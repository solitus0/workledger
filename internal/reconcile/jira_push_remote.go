package reconcile

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/solitus0/workledger/internal/adapter/jiradatacenter"
	"github.com/solitus0/workledger/internal/config"
	"github.com/solitus0/workledger/internal/reconcile/model"
)

type jiraPushAdapter struct {
	family               string
	label                string
	resolveRoutes        func(config.EffectiveConfig, string) (jiraRouteProfile, error)
	reportingDescription func(string, string) string
	open                 func(string) (jiraPushInstance, error)
}

type jiraPushInstance struct {
	discover func(context.Context, string) ([]string, *jiraFetchFailure, error)
	inspect  func(context.Context, []jiraScopeRequest, time.Time, time.Time) map[string]jiraFetchedScope
}

type jiraScopeRequest struct {
	key, issue, instance string
	inspectCleanup       bool
}

type jiraFetchedScope struct {
	targetRows       []model.Row
	cleanupRows      []model.Row
	hasOwnedWorklogs bool
	foreignPresent   bool
	failure          *jiraFetchFailure
}

type jiraFetchFailure struct {
	reasonCode   string
	reasonDetail string
}

type jiraWorklogReader interface {
	SearchIssues(context.Context, string, []string) ([]jiradatacenter.IssueBrief, error)
	CurrentUser(context.Context) (jiradatacenter.User, error)
	ListIssueWorklogs(context.Context, string) ([]jiradatacenter.Worklog, error)
}

func newJiraPushInstance(
	client jiraWorklogReader,
	resolveKey func(context.Context, jiradatacenter.IssueBrief) (string, error),
	classify func(error) jiraFetchFailure,
	observe func(jiraScopeRequest, []jiradatacenter.Worklog, jiradatacenter.User, time.Time, time.Time) jiraFetchedScope,
) jiraPushInstance {
	return jiraPushInstance{
		discover: func(ctx context.Context, jql string) ([]string, *jiraFetchFailure, error) {
			release, err := reservePlanningRead(ctx)
			if err != nil {
				return nil, nil, err
			}
			defer release()
			issues, err := client.SearchIssues(ctx, jql, nil)
			if err != nil {
				failure := classify(err)
				return nil, &failure, nil
			}
			keys := make([]string, 0, len(issues))
			for _, issue := range issues {
				key, err := resolveKey(ctx, issue)
				if err != nil {
					return nil, nil, err
				}
				keys = append(keys, key)
			}
			return keys, nil, nil
		},
		inspect: func(ctx context.Context, requests []jiraScopeRequest, from, to time.Time) map[string]jiraFetchedScope {
			fetched := make(map[string]jiraFetchedScope, len(requests))
			release, err := reservePlanningRead(ctx)
			if err != nil {
				return fetched
			}
			defer release()
			user, err := client.CurrentUser(ctx)
			if err != nil {
				failure := classify(err)
				for _, request := range requests {
					fetched[request.key] = jiraFetchedScope{failure: &failure}
				}
				return fetched
			}
			for _, request := range requests {
				worklogs, err := client.ListIssueWorklogs(ctx, request.issue)
				if err != nil {
					failure := classify(err)
					fetched[request.key] = jiraFetchedScope{failure: &failure}
					continue
				}
				fetched[request.key] = observe(request, worklogs, user, from, to)
			}
			return fetched
		},
	}
}

func (adapter jiraPushAdapter) discoverOwnedIssues(ctx context.Context, routes jiraRouteProfile, from, to time.Time, excludedIssueKeys []string) (map[string]bool, map[string]jiraFetchFailure, error) {
	owned := make(map[string]bool)
	failures := make(map[string]jiraFetchFailure)
	excluded := stringSet(excludedIssueKeys)
	jql := fmt.Sprintf("worklogAuthor = currentUser() AND worklogDate >= \"%s\" AND worklogDate <= \"%s\"", from.Format("2006-01-02"), to.Format("2006-01-02"))
	for _, name := range sortedKeys(routes.groupedTargetInstances()) {
		instance, err := adapter.open(name)
		if err != nil {
			return nil, nil, err
		}
		keys, failure, err := instance.discover(ctx, jql)
		if err != nil {
			return nil, nil, err
		}
		if failure != nil {
			failures[name] = *failure
			continue
		}
		for _, key := range keys {
			if _, skip := excluded[key]; skip {
				continue
			}
			route, ok, err := routes.resolve(key)
			if err != nil {
				return nil, nil, err
			}
			if ok && !route.reporting && route.targetInstance == name {
				owned[key] = true
			}
		}
	}
	return owned, failures, nil
}

func (adapter jiraPushAdapter) fetchScopes(ctx context.Context, requests []jiraScopeRequest, from, to time.Time) (map[string]jiraFetchedScope, error) {
	grouped := make(map[string][]jiraScopeRequest)
	for _, request := range requests {
		grouped[request.instance] = append(grouped[request.instance], request)
	}
	instances := make(map[string]jiraPushInstance, len(grouped))
	names := sortedKeys(grouped)
	for _, name := range names {
		instance, err := adapter.open(name)
		if err != nil {
			return nil, err
		}
		instances[name] = instance
	}

	fetched := make(map[string]jiraFetchedScope, len(requests))
	for start := 0; start < len(names); start += planningReadLimit {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		batch := names[start:min(start+planningReadLimit, len(names))]
		results := make(chan map[string]jiraFetchedScope, len(batch))
		var group sync.WaitGroup
		for _, name := range batch {
			group.Go(func() {
				results <- instances[name].inspect(ctx, grouped[name], from, to)
			})
		}
		group.Wait()
		close(results)
		for scopes := range results {
			for key, scope := range scopes {
				fetched[key] = scope
			}
		}
	}
	return fetched, ctx.Err()
}
