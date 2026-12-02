package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/solitus0/workledger/internal/config"
	"github.com/solitus0/workledger/internal/worklogs"
)

func (m model) renderWorklogWorkspace(width, height int) string {
	if m.workspace == nil {
		message := "Loading local workspace…"
		if !m.workspaceLoading {
			message = "Worklogs unavailable\n\nFix configuration or local storage in Status."
		}
		return m.pane(message, width, height)
	}
	if m.form != nil {
		return m.renderWorklogFormWorkspace(width, height)
	}
	if m.worklogView == unassignedWorklogView {
		return m.renderUnassignedWorkspace(width, height)
	}
	if m.worklogView == weekWorklogView {
		return m.renderWeekWorkspace(width, height)
	}
	if m.worklogView == monthWorklogView {
		return m.renderMonthWorkspace(width, height)
	}
	contentWidth := width - 2
	selector := m.renderWorklogViewSelector()
	balance := m.renderDayQuota()
	if lipgloss.Width(balance)+lipgloss.Width(selector)+2 > contentWidth {
		balance = m.renderStyledDayBalance()
	}
	heading := balance + strings.Repeat(" ", max(2, contentWidth-lipgloss.Width(balance)-lipgloss.Width(selector))) + selector
	lines := []string{heading, ""}
	if label := m.worklogSelectionLabel(); label != "" {
		lines = append(lines, m.paint(label, m.colors.Focus))
	}
	timeline := m.renderTimeline(m.selectedDayTimeline(nil, m.selectedWorklogID()), contentWidth, height < 24, false)
	lines = append(lines, strings.Split(timeline.bar, "\n")...)
	if height >= 24 {
		lines = append(lines, "", timeline.legend)
	}
	lines = append(lines, m.rule(contentWidth))
	chrome := m.pane(strings.Join(lines, "\n"), width, len(lines))
	remaining := height - len(lines)
	listWidth, detailWidth := inspectorWidths(width)
	availableHeight := min(8, max(4, remaining/3))
	indices := m.visibleWorklogIndices()
	title := fmt.Sprintf("Worklogs · %d entries", len(indices))
	if len(indices) == 1 {
		title = "Worklogs · 1 entry"
	}
	if m.worklogFilter != nil {
		title = fmt.Sprintf("Worklogs · %d of %d entries", len(indices), len(m.worklogs))
	}
	listLines := []string{}
	if remaining >= 9 {
		listLines = append(listLines, m.paintBold(title, m.colors.Secondary))
	}
	if m.worklogFilter != nil {
		listLines = append(listLines, m.paint("Find ", m.colors.Focus)+m.worklogFilter.input.View())
	}
	listLines = append(listLines, m.muted(m.worklogTableHeader(listWidth-2)))
	listLines = append(listLines, m.worklogRows(listWidth-2, max(1, remaining-availableHeight-len(listLines)))...)
	if len(indices) == 0 {
		message := "No worklogs on this day. Add a worklog to start."
		if m.worklogFilter != nil {
			message = "No matching worklogs. Clear or change the filter."
		}
		if m.worklogLoading {
			message = "Loading…"
		}
		listLines = append(listLines, message)
	}
	list := strings.Join(listLines, "\n") + "\n" + m.renderAvailableWindows(listWidth-2, min(8, remaining-len(listLines)))
	detail := m.renderWorklogInspector(detailWidth-2, remaining)
	body := m.inspector(list, detail, width, remaining)
	return lipgloss.JoinVertical(lipgloss.Left, chrome, body)
}

func (m model) renderDayQuota() string {
	booked, quota := m.dayBookedSeconds(), m.dailyQuotaSeconds()
	if m.form != nil && m.form.previewDay != nil {
		booked = m.form.previewDay.BookedSeconds
		quota = m.form.previewDay.Settings.DailyMinimumQuotaSeconds
	}
	label := m.paint(formatEstimateDuration(int64(booked)), m.colors.Information) + " logged / " + formatEstimateDuration(int64(quota)) + " target"
	switch remaining := quota - booked; {
	case remaining > 0:
		return label + "  " + m.paint(formatEstimateDuration(int64(remaining))+" remaining", m.colors.Warning)
	case remaining < 0:
		return label + "  " + m.paint(formatEstimateDuration(int64(-remaining))+" over target", m.colors.Warning)
	default:
		return label + "  " + m.paint("target met", m.colors.Success)
	}
}

