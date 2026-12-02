package worklogs

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/solitus0/workledger/internal/config"
)

func scheduleOverride[T any](value T) ScheduleField[T] {
	return ScheduleField[T]{Changed: true, Value: &value}
}

func TestDayScheduleDrivesContextAndAutomaticPlacement(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()
	ctx := context.Background()
	location, err := time.LoadLocation("Europe/Vilnius")
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.EffectiveConfig{Location: location, MinimumDurationSeconds: 900}
	const friday, saturday = "2026-12-04", "2026-12-05"
	set := func(date string, patch DaySchedulePatch) {
		t.Helper()
		if _, err := service.SetDaySchedule(ctx, cfg, date, patch, nil); err != nil {
			t.Fatal(err)
		}
	}
	set(friday, DaySchedulePatch{DayStart: scheduleOverride("10:00"), QuotaSeconds: scheduleOverride(7200)})
	set(saturday, DaySchedulePatch{DayStart: scheduleOverride("13:00"), DayEnd: scheduleOverride("16:00"), QuotaSeconds: scheduleOverride(0)})

	input := ContextInput{From: friday, To: saturday}
	result, err := service.Context(ctx, cfg, input)
	if err != nil {
		t.Fatal(err)
	}
	first, second := result.Days[0], result.Days[1]
	if result.Settings.DayStart != "08:00" || result.Summary.UntilQuotaSeconds != 7200 ||
		first.Settings.DayStart != "10:00" || first.UntilQuotaSeconds != 7200 || len(first.FreeSlots) != 2 ||
		second.Settings.Lunch != nil || !second.Settings.LunchOmitted || !second.QuotaOverridden ||
		second.UntilQuotaSeconds != 0 || len(second.FreeSlots) != 1 ||
		second.FreeSlots[0].Start.Format(time.RFC3339) != saturday+"T13:00:00+02:00" ||
		second.FreeSlots[0].End.Format("15:04") != "16:00" {
		t.Fatalf("unexpected context: %+#v", result)
	}

	flags := input
	flags.DayStart = "11:00"
	result, err = service.Context(ctx, cfg, flags)
	if err != nil || result.Days[1].Settings.Lunch == nil || result.Days[1].Settings.LunchOmitted {
		t.Fatalf("a flag that restores room for inherited lunch: %+v, %v", result, err)
	}
	flags.DayStart = "14:00"
	if _, err := service.Context(ctx, cfg, flags); !errors.Is(err, ErrValidation) {
		t.Fatalf("a flag causing a lunch conflict returned %v", err)
	}
	flags.NoLunch = true
	result, err = service.Context(ctx, cfg, flags)
	if err != nil || result.Days[1].Settings.DayStart != "14:00" || result.Days[1].Settings.LunchOmitted || result.Days[1].Settings.Lunch != nil {
		t.Fatalf("invocation flags did not override the stored schedule: %+v, %v", result, err)
	}

	fill := AddInput{From: friday, To: saturday, Fill: true, Duration: "15h", Description: "Across two days"}
	preview, err := service.PreviewAdd(ctx, cfg, fill)
	if err != nil || len(preview.Records) != 3 ||
		preview.Records[0].StartedAtUTC.In(location).Format("15:04") != "10:00" ||
		preview.Records[2].StartedAtUTC.In(location).Format("2006-01-02T15:04") != saturday+"T13:00" {
		t.Fatalf("Fill preview = %+v, %v", preview, err)
	}

	fit := AddInput{From: saturday, To: saturday, Fit: true, Duration: "1h", Description: "On a zero-quota day"}
	preview, err = service.PreviewAdd(ctx, cfg, fit)
	if err != nil || len(preview.Records) != 1 || preview.Records[0].StartedAtUTC.In(location).Format("15:04") != "13:00" {
		t.Fatalf("Fit preview = %+v, %v", preview, err)
	}
	fit.ExpectedPlacement = []PlacementExpectation{{StartedAtUTC: preview.Records[0].StartedAtUTC, DurationSeconds: 3600}}
	set(saturday, DaySchedulePatch{DayStart: scheduleOverride("14:00")})
	if _, err := service.Add(ctx, cfg, fit); !errors.Is(err, ErrPlacementChanged) {
		t.Fatalf("stale placement returned %v", err)
	}
	result, err = service.Context(ctx, cfg, input)
	if err != nil || result.Summary.WorklogCount != 0 {
		t.Fatalf("stale placement wrote a worklog: %+v, %v", result, err)
	}

	booked := mustAddWorklog(t, service, cfg, AddInput{Started: saturday + "T15:00", Duration: "30m", Description: "Move this"})
	move, err := service.PreviewMove(ctx, cfg, booked.ID, booked.Revision)
	if err != nil || len(move.Positions) != 2 || move.Positions[0].In(location).Format("15:04") != "14:00" ||
		move.Positions[1].In(location).Format("15:04") != "15:30" || move.Day.Settings.DailyMinimumQuotaSeconds != 0 {
		t.Fatalf("Move preview = %+v, %v", move, err)
	}
	set(saturday, DaySchedulePatch{DayStart: scheduleOverride("14:30")})
	if _, err := service.Move(ctx, cfg, booked.ID, booked.Revision, move.Positions[0]); !errors.Is(err, ErrPlacementChanged) {
		t.Fatalf("Move saved a position disallowed by the new schedule: %v", err)
	}
}

