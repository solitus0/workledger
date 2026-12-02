package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/solitus0/workledger/internal/worklogs"
)

func (m *model) startWorklogLoad() tea.Cmd {
	if m.workspace == nil {
		return nil
	}
	m.worklogRange = nil
	m.clearContextOutsideSelection()
	if m.dayContext.Date != m.selectedDate.Format(time.DateOnly) && (m.dayContext.Date != "" || len(m.contextDays) > 0) {
		m.projectSelectedWorklogDay()
		m.worklogSelected = clampIndex(m.worklogSelected, len(m.worklogs))
	}
	m.worklogGen++
	m.worklogLoading = true
	return m.worklogCmd(m.worklogGen, m.selectedDate)
}

func (m model) applyWorklogResult(msg worklogResultMsg) (tea.Model, tea.Cmd) {
	if msg.generation != m.worklogGen || !sameDay(msg.date, m.selectedDate) {
		return m, nil
	}
	m.worklogLoading = false
	if msg.err != nil {
		m.setNotice(noticeError, msg.err.Error())
		return m, nil
	}
	selectedID := m.selectedWorklogID()
	if m.selectAfterID != "" {
		selectedID = m.selectAfterID
		m.selectAfterID = ""
	}
	m.contextDays = msg.context.Days
	m.contextSummary = msg.context.Summary
	m.issueMetadata = msg.context.Metadata
	m.projectSelectedWorklogDay()
	if m.worklogView == unassignedWorklogView {
		m.worklogs = msg.backlog
	}
	m.updateWorklogStartSuggestion()
	m.restoreWorklogSelection(selectedID)
	return m, tea.Batch(m.startIssueTotalLoad(), m.checkWorklogMarks())
}

func (m *model) projectSelectedWorklogDay() {
	date := m.selectedDate.Format(time.DateOnly)
	m.dayContext = worklogs.ContextDay{}
	for _, day := range m.contextDays {
		if day.Date == date {
			m.dayContext = day
			break
		}
	}
	if m.worklogView != unassignedWorklogView {
		m.worklogs = m.dayContext.Worklogs
	}
}

func (m *model) clearWorklogRange() {
	m.contextDays = nil
	m.contextSummary = worklogs.ContextSummary{}
}

func (m *model) clearContextOutsideSelection() {
	if len(m.contextDays) == 0 {
		return
	}
	rangeStart, rangeEnd := m.worklogBounds(m.selectedDate)
	if m.contextDays[0].Date == m.findWorklogDate(rangeStart, 1).Format(time.DateOnly) &&
		m.contextDays[len(m.contextDays)-1].Date == m.findWorklogDate(rangeEnd, -1).Format(time.DateOnly) {
		return
	}
	m.clearWorklogRange()
	m.projectSelectedWorklogDay()
	m.worklogSelected = 0
}

func (m model) worklogCmd(generation int, date time.Time) tea.Cmd {
	ws := m.workspace
	ctx := m.ctx
	rangeStart, rangeEnd := m.worklogBounds(date)
	unassigned := m.worklogView == unassignedWorklogView
	return func() tea.Msg {
		var backlog []worklogs.LocalWorklog
		if unassigned {
			var err error
			backlog, _, err = ws.worklogs.List(ctx, ws.cfg, worklogs.ListFilters{Unassigned: true})
			if err != nil {
				return worklogResultMsg{generation: generation, date: date, err: err}
			}
		}
		result, err := ws.worklogs.Context(ctx, ws.cfg, worklogs.ContextInput{
			From:                  rangeStart.Format(time.DateOnly),
			To:                    rangeEnd.Format(time.DateOnly),
			AllowInvalidSchedules: true,
		})
		if err != nil {
			return worklogResultMsg{generation: generation, date: date, err: err}
		}
		return worklogResultMsg{generation: generation, date: date, context: result, backlog: backlog}
	}
}

func (m model) selectedDaySchedule() worklogs.ResolvedDaySchedule {
	if m.dayContext.LocalDate.IsZero() {
		return worklogs.DefaultDaySchedule(m.workspace.cfg, m.selectedDate)
	}
	return m.dayContext.ResolvedDaySchedule
}

func (m model) placementSchedule() worklogs.ResolvedDaySchedule {
	if m.form.previewDay != nil {
		return m.form.previewDay.ResolvedDaySchedule
	}
	return m.selectedDaySchedule()
}
