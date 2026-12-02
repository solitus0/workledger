package worklogs

import (
	"errors"
	"fmt"
	"time"

	"github.com/solitus0/workledger/internal/config"
	sqlitestore "github.com/solitus0/workledger/internal/store/sqlite"
)

const weekOffsetRequiresWeekdayMessage = "--week-offset requires exactly one weekday filter: --mon, --tue, --wed, --thu, --fri, --sat, or --sun"

func WeekOffsetRequiresWeekdayMessage() string {
	return weekOffsetRequiresWeekdayMessage
}

type DateWindowSelection struct {
	Today         bool
	Yesterday     bool
	Tomorrow      bool
	Monday        bool
	Tuesday       bool
	Wednesday     bool
	Thursday      bool
	Friday        bool
	Saturday      bool
	Sunday        bool
	CurrentWeek   bool
	LastWeek      bool
	CurrentMonth  bool
	LastMonth     bool
	From          string
	To            string
	WeekOffset    int
	WeekOffsetSet bool
}

func HasDateWindowSelection(selection DateWindowSelection) bool {
	return selection.Today ||
		selection.Yesterday ||
		selection.Tomorrow ||
		selection.Monday ||
		selection.Tuesday ||
		selection.Wednesday ||
		selection.Thursday ||
		selection.Friday ||
		selection.Saturday ||
		selection.Sunday ||
		selection.CurrentWeek ||
		selection.LastWeek ||
		selection.CurrentMonth ||
		selection.LastMonth ||
		selection.From != "" ||
		selection.To != ""
}

// DateWindow holds the exact time spans selected by a local date filter. The
// zero value matches all instants.
type DateWindow struct {
	spans              []DateSpan
	openStart, openEnd bool
}

// DateQuerySpan is a half-open UTC query range. Nil endpoints are unbounded.
type DateQuerySpan = sqlitestore.TimestampSpan

// QuerySpans returns the exact UTC ranges for the date window.
func (window DateWindow) QuerySpans() []DateQuerySpan {
	spans := make([]DateQuerySpan, len(window.spans))
	for i, span := range window.spans {
		if i != 0 || !window.openStart {
			start := span.Start.UTC()
			spans[i].FromInclusive = &start
		}
		if i != len(window.spans)-1 || !window.openEnd {
			end := span.End.UTC()
			spans[i].ToExclusive = &end
		}
	}
	return spans
}

// Contains reports whether an instant belongs to the selected local dates.
func (window DateWindow) Contains(instant time.Time) bool {
	if len(window.spans) == 0 {
		return true
	}
	for i, span := range window.spans {
		if (i == 0 && window.openStart || !instant.Before(span.Start)) &&
			(i == len(window.spans)-1 && window.openEnd || instant.Before(span.End)) {
			return true
		}
	}
	return false
}

// InclusiveBounds returns the outer bounds at second precision for reporting.
// Either limit is nil when open. Use Contains for exact membership.
func (window DateWindow) InclusiveBounds() (from, to *time.Time) {
	if len(window.spans) == 0 {
		return nil, nil
	}
	if !window.openStart {
		start := window.spans[0].Start
		from = &start
	}
	if !window.openEnd {
		end := window.spans[len(window.spans)-1].End.Add(-time.Second)
		to = &end
	}
	return from, to
}

// ResolveLocalDateWindowAt resolves date selectors without filling gaps
// between spans or turning an open boundary into a finite interval.
func ResolveLocalDateWindowAt(cfg config.EffectiveConfig, selection DateWindowSelection, now func() time.Time) (DateWindow, error) {
	first, last, err := selectedCivilRange(cfg.Location, selection, now)
	if err != nil {
		return DateWindow{}, err
	}
	if first != nil && last != nil {
		return LocalDateWindow(*first, *last, cfg.Location)
	}
	return localDateWindow(first, last, cfg.Location), nil
}

// LocalDateWindow resolves an inclusive range of calendar dates.
func LocalDateWindow(first, last time.Time, location *time.Location) (DateWindow, error) {
	window := DateWindow{spans: LocalDateSpans(first, last, location)}
	if len(window.spans) == 0 {
		return DateWindow{}, noLocalDates(first, last, location)
	}
	return window, nil
}

// ResolveDateWindowSelectionAt resolves a selector for consumers that need a
// continuous interval. Either boundary may be open.
func ResolveDateWindowSelectionAt(cfg config.EffectiveConfig, selection DateWindowSelection, now func() time.Time) (*time.Time, *time.Time, error) {
	first, last, err := selectedCivilRange(cfg.Location, selection, now)
	if err != nil {
		return nil, nil, err
	}
	if first != nil && last != nil {
		span, err := ContinuousLocalDateSpan(*first, *last, cfg.Location)
		if err != nil {
			return nil, nil, err
		}
		end := span.End.Add(-time.Second)
		return &span.Start, &end, nil
	}
	window := localDateWindow(first, last, cfg.Location)
	if len(window.spans) > 1 {
		return nil, nil, errors.New("a clock rollback splits the date window. Supply both range dates")
	}
	from, to := window.InclusiveBounds()
	return from, to, nil
}

// SplitLocalDateWindowError identifies a selection that cannot be represented
// as a continuous interval and supplies calendar dates for an expanded range.
type SplitLocalDateWindowError struct {
	First, Last time.Time
}

func (err SplitLocalDateWindowError) Error() string {
	return fmt.Sprintf("a clock rollback splits the date window. Include %s through %s", err.First.Format(time.DateOnly), err.Last.Format(time.DateOnly))
}