func (m model) worklogTableHeader(width int) string {
	return truncate(fmt.Sprintf("      %3s %-5s %8s  %-12s  %s", "#", "Start", "Duration", "Issue", "Summary"), width)
}

func (m model) renderAvailableWindows(width, height int) string {
	lines := []string{m.rule(width)}
	if issue := m.dayContext.ScheduleIssue; issue != nil {
		return strings.Join(append(lines, m.paintBold("Available windows", m.colors.Secondary),
			m.paint(truncate(issue.Message, width), m.colors.Destructive)), "\n")
	}
	slots := m.dayContext.FreeSlots
	if m.dayContext.Date == "" {
		return strings.Join(append(lines, m.paintBold("Available windows", m.colors.Secondary), m.muted("Availability loading…")), "\n")
	}
	total := 0
	for _, slot := range slots {
		total += slot.DurationSeconds
	}
	summary := "Available windows · " + formatEstimateDuration(int64(total)) + " free"
	if len(slots) == 0 {
		summary = "0m free · No available windows"
	}
	lines = append(lines, m.paintBold(truncate(summary, width), m.colors.Secondary))
	lunch := m.dayContext.Settings.Lunch
	lunchRows := 0
	if lunch != nil && height >= 4 {
		lunchRows = 1
	}
	count := min(len(slots), max(0, height-len(lines)-lunchRows))
	combinedLunch := false
	if count < len(slots) {
		if lunchRows > 0 {
			footer := fmt.Sprintf("%d more windows · Lunch %s–%s excluded", len(slots)-count, lunch.Start, lunch.End)
			combinedLunch = lipgloss.Width(footer) <= width
		}
		if !combinedLunch {
			count = max(0, count-1)
		}
	}
	for _, slot := range slots[:count] {
		lines = append(lines, fmt.Sprintf("%s–%s  %s", slot.Start.In(m.workspace.cfg.Location).Format("15:04"), slot.End.In(m.workspace.cfg.Location).Format("15:04"), formatEstimateDuration(int64(slot.DurationSeconds))))
	}
	if count < len(slots) {
		label := "windows"
		if len(slots)-count == 1 {
			label = "window"
		}
		footer := fmt.Sprintf("%d more %s", len(slots)-count, label)
		if combinedLunch {
			footer += " · Lunch " + lunch.Start + "–" + lunch.End + " excluded"
			lunchRows = 0
		}
		lines = append(lines, m.muted(footer))
	}
	if lunchRows > 0 {
		lines = append(lines, m.muted("Lunch "+lunch.Start+"–"+lunch.End+" excluded"))
	} else if m.dayContext.Settings.LunchOmitted && len(lines) < height {
		lines = append(lines, m.muted(truncate("Inherited lunch falls outside the workday", width)))
	}
	return strings.Join(lines, "\n")
}

func (m model) renderWorklogInspector(width, height int) string {
	item := m.selectedWorklog()
	if item == nil {
		return m.paintBold("Worklog details", m.colors.Secondary) + "\n\nNo worklog selected."
	}
	start := item.StartedAtUTC.In(m.workspace.cfg.Location)
	end := start.Add(time.Duration(item.DurationSeconds) * time.Second)
	clock := start.Format("15:04") + "–" + end.Format("15:04") + " · " + formatDuration(item.DurationSeconds)
	lines := []string{m.paintBold(worklogs.DisplayIssueKey(item.IssueKey), m.colors.Secondary)}
	effort := m.worklogInspectorEffort(item.IssueKey, width)
	spacious := height >= 14
	if spacious {
		if title := m.issueMetadata[item.IssueKey].Title; title != "" {
			titleLines := wrapIssueDescription(title, width)
			lines = append(lines, titleLines[:min(2, len(titleLines))]...)
		}
		lines = append(lines, "", m.paintBold("Selected worklog", m.colors.Secondary))
	}
	lines = append(lines, clock)
	if spacious {
		lines = append(lines, "", m.paintBold("Description", m.colors.Secondary))
	}
	gap := 0
	if spacious {
		gap = 1
	}
	budget := max(1, height-len(lines)-len(effort)-gap)
	description := wrapIssueDescription(item.Description, width)
	visible := min(len(description), budget)
	if visible > 0 {
		lines = append(lines, description[:visible]...)
		if visible < len(description) {
			lines[len(lines)-1] = truncate(lines[len(lines)-1]+"…", width)
		}
	}
	if spacious {
		lines = append(lines, "")
	}
	return strings.Join(append(lines, effort...), "\n")
}

