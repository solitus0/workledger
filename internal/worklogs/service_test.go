package worklogs

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/solitus0/workledger/internal/config"
	sqlitestore "github.com/solitus0/workledger/internal/store/sqlite"
)

func TestUpdateAndDeleteRejectStaleRevision(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()
	createdAt := time.Date(2026, 5, 1, 10, 15, 0, 0, time.UTC)
	service.now = func() time.Time { return createdAt }
	cfg := config.EffectiveConfig{Location: time.UTC}
	added, err := service.Add(context.Background(), cfg, AddInput{IssueKey: "APP-1", StartedUTC: "2026-05-01T09:00:00Z", Duration: "15m", Description: "initial"})
	if err != nil {
		t.Fatalf("Add failed: %v", err)
	}
	original := added.Records[0]
	if !original.CreatedAt.Equal(createdAt) || !original.UpdatedAt.Equal(createdAt) {
		t.Fatalf("created timestamps = %s/%s, want %s", original.CreatedAt, original.UpdatedAt, createdAt)
	}
	updatedAt := createdAt.Add(45 * time.Minute)
	service.now = func() time.Time { return updatedAt }
	description := "updated"
	updated, err := service.Update(context.Background(), cfg, original.ID, PatchInput{Description: &description, ExpectedRevision: original.Revision})
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	if updated.Revision != original.Revision+1 {
		t.Fatalf("revision = %d, want %d", updated.Revision, original.Revision+1)
	}
	if !updated.CreatedAt.Equal(createdAt) || !updated.UpdatedAt.Equal(updatedAt) {
		t.Fatalf("updated timestamps = %s/%s, want %s/%s", updated.CreatedAt, updated.UpdatedAt, createdAt, updatedAt)
	}
	shown, err := service.Show(context.Background(), original.ID)
	if err != nil {
		t.Fatalf("Show failed: %v", err)
	}
	if !shown.CreatedAt.Equal(createdAt) || !shown.UpdatedAt.Equal(updatedAt) {
		t.Fatalf("shown timestamps = %s/%s, want %s/%s", shown.CreatedAt, shown.UpdatedAt, createdAt, updatedAt)
	}

	staleDescription := "stale"
	_, err = service.Update(context.Background(), cfg, original.ID, PatchInput{Description: &staleDescription, ExpectedRevision: original.Revision})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("stale update error = %v, want ErrConflict", err)
	}
	_, err = service.Delete(context.Background(), original.ID, original.Revision)
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("stale delete error = %v, want ErrConflict", err)
	}
	if _, err := service.Delete(context.Background(), original.ID, updated.Revision); err != nil {
		t.Fatalf("Delete current revision failed: %v", err)
	}
}

func TestActiveIssueTotalSecondsSumsExactActiveIssueAcrossAllDates(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()
	cfg := config.EffectiveConfig{Location: time.UTC}
	ctx := context.Background()

	first := mustAddWorklog(t, service, cfg, AddInput{
		IssueKey: "APP-1", StartedUTC: "2026-05-01T09:00:00Z", Duration: "1h", Description: "first",
	})
	mustAddWorklog(t, service, cfg, AddInput{
		IssueKey: "APP-1", StartedUTC: "2026-06-01T09:00:00Z", Duration: "2h30m", Description: "second",
	})
	mustAddWorklog(t, service, cfg, AddInput{
		IssueKey: "APP-10", StartedUTC: "2026-07-01T09:00:00Z", Duration: "4h", Description: "nearby key",
	})

	total, err := service.ActiveIssueTotalSeconds(ctx, "APP-1")
	if err != nil || total != 3*3600+30*60 {
		t.Fatalf("active issue total = %d, err=%v", total, err)
	}

	if _, err := service.Delete(ctx, first.ID, first.Revision); err != nil {
		t.Fatalf("delete first worklog: %v", err)
	}
	total, err = service.ActiveIssueTotalSeconds(ctx, "APP-1")
	if err != nil || total != 2*3600+30*60 {
		t.Fatalf("active issue total after delete = %d, err=%v", total, err)
	}
}

func TestActiveIssueTotalSecondsValidatesIssueKey(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()

	_, err := service.ActiveIssueTotalSeconds(context.Background(), "app-1")
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("invalid issue total error = %v, want ErrValidation", err)
	}
}

func TestDeleteBatchExpectedRejectsChangedMembershipAndDeletesExactSnapshot(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()
	cfg := config.EffectiveConfig{Location: time.UTC}
	ctx := context.Background()

	first, err := service.Add(ctx, cfg, AddInput{IssueKey: "APP-1", StartedUTC: "2026-05-21T09:00:00Z", Duration: "1h", Description: "first"})
	if err != nil {
		t.Fatalf("add first: %v", err)
	}
	second, err := service.Add(ctx, cfg, AddInput{IssueKey: "APP-2", StartedUTC: "2026-05-21T10:00:00Z", Duration: "1h", Description: "second"})
	if err != nil {
		t.Fatalf("add second: %v", err)
	}
	expected := []DeleteExpectation{
		{ID: first.Records[0].ID, Revision: first.Records[0].Revision},
		{ID: second.Records[0].ID, Revision: second.Records[0].Revision},
	}
	filters := ListFilters{From: "2026-05-21", To: "2026-05-21"}

	third, err := service.Add(ctx, cfg, AddInput{IssueKey: "APP-3", StartedUTC: "2026-05-21T11:00:00Z", Duration: "1h", Description: "added after confirmation"})
	if err != nil {
		t.Fatalf("add third: %v", err)
	}
	if _, err := service.DeleteBatchExpected(ctx, cfg, filters, expected); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed membership error = %v, want ErrConflict", err)
	}
	remaining, _, err := service.List(ctx, cfg, filters)
	if err != nil || len(remaining) != 3 {
		t.Fatalf("membership conflict partially deleted rows: count=%d err=%v", len(remaining), err)
	}

	expected = append(expected, DeleteExpectation{ID: third.Records[0].ID, Revision: third.Records[0].Revision})
	result, err := service.DeleteBatchExpected(ctx, cfg, filters, expected)
	if err != nil {
		t.Fatalf("delete exact snapshot: %v", err)
	}
	if len(result.Deleted) != 3 || len(result.Items) != 3 {
		t.Fatalf("delete exact result = %#v", result)
	}
	remaining, _, err = service.List(ctx, cfg, filters)
	if err != nil || len(remaining) != 0 {
		t.Fatalf("exact snapshot remained: count=%d err=%v", len(remaining), err)
	}
}

func TestDeleteBatchExpectedRejectsStaleRevisionWithoutPartialDelete(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()
	cfg := config.EffectiveConfig{Location: time.UTC}
	ctx := context.Background()
	first, err := service.Add(ctx, cfg, AddInput{IssueKey: "APP-1", StartedUTC: "2026-05-21T09:00:00Z", Duration: "1h", Description: "first"})
	if err != nil {
		t.Fatalf("add first: %v", err)
	}
	second, err := service.Add(ctx, cfg, AddInput{IssueKey: "APP-2", StartedUTC: "2026-05-21T10:00:00Z", Duration: "1h", Description: "second"})
	if err != nil {
		t.Fatalf("add second: %v", err)
	}
	description := "changed"
	if _, err := service.Update(ctx, cfg, second.Records[0].ID, PatchInput{Description: &description, ExpectedRevision: second.Records[0].Revision}); err != nil {
		t.Fatalf("update second: %v", err)
	}
	expected := []DeleteExpectation{
		{ID: first.Records[0].ID, Revision: first.Records[0].Revision},
		{ID: second.Records[0].ID, Revision: second.Records[0].Revision},
	}
	filters := ListFilters{From: "2026-05-21", To: "2026-05-21"}
	if _, err := service.DeleteBatchExpected(ctx, cfg, filters, expected); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale revision error = %v, want ErrConflict", err)
	}
	remaining, _, err := service.List(ctx, cfg, filters)
	if err != nil || len(remaining) != 2 {
		t.Fatalf("revision conflict partially deleted rows: count=%d err=%v", len(remaining), err)
	}
}

func TestDeleteBatchCreatedWithinUsesInclusiveCapturedWindow(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()
	cfg := config.EffectiveConfig{Location: time.UTC}
	ctx := context.Background()
	capturedNow := time.Date(2026, 5, 21, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		createdAt time.Time
		startedAt string
		want      bool
	}{
		{createdAt: capturedNow.Add(-15 * time.Minute), startedAt: "2026-05-21T06:00:00Z", want: true},
		{createdAt: capturedNow.Add(-10 * time.Minute), startedAt: "2026-05-21T07:00:00Z", want: true},
		{createdAt: capturedNow, startedAt: "2026-05-21T08:00:00Z", want: true},
		{createdAt: capturedNow.Add(-15*time.Minute - time.Second), startedAt: "2026-05-21T09:00:00Z"},
		{createdAt: capturedNow.Add(time.Second), startedAt: "2026-05-21T10:00:00Z"},
	}
	for index, test := range tests {
		createdAt := test.createdAt
		service.now = func() time.Time { return createdAt }
		mustAddWorklog(t, service, cfg, AddInput{
			IssueKey: "APP-" + strconv.Itoa(index+1), StartedUTC: test.startedAt, Duration: "15m", Description: "seed",
		})
	}

	nowCalls := 0
	service.now = func() time.Time {
		nowCalls++
		return capturedNow
	}
	result, err := service.DeleteBatch(ctx, cfg, DeleteFilters{CreatedWithin: "15m"}, true)
	if err != nil {
		t.Fatalf("DeleteBatch failed: %v", err)
	}
	if nowCalls != 1 {
		t.Fatalf("now called %d times, want exactly once", nowCalls)
	}
	if len(result.Items) != 3 {
		t.Fatalf("matched %d items, want 3", len(result.Items))
	}
	if result.Filters.CreatedFrom == nil || !result.Filters.CreatedFrom.Equal(capturedNow.Add(-15*time.Minute)) || result.Filters.CreatedTo == nil || !result.Filters.CreatedTo.Equal(capturedNow) {
		t.Fatalf("unexpected effective creation window: %#v", result.Filters)
	}
}

