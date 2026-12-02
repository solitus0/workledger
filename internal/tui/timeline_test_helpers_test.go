package tui

import "github.com/solitus0/workledger/internal/worklogs"

func (m model) renderDayTimeline(records []worklogs.LocalWorklog, selectedID string) string {
	return m.renderDayTimelineWidth(records, selectedID, calculateLayout(m.width, m.height, false).workspace.width-2)
}

func (m model) renderDayTimelineWidth(records []worklogs.LocalWorklog, selectedID string, width int) string {
	return m.renderTimeline(m.selectedDayTimeline(records, selectedID), width, false, false).bar
}

func (m model) renderTimelineState(records []worklogs.LocalWorklog, selectedID string, width int) (string, timelineVisibility) {
	plan, ok := m.buildTimelinePlan(records, selectedID, width)
	if !ok {
		return m.muted("Workday unavailable"), plan.visibility
	}
	return m.renderTimelinePlan(plan, width), plan.visibility
}

func (m model) renderTimelineLegend(records []worklogs.LocalWorklog, selectedID string) string {
	return m.renderTimelineLegendWidth(records, selectedID, calculateLayout(m.width, m.height, false).workspace.width-2)
}

func (m model) renderTimelineLegendWidth(records []worklogs.LocalWorklog, selectedID string, width int) string {
	return m.renderTimeline(m.selectedDayTimeline(records, selectedID), width, false, false).legend
}

func (m model) buildTimelinePlan(records []worklogs.LocalWorklog, selectedID string, width int) (timelinePlan, bool) {
	return buildTimelinePlan(m.selectedDayTimeline(records, selectedID), m.timelineLayout(width, false))
}