// Keep one effort summary after the selected worklog, including in compact views.
func (m model) worklogInspectorEffort(issueKey string, width int) []string {
	if issueKey == "" {
		return wrapIssueDescription(m.secondary("Local only · awaiting issue key"), width)
	}
	lines := []string{m.paintBold("Issue effort · all dates", m.colors.Secondary)}
	metadata := m.issueMetadata[issueKey]
	summary := m.renderIssueTotal(issueKey) + " local"
	if maximum := metadata.MaxEstimateSeconds; maximum != nil && *maximum > 0 {
		summary += " / " + formatEstimateDuration(*maximum) + " estimate"
		if m.issueTotalIssue == issueKey && !m.issueTotalLoading && m.issueTotalErr == "" {
			summary += fmt.Sprintf(" · %.1f%%", 100*float64(m.issueTotal)/float64(*maximum))
		}
	}
	lines = append(lines, wrapIssueDescription(summary, width)...)
	if maximum := metadata.MaxEstimateSeconds; maximum != nil && *maximum > 0 && m.issueTotalIssue == issueKey && !m.issueTotalLoading && m.issueTotalErr == "" && int64(m.issueTotal) > *maximum {
		lines = append(lines, m.paint(formatEstimateDuration(int64(m.issueTotal)-*maximum)+" over estimate", m.colors.Warning))
	}
	return lines
}

func (m model) renderWorklogFormWorkspace(width, height int) string {
	contentWidth := width - 2
	timeline := m.renderTimeline(m.selectedDayTimeline(m.form.previewRecords, ""), contentWidth, height < 30, false)
	lines := []string{m.renderDayQuota(), "", timeline.bar, "", timeline.legend, m.rule(contentWidth)}
	chromeHeight := lipgloss.Height(strings.Join(lines, "\n"))
	_, detailWidth := inspectorWidths(width)
	return lipgloss.JoinVertical(lipgloss.Left, m.pane(strings.Join(lines, "\n"), width, chromeHeight),
		m.inspector(m.renderForm(height-chromeHeight), m.renderPlacementInspector(detailWidth-2, height-chromeHeight), width, height-chromeHeight))
}

func (m model) renderPlacementInspector(width, height int) string {
	lines := []string{m.renderFormSection("Calculated", m.colors.Information), ""}
	if context := m.renderIssueContext(); context != "" {
		contextLines := wrapIssueDescription(context, width)
		lines = append(lines, contextLines[:min(2, len(contextLines))]...)
		lines = append(lines, "")
	}
	if m.form.editing {
		lines = append(lines, "Update one worklog", "", "ID", m.form.id)
		return strings.Join(lines, "\n")
	}
	switch {
	case m.form.previewLoading:
		lines = append(lines, m.paint("Calculating…", m.colors.Progress))
	case m.formError != "":
		lines = append(lines, m.muted("Correct the highlighted field before saving."))
	case m.form.previewError != "" && len(m.form.previewRecords) == 0:
		color := m.colors.Destructive
		if m.form.previewOvertimeAvailable {
			color = m.colors.Warning
		}
		lines = append(lines, wrapIssueDescription(m.paint(m.form.previewError, color), width)...)
	case len(m.form.previewRecords) == 0:
		lines = append(lines, wrapIssueDescription(m.renderPlacementPreview(), width)...)
	default:
		lines = append(lines, m.paint(pluralizeWorklogs(len(m.form.previewRecords))+" · "+m.form.placement.String(), m.colors.Proposed))
		for index, record := range m.form.previewRecords {
			if index > 0 && len(lines) >= height-6 {
				lines = append(lines, m.muted("More windows in preview details"))
				break
			}
			start := record.StartedAtUTC.In(m.workspace.cfg.Location)
			end := start.Add(time.Duration(record.DurationSeconds) * time.Second)
			lines = append(lines, m.paint(start.Format("15:04")+"–"+end.Format("15:04")+"  "+formatEstimateDuration(int64(record.DurationSeconds)), m.colors.Proposed))
		}
	}
	lines = append(lines, "", m.secondary("After saving"))
	lines = append(lines, wrapIssueDescription(m.renderProjectedDayBalance(), width)...)
	if m.form.previewConflict != "" {
		lines = append(lines, "", m.paint(m.form.previewConflict, m.colors.Destructive))
	} else if !m.form.overtime {
		schedule := m.placementSchedule()
		if !schedule.Hours.End.IsZero() {
			for _, record := range m.form.previewRecords {
				if record.StartedAtUTC.Before(schedule.Hours.End) && record.StartedAtUTC.Add(time.Duration(record.DurationSeconds)*time.Second).After(schedule.Hours.End) {
					lines = append(lines, "")
					lines = append(lines, wrapIssueDescription("Starts before "+schedule.Settings.DayEnd+"; may finish later.", width)...)
					break
				}
			}
		}
	}
	return strings.Join(lines, "\n")
}

