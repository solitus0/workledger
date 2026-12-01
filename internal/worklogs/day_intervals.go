package worklogs

import (
	"slices"
	"time"
)

// DayIntervals describes the portions of worklogs inside a local calendar day.
type DayIntervals struct {
	intervals   []localInterval
	overlapping []int
	booked      int
}

func AnalyzeDayIntervals(day time.Time, records []LocalWorklog) DayIntervals {
	dayStart := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, day.Location())
	dayEnd := dayStart.AddDate(0, 0, 1)
	var result DayIntervals
	for index, record := range records {
		start := maxTime(record.StartedAtUTC.In(day.Location()), dayStart)
		end := minTime(worklogEnd(record).In(day.Location()), dayEnd)
		if start.Before(end) {
			result.intervals = append(result.intervals, localInterval{Start: start, End: end, ID: record.ID})
			result.overlapping = append(result.overlapping, index)
			result.booked += int(end.Sub(start) / time.Second)
		}
	}
	return result
}

// BookedSeconds sums elapsed time, counting each overlapping worklog.
func (day DayIntervals) BookedSeconds() int {
	return day.booked
}

// ExpandBounds extends a display window to include the clipped worklogs.
func (day DayIntervals) ExpandBounds(start, end time.Time) (time.Time, time.Time) {
	for _, interval := range day.intervals {
		start = minTime(start, interval.Start)
		end = maxTime(end, interval.End)
	}
	return start, end
}

// QuotaCrossing is the instant after which logged effort exceeds quota.
// Overlaps count each worklog and gaps contribute no effort.
func (day DayIntervals) QuotaCrossing(quota time.Duration) (time.Time, bool) {
	type event struct {
		at    time.Time
		delta int
	}
	events := make([]event, 0, 2*len(day.intervals))
	for _, interval := range day.intervals {
		events = append(events, event{interval.Start, 1}, event{interval.End, -1})
	}
	slices.SortFunc(events, func(a, b event) int { return a.at.Compare(b.at) })
	var previous time.Time
	var logged time.Duration
	active := 0
	for _, event := range events {
		if active > 0 {
			duration := event.at.Sub(previous) * time.Duration(active)
			if logged+duration > quota {
				return previous.Add((quota - logged) / time.Duration(active)), true
			}
			logged += duration
		}
		active += event.delta
		previous = event.at
	}
	return time.Time{}, false
}
