package tui

import (
	"strings"
	"time"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/solitus0/workledger/internal/worklogs"
)

type timelineVisibility struct {
	lunch, free, overtime, selected, proposed, conflict, outsideDate bool
}

type renderedTimeline struct {
	bar, legend string
}

func (m model) renderTimeline(input timelineInput, width int, compact, hourlyOvertime bool) renderedTimeline {
	plan, ok := buildTimelinePlan(input, m.timelineLayout(width, hourlyOvertime))
	bar := m.muted("Workday unavailable")
	if ok {
		if compact {
			bar = m.renderCompactTimeline(plan)
		} else {
			bar = m.renderTimelinePlan(plan, width)
		}
	}
	return renderedTimeline{bar: bar, legend: m.renderLegendForTimeline(plan.visibility)}
}

func (m model) timelineLayout(width int, hourlyOvertime bool) timelineLayout {
	framed := width >= 60 && calculateLayout(m.width, m.height, m.activityVisible()).workspace.height >= 23
	return timelineLayout{width: width, framed: framed, hourlyOvertime: hourlyOvertime}
}

func workdayTimeline(schedule worklogs.ResolvedDaySchedule) timelineInput {
	input := timelineInput{date: schedule.LocalDate, hours: schedule.Hours, quotaSeconds: schedule.Settings.DailyMinimumQuotaSeconds}
	if lunch := schedule.Settings.Lunch; lunch != nil {
		input.lunchLabel = "Lunch " + lunch.Start + "–" + lunch.End
	}
	return input
}

func (m model) selectedDayTimeline(proposed []worklogs.LocalWorklog, selectedID string) timelineInput {
	input := workdayTimeline(m.selectedDaySchedule())
	input.bookings = m.dayContext.TimelineWorklogs
	if input.bookings == nil && m.worklogView != unassignedWorklogView {
		input.bookings = m.worklogs
	}
	input.proposed = proposed
	if selectedID != "" {
		for index := range m.worklogs {
			if m.worklogs[index].ID == selectedID {
				input.selected = &m.worklogs[index]
				break
			}
		}
	}
	if m.form != nil {
		if day := m.form.previewDay; day != nil {
			preview := workdayTimeline(day.ResolvedDaySchedule)
			preview.bookings, preview.proposed = day.Bookings, proposed
			return preview
		}
		input.conflict = m.form.previewConflict != ""
	}
	return input
}

// Timeline row ownership is explicit. The annotation layer cannot overwrite
// the bar's top, fill, or bottom rows, including in monochrome terminals.
const (
	timelineRulerRow      = 0
	timelineSelectionRow  = 1
	timelineBarRow        = 2
	timelineBarHeight     = 3
	timelineContentHeight = timelineBarRow + timelineBarHeight
)

func (m model) renderTimelinePlan(plan timelinePlan, width int) string {
	content := m.timelineCanvas(plan).Render()
	if plan.framed {
		style := lipgloss.NewStyle().Border(lipgloss.NormalBorder()).Padding(0, 1).Width(width)
		if !m.deps.noColor && m.colorReady {
			style = style.BorderForeground(lipgloss.Color(m.colors.Border))
		}
		content = style.Render(content)
	}
	return content
}

func (m model) timelineCanvas(plan timelinePlan) *lipgloss.Canvas {
	height := timelineContentHeight
	if plan.lunchLabel != "" {
		height++
	}
	canvas := lipgloss.NewCanvas(plan.scale.width, height)
	layers := []*lipgloss.Layer{lipgloss.NewLayer(m.muted(plan.ruler)).Y(timelineRulerRow), lipgloss.NewLayer(m.renderTimelineBar(plan)).Y(timelineBarRow)}
	if len(plan.selected) > 0 {
		layers = append(layers, lipgloss.NewLayer(m.renderTimelineSelection(plan.selected)).Y(timelineSelectionRow))
	}
	if plan.lunchLabel != "" {
		layers = append(layers, lipgloss.NewLayer(m.muted(plan.lunchLabel)).X(plan.lunchColumn).Y(timelineContentHeight))
	}
	canvas.Compose(lipgloss.NewCompositor(layers...))
	return canvas
}

