package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/solitus0/workledger/internal/activity"
)

func TestLayoutOwnsRenderAndMouseGeometry(t *testing.T) {
	layout := calculateLayout(120, 40, true)
	if layout.rail.width != navigationWidth || layout.workspace.x != navigationWidth+1 {
		t.Fatalf("rail=%+v workspace=%+v", layout.rail, layout.workspace)
	}
	if !layout.activity.contains(layout.workspace.x, layout.activity.y) || layout.workspace.contains(layout.workspace.x, layout.activity.y) {
		t.Fatalf("activity and workspace rectangles overlap or leave the right panel: %+v", layout)
	}

	ws, deps := testWorkspace(t)
	m := newModel(t.Context(), deps, ws, nil)
	m.width, m.height = 120, 40
	_, cards := m.renderRailLayout(layout.rail.height)
	wantTabs := [...]tab{statusTab, worklogsTab, plansTab, presetsTab, issuesTab, trashTab}
	for index, card := range cards {
		next, _ := m.updateMouse(mouseClick(card.x+1, card.y+card.height/2, tea.MouseLeft))
		if got := next.(model).activeTab; got != wantTabs[index] {
			t.Fatalf("rendered rail card %d selected tab %v, want %v", index, got, wantTabs[index])
		}
	}
}

func TestMutationRefreshEffectsStayCapabilityScoped(t *testing.T) {
	if got := refreshForMutation("add"); got != refreshWorklogs|refreshIssues {
		t.Fatalf("add refresh = %v", got)
	}
	if got := refreshForMutation("delete"); got != refreshWorklogs|refreshTrash|refreshIssues {
		t.Fatalf("delete refresh = %v", got)
	}
	if got := refreshForMutation("add") | refreshPresets; got != refreshWorklogs|refreshPresets|refreshIssues {
		t.Fatalf("preset-backed add refresh = %v", got)
	}
}

func TestInteractionStateChoosesOneActiveMode(t *testing.T) {
	state := interactionState{worklogDraftState: worklogDraftState{form: &formState{}}, presetForm: &presetFormState{}, planOperation: &planOperationState{}}
	if got := state.kind(); got != interactionPlanOperation {
		t.Fatalf("active interaction = %v, want plan operation", got)
	}
	state.actions = &actionsState{}
	if got := state.kind(); got != interactionHelp {
		t.Fatalf("active interaction = %v, want help", got)
	}
	state = interactionState{}
	if got := state.kind(); got != interactionIdle {
		t.Fatalf("active interaction = %v, want idle", got)
	}
}

func TestUnknownTrackedResultFailsClosed(t *testing.T) {
	state, code, message := activityOutcome(struct{}{})
	if state != activity.StateFailed || code != "unexpected_result" || message == "" {
		t.Fatalf("unknown outcome = (%q, %q, %q)", state, code, message)
	}
}

func TestRefreshScopesOnlyStartRequestedCapabilities(t *testing.T) {
	ws, deps := testWorkspace(t)
	ws.activities = &fakeActivities{}
	assertChanged := func(scope refreshScope, worklogs, trash, presets, plans, activities, issues bool) {
		t.Helper()
		m := newModel(t.Context(), deps, ws, nil)
		beforeWorklogs, beforeTrash, beforePresets, beforePlans, beforeActivities, beforeIssues := m.worklogGen, m.trashGen, m.presetGen, m.planListGen, m.activityGen, m.issuesGen
		if cmd := m.refreshCmd(scope); cmd == nil {
			t.Fatalf("refresh %v returned no command", scope)
		}
		if (m.worklogGen != beforeWorklogs) != worklogs || (m.trashGen != beforeTrash) != trash ||
			(m.presetGen != beforePresets) != presets || (m.planListGen != beforePlans) != plans ||
			(m.activityGen != beforeActivities) != activities || (m.issuesGen != beforeIssues) != issues {
			t.Fatalf("refresh %v changed generations worklogs=%t trash=%t presets=%t plans=%t activities=%t issues=%t", scope,
				m.worklogGen != beforeWorklogs, m.trashGen != beforeTrash, m.presetGen != beforePresets,
				m.planListGen != beforePlans, m.activityGen != beforeActivities, m.issuesGen != beforeIssues)
		}
	}

	assertChanged(refreshWorklogs, true, false, false, false, false, false)
	assertChanged(refreshDateData, true, true, false, true, false, false)
	assertChanged(refreshActivity, false, false, false, false, true, false)
	assertChanged(refreshIssues, false, false, false, false, false, true)
	assertChanged(refreshWorkspace, true, true, true, true, true, true)
}
