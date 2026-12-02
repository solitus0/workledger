package tui

import (
	"math"
	"strings"
	"time"

	"github.com/solitus0/workledger/internal/worklogs"
)

type timelineState uint8

const (
	timelineFree timelineState = iota
	timelineBooked
	timelineOvertime
	timelineLunch
	timelineProposed
	timelineConflict
	timelineOutsideDate
)

type timelineSpan struct{ first, end int }
type timelinePlan struct {
	scale       timelineScale
	cells       []timelineState
	divisions   map[int]int
	selected    []timelineSpan
	framed      bool
	visibility  timelineVisibility
	ruler       string
	lunchLabel  string
	lunchColumn int
}

type timelineInput struct {
	date               time.Time
	hours              worklogs.WorkdayHours
	lunchLabel         string
	quotaSeconds       int
	bookings, proposed []worklogs.LocalWorklog
	selected           *worklogs.LocalWorklog
	conflict           bool
}

type timelineLayout struct {
	width          int
	framed         bool
	hourlyOvertime bool
}

// buildTimelinePlan computes one scale for the bar, selection, and legend.
func buildTimelinePlan(input timelineInput, layout timelineLayout) (timelinePlan, bool) {
	visibility := timelineVisibility{proposed: len(input.proposed) > 0, conflict: input.conflict}
	workdayStart, workdayEnd := input.hours.Start, input.hours.End
	if !workdayStart.Before(workdayEnd) {
		return timelinePlan{visibility: visibility}, false
	}
	records := appendTimelineRecords(input.bookings, input.proposed)
	analysis := worklogs.AnalyzeDayIntervals(input.date, records)
	overtimeStart, hasOvertime := analysis.QuotaCrossing(time.Duration(input.quotaSeconds) * time.Second)
	visibility.overtime = hasOvertime
	timelineStart, timelineEnd := analysis.ExpandBounds(workdayStart, workdayEnd)
	framed := layout.framed
	availableWidth := max(3, layout.width)
	if framed {
		availableWidth = max(3, layout.width-4)
	}
	scale := newTimelineScale(timelineStart, timelineEnd, availableWidth)
	barWidth := scale.width
	cells := make([]timelineState, barWidth)
	for index := range cells {
		local := scale.midpoint(index)
		if !analysis.ContainsInstant(local) {
			cells[index] = timelineOutsideDate
			visibility.outsideDate = true
			continue
		}
		state := timelineFree
		persisted := worklogAt(input.bookings, local)
		if persisted != nil {
			if hasOvertime && !local.Before(overtimeStart) {
				state = timelineOvertime
			} else {
				state = timelineBooked
			}
		} else if !local.Before(input.hours.LunchStart) && local.Before(input.hours.LunchEnd) {
			state = timelineLunch
		}
		if preview := worklogAt(input.proposed, local); preview != nil {
			if persisted != nil && input.conflict {
				state = timelineConflict
			} else if hasOvertime && !local.Before(overtimeStart) {
				state = timelineOvertime
			} else {
				state = timelineProposed
			}
		}
		cells[index] = state
	}
	interval := timelineQuarter
	if layout.hourlyOvertime && hasOvertime {
		interval = time.Hour
	}
	divisions := timelineCellColumns(scale, interval)
	for _, state := range cells {
		visibility.free = visibility.free || state == timelineFree
		visibility.lunch = visibility.lunch || state == timelineLunch
	}
	selected := timelineSelection(input.selected, analysis, scale)
	visibility.selected = len(selected) > 0
	plan := timelinePlan{scale: scale, cells: cells, divisions: divisions, selected: selected, framed: framed, visibility: visibility, ruler: timelineRuler(input.date, scale)}
	if visibility.lunch && layout.width >= 60 {
		start, end := input.hours.LunchStart, input.hours.LunchEnd
		plan.lunchLabel = input.lunchLabel
		position := scale.column(start.Add(end.Sub(start) / 2))
		labelWidth := len([]rune(plan.lunchLabel))
		plan.lunchColumn = min(max(0, position-labelWidth/2), max(0, barWidth-labelWidth))
	}
	return plan, true
}