func (m model) renderTimelineSelection(spans []timelineSpan) string {
	var row strings.Builder
	end := 0
	for _, span := range spans {
		row.WriteString(strings.Repeat(" ", span.first-end))
		marker := "▼"
		if count := span.end - span.first; count > 1 {
			marker = "┌" + strings.Repeat("─", count-2) + "┐"
		}
		row.WriteString(m.paint(marker, m.colors.Focus))
		end = span.end
	}
	return row.String()
}

func (m model) renderTimelineBar(plan timelinePlan) string {
	barWidth := plan.scale.width
	divisions := plan.divisions
	type paintedCell struct{ symbol, color string }
	cells := make([]paintedCell, barWidth)
	for index, state := range plan.cells {
		switch state {
		case timelineFree:
			cells[index] = paintedCell{"free", m.colors.Border}
		case timelineBooked:
			cells[index] = paintedCell{"█", m.colors.Information}
		case timelineOvertime:
			cells[index] = paintedCell{"▒", m.colors.Warning}
		case timelineLunch:
			cells[index] = paintedCell{"╱", m.colors.Secondary}
		case timelineProposed:
			cells[index] = paintedCell{"░", m.colors.Proposed}
		case timelineConflict:
			cells[index] = paintedCell{"!", m.colors.Destructive}
		case timelineOutsideDate:
			cells[index] = paintedCell{"·", m.colors.Muted}
		}
	}
	upper, band, lower := make([]string, barWidth), make([]string, barWidth), make([]string, barWidth)
	lunchStart, lunchEnd := -1, -1
	lunchSharesBorder := false
	for index, cell := range cells {
		symbol := cell.symbol
		if symbol == "·" {
			upper[index], band[index], lower[index] = " ", m.paint(symbol, cell.color), " "
			continue
		}
		switch cell.symbol {
		case "free":
			symbol = " "
			starts := index == 0 || cells[index-1].symbol != "free"
			ends := index == barWidth-1 || cells[index+1].symbol != "free"
			switch {
			case starts && ends:
				symbol = "□"
			case ends:
				symbol = "▕"
			case starts || divisions[index] > 0:
				symbol = "▏"
			}
		case "╱":
			if index >= lunchEnd {
				lunchStart, lunchEnd = index, index+1
				for lunchEnd < barWidth && cells[lunchEnd].symbol == "╱" {
					lunchEnd++
				}
				// Free cells can share their left edge even at one column.
				// Other patterns need a second column to retain their state.
				lunchSharesBorder = lunchEnd < barWidth && (cells[lunchEnd].symbol == "free" ||
					lunchEnd+1 < barWidth && cells[lunchEnd].symbol == cells[lunchEnd+1].symbol)
			}
			if index == lunchStart && (lunchEnd-lunchStart >= 3 || lunchEnd-lunchStart == 2 && lunchSharesBorder) {
				symbol = "▏"
			} else if index == lunchEnd-1 && !lunchSharesBorder && lunchEnd-lunchStart >= 2 {
				symbol = "▕"
			}
		}
		solid := cell.symbol == "█" || cell.symbol == "▒"
		if !m.deps.noColor && m.colorReady && solid {
			symbol = "█"
		}
		color := cell.color
		upper[index] = m.paint("▁", color)
		band[index] = m.renderTimelineCell(symbol, color)
		if cellWidth := divisions[index]; cellWidth > 0 && cell.symbol != "free" && symbol != "▏" && symbol != "▕" {
			if !m.deps.noColor && m.colorReady && symbol == "█" {
				// Inverse fill gives the thin rule the terminal's background
				// color, keeping it distinct in both themes without a cell gap.
				band[index] = lipgloss.NewStyle().Foreground(lipgloss.Color(color)).Reverse(true).Render("▏")
			} else if cellWidth >= 2 && index+1 < barWidth && cells[index+1].symbol == cell.symbol {
				// Leave room for the state's pattern, especially for short
				// proposals, conflicts, and lunch.
				// Keep the full-height hatch when a closing side would
				// otherwise consume the last two-column lunch cell.
				if cell.symbol != "╱" || index+1 != lunchEnd-1 || lunchSharesBorder {
					band[index] = m.renderTimelineCell("▏", color)
				}
			}
		}
		if index == lunchEnd && lunchSharesBorder {
			if !m.deps.noColor && m.colorReady && symbol == "█" {
				band[index] = lipgloss.NewStyle().Foreground(lipgloss.Color(m.colors.Secondary)).Background(lipgloss.Color(color)).Render("▏")
			} else {
				band[index] = m.paint("▏", m.colors.Secondary)
			}
		}
		lower[index] = m.paint("▔", color)
	}
	return strings.Join([]string{strings.Join(upper, ""), strings.Join(band, ""), strings.Join(lower, "")}, "\n")
}

