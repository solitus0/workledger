package tui

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/solitus0/workledger/internal/worklogs"
)

// The Actions menu observes the interaction underneath it. Keyboard and paste
// route to the foreground interaction, while results still reach the model.
func (m model) inputInteraction() interactionKind {
	if m.actions != nil {
		return interactionHelp
	}
	return m.underlyingInteraction()
}

func (m model) underlyingInteraction() interactionKind {
	if kind := m.interactionState.underlyingKind(); kind != interactionIdle {
		return kind
	}
	switch m.activeTab {
	case worklogsTab:
		if m.isWorklogList() && m.worklogFilter != nil && m.worklogFilter.editing {
			return interactionWorklogSearch
		}
	case issuesTab:
		if m.issueView == issueListView && m.issueSearch != nil && m.issueSearch.editing {
			return interactionIssueSearch
		}
		if m.issueView == epicListView && m.epicSearch != nil && m.epicSearch.editing {
			return interactionEpicSearch
		}
	}
	return interactionIdle
}

func (m model) dispatchInteraction(kind interactionKind, msg tea.Msg, key string) (tea.Model, tea.Cmd) {
	switch kind {
	case interactionHelp:
		return m.updateActions(msg)
	case interactionConfirmation:
		switch m.overlay {
		case worklogAssignmentOverlay:
			return m.updateWorklogAssignment(msg)
		case epicAssignmentOverlay:
			return m.updateEpicAssignment(msg)
		default:
			if key != "" {
				return m.updateOverlay(key)
			}
		}
	case interactionPresetPicker:
		return m.updatePresetPicker(msg)
	case interactionIssuePicker:
		return m.updateIssuePicker(msg)
	case interactionPresetForm:
		return m.updatePresetForm(msg)
	case interactionIssueForm:
		return m.updateIssueForm(msg)
	case interactionPlanForm:
		return m.updatePlanForm(msg)
	case interactionPlanOperation:
		if key != "" {
			return m.updatePlans(key)
		}
	case interactionMove:
		if key != "" {
			return m.updateMove(key)
		}
	case interactionDaySchedule:
		return m.updateDayScheduleForm(msg, key)
	case interactionWorklogForm:
		return m.updateForm(msg)
	case interactionWorklogSearch:
		return m.updateWorklogFilter(msg)
	case interactionIssueSearch:
		return m.updateIssueSearch(msg)
	case interactionEpicSearch:
		return m.updateEpicSearch(msg)
	}
	return m, nil
}

func (m model) updateOverlay(key string) (tea.Model, tea.Cmd) {
	if m.overlay == issueSortOverlay {
		return m.updateIssueSort(key)
	}
	if m.overlay == detailsOverlay {
		if key == "esc" || key == "enter" {
			m.overlay = noOverlay
			return m, nil
		}
		if key == "home" {
			m.detailViewport.GotoTop()
			return m, nil
		}
		if key == "end" {
			m.detailViewport.GotoBottom()
			return m, nil
		}
		m.detailViewport, _ = m.detailViewport.Update(actionKey(key))
		return m, nil
	}
	if key == "esc" || key == "n" {
		m.overlay = noOverlay
		m.deleteSelection = nil
		m.restoreSelection = nil
		m.presetDelete = nil
		m.planConfirmation = nil
		if m.conflict != nil {
			m.conflict = nil
		}
		return m, nil
	}
	if key != "enter" && key != "y" {
		return m, nil
	}
	switch m.overlay {
	case discardDraftOverlay:
		return m.closeDraft()
	case deleteOverlay:
		if len(m.deleteSelection) != 1 {
			m.overlay = noOverlay
			return m, nil
		}
		selected := m.deleteSelection[0]
		m.overlay = noOverlay
		m.deleteSelection = nil
		return m, m.beginActivity("worklogs.delete", tuiActivitySummary("id="+selected.ID, "issue="+selected.IssueKey), m.deleteCmd(selected))
	case deleteDayOverlay:
		if len(m.deleteSelection) == 0 {
			m.overlay = noOverlay
			return m, nil
		}
		selection := append([]worklogs.LocalWorklog(nil), m.deleteSelection...)
		m.overlay = noOverlay
		m.deleteSelection = nil
		return m, m.beginActivity("worklogs.delete-day", tuiActivitySummary(m.selectedDate.Format("2006-01-02"), fmt.Sprintf("count=%d", len(selection))), m.deleteDayCmd(m.selectedDate, selection))
	case forceOverlay:
		m.overlay = noOverlay
		m.conflict = nil
		if m.form != nil {
			m.form.force = true
			return m.beginFormSubmit()
		}
	case reloadOverlay:
		m.overlay = noOverlay
		return m, m.reloadDraftCmd()
	case restoreOverlay:
		if len(m.restoreSelection) != 1 {
			m.overlay = noOverlay
			return m, nil
		}
		item := m.restoreSelection[0]
		m.overlay = noOverlay
		m.restoreSelection = nil
		return m, m.beginActivity("trash.restore", tuiActivitySummary("trash_id="+item.ID, "issue="+item.IssueKey), m.restoreTrashCmd(item))
	case restoreDayOverlay:
		if len(m.restoreSelection) == 0 {
			m.overlay = noOverlay
			return m, nil
		}
		selection := append([]worklogs.TrashRecord(nil), m.restoreSelection...)
		m.overlay = noOverlay
		m.restoreSelection = nil
		return m, m.beginActivity("trash.restore-day", tuiActivitySummary(m.selectedDate.Format("2006-01-02"), fmt.Sprintf("count=%d", len(selection))), m.restoreTrashDayCmd(m.selectedDate, selection))
	case deletePresetOverlay:
		if m.presetDelete == nil {
			m.overlay = noOverlay
			return m, nil
		}
		item := *m.presetDelete
		m.overlay = noOverlay
		m.presetDelete = nil
		return m, m.beginActivity("presets.delete", "name="+item.Name, m.deletePresetCmd(item))
	case reconcilePlanOverlay:
		m.overlay = noOverlay
		return m, m.startPlanOperation("plan.reconcile", "")
	case applyPlanOverlay:
		m.overlay = noOverlay
		return m, m.startPlanOperation("plan.apply", "")
	case retryFailedPlanOverlay:
		m.overlay = noOverlay
		return m, m.startPlanOperation("plan.retry-failed", "failed")
	case retryUncertainPlanOverlay:
		m.overlay = noOverlay
		return m, m.startPlanOperation("plan.retry-uncertain", "uncertain")
	}
	return m, nil
}