func (m model) renderWeekWorkspace(width, height int) string {
	weekStart, weekEnd := m.worklogBounds(m.selectedDate)
	heading := fmt.Sprintf("Week · %s–%s · %s logged", weekStart.Format("2006-01-02"), weekEnd.Format("2006-01-02"), formatDuration(m.contextSummary.BookedSeconds))
	chrome := m.pane(heading+"\n"+m.renderWorklogViewSelector()+"\n", width, 3)
	listWidth, detailWidth := inspectorWidths(width)
	lines := []string{m.muted("  DAY DATE       Booked Logs Delta    !")}
	for _, day := range m.contextDays {
		date, err := time.Parse(time.DateOnly, day.Date)
		if err != nil {
			continue
		}
		selected := sameDay(date, m.selectedDate)
		prefix := "  "
		if selected {
			prefix = "> "
		}
		delta := "—"
		if dayHasQuota(date, day) {
			delta = formatDelta(day.BookedSeconds - m.quotaForDay(day))
		}
		row := fmt.Sprintf("%s%-3s %-10s %-6s %4d %-8s %d", prefix, date.Format("Mon"), day.Date, formatEstimateDuration(int64(day.BookedSeconds)), len(day.Worklogs), delta, len(day.Collisions))
		lines = append(lines, m.selectedRow(row, listWidth-2, selected))
	}
	if len(m.contextDays) == 0 {
		lines = append(lines, "No weekly context available.")
	}
	lines = append(lines, "", m.rule(listWidth-2), m.paintBold("Selected day", m.colors.Secondary), m.renderStyledDayBalance())
	lines = append(lines, m.unselectedWorklogRows(listWidth-2, max(0, height-3-len(lines)))...)
	detail := m.renderWeekDayDetail(detailWidth-2, height-3)
	return lipgloss.JoinVertical(lipgloss.Left, chrome, m.inspector(strings.Join(lines, "\n"), detail, width, height-3))
}

func (m model) renderWorklogViewSelector() string {
	return m.selector([]string{"Day", "Week", "Month", "Unassigned"}, int(m.worklogView))
}

func (m model) renderWeekDayDetail(width, height int) string {
	// Only Week browsing uses the hourly grid for overtime.
	timeline := m.renderTimeline(m.selectedDayTimeline(nil, ""), width, false, true)
	lines := []string{m.selectedDate.Format("Monday, 2006-01-02"), "", timeline.bar, ""}
	lines = append(lines, wrapIssueDescription(timeline.legend, width)...)
	lines = append(lines, m.renderAvailableWindows(width, max(4, height-len(lines))))
	return strings.Join(lines, "\n")
}

func (m model) unselectedWorklogRows(width, height int) []string {
	if len(m.worklogs) == 0 || height <= 0 {
		return nil
	}
	end := min(len(m.worklogs), height)
	rows := make([]string, 0, end)
	descriptionWidth := max(10, width-38)
	for _, item := range m.worklogs[:end] {
		local := item.StartedAtUTC.In(m.workspace.cfg.Location)
		rows = append(rows, fmt.Sprintf("  %-7s %-10s %-14s %s", local.Format("15:04"), formatDuration(item.DurationSeconds), worklogs.DisplayIssueKey(item.IssueKey), truncate(item.Description, descriptionWidth)))
	}
	return rows
}

func formatDelta(seconds int) string {
	sign := "+"
	if seconds < 0 {
		sign = "-"
		seconds = -seconds
	}
	if seconds%60 == 0 {
		return sign + formatDuration(seconds)
	}
	return sign + formatEstimateDuration(int64(seconds))
}