func TestDeleteBatchCreatedWithinCombinesWithExistingSelectors(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()
	cfg := config.EffectiveConfig{Location: time.UTC}
	ctx := context.Background()
	now := time.Date(2026, 5, 21, 12, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return now.Add(-5 * time.Minute) }
	mustAddWorklog(t, service, cfg, AddInput{IssueKey: "APP-1", StartedUTC: "2026-05-21T09:00:00Z", Duration: "15m", Description: "match"})
	mustAddWorklog(t, service, cfg, AddInput{IssueKey: "APP-2", StartedUTC: "2026-05-21T10:00:00Z", Duration: "15m", Description: "wrong issue"})
	mustAddWorklog(t, service, cfg, AddInput{IssueKey: "APP-1", StartedUTC: "2026-05-22T09:00:00Z", Duration: "15m", Description: "wrong date"})
	service.now = func() time.Time { return now }

	result, err := service.DeleteBatch(ctx, cfg, DeleteFilters{
		ListFilters:   ListFilters{Issue: "APP-1", From: "2026-05-21", To: "2026-05-21"},
		CreatedWithin: "15m",
	}, true)
	if err != nil {
		t.Fatalf("DeleteBatch failed: %v", err)
	}
	if len(result.Items) != 1 || result.Items[0].IssueKey != "APP-1" || result.Items[0].Description != "match" {
		t.Fatalf("unexpected combined-filter result: %#v", result.Items)
	}
}

