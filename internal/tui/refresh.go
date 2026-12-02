package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

type pollTickMsg time.Time

type pollResultMsg struct {
	changed         bool
	activityChanged bool
	err             error
	activityErr     error
}

type refreshScope uint8

const (
	refreshWorklogs refreshScope = 1 << iota
	refreshTrash
	refreshPresets
	refreshPlans
	refreshActivity
	refreshIssues
	refreshPlanReview
	refreshDateData  = refreshWorklogs | refreshTrash | refreshPlans
	refreshDomain    = refreshDateData | refreshPresets | refreshIssues
	refreshWorkspace = refreshDomain | refreshActivity
)

func (m *model) refreshCmd(scope refreshScope) tea.Cmd {
	m.deferredRefresh &^= scope
	cmds := make([]tea.Cmd, 0, 7)
	if scope&refreshWorklogs != 0 {
		cmds = append(cmds, m.startWorklogLoad())
	}
	if scope&refreshTrash != 0 {
		cmds = append(cmds, m.startTrashLoad())
	}
	if scope&refreshPresets != 0 {
		cmds = append(cmds, m.startPresetLoad())
	}
	if scope&refreshPlans != 0 {
		cmds = append(cmds, m.startPlanLoad())
	}
	if scope&refreshActivity != 0 {
		cmds = append(cmds, m.startActivityLoad())
	}
	if scope&refreshIssues != 0 {
		cmds = append(cmds, m.startIssueLoad())
	}
	if scope&refreshPlanReview != 0 && m.plan != nil && m.workspace != nil && m.workspace.plans != nil {
		cmds = append(cmds, m.startPlanDetailLoad(m.plan.ID))
	}
	return tea.Batch(cmds...)
}

func (m model) applyWorkspacePoll(msg pollResultMsg) (tea.Model, tea.Cmd) {
	cmds := []tea.Cmd{tickCmd()}
	if msg.err != nil {
		m.setNotice(noticeError, msg.err.Error())
		return m, tea.Batch(cmds...)
	}
	if msg.activityErr != nil {
		m.setNotice(noticeError, msg.activityErr.Error())
	}
	if msg.activityChanged {
		cmds = append(cmds, m.startActivityLoad())
	}
	if m.scheduleForm != nil && (msg.changed || m.scheduleForm.checkNeeded) {
		cmds = append(cmds, m.checkDayScheduleRevision())
	}
	if msg.changed {
		cmds = append(cmds, m.queueExternalRefresh())
	}
	return m, tea.Batch(cmds...)
}

func (m *model) queueExternalRefresh() tea.Cmd {
	m.deferredRefresh |= refreshDomain
	m.invalidatePlanReview()
	var cmds []tea.Cmd
	if m.issueHistory != nil {
		cmds = append(cmds, m.reloadIssueHistory())
	}
	switch {
	case m.planOperation != nil:
		// Its completion will release the queued reads.
	case m.move != nil:
		if !m.move.saving {
			cmds = append(cmds, m.loadMove(m.move.preview.Source.Revision))
		}
	case m.worklogAssignment != nil:
		m.worklogAssignment.stale = true
		m.worklogAssignment.err = "Worklogs changed externally; cancel and reopen assignment."
	case m.epicAssignment != nil:
		m.epicAssignment.stale = true
		m.epicAssignment.err = "Issues changed externally; cancel and reopen before applying."
		cmds = append(cmds, m.refreshCmd(refreshIssues))
	case m.issueForm != nil:
		m.issueForm.stale = true
		m.issueFormError = "issues changed externally; cancel and reopen before saving"
		cmds = append(cmds, m.refreshCmd(refreshIssues))
	case m.presetForm != nil:
		m.presetForm.stale = true
		m.setNotice(noticeWarning, "presets changed externally; reload before saving")
	case m.form != nil:
		cmds = append(cmds, m.worklogDraftLedgerChanged())
	}
	return tea.Batch(cmds...)
}

// Keep queued reads while a draft or operation owns the data on screen.
func (m *model) flushDeferredRefresh() tea.Cmd {
	if m.deferredRefresh == 0 || m.workspace == nil || m.planOperation != nil ||
		m.move != nil || m.worklogAssignment != nil || m.epicAssignment != nil ||
		m.issueForm != nil || m.form != nil {
		return nil
	}
	return m.refreshCmd(m.deferredRefresh)
}

func tickCmd() tea.Cmd {
	return tea.Tick(time.Second, func(value time.Time) tea.Msg { return pollTickMsg(value) })
}

func (m model) pollCmd() tea.Cmd {
	return func() tea.Msg {
		changed, err := m.workspace.tracker.Poll(m.ctx)
		if err != nil {
			return pollResultMsg{err: err}
		}
		activityChanged, activityErr := m.workspace.activityTracker.Poll(m.ctx)
		return pollResultMsg{changed: changed, activityChanged: activityChanged, activityErr: activityErr}
	}
}

func refreshForMutation(kind string) refreshScope {
	switch kind {
	case "restore", "restore-day", "delete", "delete-day":
		return refreshWorklogs | refreshTrash | refreshIssues
	case "add", "edit", "move":
		return refreshWorklogs | refreshIssues
	default:
		return refreshWorkspace
	}
}
