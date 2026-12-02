package worklogs

import (
	"slices"
	"time"
)

// DayIntervals describes the portions of worklogs inside a local calendar day.
type DayIntervals struct {
	spans       []DateSpan
	intervals   []localInterval
	overlapping []int
	booked      int
}

func AnalyzeDayIntervals(day time.Time, records []LocalWorklog) DayIntervals {
	result := DayIntervals{spans: LocalDateSpans(day, day, day.Location())}
	for index, record := range records {
		started := record.StartedAtUTC.In(day.Location())
		ended := worklogEnd(record).In(day.Location())
		firstInterval := len(result.intervals)
		for _, span := range result.spans {
			portion, ok := span.intersect(started, ended)
			if !ok {
				continue
			}
			result.intervals = append(result.intervals, localInterval{Start: portion.Start, End: portion.End, ID: record.ID})
			result.booked += int(portion.End.Sub(portion.Start) / time.Second)
		}
		if len(result.intervals) > firstInterval {
			result.overlapping = append(result.overlapping, index)
		}
	}
	return result
}

func (day DayIntervals) overlappingWorklogs(records []LocalWorklog) []LocalWorklog {
	items := make([]LocalWorklog, 0, len(day.overlapping))
	for _, index := range day.overlapping {
		items = append(items, records[index])
	}
	return items
}

// ContainsInstant reports whether the instant belongs to the analyzed date.
func (day DayIntervals) ContainsInstant(instant time.Time) bool {
	return slices.ContainsFunc(day.spans, func(span DateSpan) bool {
		return !instant.Before(span.Start) && instant.Before(span.End)
	})
}

// Clip returns the portions of a half-open interval that belong to the date.
func (day DayIntervals) Clip(start, end time.Time) []DateSpan {
	var portions []DateSpan
	for _, span := range day.spans {
		if portion, ok := span.intersect(start, end); ok {
			portions = append(portions, portion)
		}
	}
	return portions
}

func (span DateSpan) intersect(start, end time.Time) (DateSpan, bool) {
	portion := DateSpan{Start: maxTime(start, span.Start), End: minTime(end, span.End)}
	return portion, portion.Start.Before(portion.End)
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