func TestDaySchedulePatchAndRepair(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()
	ctx := context.Background()
	cfg := config.EffectiveConfig{Location: time.UTC}
	const date = "2026-12-02"
	first, err := service.SetDaySchedule(ctx, cfg, date, DaySchedulePatch{
		DayStart: scheduleOverride("09:00"), Lunch: scheduleOverride("13:00-14:00"),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetDaySchedule(ctx, cfg, date, DaySchedulePatch{
		DayEnd: scheduleOverride("12:00"), QuotaSeconds: scheduleOverride(18000),
	}, nil); !errors.Is(err, ErrValidation) {
		t.Fatalf("invalid atomic edit returned %v", err)
	}
	unchanged, err := service.ShowDaySchedule(ctx, cfg, date)
	if err != nil || unchanged.Revision != first.Revision || unchanged.Overrides.QuotaSeconds != nil || unchanged.Overrides.DayEnd != nil {
		t.Fatalf("invalid edit affected state: %+v, %v", unchanged, err)
	}

	cfg.DayEnd, cfg.DailyLunch = "13:30", "12:00-12:45"
	invalid, err := service.ShowDaySchedule(ctx, cfg, date)
	if err != nil || len(invalid.Issues) != 1 || invalid.Issues[0].Field != "lunch" {
		t.Fatalf("saved inputs should remain editable: %+v, %v", invalid, err)
	}
	input := ContextInput{From: date, To: date}
	if _, err := service.Context(ctx, cfg, input); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), date) {
		t.Fatalf("planning should report the invalid date: %v", err)
	}
	input.AllowInvalidSchedules = true
	result, err := service.Context(ctx, cfg, input)
	if err != nil || result.Days[0].ScheduleIssue == nil || len(result.Days[0].FreeSlots) != 0 {
		t.Fatalf("interactive context should retain the invalid date: %+v, %v", result, err)
	}
	repaired, err := service.SetDaySchedule(ctx, cfg, date, DaySchedulePatch{Lunch: scheduleOverride(ScheduleWithoutLunch)}, &invalid.Revision)
	if err != nil || repaired.Effective.Lunch != nil || repaired.Effective.LunchOmitted || repaired.Effective.DayStart != "09:00" {
		t.Fatalf("repair changed other overrides: %+v, %v", repaired, err)
	}
	if _, err := service.SetDaySchedule(ctx, cfg, date, DaySchedulePatch{QuotaSeconds: scheduleOverride(0)}, &invalid.Revision); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale save returned %v", err)
	}
	cleared, err := service.SetDaySchedule(ctx, cfg, date, DaySchedulePatch{
		DayStart: ScheduleField[string]{Changed: true}, Lunch: ScheduleField[string]{Changed: true},
	}, &repaired.Revision)
	if err != nil || cleared.Revision != "" || cleared.Effective.DayStart != "08:00" || cleared.Effective.Lunch == nil {
		t.Fatalf("reset should remove the empty row: %+v, %v", cleared, err)
	}
}

func TestMoveAndContextSkipNonexistentCivilDate(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()
	location, err := time.LoadLocation("Pacific/Apia")
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.EffectiveConfig{Location: location}
	const date = "2011-12-29"
	source := mustAddWorklog(t, service, cfg, AddInput{Started: date + "T10:00", Duration: "30m", Description: "Source"})
	booked := mustAddWorklog(t, service, cfg, AddInput{Started: date + "T08:00", Duration: "1h", Description: "Other booking"})
	preview, err := service.PreviewMove(t.Context(), cfg, source.ID, source.Revision)
	if err != nil || len(preview.Day.Bookings) != 1 || preview.Day.Bookings[0].ID != booked.ID || len(preview.Positions) == 0 ||
		preview.Positions[0].In(location).Format("15:04") != "09:00" {
		t.Fatalf("Move missed occupancy before the skipped civil date: %+v, %v", preview, err)
	}

	result, err := service.Context(t.Context(), cfg, ContextInput{From: date, To: "2011-12-31"})
	if err != nil || len(result.Days) != 2 || result.Days[0].Date != date || result.Days[1].Date != "2011-12-31" ||
		result.Days[0].BookedSeconds != 5400 {
		t.Fatalf("Context did not preserve the two real local dates: %+v, %v", result.Days, err)
	}
}

