package reconcile

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSavedPlanListAndReviewShareExecutionState(t *testing.T) {
	store := newTestStore(t)
	defer store.Close()
	service := NewService(store)
	attemptedAt := mustTime("2026-05-01T09:00:00Z")
	plan := Plan{ID: "test-plan", Direction: "push", AdapterFamily: "clockify", ConfigFingerprint: "test", WindowFromUTC: attemptedAt, WindowToUTC: attemptedAt.Add(time.Hour), CreatedAt: attemptedAt}
	item := newPlanItem(plan, "APP-1", nil)
	item.ID, item.PlanStatus, item.PlannedAction = "test-item", "ready", "create"
	plan.Items = []PlanItem{item}
	service.now = func() time.Time { return attemptedAt }
	if err := service.insertPlan(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"uncertain", "failed", "pending"} {
		if err := service.recordDeliveryAttempt(plan.ID, item.ID, state, state); err != nil {
			t.Fatal(err)
		}
	}
	for _, test := range []struct {
		elapsed time.Duration
		state   string
	}{
		{0, "pending"},
		{15 * time.Minute, "pending"},
		{15*time.Minute + time.Second, "uncertain"},
	} {
		service.now = func() time.Time { return attemptedAt.Add(test.elapsed) }
		loaded, err := service.LoadPlan(plan.ID)
		if err != nil {
			t.Fatal(err)
		}
		listed, err := service.ListRecentPlans(1)
		if err != nil {
			t.Fatal(err)
		}
		if len(listed) != 1 || listed[0].ExecutionState != test.state || loaded.ExecutionState != test.state {
			t.Fatalf("after %v: review=%s list=%+v, want %s", test.elapsed, loaded.ExecutionState, listed, test.state)
		}
		if latest := loaded.Items[0].LatestAttempt; latest == nil || latest.State != "pending" {
			t.Fatalf("latest attempt = %+v, want most recently written pending attempt", latest)
		}
	}
}

func TestPlanExecutionReviewProjectsOnlyFullGroupMutations(t *testing.T) {
	selected := PlanItem{ID: "selected", PlanStatus: "ready", ExecutionState: "not_attempted", PlanDirection: "push",
		TargetAdapterFamily: "jira-cloud", TargetAdapterInstance: "primary", TargetIssue: "APP-1",
		PlannedAction: "replace", LocalRowCount: 2, RemoteRowCount: 1,
		InspectionSummary: InspectionSummary{CreateRowCount: 2, DeleteRowCount: 1}}
	other := selected
	other.ID, other.ExecutionState = "other", "failed"
	plan := Plan{ID: "test-plan", Direction: "push", Items: []PlanItem{selected, other}}
	review := plan.ReviewExecution("not_attempted")
	if review.ScopeCount != 1 || review.VerifyOnlyCount != 1 || review.CreateCount != 0 || review.DeleteCount != 0 || len(review.RemoteCleanup) != 0 || !review.DiffComplete {
		t.Fatalf("partial review = %+v", review)
	}

	plan.Items[1].ExecutionState = "not_attempted"
	full := plan.ReviewExecution("not_attempted")
	if full.ScopeCount != 2 || full.VerifyOnlyCount != 0 || full.CreateCount != 4 || full.DeleteCount != 2 || len(full.RemoteCleanup) != 2 {
		t.Fatalf("full review = %+v", full)
	}
	if err := full.requireToken(review.Token); !errors.Is(err, ErrPrecondition) {
		t.Fatalf("changed confirmation = %v, want precondition failure", err)
	}
}

func TestSavedPlanReservationRejectsChangedExecutionState(t *testing.T) {
	store := newTestStore(t)
	defer store.Close()
	service := NewService(store)
	now := mustTime("2026-05-01T09:00:00Z")
	service.now = func() time.Time { return now }
	plan := Plan{ID: "test-plan", Direction: "pull", AdapterFamily: "clockify", ConfigFingerprint: "test", WindowFromUTC: now, WindowToUTC: now.Add(time.Hour), CreatedAt: now}
	item := newPlanItem(plan, "APP-1", nil)
	item.ID, item.PlanStatus, item.ExecutionState = "test-item", "ready", "not_attempted"
	plan.Items = []PlanItem{item}
	ctx := context.Background()
	if err := service.insertPlan(ctx, plan); err != nil {
		t.Fatal(err)
	}
	if err := service.recordPendingGroup(ctx, plan.Items); err != nil {
		t.Fatal(err)
	}
	if err := service.recordPendingGroup(ctx, plan.Items); !errors.Is(err, ErrPrecondition) {
		t.Fatalf("second reservation = %v, want precondition failure", err)
	}
}