// ContinuousLocalDateSpan returns the exact span for an inclusive date range.
func ContinuousLocalDateSpan(first, last time.Time, location *time.Location) (DateSpan, error) {
	spans := LocalDateSpans(first, last, location)
	switch len(spans) {
	case 0:
		return DateSpan{}, noLocalDates(first, last, location)
	case 1:
		return spans[0], nil
	default:
		first, last = CivilDate(first), CivilDate(last)
		for i := 1; i < len(spans); i++ {
			for _, boundary := range []time.Time{spans[i-1].End, spans[i].Start.Add(-time.Nanosecond)} {
				date := CivilDate(boundary.In(location))
				first = minTime(first, date)
				last = maxTime(last, date)
			}
		}
		return DateSpan{}, SplitLocalDateWindowError{First: first, Last: last}
	}
}

func selectedCivilRange(location *time.Location, selection DateWindowSelection, now func() time.Time) (*time.Time, *time.Time, error) {
	if err := validateDateWindowSelection(selection); err != nil {
		return nil, nil, err
	}
	if selection.From != "" || selection.To != "" {
		return explicitCivilRange(selection, location, now)
	}
	if !HasDateWindowSelection(selection) {
		return nil, nil, nil
	}

	today := CivilDate(now().In(location))
	var first, last time.Time
	switch {
	case selection.Today:
		first, last = today, today
	case selection.Yesterday:
		first = today.AddDate(0, 0, -1)
		last = first
	case selection.Tomorrow:
		first = today.AddDate(0, 0, 1)
		last = first
	case selection.Monday, selection.Tuesday, selection.Wednesday, selection.Thursday, selection.Friday, selection.Saturday, selection.Sunday:
		weekdays := [...]bool{selection.Monday, selection.Tuesday, selection.Wednesday, selection.Thursday, selection.Friday, selection.Saturday, selection.Sunday}
		monday := CivilWeekStart(today)
		for index, selected := range weekdays {
			if selected {
				first = monday.AddDate(0, 0, index+selection.WeekOffset*7)
				last = first
				break
			}
		}
	case selection.CurrentWeek, selection.LastWeek:
		first = CivilWeekStart(today)
		if selection.LastWeek {
			first = first.AddDate(0, 0, -7)
		}
		last = first.AddDate(0, 0, 6)
	case selection.CurrentMonth, selection.LastMonth:
		first = time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC)
		if selection.LastMonth {
			first = first.AddDate(0, -1, 0)
		}
		last = first.AddDate(0, 1, -1)
	}
	return &first, &last, nil
}

func explicitCivilRange(selection DateWindowSelection, location *time.Location, now func() time.Time) (*time.Time, *time.Time, error) {
	var first, last time.Time
	var err error
	if selection.From != "" {
		first, err = parseCivilDateSelectorAt(selection.From, location, now)
		if err != nil {
			return nil, nil, err
		}
	}
	if selection.To != "" {
		last, err = parseCivilDateSelectorAt(selection.To, location, now)
		if err != nil {
			return nil, nil, err
		}
	}
	switch {
	case selection.From == "":
		return nil, &last, nil
	case selection.To == "":
		return &first, nil, nil
	case first.After(last):
		first, last = last, first
	}
	return &first, &last, nil
}

func noLocalDates(first, last time.Time, location *time.Location) error {
	return fmt.Errorf("no local dates exist from %s to %s in %s", first.Format(time.DateOnly), last.Format(time.DateOnly), location)
}

func validateDateWindowSelection(selection DateWindowSelection) error {
	if selection.WeekOffsetSet {
		if hasNonWeekdayDateWindowSelection(selection) {
			return errors.New("--week-offset only modifies weekday filters and cannot be combined with --today, --yesterday, --tomorrow, --current-week, --last-week, --current-month, --last-month, --from, or --to")
		}
		if countWeekdaySelections(selection) != 1 {
			return errors.New(weekOffsetRequiresWeekdayMessage)
		}
	}

	shortcuts := 0
	for _, selected := range []bool{
		selection.Today,
		selection.Yesterday,
		selection.Tomorrow,
		selection.Monday,
		selection.Tuesday,
		selection.Wednesday,
		selection.Thursday,
		selection.Friday,
		selection.Saturday,
		selection.Sunday,
		selection.CurrentWeek,
		selection.LastWeek,
		selection.CurrentMonth,
		selection.LastMonth,
	} {
		if selected {
			shortcuts++
		}
	}
	if shortcuts > 1 {
		return errors.New("today, yesterday, tomorrow, mon, tue, wed, thu, fri, sat, sun, current-week, last-week, current-month, and last-month are mutually exclusive")
	}
	if shortcuts > 0 && (selection.From != "" || selection.To != "") {
		return errors.New("today, yesterday, tomorrow, mon, tue, wed, thu, fri, sat, sun, current-week, last-week, current-month, and last-month cannot be combined with from or to")
	}
	return nil
}

func countWeekdaySelections(selection DateWindowSelection) int {
	count := 0
	for _, selected := range []bool{
		selection.Monday,
		selection.Tuesday,
		selection.Wednesday,
		selection.Thursday,
		selection.Friday,
		selection.Saturday,
		selection.Sunday,
	} {
		if selected {
			count++
		}
	}
	return count
}

func hasNonWeekdayDateWindowSelection(selection DateWindowSelection) bool {
	return selection.Today ||
		selection.Yesterday ||
		selection.Tomorrow ||
		selection.CurrentWeek ||
		selection.LastWeek ||
		selection.CurrentMonth ||
		selection.LastMonth ||
		selection.From != "" ||
		selection.To != ""
}
