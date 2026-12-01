package reconcile

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"

	"github.com/solitus0/workledger/internal/adapter/jiradatacenter"
)

type blockedJiraPullReader struct {
	fakeJiraDataClient
	started chan struct{}
	release chan struct{}
}

func (r *blockedJiraPullReader) ListIssueWorklogs(ctx context.Context, _ string) ([]jiradatacenter.Worklog, error) {
	r.started <- struct{}{}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-r.release:
		return nil, nil
	}
}

func TestJiraPullSharesPlanningReadLimitAcrossRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Channels created in the test scope let synctest observe blocked admission.
		saved := planningReads
		planningReads = make(chan struct{}, planningReadLimit)
		defer func() { planningReads = saved }()
		client := &blockedJiraPullReader{
			started: make(chan struct{}, 20),
			release: make(chan struct{}),
		}
		source := jiraPullSource{
			client: client, prefixes: []string{"TEST-"},
			resolve: func(_ context.Context, issue jiradatacenter.IssueBrief) (string, string, error) {
				return issue.Key, issue.Key, nil
			},
		}
		issues := make([]jiradatacenter.IssueBrief, 10)
		for index := range issues {
			issues[index].Key = fmt.Sprintf("TEST-%d", index+1)
		}

		canceled, cancel := context.WithCancel(t.Context())
		defer cancel()
		canceledResult, remainingResult := make(chan error, 1), make(chan error, 1)
		go func() {
			_, err := fetchJiraPullScopes(canceled, source, issues, nil)
			canceledResult <- err
		}()
		go func() {
			_, err := fetchJiraPullScopes(t.Context(), source, issues, nil)
			remainingResult <- err
		}()
		synctest.Wait()
		if got := len(client.started); got != planningReadLimit {
			t.Errorf("started %d remote reads with the first reads blocked, want %d", got, planningReadLimit)
		}
		cancel()
		close(client.release)
		if err := <-canceledResult; !errors.Is(err, context.Canceled) {
			t.Errorf("canceled pull returned %v", err)
		}
		if err := <-remainingResult; err != nil {
			t.Errorf("independent pull returned %v", err)
		}
	})
}
