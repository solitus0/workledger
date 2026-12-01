package worklogs

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	sqlitestore "github.com/solitus0/workledger/internal/store/sqlite"
)

// ListPullScope uses the saved inclusive start-time window and stable row order.
func ListPullScope(ctx context.Context, queryer sqlQueryer, issueKey string, from, to time.Time) ([]LocalWorklog, error) {
	rows, err := queryer.QueryContext(ctx, `SELECT `+activeWorklogColumns+` FROM worklogs
		WHERE issue_key = ? AND started_at_utc >= ? AND started_at_utc <= ? ORDER BY started_at_utc, id`,
		issueKey, sqlitestore.RFC3339UTC(from.UTC()), sqlitestore.RFC3339UTC(to.UTC()))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]LocalWorklog, 0)
	for rows.Next() {
		item, err := scanWorklog(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

type PullScope struct {
	IssueKey           string
	From, To           time.Time
	PlanID, PlanItemID string
}

// MergePullScope runs on the reserved writer so the caller can commit the merge
// and its delivery attempt together.
func MergePullScope(ctx context.Context, conn *sql.Conn, scope PullScope, desired []LocalWorklog, now time.Time) (int, error) {
	current, err := ListPullScope(ctx, conn, scope.IssueKey, scope.From, scope.To)
	if err != nil {
		return 0, err
	}

	type matchKey struct {
		issueKey, description string
		started               time.Time
		duration              int
	}
	keyOf := func(row LocalWorklog) matchKey {
		return matchKey{row.IssueKey, row.Description, row.StartedAtUTC.UTC().Truncate(time.Second), row.DurationSeconds}
	}
	matches := make(map[matchKey]int, len(current))
	for _, row := range current {
		matches[keyOf(row)]++
	}
	retained := make(map[matchKey]int, len(matches))
	var inserted []LocalWorklog
	for _, row := range desired {
		key := keyOf(row)
		if retained[key] < matches[key] {
			retained[key]++
		} else {
			inserted = append(inserted, row)
		}
	}
	var removed []LocalWorklog
	var archive []TrashArchiveInput
	for _, row := range current {
		key := keyOf(row)
		if retained[key] > 0 {
			retained[key]--
			continue
		}
		removed = append(removed, row)
		archive = append(archive, TrashArchiveInput{
			StorageScope: TrashScopeLocal, SourceWorklogID: row.ID,
			SourceCreatedAt: &row.CreatedAt, SourceUpdatedAt: &row.UpdatedAt, SourceRevision: &row.Revision,
			IssueKey: row.IssueKey, StartedAtUTC: row.StartedAtUTC, DurationSeconds: row.DurationSeconds,
			Description: row.Description, Metadata: row.Metadata, TrashedAt: now,
			ReasonCode: "pull_merge_removed_local", ReasonDetail: "Removed from local ledger during pull plan apply",
			PlanDirection: "pull", PlanID: scope.PlanID, PlanItemID: scope.PlanItemID,
		})
	}
	if len(removed) != 0 {
		if _, err := InsertTrashRowsTx(ctx, conn, archive); err != nil {
			return 0, err
		}
		if err := deletePullScopeRows(ctx, conn, removed); err != nil {
			return 0, err
		}
	}
	if _, err := insertNewWorklogs(ctx, conn, inserted, now); err != nil {
		return 0, err
	}
	return len(removed), nil
}

func deletePullScopeRows(ctx context.Context, tx *sql.Conn, rows []LocalWorklog) error {
	statement, err := tx.PrepareContext(ctx, `DELETE FROM worklogs WHERE id = ? AND revision = ?`)
	if err != nil {
		return err
	}
	defer statement.Close()
	for _, row := range rows {
		result, err := statement.ExecContext(ctx, row.ID, row.Revision)
		if err != nil {
			return err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return fmt.Errorf("%w: worklog %s changed during pull apply", ErrConflict, row.ID)
		}
	}
	return nil
}
