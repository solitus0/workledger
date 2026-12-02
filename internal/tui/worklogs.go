package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/solitus0/workledger/internal/worklogs"
)

func (m model) canStepWorklogDate() bool {
	return m.worklogView != unassignedWorklogView
}

func (m model) canOpenMove() bool {
	return !m.worklogLoading && m.selectedWorklog() != nil
}

func (m model) updateWorklogs(key string) (tea.Model, tea.Cmd) {
	if m.workspace == nil {
		return m, nil
	}
	switch key {
	case "/":
		if m.isWorklogList() {
			return m, m.openWorklogFilter()
		}
	case "esc":
		if m.worklogRange != nil {
			m.worklogRange = nil
			return m, nil
		}
		if len(m.worklogMarks) > 0 {
			m.worklogMarks = nil
			return m, nil
		}
		if m.worklogFilter != nil {
			return m, m.clearWorklogFilter()
		}
	case "u":
		return m.switchWorklogView(unassignedWorklogView)
	case "d":
		return m.switchWorklogView(dayWorklogView)
	case "w":
		return m.switchWorklogView(weekWorklogView)
	case "m":
		return m.switchWorklogView(monthWorklogView)
	case "t":
		m.selectedDate = beginningOfDay(m.deps.now(), m.workspace.cfg.Location)
		return m, m.refreshCmd(refreshDateData)
	case "r":
		return m, m.beginActivity("worklogs.refresh", m.selectedDate.Format("2006-01-02"), m.startWorklogLoad())
	case "s":
		if m.canEditDaySchedule() {
			cmd := m.loadDaySchedule(m.selectedDate.Format(time.DateOnly))
			return m, cmd
		}
	case "a":
		return m, m.openAddForm()
	case "A":
		return m, m.openPresetPicker()
	}
	if key == "D" {
		if m.worklogView == monthWorklogView {
			return m, nil
		}
		if m.worklogView == weekWorklogView {
			if len(m.worklogs) == 0 {
				m.setNotice(noticeInfo, "no worklogs to delete on the selected day")
				return m, nil
			}
			m.deleteSelection = append([]worklogs.LocalWorklog(nil), m.worklogs...)
			m.overlay = deleteDayOverlay
			return m, nil
		}
		if selected := m.selectedWorklog(); selected != nil {
			m.deleteSelection = []worklogs.LocalWorklog{*selected}
			m.overlay = deleteOverlay
		}
		return m, nil
	}
	if m.worklogView == monthWorklogView {
		return m.updateMonth(key)
	}
	if m.worklogView == weekWorklogView {
		return m.updateWeek(key)
	}
	switch key {
	case "space", " ":
		m.toggleWorklogMark()
		return m, nil
	case "v", "V":
		m.toggleWorklogRange(key == "V")
		return m, nil
	case "ctrl+a":
		m.markVisibleWorklogs()
		return m, nil
	case "b":
		return m.openWorklogAssignment()
	case "home", "end", "pgup", "pgdown":
		m.navigateWorklogList(key)
		return m, m.startIssueTotalLoad()
	case "up", "k":
		m.moveWorklogSelection(-1)
		return m, m.startIssueTotalLoad()
	case "down", "j":
		m.moveWorklogSelection(1)
		return m, m.startIssueTotalLoad()
	case "left", "h", "right", "l":
		if !m.canStepWorklogDate() {
			return m, nil
		}
		days := 1
		if key == "left" || key == "h" {
			days = -1
		}
		m.selectedDate = m.shiftSelectedDate(days)
		return m, m.refreshCmd(refreshDateData)
	case "M":
		if m.canOpenMove() {
			return m, m.openMove(*m.selectedWorklog())
		}
	case "e":
		if selected := m.selectedWorklog(); selected != nil {
			m.openEditForm(*selected)
			if m.worklogView == unassignedWorklogView {
				m.selectedDate = beginningOfDay(selected.StartedAtUTC, m.workspace.cfg.Location)
				return m, m.refreshCmd(refreshWorklogs | refreshPlans)
			}
		}
	case "enter":
		if m.selectedWorklog() != nil {
			m.openWorklogDetails()
		}
	}
	return m, nil
}

func (m model) updateWeek(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "up", "k":
		return m.selectWeekDate(m.shiftSelectedDate(-1))
	case "down", "j":
		return m.selectWeekDate(m.shiftSelectedDate(1))
	case "left", "h":
		m.selectedDate = m.shiftSelectedDate(-7)
		return m, m.refreshCmd(refreshDateData)
	case "right", "l":
		m.selectedDate = m.shiftSelectedDate(7)
		return m, m.refreshCmd(refreshDateData)
	case "enter":
		return m.switchWorklogView(dayWorklogView)
	}
	return m, nil
}

