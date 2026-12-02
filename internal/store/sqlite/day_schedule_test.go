package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

func TestDayScheduleStorageUpgradeAndChangeTracking(t *testing.T) {
	path := filepath.Join(t.TempDir(), "worklogs.db")
	store, _, err := Bootstrap(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`INSERT INTO worklogs(id, issue_key, started_at_utc, duration_seconds, description, created_at, updated_at)
		VALUES('saved', 'APP-1', '2026-12-02T09:00:00Z', 3600, 'saved', '2026-12-02T09:00:00Z', '2026-12-02T09:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`DROP TABLE day_schedule_overrides`); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	_, err = OpenExisting(path)
	var openErr *OpenExistingError
	if !errors.As(err, &openErr) || openErr.Kind != OpenExistingErrorSchemaMismatch {
		t.Fatalf("open before upgrade = %v", err)
	}

	store, status, err := Bootstrap(path)
	if err != nil || status != StatusRepaired {
		t.Fatalf("bootstrap = %v, %v", status, err)
	}
	defer store.Close()
	var description string
	if err := store.DB().QueryRow(`SELECT description FROM worklogs WHERE id = 'saved'`).Scan(&description); err != nil || description != "saved" {
		t.Fatalf("worklog was changed during upgrade: %q, %v", description, err)
	}

	ctx := context.Background()
	tracker, err := store.NewChangeTracker(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tracker.Close()
	writer, err := OpenExisting(path)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	const date = "2026-12-02"
	zero := 0
	for _, revision := range []string{"insert", "update", ""} {
		data := DayScheduleOverride{Date: date, Revision: revision, QuotaSeconds: &zero}
		if err := writer.WithImmediateTransaction(ctx, func(conn *sql.Conn) error {
			return WriteDayScheduleOverride(ctx, conn, data)
		}); err != nil {
			t.Fatal(err)
		}
		if changed, err := tracker.Poll(ctx); err != nil || !changed {
			t.Fatalf("change tracker after %q = %v, %v", revision, changed, err)
		}
	}
	days, err := ReadDayScheduleOverrides(ctx, store.DB(), date, date)
	if err != nil || len(days) != 0 {
		t.Fatalf("cleared overrides = %+v, %v", days, err)
	}
}
