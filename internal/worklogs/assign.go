package worklogs

import (
	"context"
	"database/sql"

	"fmt"
	"strings"
	"time"

	sqlitestore "github.com/solitus0/workledger/internal/store/sqlite"
)

type AssignmentExpectation struct {
	ID       string
	Revision int64
}

type AssignInput struct {
	IDs      []string
	IssueKey string
	Expected []AssignmentExpectation
}

type AssignResult struct {
	DryRun  bool
	Records []LocalWorklog
}

// LookupIDs returns existing records only, in requested order, including records
// outside a frontend's loaded date or filter. Queries stay below SQLite's limit.
func (s *Service) LookupIDs(ctx context.Context, ids []string) ([]LocalWorklog, error) {
	return lookupWorklogIDs(ctx, ids, s.store.DB())
}

func lookupWorklogIDs(ctx context.Context, ids []string, queryer sqlQueryer) ([]LocalWorklog, error) {
	found := make(map[string]LocalWorklog, len(ids))
	for start := 0; start < len(ids); start += sqliteQueryBatchSize {
		batch := ids[start:min(start+sqliteQueryBatchSize, len(ids))]
		args := make([]any, len(batch))
		for i, id := range batch {
			args[i] = id
		}
		rows, err := queryer.QueryContext(ctx, `SELECT `+activeWorklogColumns+` FROM worklogs WHERE id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(batch)), ",")+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			item, err := scanWorklog(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			found[item.ID] = item
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	items := make([]LocalWorklog, 0, len(found))
	for _, id := range ids {
		if item, ok := found[id]; ok {
			items = append(items, item)
		}
	}
	return items, nil
}

// Assign changes only the issue keys and mutation metadata of explicitly
// selected unassigned records. Validation and writes share one transaction.
func (s *Service) Assign(ctx context.Context, input AssignInput, dry bool) (AssignResult, error) {
	invalid := func(message string) error {
		return ValidationError{Issues: []ValidationIssue{{Field: "assign", Message: message}}}
	}
	if !IsValidIssueKey(input.IssueKey) {
		return AssignResult{}, invalid("issue must match <PROJECTKEY>-<NUMBER>")
	}
	if len(input.IDs) == 0 {
		return AssignResult{}, invalid("select at least one worklog ID")
	}
	seen := make(map[string]bool, len(input.IDs))
	for _, id := range input.IDs {
		if id == "" || seen[id] {
			return AssignResult{}, invalid("worklog IDs must be non-empty and unique")
		}
		seen[id] = true
	}
	expected := make(map[string]int64, len(input.Expected))
	for _, item := range input.Expected {
		if !seen[item.ID] || item.Revision <= 0 || expected[item.ID] != 0 {
			return AssignResult{}, invalid("expected revisions must match the selected IDs")
		}
		expected[item.ID] = item.Revision
	}
	if len(input.Expected) > 0 && len(expected) != len(seen) {
		return AssignResult{}, invalid("each selected worklog requires an expected revision")
	}
	if dry {
		snapshot, err := s.store.DB().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return AssignResult{}, err
		}
		defer snapshot.Rollback()
		items, err := s.prepareAssignment(ctx, snapshot, input, expected)
		if err != nil {
			return AssignResult{}, err
		}
		for i := range items {
			items[i].IssueKey = input.IssueKey
		}
		return AssignResult{DryRun: true, Records: items}, nil
	}

	var items []LocalWorklog
	err := s.store.WithImmediateTransaction(ctx, func(conn *sql.Conn) error {
		var err error
		items, err = s.prepareAssignment(ctx, conn, input, expected)
		if err != nil {
			return err
		}
		return s.persistAssignment(ctx, conn, input.IssueKey, items)
	})
	if err != nil {
		return AssignResult{}, err
	}
	return AssignResult{Records: items}, nil
}

func (s *Service) prepareAssignment(ctx context.Context, queryer sqlQueryer, input AssignInput, expected map[string]int64) ([]LocalWorklog, error) {
	items, err := lookupWorklogIDs(ctx, input.IDs, queryer)
	if err != nil {
		return nil, err
	}
	if len(items) != len(input.IDs) {
		return nil, fmt.Errorf("%w: a selected worklog no longer exists", ErrNotFound)
	}
	for _, item := range items {
		if revision, ok := expected[item.ID]; ok && revision != item.Revision {
			return nil, fmt.Errorf("%w: selected worklog %s changed; reopen assignment", ErrConflict, item.ID)
		}
		if item.IssueKey != "" {
			return nil, ValidationError{Issues: []ValidationIssue{{Field: "assign", Message: fmt.Sprintf("worklog %s already has issue %s; edit it individually", item.ID, item.IssueKey)}}}
		}
		candidate := item
		candidate.IssueKey = input.IssueKey
		if err := s.validateWorklogChange(ctx, queryer, candidate, item.ID, false, time.UTC); err != nil {
			return nil, err
		}
	}
	return items, nil
}

func (s *Service) persistAssignment(ctx context.Context, conn *sql.Conn, issueKey string, items []LocalWorklog) error {
	statement, err := conn.PrepareContext(ctx, `UPDATE worklogs SET issue_key = ?, updated_at = ?, revision = revision + 1 WHERE id = ? AND revision = ? AND issue_key = ''`)
	if err != nil {
		return err
	}
	defer statement.Close()
	now := s.now().UTC()
	for i, item := range items {
		updated, err := statement.ExecContext(ctx, issueKey, sqlitestore.RFC3339UTC(now), item.ID, item.Revision)
		if err != nil {
			return err
		}
		count, err := updated.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return ErrConflict
		}
		items[i].IssueKey = issueKey
		items[i].UpdatedAt = now
		items[i].Revision++
	}
	return nil
}
