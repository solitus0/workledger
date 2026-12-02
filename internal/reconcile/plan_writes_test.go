package reconcile

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/solitus0/workledger/internal/config"
	"github.com/solitus0/workledger/internal/reconcile/model"
	sqlitestore "github.com/solitus0/workledger/internal/store/sqlite"
	"github.com/solitus0/workledger/internal/worklogs"
)

func TestLocalPlanWritesPreserveExternalScheduleChange(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "ledger.db")
	store, _, err := sqlitestore.Bootstrap(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	tracker, err := store.NewExternalChangeTracker(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tracker.Close()
	other, err := sqlitestore.OpenExisting(path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()

	assertPoll := func(write string, want bool) {
		t.Helper()
		if changed, err := tracker.Poll(ctx); changed != want || err != nil {
			t.Fatalf("poll after %s = %v, %v, want %v", write, changed, err, want)
		}
	}
	service := NewService(store)
	start := mustTime("2026-05-01T10:00:00Z")
	item := PlanItem{ID: "item", PlanID: "plan", IssueKey: "APP-1", TargetIssue: "APP-1",
		PlanDirection: "push", TargetAdapterFamily: "clockify", TargetAdapterInstance: "clockify",
		WindowFromUTC: start, WindowToUTC: start.Add(time.Hour), PlanStatus: "ready"}
	plan := Plan{ID: item.PlanID, Direction: item.PlanDirection, CreatedAt: start, PlanningStatus: "ready",
		WindowFromUTC: item.WindowFromUTC, WindowToUTC: item.WindowToUTC, Items: []PlanItem{item}}
	if err := service.insertPlan(ctx, plan); err != nil {
		t.Fatal(err)
	}
	assertPoll("local plan creation", false)

	if err := service.recordDeliveryAttempt(plan.ID, item.ID, "succeeded", "completed"); err != nil {
		t.Fatal(err)
	}
	assertPoll("local delivery outcome", false)
	if err := service.markPlanApplied(ctx, plan.ID, start.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	assertPoll("local plan finalization", false)

	hour := "10:00"
	cfg := config.EffectiveConfig{Location: time.UTC}
	if _, err := worklogs.NewService(other).SetDaySchedule(ctx, cfg, start.Format(time.DateOnly), worklogs.DaySchedulePatch{
		DayStart: worklogs.ScheduleField[string]{Changed: true, Value: &hour},
	}, nil); err != nil {
		t.Fatal(err)
	}
	rows := []model.Row{{IssueKey: item.IssueKey, StartedAtUTC: start, DurationSeconds: 1800, Description: "Archived remote work"}}
	if count, err := service.archiveRemoteTrashRows(ctx, item, rows); count != 1 || err != nil {
		t.Fatalf("archive remote work = %d, %v", count, err)
	}
	assertPoll("interleaved external override and local archive", true)
	assertPoll("the same external override a second time", false)
	if count, err := service.archiveRemoteTrashRows(ctx, item, rows); count != 1 || err != nil {
		t.Fatalf("archive remote work = %d, %v", count, err)
	}
	assertPoll("local remote-trash archive", false)
}