func (m model) selectWeekDate(date time.Time) (tea.Model, tea.Cmd) {
	previous := m.selectedDate
	m.selectContextDate(date)
	if sameDay(m.selectedDate, previous) {
		return m, nil
	}
	var refresh refreshScope
	if m.worklogLoading {
		refresh |= refreshWorklogs
	}
	if m.currentPlanListRange() != m.planListRange {
		refresh |= refreshPlans
	}
	return m, m.refreshCmd(refresh)
}

func (m *model) selectContextDate(date time.Time) {
	rangeStart, rangeEnd := m.worklogBounds(m.selectedDate)
	civil := worklogs.CivilDate(date)
	if civil.Before(rangeStart) || civil.After(rangeEnd) {
		return
	}
	start, ok := worklogs.LocalDayStart(civil, m.workspace.cfg.Location)
	if !ok {
		return
	}
	m.selectedDate = start
	m.projectSelectedWorklogDay()
	m.worklogSelected = clampIndex(m.worklogSelected, len(m.worklogs))
}

func (m model) switchWorklogView(view worklogView) (tea.Model, tea.Cmd) {
	previous := m.worklogView
	m.worklogRange = nil
	m.worklogView = view
	if view == dayWorklogView {
		m.restoreWorklogSelection(m.selectedWorklogID())
	}
	if previous == unassignedWorklogView || view == unassignedWorklogView || (previous == monthWorklogView) != (view == monthWorklogView) {
		m.clearWorklogRange()
		if previous == unassignedWorklogView || view == unassignedWorklogView {
			m.worklogSelected = 0
		}
		if view == unassignedWorklogView {
			m.worklogs = nil
		} else {
			m.worklogs = m.dayContext.Worklogs
			m.worklogSelected = clampIndex(m.worklogSelected, len(m.worklogs))
		}
		return m, m.startWorklogLoad()
	}
	return m, m.startIssueTotalLoad()
}

func (m model) worklogBounds(date time.Time) (time.Time, time.Time) {
	if m.worklogView == monthWorklogView {
		return monthBounds(date)
	}
	return weekBounds(date)
}

func monthBounds(date time.Time) (time.Time, time.Time) {
	start := time.Date(date.Year(), date.Month(), 1, 0, 0, 0, 0, time.UTC)
	return start, start.AddDate(0, 1, -1)
}

func (m model) shiftSelectedDate(days int) time.Time {
	step := 1
	if days < 0 {
		step = -1
	}
	return m.findWorklogDate(worklogs.CivilDate(m.selectedDate).AddDate(0, 0, days), step)
}

func (m model) findWorklogDate(date time.Time, step int) time.Time {
	for ; ; date = date.AddDate(0, 0, step) {
		if start, ok := worklogs.LocalDayStart(date, m.workspace.cfg.Location); ok {
			return start
		}
	}
}

func (m model) updateMonth(key string) (tea.Model, tea.Cmd) {
	shift := 0
	switch key {
	case "left", "h":
		shift = -1
	case "right", "l":
		shift = 1
	case "up", "k":
		shift = -7
	case "down", "j":
		shift = 7
	case "pgup", "pgdown":
		months := 1
		if key == "pgup" {
			months = -1
		}
		start, _ := monthBounds(m.selectedDate)
		start = start.AddDate(0, months, 0)
		_, end := monthBounds(start)
		date := start.AddDate(0, 0, min(m.selectedDate.Day(), end.Day())-1)
		target := m.findWorklogDate(date, months)
		if target.Month() != start.Month() {
			target = m.findWorklogDate(date, -months)
		}
		m.selectedDate = target
		return m, m.refreshCmd(refreshDateData)
	case "enter":
		return m.switchWorklogView(dayWorklogView)
	default:
		return m, nil
	}
	date := worklogs.CivilDate(m.selectedDate).AddDate(0, 0, shift)
	start, end := monthBounds(m.selectedDate)
	for !date.Before(start) && !date.After(end) {
		if selected, ok := worklogs.LocalDayStart(date, m.workspace.cfg.Location); ok {
			return m.selectMonthDate(selected)
		}
		date = date.AddDate(0, 0, shift)
	}
	return m, nil
}

func (m model) selectMonthDate(date time.Time) (tea.Model, tea.Cmd) {
	previous := m.selectedDate
	m.selectContextDate(date)
	if sameDay(m.selectedDate, previous) {
		return m, nil
	}
	scope := refreshTrash | refreshPlans
	if m.worklogLoading {
		// A pending result is tied to the previously selected date.
		scope |= refreshWorklogs
	}
	return m, m.refreshCmd(scope)
}