func TestDeleteBatchCreatedWithinDeletesRecentlyPulledStyleRow(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()
	now := time.Date(2026, 5, 21, 12, 0, 0, 0, time.UTC)
	createdAt := sqlitestore.RFC3339UTC(now.Add(-time.Minute))
	if _, err := store.DB().Exec(`INSERT INTO worklogs(id, issue_key, started_at_utc, duration_seconds, description, created_at, updated_at, revision) VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
		"pulled-row", "APP-1", "2026-04-01T09:00:00Z", 900, "recently pulled", createdAt, createdAt, 1); err != nil {
		t.Fatalf("seed pulled-style row: %v", err)
	}
	service.now = func() time.Time { return now }

	result, err := service.DeleteBatch(context.Background(), config.EffectiveConfig{Location: time.UTC}, DeleteFilters{CreatedWithin: "15m"}, false)
	if err != nil {
		t.Fatalf("DeleteBatch failed: %v", err)
	}
	if len(result.Deleted) != 1 || result.Deleted[0].ID != "pulled-row" {
		t.Fatalf("unexpected deletion result: %#v", result.Deleted)
	}
	var activeCount, trashCount int
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM worklogs WHERE id = 'pulled-row'`).Scan(&activeCount); err != nil {
		t.Fatal(err)
	}
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM trashed_worklogs WHERE source_worklog_id = 'pulled-row' AND source_created_at = ?`, createdAt).Scan(&trashCount); err != nil {
		t.Fatal(err)
	}
	if activeCount != 0 || trashCount != 1 {
		t.Fatalf("pulled row active=%d trash=%d", activeCount, trashCount)
	}
}

func TestDeleteBatchCreatedWithinValidation(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()
	cfg := config.EffectiveConfig{Location: time.UTC}

	for _, value := range []string{"invalid", "0s", "-1s", "1500ms"} {
		t.Run(value, func(t *testing.T) {
			_, err := service.DeleteBatch(context.Background(), cfg, DeleteFilters{CreatedWithin: value}, true)
			if !errors.Is(err, ErrValidation) {
				t.Fatalf("DeleteBatch(%q) error = %v, want validation error", value, err)
			}
		})
	}
	if _, err := service.DeleteBatch(context.Background(), cfg, DeleteFilters{}, true); !errors.Is(err, ErrValidation) {
		t.Fatalf("selectorless DeleteBatch error = %v, want validation error", err)
	}
}

func TestTUIFacingReadsHonorCancellation(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()
	cfg := config.EffectiveConfig{Location: time.UTC}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, _, err := service.List(ctx, cfg, ListFilters{Today: true}); !errors.Is(err, context.Canceled) {
		t.Fatalf("List cancellation = %v", err)
	}
	if _, err := service.Show(ctx, "missing"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Show cancellation = %v", err)
	}
	if _, err := service.Context(ctx, cfg, ContextInput{Today: true, NoLunch: true}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Context cancellation = %v", err)
	}
}

func TestParseDateSelectorAtSupportsSemanticWeekdays(t *testing.T) {
	fixedNow := func() time.Time {
		return time.Date(2026, 5, 6, 12, 0, 0, 0, time.UTC)
	}
	tests := []struct {
		selector string
		want     string
	}{
		{selector: "mon", want: "2026-05-04T00:00:00Z"},
		{selector: "tue", want: "2026-05-05T00:00:00Z"},
		{selector: "wed", want: "2026-05-06T00:00:00Z"},
		{selector: "thu", want: "2026-05-07T00:00:00Z"},
		{selector: "fri", want: "2026-05-08T00:00:00Z"},
		{selector: "sat", want: "2026-05-09T00:00:00Z"},
		{selector: "sun", want: "2026-05-10T00:00:00Z"},
	}

	for _, tc := range tests {
		t.Run(tc.selector, func(t *testing.T) {
			got, err := parseDateSelectorAt(tc.selector, time.UTC, fixedNow)
			if err != nil {
				t.Fatalf("parse date selector: %v", err)
			}
			if formatted := got.Format(time.RFC3339); formatted != tc.want {
				t.Fatalf("expected %s, got %s", tc.want, formatted)
			}
		})
	}
}

func TestParseSemanticWeekdayUsesEffectiveLocalWeek(t *testing.T) {
	location, err := time.LoadLocation("Europe/Vilnius")
	if err != nil {
		t.Fatalf("load location: %v", err)
	}
	fixedNow := func() time.Time {
		return time.Date(2026, 5, 10, 22, 30, 0, 0, time.UTC)
	}

	date, err := parseDateSelectorAt("sun", location, fixedNow)
	if err != nil {
		t.Fatalf("parse date selector: %v", err)
	}
	if got := date.Format(time.RFC3339); got != "2026-05-17T00:00:00+03:00" {
		t.Fatalf("expected Sunday in the Vilnius local week, got %s", got)
	}

	started, err := parseLocalTimestampAt("sunT08:00", location, fixedNow)
	if err != nil {
		t.Fatalf("parse local timestamp: %v", err)
	}
	if got := started.Format(time.RFC3339); got != "2026-05-17T05:00:00Z" {
		t.Fatalf("expected local Sunday timestamp in UTC, got %s", got)
	}
}

func TestParseLocalTimestampPreservesDSTValidation(t *testing.T) {
	location, err := time.LoadLocation("Europe/Vilnius")
	if err != nil {
		t.Fatalf("load location: %v", err)
	}

	if _, err := parseLocalTimestampAt("2026-03-29T03:30", location, time.Now); err == nil || err.Error() != "local time does not exist in the effective timezone" {
		t.Fatalf("expected nonexistent local time error, got %v", err)
	}
	if _, err := parseLocalTimestampAt("2026-10-25T03:30", location, time.Now); err == nil || err.Error() != "local time is ambiguous in the effective timezone" {
		t.Fatalf("expected ambiguous local time error, got %v", err)
	}
}

func TestParseDateSelectorAtUsesCanonicalFormatError(t *testing.T) {
	want := "date must use YYYY-MM-DD, today, yesterday, tomorrow, mon, tue, wed, thu, fri, sat, sun, +Nd, or -Nd"
	for _, value := range []string{"monday", "Mon", "+xd", "2026-02-30"} {
		t.Run(value, func(t *testing.T) {
			_, err := parseDateSelectorAt(value, time.UTC, time.Now)
			if err == nil || err.Error() != want {
				t.Fatalf("expected %q, got %v", want, err)
			}
		})
	}
}

func TestNormalizeListFiltersAtSupportsSemanticWeekdayRange(t *testing.T) {
	cfg := config.EffectiveConfig{Location: time.UTC}
	fixedNow := func() time.Time {
		return time.Date(2026, 5, 6, 12, 0, 0, 0, time.UTC)
	}

	effective, err := normalizeListFiltersAt(cfg, ListFilters{From: "mon", To: "fri"}, false, fixedNow)
	if err != nil {
		t.Fatalf("normalize weekday range: %v", err)
	}
	if got := effective.From.Format(time.RFC3339); got != "2026-05-04T00:00:00Z" {
		t.Fatalf("unexpected range start %s", got)
	}
	if got := effective.To.Format(time.RFC3339); got != "2026-05-08T23:59:59Z" {
		t.Fatalf("unexpected range end %s", got)
	}
}

func TestSemanticWeekdayTimestampWorksAcrossWritePaths(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()

	cfg := config.EffectiveConfig{Location: time.UTC, MinimumDurationSeconds: 900}

	added, err := service.Add(context.Background(), cfg, AddInput{
		IssueKey:    "ABC-123",
		Started:     "monT08:00",
		Duration:    "30m",
		Description: "Semantic add",
	})
	if err != nil {
		t.Fatalf("add with semantic weekday: %v", err)
	}
	if got := added.Records[0].StartedAtUTC; got.Weekday() != time.Monday || got.Format("15:04") != "08:00" {
		t.Fatalf("unexpected add timestamp %s", got.Format(time.RFC3339))
	}

	updatedStarted := "monT09:00"
	updated, err := service.Update(context.Background(), cfg, added.Records[0].ID, PatchInput{Started: &updatedStarted, ExpectedRevision: added.Records[0].Revision})
	if err != nil {
		t.Fatalf("update with semantic weekday: %v", err)
	}
	if got := updated.StartedAtUTC; got.Weekday() != time.Monday || got.Format("15:04") != "09:00" {
		t.Fatalf("unexpected update timestamp %s", got.Format(time.RFC3339))
	}

	batchStarted := "monT10:00"
	durationSeconds := 1800
	applied, err := service.Apply(context.Background(), cfg, RawApplyPayload{Adds: []RawApplyAdd{{
		IssueKey:        "ABC-124",
		StartedAt:       &batchStarted,
		DurationSeconds: &durationSeconds,
		Description:     "Semantic batch",
	}}}, false, true)
	if err != nil {
		t.Fatalf("apply with semantic weekday: %v", err)
	}
	if got := applied.Records[0].StartedAtUTC; got.Weekday() != time.Monday || got.Format("15:04") != "10:00" {
		t.Fatalf("unexpected batch timestamp %s", got.Format(time.RFC3339))
	}
}

func TestNormalizeListFiltersAtWeekShortcuts(t *testing.T) {
	cfg := config.EffectiveConfig{Location: time.UTC}
	fixedNow := func() time.Time {
		return time.Date(2026, 5, 6, 12, 0, 0, 0, time.UTC)
	}

	current, err := normalizeListFiltersAt(cfg, ListFilters{CurrentWeek: true}, false, fixedNow)
	if err != nil {
		t.Fatalf("current week filters failed: %v", err)
	}
	if current.From == nil || current.To == nil {
		t.Fatal("expected current week bounds")
	}
	if got := current.From.Format(time.RFC3339); got != "2026-05-04T00:00:00Z" {
		t.Fatalf("unexpected current week from %s", got)
	}
	if got := current.To.Format(time.RFC3339); got != "2026-05-10T23:59:59Z" {
		t.Fatalf("unexpected current week to %s", got)
	}

	last, err := normalizeListFiltersAt(cfg, ListFilters{LastWeek: true}, false, fixedNow)
	if err != nil {
		t.Fatalf("last week filters failed: %v", err)
	}
	if last.From == nil || last.To == nil {
		t.Fatal("expected last week bounds")
	}
	if got := last.From.Format(time.RFC3339); got != "2026-04-27T00:00:00Z" {
		t.Fatalf("unexpected last week from %s", got)
	}
	if got := last.To.Format(time.RFC3339); got != "2026-05-03T23:59:59Z" {
		t.Fatalf("unexpected last week to %s", got)
	}
}

func TestNormalizeListFiltersAtRelativeDayShortcuts(t *testing.T) {
	cfg := config.EffectiveConfig{Location: time.UTC}
	fixedNow := func() time.Time {
		return time.Date(2026, 5, 6, 12, 0, 0, 0, time.UTC)
	}

	tomorrow, err := normalizeListFiltersAt(cfg, ListFilters{Tomorrow: true}, false, fixedNow)
	if err != nil {
		t.Fatalf("tomorrow filters failed: %v", err)
	}
	if tomorrow.From == nil || tomorrow.To == nil {
		t.Fatal("expected tomorrow bounds")
	}
	if got := tomorrow.From.Format(time.RFC3339); got != "2026-05-07T00:00:00Z" {
		t.Fatalf("unexpected tomorrow from %s", got)
	}
	if got := tomorrow.To.Format(time.RFC3339); got != "2026-05-07T23:59:59Z" {
		t.Fatalf("unexpected tomorrow to %s", got)
	}
}

func TestNormalizeListFiltersAtWeekdayShortcuts(t *testing.T) {
	cfg := config.EffectiveConfig{Location: time.UTC}
	fixedNow := func() time.Time {
		return time.Date(2026, 5, 6, 12, 0, 0, 0, time.UTC)
	}

	monday, err := normalizeListFiltersAt(cfg, ListFilters{Monday: true}, false, fixedNow)
	if err != nil {
		t.Fatalf("monday filters failed: %v", err)
	}
	if got := monday.From.Format(time.RFC3339); got != "2026-05-04T00:00:00Z" {
		t.Fatalf("unexpected monday from %s", got)
	}
	if got := monday.To.Format(time.RFC3339); got != "2026-05-04T23:59:59Z" {
		t.Fatalf("unexpected monday to %s", got)
	}

	sunday, err := normalizeListFiltersAt(cfg, ListFilters{Sunday: true}, false, fixedNow)
	if err != nil {
		t.Fatalf("sunday filters failed: %v", err)
	}
	if got := sunday.From.Format(time.RFC3339); got != "2026-05-10T00:00:00Z" {
		t.Fatalf("unexpected sunday from %s", got)
	}
	if got := sunday.To.Format(time.RFC3339); got != "2026-05-10T23:59:59Z" {
		t.Fatalf("unexpected sunday to %s", got)
	}
}

func TestNormalizeListFiltersAtWeekdayShortcutsWithWeekOffset(t *testing.T) {
	cfg := config.EffectiveConfig{Location: time.UTC}
	fixedNow := func() time.Time {
		return time.Date(2026, 5, 6, 12, 0, 0, 0, time.UTC)
	}

	previousMonday, err := normalizeListFiltersAt(cfg, ListFilters{Monday: true, WeekOffset: -1, WeekOffsetSet: true}, false, fixedNow)
	if err != nil {
		t.Fatalf("previous monday filters failed: %v", err)
	}
	if got := previousMonday.From.Format(time.RFC3339); got != "2026-04-27T00:00:00Z" {
		t.Fatalf("unexpected previous monday from %s", got)
	}
	if got := previousMonday.To.Format(time.RFC3339); got != "2026-04-27T23:59:59Z" {
		t.Fatalf("unexpected previous monday to %s", got)
	}

	nextFriday, err := normalizeListFiltersAt(cfg, ListFilters{Friday: true, WeekOffset: 1, WeekOffsetSet: true}, false, fixedNow)
	if err != nil {
		t.Fatalf("next friday filters failed: %v", err)
	}
	if got := nextFriday.From.Format(time.RFC3339); got != "2026-05-15T00:00:00Z" {
		t.Fatalf("unexpected next friday from %s", got)
	}
	if got := nextFriday.To.Format(time.RFC3339); got != "2026-05-15T23:59:59Z" {
		t.Fatalf("unexpected next friday to %s", got)
	}
}

func TestNormalizeListFiltersAtMonthShortcuts(t *testing.T) {
	cfg := config.EffectiveConfig{Location: time.UTC}
	fixedNow := func() time.Time {
		return time.Date(2026, 5, 6, 12, 0, 0, 0, time.UTC)
	}

	current, err := normalizeListFiltersAt(cfg, ListFilters{CurrentMonth: true}, false, fixedNow)
	if err != nil {
		t.Fatalf("current month filters failed: %v", err)
	}
	if current.From == nil || current.To == nil {
		t.Fatal("expected current month bounds")
	}
	if got := current.From.Format(time.RFC3339); got != "2026-05-01T00:00:00Z" {
		t.Fatalf("unexpected current month from %s", got)
	}
	if got := current.To.Format(time.RFC3339); got != "2026-05-31T23:59:59Z" {
		t.Fatalf("unexpected current month to %s", got)
	}

	last, err := normalizeListFiltersAt(cfg, ListFilters{LastMonth: true}, false, fixedNow)
	if err != nil {
		t.Fatalf("last month filters failed: %v", err)
	}
	if last.From == nil || last.To == nil {
		t.Fatal("expected last month bounds")
	}
	if got := last.From.Format(time.RFC3339); got != "2026-04-01T00:00:00Z" {
		t.Fatalf("unexpected last month from %s", got)
	}
	if got := last.To.Format(time.RFC3339); got != "2026-04-30T23:59:59Z" {
		t.Fatalf("unexpected last month to %s", got)
	}
}

func TestNormalizeListFiltersAtLastMonthYearBoundary(t *testing.T) {
	cfg := config.EffectiveConfig{Location: time.UTC}
	fixedNow := func() time.Time {
		return time.Date(2026, 1, 6, 12, 0, 0, 0, time.UTC)
	}

	last, err := normalizeListFiltersAt(cfg, ListFilters{LastMonth: true}, false, fixedNow)
	if err != nil {
		t.Fatalf("last month filters failed: %v", err)
	}
	if last.From == nil || last.To == nil {
		t.Fatal("expected last month bounds")
	}
	if got := last.From.Format(time.RFC3339); got != "2025-12-01T00:00:00Z" {
		t.Fatalf("unexpected last month from %s", got)
	}
	if got := last.To.Format(time.RFC3339); got != "2025-12-31T23:59:59Z" {
		t.Fatalf("unexpected last month to %s", got)
	}
}

func TestNormalizeContextFiltersAtWeekShortcuts(t *testing.T) {
	cfg := config.EffectiveConfig{Location: time.UTC}
	fixedNow := func() time.Time {
		return time.Date(2026, 5, 6, 12, 0, 0, 0, time.UTC)
	}

	current, err := normalizeContextFiltersAt(cfg, ContextInput{CurrentWeek: true}, fixedNow)
	if err != nil {
		t.Fatalf("current week context failed: %v", err)
	}
	if current.From == nil || current.To == nil {
		t.Fatal("expected current week bounds")
	}
	if got := current.From.Format(time.RFC3339); got != "2026-05-04T00:00:00Z" {
		t.Fatalf("unexpected current week from %s", got)
	}
	if got := current.To.Format(time.RFC3339); got != "2026-05-10T23:59:59Z" {
		t.Fatalf("unexpected current week to %s", got)
	}

	last, err := normalizeContextFiltersAt(cfg, ContextInput{LastWeek: true}, fixedNow)
	if err != nil {
		t.Fatalf("last week context failed: %v", err)
	}
	if last.From == nil || last.To == nil {
		t.Fatal("expected last week bounds")
	}
	if got := last.From.Format(time.RFC3339); got != "2026-04-27T00:00:00Z" {
		t.Fatalf("unexpected last week from %s", got)
	}
	if got := last.To.Format(time.RFC3339); got != "2026-05-03T23:59:59Z" {
		t.Fatalf("unexpected last week to %s", got)
	}
}

func TestNormalizeContextFiltersAtWeekdayShortcuts(t *testing.T) {
	cfg := config.EffectiveConfig{Location: time.UTC}
	fixedNow := func() time.Time {
		return time.Date(2026, 5, 6, 12, 0, 0, 0, time.UTC)
	}

	friday, err := normalizeContextFiltersAt(cfg, ContextInput{Friday: true}, fixedNow)
	if err != nil {
		t.Fatalf("friday context failed: %v", err)
	}
	if got := friday.From.Format(time.RFC3339); got != "2026-05-08T00:00:00Z" {
		t.Fatalf("unexpected friday from %s", got)
	}
	if got := friday.To.Format(time.RFC3339); got != "2026-05-08T23:59:59Z" {
		t.Fatalf("unexpected friday to %s", got)
	}
}

func TestNormalizeContextFiltersAtWeekdayShortcutsWithWeekOffset(t *testing.T) {
	cfg := config.EffectiveConfig{Location: time.UTC}
	fixedNow := func() time.Time {
		return time.Date(2026, 5, 6, 12, 0, 0, 0, time.UTC)
	}

	previousFriday, err := normalizeContextFiltersAt(cfg, ContextInput{Friday: true, WeekOffset: -1, WeekOffsetSet: true}, fixedNow)
	if err != nil {
		t.Fatalf("previous friday context failed: %v", err)
	}
	if got := previousFriday.From.Format(time.RFC3339); got != "2026-05-01T00:00:00Z" {
		t.Fatalf("unexpected previous friday from %s", got)
	}
	if got := previousFriday.To.Format(time.RFC3339); got != "2026-05-01T23:59:59Z" {
		t.Fatalf("unexpected previous friday to %s", got)
	}
}

func TestNormalizeContextFiltersAtMonthShortcuts(t *testing.T) {
	cfg := config.EffectiveConfig{Location: time.UTC}
	fixedNow := func() time.Time {
		return time.Date(2026, 5, 6, 12, 0, 0, 0, time.UTC)
	}

	current, err := normalizeContextFiltersAt(cfg, ContextInput{CurrentMonth: true}, fixedNow)
	if err != nil {
		t.Fatalf("current month context failed: %v", err)
	}
	if current.From == nil || current.To == nil {
		t.Fatal("expected current month bounds")
	}
	if got := current.From.Format(time.RFC3339); got != "2026-05-01T00:00:00Z" {
		t.Fatalf("unexpected current month from %s", got)
	}
	if got := current.To.Format(time.RFC3339); got != "2026-05-31T23:59:59Z" {
		t.Fatalf("unexpected current month to %s", got)
	}

	last, err := normalizeContextFiltersAt(cfg, ContextInput{LastMonth: true}, fixedNow)
	if err != nil {
		t.Fatalf("last month context failed: %v", err)
	}
	if last.From == nil || last.To == nil {
		t.Fatal("expected last month bounds")
	}
	if got := last.From.Format(time.RFC3339); got != "2026-04-01T00:00:00Z" {
		t.Fatalf("unexpected last month from %s", got)
	}
	if got := last.To.Format(time.RFC3339); got != "2026-04-30T23:59:59Z" {
		t.Fatalf("unexpected last month to %s", got)
	}
}

func TestNormalizeListFiltersAtRejectsMixedShortcuts(t *testing.T) {
	cfg := config.EffectiveConfig{Location: time.UTC}
	_, err := normalizeListFiltersAt(cfg, ListFilters{Today: true, CurrentWeek: true}, false, time.Now)
	if err == nil {
		t.Fatal("expected validation error")
	}
}

func TestNormalizeListFiltersAtRejectsInvalidWeekOffsetUsage(t *testing.T) {
	cfg := config.EffectiveConfig{Location: time.UTC}

	tests := []ListFilters{
		{WeekOffset: -1, WeekOffsetSet: true},
		{Monday: true, Tuesday: true, WeekOffset: -1, WeekOffsetSet: true},
		{Today: true, WeekOffset: -1, WeekOffsetSet: true},
		{Tomorrow: true, WeekOffset: -1, WeekOffsetSet: true},
		{From: "2026-05-01", To: "2026-05-01", WeekOffset: -1, WeekOffsetSet: true},
	}

	for _, filters := range tests {
		_, err := normalizeListFiltersAt(cfg, filters, false, time.Now)
		if err == nil {
			t.Fatalf("expected validation error for %#v", filters)
		}
	}
}

func TestNormalizeListFiltersAtAcceptsMonthSelectorAsExplicitTimeSelector(t *testing.T) {
	cfg := config.EffectiveConfig{Location: time.UTC}
	if !hasListTimeSelector(ListFilters{CurrentMonth: true}) {
		t.Fatal("expected current-month to count as explicit selector")
	}
	if !hasListTimeSelector(ListFilters{LastMonth: true}) {
		t.Fatal("expected last-month to count as explicit selector")
	}
	if !hasListTimeSelector(ListFilters{Friday: true}) {
		t.Fatal("expected friday to count as explicit selector")
	}
	if !hasListTimeSelector(ListFilters{Tomorrow: true}) {
		t.Fatal("expected tomorrow to count as explicit selector")
	}
	_, err := normalizeListFiltersAt(cfg, ListFilters{CurrentMonth: true, From: "2026-05-01"}, false, time.Now)
	if err == nil {
		t.Fatal("expected mixed current-month and range validation error")
	}
}

func TestNormalizeListFiltersAtIssuePrefixValidation(t *testing.T) {
	cfg := config.EffectiveConfig{Location: time.UTC}

	effective, err := normalizeListFiltersAt(cfg, ListFilters{IssuePrefix: "IRW"}, false, time.Now)
	if err != nil {
		t.Fatalf("expected valid issue prefix, got %v", err)
	}
	if effective.IssuePrefix == nil || *effective.IssuePrefix != "IRW" {
		t.Fatalf("unexpected effective issue prefix %#v", effective.IssuePrefix)
	}

	_, err = normalizeListFiltersAt(cfg, ListFilters{IssuePrefix: "irw"}, false, time.Now)
	if err == nil {
		t.Fatal("expected validation error")
	}
	validation, ok := err.(ValidationError)
	if !ok || len(validation.Issues) == 0 || validation.Issues[0].Field != "issue_prefix" {
		t.Fatalf("expected issue_prefix validation error, got %#v", err)
	}
}

func TestListAndSearchSupportExactIssuePrefixBoundary(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()

	cfg := config.EffectiveConfig{Location: time.UTC}
	service.now = func() time.Time { return time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC) }

	mustAddWorklog(t, service, cfg, AddInput{
		IssueKey:    "IRW-1",
		StartedUTC:  "2026-05-03T06:00:00Z",
		Duration:    "30m",
		Description: "IRW current month item",
	})
	nearMiss := mustAddWorklog(t, service, cfg, AddInput{
		IssueKey:    "IRW2-1",
		StartedUTC:  "2026-05-04T06:00:00Z",
		Duration:    "45m",
		Description: "IRW2 current month item",
	})
	exact := mustAddWorklog(t, service, cfg, AddInput{
		IssueKey:    "IRW-2",
		StartedUTC:  "2026-05-05T06:00:00Z",
		Duration:    "1h",
		Description: "IRW docs item",
	})

	active, effective, err := service.List(context.Background(), cfg, ListFilters{
		IssuePrefix:  "IRW",
		CurrentMonth: true,
	})
	if err != nil {
		t.Fatalf("list failed: %v", err)
	}
	if effective.IssuePrefix == nil || *effective.IssuePrefix != "IRW" {
		t.Fatalf("unexpected effective issue prefix %#v", effective.IssuePrefix)
	}
	if len(active) != 2 {
		t.Fatalf("expected two IRW rows, got %#v", active)
	}
	if active[0].IssueKey != "IRW-1" || active[1].IssueKey != "IRW-2" {
		t.Fatalf("unexpected list matches %#v", active)
	}

	filtered, _, err := service.List(context.Background(), cfg, ListFilters{
		Issue:        exact.IssueKey,
		IssuePrefix:  "IRW",
		CurrentMonth: true,
	})
	if err != nil {
		t.Fatalf("intersection list failed: %v", err)
	}
	if len(filtered) != 1 || filtered[0].IssueKey != exact.IssueKey {
		t.Fatalf("expected intersection to keep %s, got %#v", exact.IssueKey, filtered)
	}

	empty, _, err := service.List(context.Background(), cfg, ListFilters{
		Issue:        nearMiss.IssueKey,
		IssuePrefix:  "IRW",
		CurrentMonth: true,
	})
	if err != nil {
		t.Fatalf("near-miss intersection list failed: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("expected no IRW matches for %s, got %#v", nearMiss.IssueKey, empty)
	}

	search, _, _, err := service.Search(context.Background(), cfg, SearchInput{
		Query: "item",
		ListFilters: ListFilters{
			IssuePrefix: "IRW",
		},
	})
	if err != nil {
		t.Fatalf("search failed: %v", err)
	}
	if len(search) != 2 {
		t.Fatalf("expected two search matches, got %#v", search)
	}
	if search[0].IssueKey != "IRW-2" || search[1].IssueKey != "IRW-1" {
		t.Fatalf("unexpected search matches %#v", search)
	}
}

func TestSearchMatchesCaseInsensitiveLiteralSubstringAndOrdering(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()

	cfg := config.EffectiveConfig{Location: time.UTC}
	service.now = func() time.Time { return time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC) }

	first := mustAddWorklog(t, service, cfg, AddInput{
		IssueKey:    "ABC-123",
		StartedUTC:  "2026-05-03T06:00:00Z",
		Duration:    "30m",
		Description: "Refined API docs",
	})
	second := mustAddWorklog(t, service, cfg, AddInput{
		IssueKey:    "ABC-124",
		StartedUTC:  "2026-05-04T06:00:00Z",
		Duration:    "45m",
		Description: "api DOCS follow-up",
	})

	active, effective, query, err := service.Search(context.Background(), cfg, SearchInput{
		Query: "Api DoCs",
	})
	if err != nil {
		t.Fatalf("search failed: %v", err)
	}
	if query != "Api DoCs" {
		t.Fatalf("expected normalized query to preserve internal text, got %q", query)
	}
	if effective.From != nil || effective.To != nil {
		t.Fatal("expected no time selector requirement for search")
	}
	if len(active) != 2 {
		t.Fatalf("expected two matches, got %d", len(active))
	}
	if active[0].ID != second.ID || active[1].ID != first.ID {
		t.Fatalf("unexpected ordering: %#v", active)
	}
}

func TestSearchSupportsIssueDateLiteral(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()

	cfg := config.EffectiveConfig{Location: time.UTC}
	service.now = func() time.Time { return time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC) }

	literal := mustAddWorklog(t, service, cfg, AddInput{
		IssueKey:    "ABC-123",
		StartedUTC:  "2026-05-03T06:00:00Z",
		Duration:    "30m",
		Description: "Fix 100%_done behavior",
	})
	mustAddWorklog(t, service, cfg, AddInput{
		IssueKey:    "ABC-124",
		StartedUTC:  "2026-05-04T06:00:00Z",
		Duration:    "30m",
		Description: "Fix 100percent done behavior",
	})
	if _, err := service.Delete(context.Background(), literal.ID, literal.Revision); err != nil {
		t.Fatalf("delete failed: %v", err)
	}

	active, _, _, err := service.Search(context.Background(), cfg, SearchInput{
		Query: "%_done",
		ListFilters: ListFilters{
			From:  "2026-05-03",
			To:    "2026-05-04",
			Issue: "ABC-123",
		},
	})
	if err != nil {
		t.Fatalf("active search failed: %v", err)
	}
	if len(active) != 0 {
		t.Fatalf("expected no active match after delete, got active=%d", len(active))
	}
}

func TestListOrdersActiveWorklogsOldestFirst(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()

	cfg := config.EffectiveConfig{Location: time.UTC}

	later := mustAddWorklog(t, service, cfg, AddInput{
		IssueKey:    "ABC-124",
		StartedUTC:  "2026-05-04T06:00:00Z",
		Duration:    "30m",
		Description: "Later",
	})
	earlier := mustAddWorklog(t, service, cfg, AddInput{
		IssueKey:    "ABC-123",
		StartedUTC:  "2026-05-03T06:00:00Z",
		Duration:    "30m",
		Description: "Earlier",
	})

	active, _, err := service.List(context.Background(), cfg, ListFilters{
		From: "2026-05-03",
		To:   "2026-05-04",
	})
	if err != nil {
		t.Fatalf("list failed: %v", err)
	}
	if len(active) != 2 {
		t.Fatalf("expected two active worklogs, got %d", len(active))
	}
	if active[0].ID != earlier.ID || active[1].ID != later.ID {
		t.Fatalf("unexpected ordering: %#v", active)
	}
}

func TestSearchRejectsBlankQuery(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()

	cfg := config.EffectiveConfig{Location: time.UTC}
	_, _, _, err := service.Search(context.Background(), cfg, SearchInput{Query: "   "})
	if err == nil {
		t.Fatal("expected validation error")
	}
}

func TestPreviewAddNormalizesAndDoesNotPersist(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()

	cfg := config.EffectiveConfig{Location: time.UTC, MinimumDurationSeconds: 900}

	result, err := service.PreviewAdd(context.Background(), cfg, AddInput{
		IssueKey:    "ABC-123",
		Started:     "2026-05-03T09:00",
		Duration:    "1h",
		Description: "  Investigated \n bug  ",
	})
	if err != nil {
		t.Fatalf("preview add failed: %v", err)
	}
	if !result.DryRun || len(result.Records) != 1 {
		t.Fatalf("unexpected preview result %#v", result)
	}
	record := result.Records[0]
	if record.ID != "" {
		t.Fatalf("expected preview to omit id, got %q", record.ID)
	}
	if record.IssueKey != "ABC-123" {
		t.Fatalf("unexpected issue key %q", record.IssueKey)
	}
	if got := record.StartedAtUTC.Format(time.RFC3339); got != "2026-05-03T09:00:00Z" {
		t.Fatalf("unexpected started_at_utc %s", got)
	}
	if record.DurationSeconds != 3600 {
		t.Fatalf("unexpected duration %d", record.DurationSeconds)
	}
	if record.Description != "Investigated bug" {
		t.Fatalf("unexpected description %q", record.Description)
	}
	if got := countActiveWorklogs(t, store); got != 0 {
		t.Fatalf("expected no persisted worklogs, got %d", got)
	}
}

func TestPreviewAddEnforcesConflictsAndForce(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()

	cfg := config.EffectiveConfig{Location: time.UTC, MinimumDurationSeconds: 900}
	mustAddWorklog(t, service, cfg, AddInput{
		IssueKey:    "ABC-123",
		StartedUTC:  "2026-05-03T06:00:00Z",
		Duration:    "1h",
		Description: "First",
	})

	_, err := service.PreviewAdd(context.Background(), cfg, AddInput{
		IssueKey:    "ABC-124",
		StartedUTC:  "2026-05-03T06:30:00Z",
		Duration:    "1h",
		Description: "Overlap",
	})
	if err == nil {
		t.Fatal("expected preview conflict")
	}

	result, err := service.PreviewAdd(context.Background(), cfg, AddInput{
		IssueKey:    "ABC-124",
		StartedUTC:  "2026-05-03T06:30:00Z",
		Duration:    "1h",
		Description: "Overlap",
		Force:       true,
	})
	if err != nil {
		t.Fatalf("forced preview add failed: %v", err)
	}
	record := result.Records[0]
	if record.ID != "" {
		t.Fatalf("expected forced preview to omit id, got %q", record.ID)
	}
	if got := countActiveWorklogs(t, store); got != 1 {
		t.Fatalf("expected persisted row count to stay 1, got %d", got)
	}
}

func TestPreviewAddFitCreatesOneContinuousWorklog(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()

	cfg := config.EffectiveConfig{
		Location:               time.UTC,
		MinimumDurationSeconds: 900,
		DayStart:               "09:00",
		DayEnd:                 "17:00",
		DailyLunch:             "12:00-12:45",
	}
	service.now = func() time.Time {
		return time.Date(2026, 5, 3, 7, 0, 0, 0, time.UTC)
	}
	mustAddWorklog(t, service, cfg, AddInput{
		IssueKey:    "ABC-123",
		StartedUTC:  "2026-05-03T09:00:00Z",
		Duration:    "1h",
		Description: "Morning",
	})
	mustAddWorklog(t, service, cfg, AddInput{
		IssueKey:    "ABC-125",
		StartedUTC:  "2026-05-03T11:00:00Z",
		Duration:    "1h",
		Description: "Late morning",
	})

	result, err := service.PreviewAdd(context.Background(), cfg, AddInput{
		IssueKey:    "ABC-124",
		Fit:         true,
		Today:       true,
		Duration:    "2h",
		Description: "Fit",
	})
	if err != nil {
		t.Fatalf("fit preview failed: %v", err)
	}
	if len(result.Records) != 1 {
		t.Fatalf("expected 1 fitted record, got %#v", result)
	}
	record := result.Records[0]
	if got := record.StartedAtUTC.Format(time.RFC3339); got != "2026-05-03T12:45:00Z" {
		t.Fatalf("unexpected start %s", got)
	}
	if record.DurationSeconds != 7200 {
		t.Fatalf("unexpected duration %d", record.DurationSeconds)
	}
}

func TestAddRejectsChangedExpectedAutomaticPlacement(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()
	cfg := config.EffectiveConfig{
		Location: time.UTC, MinimumDurationSeconds: 900,
		DayStart: "09:00", DayEnd: "17:00", DailyLunch: "12:00-12:45",
	}
	input := AddInput{
		IssueKey: "ABC-124", Fit: true, From: "2026-05-03", To: "2026-05-03",
		Duration: "1h", Description: "Fit",
	}
	preview, err := service.PreviewAdd(context.Background(), cfg, input)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	input.ExpectedPlacement = []PlacementExpectation{{
		StartedAtUTC: preview.Records[0].StartedAtUTC, DurationSeconds: preview.Records[0].DurationSeconds,
	}}
	mustAddWorklog(t, service, cfg, AddInput{
		IssueKey: "ABC-123", StartedUTC: "2026-05-03T09:00:00Z", Duration: "1h", Description: "Concurrent",
	})

	if _, err := service.Add(context.Background(), cfg, input); !errors.Is(err, ErrPlacementChanged) {
		t.Fatalf("changed placement error = %v, want ErrPlacementChanged", err)
	}
	if got := countActiveWorklogs(t, store); got != 1 {
		t.Fatalf("active worklogs = %d, want only concurrent row", got)
	}
}

func TestAutomaticAddSerializesPlacementWithConcurrentWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "worklogs.db")
	store1, _, err := sqlitestore.Bootstrap(path)
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	defer store1.Close()
	store2, err := sqlitestore.OpenExisting(path)
	if err != nil {
		t.Fatalf("open second store: %v", err)
	}
	defer store2.Close()

	ctx := context.Background()
	conn, err := store1.DB().Conn(ctx)
	if err != nil {
		t.Fatalf("writer connection: %v", err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		t.Fatalf("begin writer: %v", err)
	}
	now := sqlitestore.RFC3339UTC(time.Now().UTC())
	if _, err := conn.ExecContext(ctx, `INSERT INTO worklogs(id, issue_key, started_at_utc, duration_seconds, description, created_at, updated_at) VALUES(?, ?, ?, ?, ?, ?, ?)`,
		"concurrent", "ABC-123", "2026-05-03T08:00:00Z", 3600, "Concurrent", now, now); err != nil {
		t.Fatalf("insert concurrent row: %v", err)
	}

	type addOutcome struct {
		result AddResult
		err    error
	}
	outcomes := make(chan addOutcome, 1)
	go func() {
		result, addErr := NewService(store2).Add(ctx, config.EffectiveConfig{
			Location: time.UTC, MinimumDurationSeconds: 900,
			DayStart: "08:00", DayEnd: "17:00", DailyLunch: "12:00-12:45",
		}, AddInput{
			IssueKey: "ABC-124", Fit: true, From: "2026-05-03", To: "2026-05-03",
			Duration: "1h", Description: "Serialized",
		})
		outcomes <- addOutcome{result: result, err: addErr}
	}()

	select {
	case outcome := <-outcomes:
		t.Fatalf("automatic add completed before writer commit: %#v", outcome)
	case <-time.After(100 * time.Millisecond):
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		t.Fatalf("commit writer: %v", err)
	}
	outcome := <-outcomes
	if outcome.err != nil {
		t.Fatalf("automatic add: %v", outcome.err)
	}
	if len(outcome.result.Records) != 1 || outcome.result.Records[0].StartedAtUTC.Format(time.RFC3339) != "2026-05-03T09:00:00Z" {
		t.Fatalf("serialized placement = %#v, want 09:00", outcome.result.Records)
	}
}

func TestPreviewAddFitRefusesFragmentedPlacement(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()

	cfg := config.EffectiveConfig{
		Location:               time.UTC,
		MinimumDurationSeconds: 900,
		DayStart:               "09:00",
		DayEnd:                 "17:00",
		DailyLunch:             "12:00-12:45",
	}
	service.now = func() time.Time {
		return time.Date(2026, 5, 3, 7, 0, 0, 0, time.UTC)
	}
	mustAddWorklog(t, service, cfg, AddInput{
		IssueKey:    "ABC-123",
		StartedUTC:  "2026-05-03T10:00:00Z",
		Duration:    "1h",
		Description: "Middle",
	})
	mustAddWorklog(t, service, cfg, AddInput{
		IssueKey:    "ABC-125",
		StartedUTC:  "2026-05-03T13:45:00Z",
		Duration:    "10h15m",
		Description: "Rest",
	})

	_, err := service.PreviewAdd(context.Background(), cfg, AddInput{
		IssueKey:    "ABC-124",
		Fit:         true,
		Today:       true,
		Duration:    "2h",
		Description: "Fit",
	})
	assertNoAutomaticPlacement(t, err)
}

func TestPreviewAddFitRespectsLunchAndNoLunch(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()

	cfg := config.EffectiveConfig{
		Location:               time.UTC,
		MinimumDurationSeconds: 900,
		DayStart:               "09:00",
		DayEnd:                 "17:00",
		DailyLunch:             "12:00-12:45",
	}
	service.now = func() time.Time {
		return time.Date(2026, 5, 3, 7, 0, 0, 0, time.UTC)
	}

	result, err := service.PreviewAdd(context.Background(), cfg, AddInput{
		IssueKey:    "ABC-124",
		Fit:         true,
		Today:       true,
		Duration:    "4h",
		Description: "Fit",
	})
	if err != nil {
		t.Fatalf("fit preview failed: %v", err)
	}
	if len(result.Records) != 1 {
		t.Fatalf("expected 1 fitted record, got %#v", result)
	}
	if got := result.Records[0].StartedAtUTC.Format(time.RFC3339); got != "2026-05-03T12:45:00Z" {
		t.Fatalf("unexpected start %s", got)
	}

	noLunchResult, err := service.PreviewAdd(context.Background(), cfg, AddInput{
		IssueKey:    "ABC-124",
		Fit:         true,
		Today:       true,
		NoLunch:     true,
		Duration:    "4h",
		Description: "Fit",
	})
	if err != nil {
		t.Fatalf("fit no-lunch preview failed: %v", err)
	}
	if got := noLunchResult.Records[0].StartedAtUTC.Format(time.RFC3339); got != "2026-05-03T09:00:00Z" {
		t.Fatalf("unexpected no-lunch start %s", got)
	}
}

func TestAddFitExtendsPastDayEndWithoutWarning(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()

	cfg := config.EffectiveConfig{
		Location:               time.UTC,
		MinimumDurationSeconds: 900,
		DayStart:               "09:00",
		DayEnd:                 "17:00",
		DailyLunch:             "12:00-12:45",
	}
	service.now = func() time.Time {
		return time.Date(2026, 5, 3, 7, 0, 0, 0, time.UTC)
	}
	mustAddWorklog(t, service, cfg, AddInput{
		IssueKey:    "ABC-123",
		StartedUTC:  "2026-05-03T09:00:00Z",
		Duration:    "7h",
		Description: "Busy",
	})

	result, err := service.Add(context.Background(), cfg, AddInput{
		IssueKey:    "ABC-124",
		Fit:         true,
		Today:       true,
		Duration:    "2h",
		Description: "Overflow",
	})
	if err != nil {
		t.Fatalf("fit add failed: %v", err)
	}
	if len(result.Records) != 1 {
		t.Fatalf("expected 1 record, got %#v", result)
	}
	if got := result.Records[0].StartedAtUTC.Format(time.RFC3339); got != "2026-05-03T16:00:00Z" {
		t.Fatalf("unexpected start %s", got)
	}
	if got := countActiveWorklogs(t, store); got != 2 {
		t.Fatalf("expected two persisted rows, got %d", got)
	}
}

func TestPreviewAddFitSkipsSlotStartingAtDayEnd(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()

	cfg := config.EffectiveConfig{
		Location:               time.UTC,
		MinimumDurationSeconds: 900,
		DayStart:               "09:00",
		DayEnd:                 "17:00",
		DailyLunch:             "12:00-13:00",
	}
	mustAddWorklog(t, service, cfg, AddInput{
		IssueKey:    "ABC-123",
		StartedUTC:  "2026-05-03T09:00:00Z",
		Duration:    "8h",
		Description: "Busy",
	})

	result, err := service.PreviewAdd(context.Background(), cfg, AddInput{
		IssueKey:    "ABC-124",
		Fit:         true,
		From:        "2026-05-03",
		To:          "2026-05-04",
		Duration:    "2h",
		Description: "Fit",
	})
	if err != nil {
		t.Fatalf("fit preview failed: %v", err)
	}
	assertRecords(t, result.Records, []expectedRecord{{start: "2026-05-04T09:00:00Z", duration: 7200}})
}

func TestPreviewAddFitOvertimeRestoresPostEndPlacement(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()

	cfg := config.EffectiveConfig{
		Location:               time.UTC,
		MinimumDurationSeconds: 900,
		DayStart:               "09:00",
		DayEnd:                 "17:00",
		DailyLunch:             "12:00-13:00",
	}
	mustAddWorklog(t, service, cfg, AddInput{
		IssueKey:    "ABC-123",
		StartedUTC:  "2026-05-03T09:00:00Z",
		Duration:    "9h",
		Description: "Busy",
	})

	_, err := service.PreviewAdd(context.Background(), cfg, AddInput{
		IssueKey:    "ABC-124",
		Fit:         true,
		From:        "2026-05-03",
		To:          "2026-05-03",
		Duration:    "2h",
		Description: "Fit",
	})
	assertAutomaticPlacementMessage(t, err, "no free slot available in the current time window; use --overtime to allow placement starting at or after day_end")

	result, err := service.PreviewAdd(context.Background(), cfg, AddInput{
		IssueKey:    "ABC-124",
		Fit:         true,
		Overtime:    true,
		From:        "2026-05-03",
		To:          "2026-05-03",
		Duration:    "2h",
		Description: "Fit",
	})
	if err != nil {
		t.Fatalf("overtime fit preview failed: %v", err)
	}
	assertRecords(t, result.Records, []expectedRecord{{start: "2026-05-03T18:00:00Z", duration: 7200}})
}

func TestPreviewAddFitRespectsDayStartAndMidnight(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()

	cfg := config.EffectiveConfig{
		Location:               time.UTC,
		MinimumDurationSeconds: 900,
		DayStart:               "22:00",
		DayEnd:                 "23:00",
		DailyLunch:             "23:00-23:15",
	}
	service.now = func() time.Time {
		return time.Date(2026, 5, 3, 7, 0, 0, 0, time.UTC)
	}

	result, err := service.PreviewAdd(context.Background(), cfg, AddInput{
		IssueKey:    "ABC-124",
		Fit:         true,
		Today:       true,
		NoLunch:     true,
		Duration:    "1h",
		Description: "Fit",
	})
	if err != nil {
		t.Fatalf("fit preview failed: %v", err)
	}
	if got := result.Records[0].StartedAtUTC.Format(time.RFC3339); got != "2026-05-03T22:00:00Z" {
		t.Fatalf("unexpected start %s", got)
	}

	_, err = service.PreviewAdd(context.Background(), cfg, AddInput{
		IssueKey:    "ABC-124",
		Fit:         true,
		Today:       true,
		NoLunch:     true,
		Duration:    "3h",
		Description: "Too long",
	})
	assertNoAutomaticPlacement(t, err)
}

func TestPreviewAddFitOvertimeDoesNotCrossLocalMidnightOnDSTDay(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()

	location, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("load location: %v", err)
	}
	cfg := config.EffectiveConfig{
		Location:               location,
		MinimumDurationSeconds: 900,
		DayStart:               "00:00",
		DayEnd:                 "01:00",
	}

	_, err = service.PreviewAdd(context.Background(), cfg, AddInput{
		IssueKey:    "ABC-124",
		Fit:         true,
		Overtime:    true,
		From:        "2026-03-08",
		To:          "2026-03-08",
		NoLunch:     true,
		Duration:    "24h",
		Description: "Too long",
	})
	assertNoAutomaticPlacement(t, err)
}

func TestPreviewAddFillSplitsAcrossEarliestGapsAndLunch(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()

	cfg := config.EffectiveConfig{
		Location:               time.UTC,
		MinimumDurationSeconds: 900,
		DayStart:               "09:00",
		DayEnd:                 "17:00",
		DailyLunch:             "12:00-13:00",
	}
	service.now = func() time.Time {
		return time.Date(2026, 5, 3, 7, 0, 0, 0, time.UTC)
	}
	mustAddWorklog(t, service, cfg, AddInput{
		IssueKey:    "ABC-123",
		StartedUTC:  "2026-05-03T10:00:00Z",
		Duration:    "1h",
		Description: "Middle",
	})

	result, err := service.PreviewAdd(context.Background(), cfg, AddInput{
		IssueKey:    "ABC-124",
		Fill:        true,
		Today:       true,
		Duration:    "3h",
		Description: "Fill",
	})
	if err != nil {
		t.Fatalf("fill preview failed: %v", err)
	}
	assertRecords(t, result.Records, []expectedRecord{
		{start: "2026-05-03T09:00:00Z", duration: 3600},
		{start: "2026-05-03T11:00:00Z", duration: 3600},
		{start: "2026-05-03T13:00:00Z", duration: 3600},
	})
}

func TestPreviewAddFillCanSpanSelectedDates(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()

	cfg := config.EffectiveConfig{
		Location:               time.UTC,
		MinimumDurationSeconds: 900,
		DayStart:               "09:00",
		DayEnd:                 "17:00",
		DailyLunch:             "12:00-13:00",
	}

	result, err := service.PreviewAdd(context.Background(), cfg, AddInput{
		IssueKey:    "ABC-124",
		Fill:        true,
		From:        "2026-05-03",
		To:          "2026-05-04",
		Duration:    "27h",
		Description: "Fill",
	})
	if err != nil {
		t.Fatalf("fill preview failed: %v", err)
	}
	assertRecords(t, result.Records, []expectedRecord{
		{start: "2026-05-03T09:00:00Z", duration: 10800},
		{start: "2026-05-03T13:00:00Z", duration: 39600},
		{start: "2026-05-04T09:00:00Z", duration: 10800},
		{start: "2026-05-04T13:00:00Z", duration: 36000},
	})
}

func TestPreviewAddFillAppliesDayEndToEveryFragment(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()

	cfg := config.EffectiveConfig{
		Location:               time.UTC,
		MinimumDurationSeconds: 900,
		DayStart:               "09:00",
		DayEnd:                 "17:00",
		DailyLunch:             "12:00-13:00",
	}
	mustAddWorklog(t, service, cfg, AddInput{
		IssueKey:    "ABC-123",
		StartedUTC:  "2026-05-03T09:00:00Z",
		Duration:    "7h",
		Description: "Busy before end",
	})
	mustAddWorklog(t, service, cfg, AddInput{
		IssueKey:    "ABC-123",
		StartedUTC:  "2026-05-03T17:00:00Z",
		Duration:    "1h",
		Description: "Boundary",
	})

	result, err := service.PreviewAdd(context.Background(), cfg, AddInput{
		IssueKey:    "ABC-124",
		Fill:        true,
		From:        "2026-05-03",
		To:          "2026-05-04",
		Duration:    "2h",
		Description: "Fill",
	})
	if err != nil {
		t.Fatalf("fill preview failed: %v", err)
	}
	assertRecords(t, result.Records, []expectedRecord{
		{start: "2026-05-03T16:00:00Z", duration: 3600},
		{start: "2026-05-04T09:00:00Z", duration: 3600},
	})

	overtimeResult, err := service.PreviewAdd(context.Background(), cfg, AddInput{
		IssueKey:    "ABC-124",
		Fill:        true,
		Overtime:    true,
		From:        "2026-05-03",
		To:          "2026-05-04",
		Duration:    "2h",
		Description: "Fill",
	})
	if err != nil {
		t.Fatalf("overtime fill preview failed: %v", err)
	}
	assertRecords(t, overtimeResult.Records, []expectedRecord{
		{start: "2026-05-03T16:00:00Z", duration: 3600},
		{start: "2026-05-03T18:00:00Z", duration: 3600},
	})
}

func TestPreviewAddFillExtendsPastDayEndWithoutWarning(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()

	cfg := config.EffectiveConfig{
		Location:               time.UTC,
		MinimumDurationSeconds: 900,
		DayStart:               "09:00",
		DayEnd:                 "17:00",
		DailyLunch:             "12:00-13:00",
	}
	mustAddWorklog(t, service, cfg, AddInput{
		IssueKey:    "ABC-123",
		StartedUTC:  "2026-05-03T09:00:00Z",
		Duration:    "7h",
		Description: "Busy",
	})

	result, err := service.PreviewAdd(context.Background(), cfg, AddInput{
		IssueKey:    "ABC-124",
		Fill:        true,
		From:        "2026-05-03",
		To:          "2026-05-03",
		Duration:    "2h",
		Description: "Fill",
	})
	if err != nil {
		t.Fatalf("fill preview failed: %v", err)
	}
	if len(result.Records) != 1 {
		t.Fatalf("expected 1 record, got %#v", result)
	}
	if got := result.Records[0].StartedAtUTC.Format(time.RFC3339); got != "2026-05-03T16:00:00Z" {
		t.Fatalf("unexpected start %s", got)
	}
}

func TestPreviewAddFillAdjustsFragmentsToMinimumDuration(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()

	cfg := config.EffectiveConfig{
		Location:               time.UTC,
		MinimumDurationSeconds: 900,
		DayStart:               "09:00",
		DayEnd:                 "17:00",
		DailyLunch:             "10:00-10:15",
	}
	service.now = func() time.Time {
		return time.Date(2026, 5, 3, 7, 0, 0, 0, time.UTC)
	}
	mustAddWorklog(t, service, cfg, AddInput{
		IssueKey:    "ABC-123",
		StartedUTC:  "2026-05-03T10:35:00Z",
		Duration:    "13h25m",
		Description: "Rest",
	})

	result, err := service.PreviewAdd(context.Background(), cfg, AddInput{
		IssueKey:    "ABC-124",
		Fill:        true,
		Today:       true,
		Duration:    "70m",
		Description: "Fill",
	})
	if err != nil {
		t.Fatalf("fill preview failed: %v", err)
	}
	assertRecords(t, result.Records, []expectedRecord{
		{start: "2026-05-03T09:00:00Z", duration: 3300},
		{start: "2026-05-03T10:15:00Z", duration: 900},
	})
}

func TestAddFillFailsAtomicallyWhenFullDurationCannotBePlaced(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()

	cfg := config.EffectiveConfig{
		Location:               time.UTC,
		MinimumDurationSeconds: 900,
		DayStart:               "09:00",
		DayEnd:                 "17:00",
		DailyLunch:             "12:00-13:00",
	}
	_, err := service.Add(context.Background(), cfg, AddInput{
		IssueKey:    "ABC-124",
		Fill:        true,
		From:        "2026-05-03",
		To:          "2026-05-03",
		Duration:    "15h",
		Description: "Fill",
	})
	assertNoAutomaticPlacement(t, err)
	if got := countActiveWorklogs(t, store); got != 0 {
		t.Fatalf("expected no persisted rows, got %d", got)
	}
}

type expectedRecord struct {
	start    string
	duration int
}

func assertRecords(t *testing.T, records []LocalWorklog, expected []expectedRecord) {
	t.Helper()

	if len(records) != len(expected) {
		t.Fatalf("expected %d records, got %#v", len(expected), records)
	}
	for index, want := range expected {
		record := records[index]
		if got := record.StartedAtUTC.Format(time.RFC3339); got != want.start {
			t.Fatalf("record %d: unexpected start %s", index, got)
		}
		if record.DurationSeconds != want.duration {
			t.Fatalf("record %d: unexpected duration %d", index, record.DurationSeconds)
		}
	}
}

func assertNoAutomaticPlacement(t *testing.T, err error) {
	assertAutomaticPlacementMessage(t, err, "no free slot available in the current time window")
}

func assertAutomaticPlacementMessage(t *testing.T, err error, expected string) {
	t.Helper()

	if err == nil {
		t.Fatal("expected automatic placement validation error")
	}
	validationErr, ok := err.(ValidationError)
	if !ok {
		t.Fatalf("expected validation error, got %T", err)
	}
	if len(validationErr.Issues) != 1 {
		t.Fatalf("expected one validation issue, got %#v", validationErr)
	}
	issue := validationErr.Issues[0]
	if issue.Field != "placement" || issue.Message != expected {
		t.Fatalf("unexpected validation issue %#v", issue)
	}
}

func newTestService(t *testing.T) (*sqlitestore.Store, *Service) {
	t.Helper()

	store, _, err := sqlitestore.Bootstrap(filepath.Join(t.TempDir(), "worklogs.db"))
	if err != nil {
		t.Fatalf("bootstrap store: %v", err)
	}
	return store, NewService(store)
}

func mustAddWorklog(t *testing.T, service *Service, cfg config.EffectiveConfig, input AddInput) LocalWorklog {
	t.Helper()

	item, err := service.Add(context.Background(), cfg, input)
	if err != nil {
		t.Fatalf("add worklog: %v", err)
	}
	if len(item.Records) != 1 {
		t.Fatalf("expected single record add result, got %#v", item)
	}
	return item.Records[0]
}

func countActiveWorklogs(t *testing.T, store *sqlitestore.Store) int {
	t.Helper()

	var count int
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM worklogs`).Scan(&count); err != nil {
		if err == sql.ErrNoRows {
			return 0
		}
		t.Fatalf("count worklogs: %v", err)
	}
	return count
}