func timelineSelection(record *worklogs.LocalWorklog, day worklogs.DayIntervals, scale timelineScale) []timelineSpan {
	start, end, ok := selectedTimelineInterval(record, scale.start, scale.end)
	if !ok {
		return nil
	}
	var selected []timelineSpan
	for _, portion := range day.Clip(start, end) {
		first, end := max(0, scale.column(portion.Start)), min(scale.width, scale.column(portion.End))
		if first >= end {
			// A caret marks the clipped interval even when the bar samples
			// a neighboring date in the same column.
			midpoint := portion.Start.Add(portion.End.Sub(portion.Start) / 2)
			relative := float64(midpoint.Sub(scale.start)) / float64(scale.end.Sub(scale.start))
			first = min(scale.width-1, max(0, int(relative*float64(scale.width))))
			end = first + 1
		}
		if previous := len(selected) - 1; previous >= 0 && selected[previous].end > first {
			selected[previous].end = max(selected[previous].end, end)
		} else {
			selected = append(selected, timelineSpan{first: first, end: end})
		}
	}
	return selected
}

const timelineQuarter = 15 * time.Minute

type timelineScale struct {
	start, end time.Time
	width      int
}

func newTimelineScale(start, end time.Time, availableWidth int) timelineScale {
	return timelineScale{start: start, end: end, width: availableWidth}
}

func (s timelineScale) column(value time.Time) int {
	// A boundary at a sampled midpoint belongs to the interval starting
	// there. Equal durations differ by at most one rounded terminal column.
	return int(math.Ceil(float64(s.width)*float64(value.Sub(s.start))/float64(s.end.Sub(s.start)) - 0.5))
}

func (s timelineScale) midpoint(column int) time.Time {
	return s.start.Add(time.Duration(float64(s.end.Sub(s.start)) * (float64(column) + 0.5) / float64(s.width)))
}

func timelineHourAfter(value time.Time) time.Time {
	return time.Date(value.Year(), value.Month(), value.Day(), value.Hour(), 0, 0, 0, value.Location()).Add(time.Hour)
}

// Divisions use local clock boundaries, including when the axis begins inside
// a cell. Their widths remain proportional to actual time.
func timelineCellColumns(scale timelineScale, interval time.Duration) map[int]int {
	columns := map[int]int{}
	start, end := scale.start, scale.end
	minutes := int(interval / time.Minute)
	clockMinutes := start.Hour()*60 + start.Minute()
	tick := time.Date(start.Year(), start.Month(), start.Day(), 0, clockMinutes/minutes*minutes, 0, 0, start.Location()).Add(interval)
	for ; tick.Before(end); tick = tick.Add(interval) {
		column := scale.column(tick)
		nextColumn := scale.width
		if next := tick.Add(interval); next.Before(end) {
			nextColumn = min(scale.width, scale.column(next))
		}
		if column > 0 && column < scale.width {
			columns[column] = nextColumn - column
		}
	}
	return columns
}

func timelineRuler(selectedDate time.Time, scale timelineScale) string {
	start, end, width := scale.start, scale.end, scale.width
	ruler := []rune(strings.Repeat(" ", width))
	first, last := timelineEndLabel(selectedDate, start), timelineEndLabel(selectedDate, end)
	copy(ruler, []rune(first))
	lastColumn := max(0, width-len(last))
	copy(ruler[lastColumn:], []rune(last))
	previousEnd := len(first)
	for tick := timelineHourAfter(start); tick.Before(end); tick = tick.Add(time.Hour) {
		label := tick.Format("15:04")
		column := max(0, scale.column(tick)-len(label)/2)
		// Keep one cell between labels at either end of the ruler; shifting
		// an edge label by one cell is preferable to losing a whole hour.
		if previousEnd == len(first) && column == previousEnd {
			column++
		}
		if column == lastColumn-len(label) {
			column--
		}
		if column <= previousEnd || column+len(label) >= lastColumn {
			continue
		}
		copy(ruler[column:], []rune(label))
		previousEnd = column + len(label)
	}
	return string(ruler)
}

func appendTimelineRecords(persisted, preview []worklogs.LocalWorklog) []worklogs.LocalWorklog {
	records := make([]worklogs.LocalWorklog, 0, len(persisted)+len(preview))
	records = append(records, persisted...)
	return append(records, preview...)
}

func selectedTimelineInterval(record *worklogs.LocalWorklog, timelineStart, timelineEnd time.Time) (time.Time, time.Time, bool) {
	if record == nil {
		return time.Time{}, time.Time{}, false
	}
	start := record.StartedAtUTC
	end := start.Add(time.Duration(record.DurationSeconds) * time.Second)
	if start.Before(timelineStart) {
		start = timelineStart
	}
	if end.After(timelineEnd) {
		end = timelineEnd
	}
	return start, end, start.Before(end)
}