func TestDeleteBatchExpectedMatchesBothSpansOfRollbackDate(t *testing.T) {
	location, err := time.LoadLocation("America/Goose_Bay")
	if err != nil {
		t.Fatal(err)
	}
	store, service := newTestService(t)
	defer store.Close()
	cfg := config.EffectiveConfig{Location: location, MinimumDurationSeconds: 60}
	const date = "1988-10-29"
	first := mustAddWorklog(t, service, cfg, AddInput{StartedUTC: "1988-10-29T23:00:00Z", Duration: "30m", Description: "First span"})
	gap := mustAddWorklog(t, service, cfg, AddInput{StartedUTC: "1988-10-30T02:00:00Z", Duration: "1m", Description: "Intervening date"})
	resumed := mustAddWorklog(t, service, cfg, AddInput{StartedUTC: "1988-10-30T03:00:00Z", Duration: "30m", Description: "Resumed span"})
	preview, err := service.Context(t.Context(), cfg, ContextInput{From: date, To: date})
	if err != nil {
		t.Fatal(err)
	}
	items := preview.Days[0].Worklogs
	if len(items) != 2 || items[0].ID != first.ID || items[1].ID != resumed.ID {
		t.Fatalf("preview included the wrong local dates: %+v", items)
	}
	expected := []DeleteExpectation{{ID: first.ID, Revision: first.Revision}, {ID: resumed.ID, Revision: resumed.Revision}}
	filters := ListFilters{From: date, To: date}
	added := mustAddWorklog(t, service, cfg, AddInput{StartedUTC: "1988-10-30T03:30:00Z", Duration: "30m", Description: "Added after preview"})
	if _, err := service.DeleteBatchExpected(t.Context(), cfg, filters, expected); !errors.Is(err, ErrConflict) {
		t.Fatalf("resumed-date membership changed after preview: %v", err)
	}
	expected = append(expected, DeleteExpectation{ID: added.ID, Revision: added.Revision})
	result, err := service.DeleteBatchExpected(t.Context(), cfg, filters, expected)
	if err != nil || len(result.Deleted) != len(expected) {
		t.Fatalf("deleting unchanged bookings from both spans: %+v, %v", result, err)
	}
	left, _, err := service.List(t.Context(), cfg, ListFilters{From: date, To: "1988-10-30"})
	if err != nil || len(left) != 1 || left[0].ID != gap.ID {
		t.Fatalf("delete must leave the neighboring date's booking: %+v, %v", left, err)
	}
}

func TestSplitDateOccupancyUsesAnIndexedSearch(t *testing.T) {
	location, err := time.LoadLocation("America/Goose_Bay")
	if err != nil {
		t.Fatal(err)
	}
	store, service := newTestService(t)
	defer store.Close()
	cfg := config.EffectiveConfig{Location: location, MinimumDurationSeconds: 60}
	spanning := mustAddWorklog(t, service, cfg, AddInput{StartedUTC: "1988-10-30T02:00:00Z", Duration: "3h", Description: "Both spans"})
	mustAddWorklog(t, service, cfg, AddInput{StartedUTC: "1988-10-30T03:00:00Z", Duration: "30m", Description: "Gap only", Force: true})
	date := time.Date(1988, time.October, 30, 0, 0, 0, 0, time.UTC)
	queryer := &overlapQueryPlan{DB: store.DB()}
	items, err := listActiveOverlappingSpans(t.Context(), LocalDateSpans(date, date, location), queryer)
	if err != nil || len(items) != 1 || items[0].ID != spanning.ID {
		t.Fatalf("split-date overlap = %+v, %v", items, err)
	}
	plan := strings.Join(queryer.details, "\n")
	if !strings.Contains(plan, "SEARCH worklogs") || strings.Contains(plan, "SCAN worklogs") {
		t.Fatalf("expected a bounded worklogs search, got:\n%s", plan)
	}
}

type overlapQueryPlan struct {
	*sql.DB
	details []string
}

func (plan *overlapQueryPlan) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	rows, err := plan.DB.QueryContext(ctx, "EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			return nil, err
		}
		plan.details = append(plan.details, detail)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return plan.DB.QueryContext(ctx, query, args...)
}

func TestWeekdayPlacementUsesScheduleAfterMidnightDSTJump(t *testing.T) {
	store, service := newTestService(t)
	defer store.Close()
	location, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatal(err)
	}
	service.now = func() time.Time { return time.Date(2026, 9, 2, 12, 0, 0, 0, location) }
	cfg := config.EffectiveConfig{Location: location}
	const sunday = "2026-09-06"
	if _, err := service.SetDaySchedule(t.Context(), cfg, sunday, DaySchedulePatch{DayStart: scheduleOverride("10:00")}, nil); err != nil {
		t.Fatal(err)
	}
	preview, err := service.PreviewAdd(t.Context(), cfg, AddInput{Fit: true, Sunday: true, Duration: "30m", Description: "Sunday fixture"})
	if err != nil || len(preview.Records) != 1 || preview.Records[0].StartedAtUTC.In(location).Format(time.RFC3339) != sunday+"T10:00:00-03:00" {
		t.Fatalf("Sunday placement: %+v, %v", preview, err)
	}
	result, err := service.Context(t.Context(), cfg, ContextInput{CurrentWeek: true})
	if err != nil || len(result.Days) != 7 || result.Days[6].Date != sunday || result.Days[6].Settings.DayStart != "10:00" {
		t.Fatalf("weekly context missed the Sunday schedule: %+v, %v", result.Days, err)
	}
}
