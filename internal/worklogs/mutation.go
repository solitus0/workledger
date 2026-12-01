package worklogs

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"
	sqlitestore "github.com/solitus0/workledger/internal/store/sqlite"
)

// A preview may validate a read snapshot. Executed mutations must validate on
// the same reserved writer used to persist the result.
type conflictReporting int

const (
	allConflicts conflictReporting = iota
	firstConflict
)

func (s *Service) validateWorklogChange(ctx context.Context, queryer sqlQueryer, candidate LocalWorklog, excludeID string, force bool, location *time.Location) error {
	if force {
		return nil
	}
	existing, err := s.listActiveOverlappingWithQueryer(ctx, candidate.StartedAtUTC, worklogEnd(candidate), queryer)
	if err != nil {
		return err
	}
	return candidateConflict(candidate, existing, excludeID, location, allConflicts)
}

func (s *Service) validateCandidates(ctx context.Context, queryer sqlQueryer, candidates []LocalWorklog, location *time.Location, force bool, reporting conflictReporting) error {
	if force || len(candidates) == 0 {
		return nil
	}
	start, end := worklogEnvelope(candidates)
	existing, err := s.listActiveOverlappingWithQueryer(ctx, start, end, queryer)
	if err != nil {
		return err
	}
	for _, candidate := range candidates {
		if err := candidateConflict(candidate, existing, "", location, reporting); err != nil {
			return err
		}
		existing = append(existing, candidate)
	}
	return nil
}

func candidateConflict(candidate LocalWorklog, existing []LocalWorklog, excludeID string, location *time.Location, reporting conflictReporting) error {
	detail := ConflictDetail{}
	for _, item := range existing {
		if excludeID != "" && item.ID == excludeID {
			continue
		}
		duplicate := isDuplicate(candidate, item)
		if !duplicate && !overlaps(candidate, item) {
			continue
		}
		if reporting == firstConflict {
			return conflictValidation(candidate, item, location)
		}
		detail.ConflictingIDs = append(detail.ConflictingIDs, item.ID)
		if duplicate {
			detail.Reason = "duplicate"
			continue
		}
		if detail.Reason == "" {
			detail.Reason = "overlap"
		}
		detail.ConflictingWindows = append(detail.ConflictingWindows, conflictWindow(item))
	}
	if detail.Reason == "" {
		return nil
	}
	detail.Attempted = ToRecordView(candidate, location)
	return ValidationError{Conflict: &detail}
}

func conflictWindow(item LocalWorklog) [2]string {
	return [2]string{sqlitestore.RFC3339UTC(item.StartedAtUTC), sqlitestore.RFC3339UTC(worklogEnd(item))}
}

type worklogPreparer interface {
	PrepareContext(context.Context, string) (*sql.Stmt, error)
}

func (s *Service) insertNewWorklogs(ctx context.Context, tx worklogPreparer, candidates []LocalWorklog) ([]LocalWorklog, error) {
	now := s.now().UTC()
	created := make([]LocalWorklog, len(candidates))
	for index, candidate := range candidates {
		candidate.ID = uuid.NewString()
		candidate.Revision = 1
		candidate.CreatedAt = now
		candidate.UpdatedAt = now
		created[index] = candidate
	}
	if err := insertWorklogs(ctx, tx, created); err != nil {
		return nil, err
	}
	return created, nil
}

func insertWorklogs(ctx context.Context, tx worklogPreparer, records []LocalWorklog) error {
	if len(records) == 0 {
		return nil
	}
	statement, err := tx.PrepareContext(ctx, `INSERT INTO worklogs(id, issue_key, started_at_utc, duration_seconds, description, created_at, updated_at, revision, metadata_json) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer statement.Close()
	for _, record := range records {
		if _, err := statement.ExecContext(ctx, record.ID, record.IssueKey, sqlitestore.RFC3339UTC(record.StartedAtUTC),
			record.DurationSeconds, record.Description, sqlitestore.RFC3339UTC(record.CreatedAt), sqlitestore.RFC3339UTC(record.UpdatedAt),
			record.Revision, record.Metadata); err != nil {
			return err
		}
	}
	return nil
}