func TestUpdateIssueKeyDoesNotCreateDeleteMarker(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()

	cfg := config.EffectiveConfig{Location: time.UTC, MinimumDurationSeconds: 900}
	wl := mustAddWorklog(t, service, cfg, AddInput{
		IssueKey:    "OLD-1",
		StartedUTC:  "2026-05-29T09:00:00Z",
		Duration:    "1h",
		Description: "original work",
	})

	newKey := "NEW-2"
	updated, err := service.Update(context.Background(), cfg, wl.ID, PatchInput{IssueKey: &newKey, ExpectedRevision: wl.Revision})
	if err != nil {
		t.Fatalf("update failed: %v", err)
	}
	if updated.IssueKey != "NEW-2" {
		t.Fatalf("expected issue key NEW-2, got %q", updated.IssueKey)
	}
	if got := countActiveWorklogs(t, store); got != 1 {
		t.Fatalf("expected 1 active worklog, got %d", got)
	}

	t.Run("changing non-issue fields creates no delete marker", func(t *testing.T) {
		store2, service2 := newTestService(t)
		defer store2.Close()

		wl2 := mustAddWorklog(t, service2, cfg, AddInput{
			IssueKey:    "ABC-1",
			StartedUTC:  "2026-05-29T10:00:00Z",
			Duration:    "1h",
			Description: "work",
		})
		newDesc := "updated work"
		if _, err := service2.Update(context.Background(), cfg, wl2.ID, PatchInput{Description: &newDesc, ExpectedRevision: wl2.Revision}); err != nil {
			t.Fatalf("update description failed: %v", err)
		}
		if got := countActiveWorklogs(t, store2); got != 1 {
			t.Fatalf("expected one active worklog after description update, got %d", got)
		}
	})

	t.Run("same issue key creates no delete marker", func(t *testing.T) {
		store3, service3 := newTestService(t)
		defer store3.Close()

		wl3 := mustAddWorklog(t, service3, cfg, AddInput{
			IssueKey:    "ABC-1",
			StartedUTC:  "2026-05-29T10:00:00Z",
			Duration:    "1h",
			Description: "work",
		})
		sameKey := "ABC-1"
		if _, err := service3.Update(context.Background(), cfg, wl3.ID, PatchInput{IssueKey: &sameKey, ExpectedRevision: wl3.Revision}); err != nil {
			t.Fatalf("update same issue key failed: %v", err)
		}
		if got := countActiveWorklogs(t, store3); got != 1 {
			t.Fatalf("expected one active worklog for same-key update, got %d", got)
		}
	})
}