func (m model) worklogRows(width, height int) []string {
	indices := m.visibleWorklogIndices()
	if len(indices) == 0 {
		return nil
	}
	position := slices.Index(indices, m.worklogSelected)
	start, end := visibleRange(position, len(indices), height)
	rows := make([]string, 0, end-start)
	for _, index := range indices[start:end] {
		item := m.worklogs[index]
		prefix := "  "
		if index == m.worklogSelected {
			prefix = "> "
		}
		local := item.StartedAtUTC.In(m.workspace.cfg.Location)
		mark := "[ ] "
		if _, ok := m.worklogMarks[item.ID]; ok {
			mark = "[x] "
		}
		prefix += mark
		row := fmt.Sprintf("%s%3d %-5s %8s  %-12s  %s", prefix, index+1, local.Format("15:04"), formatEstimateDuration(int64(item.DurationSeconds)), truncate(worklogs.DisplayIssueKey(item.IssueKey), 12), item.Description)
		rows = append(rows, m.selectedRow(row, width, index == m.worklogSelected))
	}
	return rows
}

func (m model) renderWorklogDetail() string {
	item := m.selectedWorklog()
	if item == nil {
		return "No worklog selected."
	}
	local := item.StartedAtUTC.In(m.workspace.cfg.Location)
	created := item.CreatedAt.In(m.workspace.cfg.Location)
	updated := item.UpdatedAt.In(m.workspace.cfg.Location)
	metadata := m.issueMetadata[item.IssueKey]
	extra := ""
	if metadata.Title != "" {
		extra += "\nTitle             " + metadata.Title
	}
	if metadata.MaxEstimateSeconds != nil && *metadata.MaxEstimateSeconds > 0 {
		usage := "Unavailable"
		if m.issueTotalIssue == item.IssueKey && !m.issueTotalLoading && m.issueTotalErr == "" {
			maximum := *metadata.MaxEstimateSeconds
			usage = fmt.Sprintf("%.1f%% (%s / %s)", 100*float64(m.issueTotal)/float64(maximum), formatEstimateDuration(int64(m.issueTotal)), formatEstimateDuration(maximum))
			if int64(m.issueTotal) > maximum {
				usage += " · " + formatEstimateDuration(int64(m.issueTotal)-maximum) + " over estimate"
			}
		} else if m.issueTotalLoading {
			usage = "Loading…"
		}
		extra += "\nEstimate used:    " + usage
	}
	return fmt.Sprintf("Issue             %s%s\nLocal issue total %s\nStart             %s\nDuration          %s\nCreated           %s\nUpdated           %s\nID                %s\n\n%s",
		worklogs.DisplayIssueKey(item.IssueKey), extra, m.renderIssueTotal(item.IssueKey), local.Format("2006-01-02 15:04"), formatDuration(item.DurationSeconds),
		created.Format("2006-01-02 15:04"), updated.Format("2006-01-02 15:04"), item.ID, item.Description)
}

func (m model) renderIssueTotal(issueKey string) string {
	if issueKey == "" {
		return "Unassigned · local only"
	}
	if m.issueTotalIssue != issueKey {
		return "Unavailable"
	}
	if m.issueTotalLoading {
		return m.paint("Loading…", m.colors.Progress)
	}
	if m.issueTotalErr != "" {
		return "Unavailable"
	}
	return formatDuration(m.issueTotal)
}

func (m model) renderForm(height int) string {
	title := "Add worklog"
	if m.form.editing {
		title = "Edit worklog"
	}
	details := []string{m.renderFormSection("Worklog details", m.colors.Focus)}
	warnings := []string{}
	if m.form.stale {
		warnings = append(warnings, m.paint("Changed externally — reload before saving.", m.colors.Warning))
	}

	for _, field := range m.formFields() {
		index, ok := inputIndexForField(field)
		if !ok {
			continue
		}
		label := map[formField]string{issueField: "Issue", startField: "Start", durationField: "Duration", descriptionField: "Description"}[field]
		if field == startField && !m.form.editing {
			label = "Start time"
		}
		details = append(details, m.renderFormRow(label, m.inputView(m.form.inputs[index], field == m.form.focus), field == m.form.focus))
		if m.formError != "" && field == m.form.errorField {
			details = append(details, strings.Split(m.fieldError(m.formError, m.formContentWidth()), "\n")...)
		}
	}
	essential := len(details) + len(warnings)
	options := 0
	if !m.form.editing {
		essential += 2 // Blank row and Placement cue.
		if m.form.placement != manualPlacement {
			options = 2
			essential += options
		}
	}
	lines := []string{}
	if height >= essential+2 {
		lines = append(lines, m.paintBold(title, m.colors.Focus), "")
	} else if height >= essential+1 {
		lines = append(lines, m.paintBold(title, m.colors.Focus))
	}
	lines = append(lines, warnings...)
	lines = append(lines, details...)
	if !m.form.editing {
		lines = append(lines, "", m.renderFormSectionRow("Placement", m.renderPlacementSelector(), m.form.focus == placementField, m.colors.Focus))
		if height > len(lines)+options {
			lines = append(lines, m.muted(m.form.placement.Description()))
		}
		if m.form.placement != manualPlacement {
			overtime, lunch := "[ ]", "[ ]"
			if m.form.overtime {
				overtime = "[x]"
			}
			if m.form.noLunch {
				lunch = "[x]"
			}
			dayEnd := m.placementSchedule().Settings.DayEnd
			if height > len(lines)+options {
				lines = append(lines, "")
			}
			lines = append(lines, overtime+" Allow starts after "+dayEnd, lunch+" Use lunch time")
		}
	}
	return strings.Join(lines, "\n")
}