func (m model) renderTimelineCell(symbol, color string) string {
	if m.deps.noColor || !m.colorReady {
		return symbol
	}
	style := lipgloss.NewStyle().Foreground(lipgloss.Color(color))
	if symbol == "█" {
		// An opaque cell fill matches inverse divider cells even when a
		// terminal font leaves padding around its full-block glyph.
		style = style.Background(lipgloss.Color(color))
	}
	return style.Render(symbol)
}

type timelineLegendItem struct {
	symbol string
	color  string
	label  string
}

func (m model) renderLegendForTimeline(visibility timelineVisibility) string {
	items := []timelineLegendItem{
		{symbol: "█", color: m.colors.Information, label: "booked"},
	}
	if visibility.selected {
		items = append(items, timelineLegendItem{symbol: "┌─┐/▼", color: m.colors.Focus, label: "selected"})
	}
	if visibility.proposed {
		items = append(items, timelineLegendItem{symbol: "░", color: m.colors.Proposed, label: "proposed"})
		if visibility.conflict {
			items = append(items, timelineLegendItem{symbol: "!", color: m.colors.Destructive, label: "conflict"})
		}
	}
	if visibility.overtime {
		symbol := "▒"
		if !m.deps.noColor && m.colorReady {
			symbol = "█"
		}
		items = append(items, timelineLegendItem{symbol: symbol, color: m.colors.Warning, label: "overtime"})
	}
	items = m.appendBaseTimelineLegend(items, visibility)
	if visibility.overtime {
		m.compactTimelineLegend(items, calculateLayout(m.width, m.height, false).workspace.width-2)
	}
	return m.renderLegendItems(items)
}

func (m model) appendBaseTimelineLegend(items []timelineLegendItem, visibility timelineVisibility) []timelineLegendItem {
	if visibility.lunch {
		items = append(items, timelineLegendItem{symbol: "╱", color: m.colors.Secondary, label: "lunch"})
	}
	if visibility.free {
		items = append(items, timelineLegendItem{symbol: "□", color: m.colors.Muted, label: "free"})
	}
	if visibility.outsideDate {
		items = append(items, timelineLegendItem{symbol: "·", color: m.colors.Muted, label: "other date"})
	}
	return items
}

func (m model) compactTimelineLegend(items []timelineLegendItem, width int) {
	if timelineLegendWidth(items) <= width {
		return
	}
	for index := range items {
		switch items[index].label {
		case "selected":
			items[index].label = "sel"
		case "overtime":
			items[index].label = "OT"
		}
	}
}

func timelineLegendWidth(items []timelineLegendItem) int {
	width := 0
	for index, item := range items {
		if index > 0 {
			width += 2
		}
		width += utf8.RuneCountInString(item.symbol) + 1 + utf8.RuneCountInString(item.label)
	}
	return width
}

func (m model) renderLegendItems(items []timelineLegendItem) string {
	parts := make([]string, 0, len(items))
	for _, item := range items {
		parts = append(parts, m.paint(item.symbol, item.color)+" "+m.muted(item.label))
	}
	return strings.Join(parts, "  ")
}

func timelineEndLabel(selectedDate, value time.Time) string {
	if value.Hour() == 0 && value.Minute() == 0 && !sameDay(selectedDate, value) {
		return "24:00"
	}
	return value.Format("15:04")
}

func worklogAt(records []worklogs.LocalWorklog, value time.Time) *worklogs.LocalWorklog {
	for index := range records {
		record := &records[index]
		start := record.StartedAtUTC.In(value.Location())
		end := start.Add(time.Duration(record.DurationSeconds) * time.Second)
		if !value.Before(start) && value.Before(end) {
			return record
		}
	}
	return nil
}

// Compact timelines retain the exact time scale and state patterns while
// yielding the frame, lunch caption and unused selection row to the task.
func (m model) renderCompactTimeline(plan timelinePlan) string {
	lines := []string{m.muted(plan.ruler)}
	if len(plan.selected) > 0 {
		lines = append(lines, m.renderTimelineSelection(plan.selected))
	}
	lines = append(lines, m.renderTimelineBar(plan))
	return strings.Join(lines, "\n")
}
