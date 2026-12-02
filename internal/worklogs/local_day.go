package worklogs

import "time"

// CivilDate returns the calendar fields as a UTC date for date arithmetic.
func CivilDate(date time.Time) time.Time {
	return time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC)
}

// CivilWeekStart returns the Monday of the supplied calendar date as a UTC date.
func CivilWeekStart(date time.Time) time.Time {
	return CivilDate(date).AddDate(0, 0, -weekdayOffsetFromMonday(date.Weekday()))
}

// LocalDayStart returns the first instant with the supplied calendar date in
// location. The date's calendar fields are used even if midnight was skipped.
func LocalDayStart(date time.Time, location *time.Location) (time.Time, bool) {
	spans := LocalDateSpans(date, date, location)
	if len(spans) == 0 {
		return time.Time{}, false
	}
	return spans[0].Start, true
}

// DateSpan is a half-open interval of instants in a local date selection.
type DateSpan struct {
	Start, End time.Time
}

// LocalDateSpans resolves inclusive calendar dates to chronologically ordered
// spans. A rollback across midnight can split a date into multiple spans.
func LocalDateSpans(first, last time.Time, location *time.Location) []DateSpan {
	first, last = CivilDate(first), CivilDate(last)
	return localDateWindow(&first, &last, location).spans
}

func localDateWindow(first, last *time.Time, location *time.Location) DateWindow {
	if first == nil && last == nil {
		return DateWindow{}
	}
	var lower, upper time.Time
	if last != nil {
		upper = last.AddDate(0, 0, 1)
		lower = upper
	}
	if first != nil {
		lower = *first
		if last == nil {
			upper = lower
		} else if !lower.Before(upper) {
			return DateWindow{}
		}
	}
	// Each IANA offset places local midnight within 24 hours of its UTC label.
	// Outside that margin an open-ended selector includes every instant on its open side.
	limit := upper.Add(24 * time.Hour)
	var spans []DateSpan
	for instant := lower.Add(-24 * time.Hour).In(location); instant.Before(limit); {
		_, offset := instant.Zone()
		transition := zoneEndBefore(instant, limit)
		shift := -time.Duration(offset) * time.Second
		start, end := instant, transition.In(location)
		if first != nil {
			start = maxTime(lower.Add(shift).In(location), start)
		}
		if last != nil {
			end = minTime(upper.Add(shift).In(location), end)
		}
		if start.Before(end) {
			if previous := len(spans) - 1; previous >= 0 && spans[previous].End.Equal(start) {
				spans[previous].End = end
			} else {
				spans = append(spans, DateSpan{Start: start, End: end})
			}
		}
		instant = transition
	}
	return DateWindow{spans: spans, openStart: first == nil, openEnd: last == nil}
}

func zoneEndBefore(instant, limit time.Time) time.Time {
	_, end := instant.ZoneBounds()
	if end.IsZero() {
		return limit
	}
	if !end.After(instant) {
		// Extrapolated POSIX rules can report the 365th day as the end of
		// a leap year. The final year's offset remains in use until January 1.
		end = time.Date(instant.UTC().Year()+1, time.January, 1, 0, 0, 0, 0, time.UTC).In(instant.Location())
	}
	return minTime(end, limit)
}

func matchingLocalCandidates(year int, month time.Month, day, hour, minute int, location *time.Location) []time.Time {
	if hour < 0 || hour >= 24 || minute < 0 || minute >= 60 {
		return nil
	}
	wall := time.Date(year, month, day, hour, minute, 0, 0, time.UTC)
	limit := wall.Add(24 * time.Hour)
	var candidates []time.Time
	for instant := wall.Add(-24 * time.Hour).In(location); instant.Before(limit); {
		_, offset := instant.Zone()
		end := zoneEndBefore(instant, limit)
		candidate := wall.Add(-time.Duration(offset) * time.Second)
		if !candidate.Before(instant) && candidate.Before(end) {
			candidates = append(candidates, candidate)
		}
		instant = end
	}
	return candidates
}