func (m model) renderFormRow(label, value string, focused bool) string {
	marker := "│"
	if focused {
		marker = "›"
	}
	label = fmt.Sprintf("%-14s", marker+" "+label)
	if focused {
		label = m.paintBold(label, m.colors.Focus)
	} else {
		label = m.secondary(label)
	}
	return label + " " + value
}

func (m model) renderFormSection(label, color string) string {
	return m.paint("─ "+label, color)
}

func (m model) renderFormSectionRow(label, value string, focused bool, color string) string {
	marker := "─"
	if focused {
		marker = "›"
	}
	label = fmt.Sprintf("%-14s", marker+" "+label)
	return m.paint(label, color) + " " + value
}

func (p placementMode) Description() string {
	switch p {
	case fitPlacement:
		return "Find one continuous slot"
	case fillPlacement:
		return "Split work across the earliest available slots"
	default:
		return "Choose the start time"
	}
}

func (m model) renderPlacementSelector() string {
	return m.selector([]string{"Manual", "Fit", "Fill"}, int(m.form.placement))
}

func (m model) renderPlacementPreview() string {
	switch {
	case m.form.previewLoading:
		return m.paint("Calculating…", m.colors.Progress)
	case m.form.previewConflict != "" && len(m.form.previewRecords) > 0:
		return m.paint(formatPreviewWindows(m.form.previewRecords, m.workspace.cfg.Location)+" · "+m.form.previewConflict, m.colors.Destructive)
	case m.form.previewError != "":
		color := m.colors.Destructive
		if m.form.previewOvertimeAvailable {
			color = m.colors.Warning
		}
		return m.paint(m.form.previewError, color)
	case len(m.form.previewRecords) == 0:
		if m.form.placement == manualPlacement {
			return m.muted("Enter issue, start time, and duration")
		}
		return m.muted("Enter duration (issue is optional)")
	}
	return m.paint(formatPreviewWindows(m.form.previewRecords, m.workspace.cfg.Location), m.colors.Proposed)
}

func formatPreviewWindows(records []worklogs.LocalWorklog, location *time.Location) string {
	parts := make([]string, 0, min(2, len(records)))
	for index, record := range records {
		if index == 2 {
			break
		}
		start := record.StartedAtUTC.In(location)
		end := start.Add(time.Duration(record.DurationSeconds) * time.Second)
		parts = append(parts, start.Format("15:04")+"–"+end.Format("15:04"))
	}
	preview := strings.Join(parts, " + ")
	if len(records) > 2 {
		preview += fmt.Sprintf(" + %d more", len(records)-2)
	}
	return fmt.Sprintf("%s · %s", pluralizeWorklogs(len(records)), preview)
}

func (m model) renderDayBalance() string {
	booked := m.dayBookedSeconds()
	remaining := m.dailyQuotaSeconds() - booked
	if remaining > 0 {
		return fmt.Sprintf("%s logged · %s remaining", formatDuration(booked), formatEstimateDuration(int64(remaining)))
	}
	if remaining < 0 {
		return fmt.Sprintf("%s logged · %s over target", formatDuration(booked), formatEstimateDuration(int64(-remaining)))
	}
	return fmt.Sprintf("%s logged · target met", formatDuration(booked))
}