func TestUpdateAndShiftValidateAfterReservingWriter(t *testing.T) {
	schedule := "2026-05-01T10:00:00Z"
	cfg := config.EffectiveConfig{Location: time.UTC}
	for _, test := range []struct {
		name string
		run  func(context.Context, *Service, LocalWorklog) error
	}{
		{"update", func(ctx context.Context, service *Service, original LocalWorklog) error {
			_, err := service.Update(ctx, cfg, original.ID, PatchInput{StartedUTC: &schedule, ExpectedRevision: original.Revision})
			return err
		}},
		{"shift", func(ctx context.Context, service *Service, original LocalWorklog) error {
			_, err := service.Shift(ctx, cfg, ListFilters{Issue: original.IssueKey}, "1h", false)
			return err
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			path := filepath.Join(t.TempDir(), "ledger.db")
			store, _, err := sqlitestore.Bootstrap(path)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			other, err := sqlitestore.OpenExisting(path)
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			writer, editing := NewService(store), NewService(other)
			original := mustAddWorklog(t, writer, cfg, AddInput{IssueKey: "APP-1", StartedUTC: "2026-05-01T09:00:00Z", Duration: "30m", Description: "original"})
			done := make(chan error, 1)
			err = store.WithImmediateTransaction(ctx, func(conn *sql.Conn) error {
				_, err := writer.AddInImmediateTransaction(ctx, cfg, AddInput{
					IssueKey: "APP-2", StartedUTC: schedule, Duration: "30m", Description: "competing",
				}, conn)
				if err != nil {
					return err
				}
				go func() { done <- test.run(ctx, editing, original) }()
				select {
				case err := <-done:
					t.Fatalf("mutation finished before competing writer committed: %v", err)
				case <-time.After(100 * time.Millisecond):
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := <-done; !errors.Is(err, ErrConflict) {
				t.Fatalf("mutation returned %v, want a conflict", err)
			}
			saved, err := editing.Show(ctx, original.ID)
			if err != nil || !saved.StartedAtUTC.Equal(original.StartedAtUTC) || saved.Revision != original.Revision {
				t.Fatalf("original worklog changed: %+v, %v", saved, err)
			}
		})
	}
}