func (m model) renderStyledDayBalance() string {
	booked := m.dayBookedSeconds()
	remaining := m.dailyQuotaSeconds() - booked
	logged := m.paint(formatDuration(booked)+" logged", m.colors.Information)
	switch {
	case remaining > 0:
		return logged + " · " + m.paint(formatEstimateDuration(int64(remaining))+" remaining", m.colors.Warning)
	case remaining < 0:
		return logged + " · " + m.paint(formatEstimateDuration(int64(-remaining))+" over target", m.colors.Warning)
	default:
		return logged + " · " + m.paint("target met", m.colors.Success)
	}
}

func (m model) renderProjectedDayBalance() string {
	if m.form.previewLoading {
		return m.muted("Waiting for placement preview")
	}
	if len(m.form.previewRecords) == 0 {
		return m.muted("No projected change")
	}
	schedule := m.placementSchedule()
	booked := m.dayBookedSeconds()
	if m.form.previewDay != nil {
		booked = m.form.previewDay.BookedSeconds
	}
	projected := booked + worklogs.AnalyzeDayIntervals(schedule.LocalDate, m.form.previewRecords).BookedSeconds()
	remaining := schedule.Settings.DailyMinimumQuotaSeconds - projected
	result := formatDuration(projected) + " total"
	if remaining > 0 {
		return m.muted(result + " · " + formatEstimateDuration(int64(remaining)) + " below daily target")
	}
	if remaining < 0 {
		return m.paint(result+" · "+formatEstimateDuration(int64(-remaining))+" over daily target", m.colors.Warning)
	}
	return m.paint(result+" · daily target met", m.colors.Proposed)
}

func (m model) renderIssueContext() string {
	if m.issueMetadata == nil || m.form == nil {
		return ""
	}
	key := strings.ToUpper(strings.TrimSpace(m.form.inputs[issueInput].Value()))
	metadata, ok := m.issueMetadata[key]
	if !ok {
		return ""
	}
	parts := make([]string, 0, 3)
	if metadata.Title != "" {
		parts = append(parts, metadata.Title)
	}
	if metadata.SourceAdapterFamily != "" {
		parts = append(parts, strings.ReplaceAll(metadata.SourceAdapterFamily, "_", " "))
	}
	if metadata.MaxEstimateSeconds != nil {
		estimate := "estimate " + formatEstimateDuration(*metadata.MaxEstimateSeconds)
		if metadata.EstimateSource == "manual" {
			estimate += " (manual)"
		}
		parts = append(parts, estimate)
	}
	return strings.Join(parts, " · ")
}

func (m model) dayBookedSeconds() int {
	if m.dayContext.Date != "" {
		return m.dayContext.BookedSeconds
	}
	total := 0
	for _, item := range m.worklogs {
		total += item.DurationSeconds
	}
	return total
}

func (m model) dailyQuotaSeconds() int {
	return m.quotaForDay(m.dayContext)
}

func (m model) quotaForDay(day worklogs.ContextDay) int {
	if !day.LocalDate.IsZero() {
		return day.Settings.DailyMinimumQuotaSeconds
	}
	return m.defaultDailyQuotaSeconds()
}

func (m model) defaultDailyQuotaSeconds() int {
	if m.workspace.cfg.DailyMinimumQuotaSeconds > 0 {
		return m.workspace.cfg.DailyMinimumQuotaSeconds
	}
	return config.DefaultDailyMinimumQuota
}

func (m model) formContentWidth() int {
	width := calculateLayout(m.width, m.height, m.activityVisible()).workspace.width
	if m.form != nil {
		width, _ = inspectorWidths(width)
	}
	return max(24, width-2)
}

func pluralizeWorklogs(count int) string {
	if count == 1 {
		return "1 worklog"
	}
	return fmt.Sprintf("%d worklogs", count)
}

// Estimates retain whole seconds; unlike worklogs, they need not be minute-aligned.
func formatEstimateDuration(seconds int64) string {
	parts := make([]string, 0, 3)
	if hours := seconds / 3600; hours > 0 {
		parts = append(parts, fmt.Sprintf("%dh", hours))
	}
	if minutes := (seconds % 3600) / 60; minutes > 0 {
		parts = append(parts, fmt.Sprintf("%dm", minutes))
	}
	if remainder := seconds % 60; remainder > 0 {
		parts = append(parts, fmt.Sprintf("%ds", remainder))
	}
	if len(parts) == 0 {
		return "0h"
	}
	return strings.Join(parts, "")
}
