package tui

import (
	"fmt"
	"testing"
	"time"

	"github.com/solitus0/workledger/internal/config"
	"github.com/solitus0/workledger/internal/worklogs"
)

func TestTimelineCellsFillWidthWithBalancedRounding(t *testing.T) {
	for _, width := range []int{26, 30, 75, 95, 140, 570} {
		for _, offset := range []time.Duration{0, 8 * time.Minute, 52 * time.Minute} {
			t.Run(fmt.Sprintf("%d/%s", width, offset), func(t *testing.T) {
				start := time.Date(2026, 10, 9, 7, 0, 0, 0, time.FixedZone("local", 310*60)).Add(offset)
				end := start.Add(10*time.Hour + 17*time.Minute)
				scale := newTimelineScale(start, end, width)
				if scale.width != width || !scale.start.Equal(start) || !scale.end.Equal(end) {
					t.Fatalf("grid exceeded viewport or changed bounds: %+v", scale)
				}
				rules := timelineCellColumns(scale, timelineQuarter)
				complete := 0
				minWidth, maxWidth := width, 0
				for column, cellWidth := range rules {
					if column+cellWidth < scale.width {
						complete++
						minWidth = min(minWidth, cellWidth)
						maxWidth = max(maxWidth, cellWidth)
					}
				}
				if maxWidth-minWidth > 1 {
					t.Fatalf("complete cells differ by more than one column: %d–%d", minWidth, maxWidth)
				}
				if complete == 0 {
					t.Fatal("no complete cells tested")
				}
				if !scale.midpoint(scale.width - 1).Before(end) {
					t.Fatal("last column samples outside actual bounds")
				}
			})
		}
	}
}

func TestTimelineClipsBookingAndSelectionAcrossMidnightRollback(t *testing.T) {
	location, err := time.LoadLocation("America/Goose_Bay")
	if err != nil {
		t.Fatal(err)
	}
	date := time.Date(1988, time.October, 29, 0, 0, 0, 0, location)
	schedule := testResolvedSchedule(config.EffectiveConfig{Location: location}, date, worklogs.ContextSettings{DayStart: "21:00", DayEnd: "21:30"})
	if schedule.ScheduleIssue != nil {
		t.Fatal("invalid fixture hours")
	}
	record := worklogs.LocalWorklog{
		ID: "rollback", StartedAtUTC: time.Date(1988, time.October, 30, 1, 59, 0, 0, time.UTC), DurationSeconds: 900,
	}
	plan, ok := buildTimelinePlan(timelineInput{
		date: date, hours: schedule.Hours, quotaSeconds: 8 * 3600, bookings: []worklogs.LocalWorklog{record}, selected: &record,
	}, timelineLayout{width: 600})
	if !ok || len(plan.selected) != 2 || !plan.visibility.outsideDate {
		t.Fatalf("expected selection on both sides of the gap, got %+v", plan.selected)
	}
	for i, cell := range plan.cells {
		instant := plan.scale.midpoint(i)
		if !sameDay(instant, date) {
			if cell != timelineOutsideDate || (i >= plan.selected[0].first && i < plan.selected[0].end) ||
				(i >= plan.selected[1].first && i < plan.selected[1].end) {
				t.Fatalf("timeline painted or selected time from the other date at %s", instant)
			}
		} else if !instant.Before(record.StartedAtUTC) && cell != timelineBooked {
			t.Fatalf("timeline omitted booked time on the selected date at %s", instant)
		}
	}
}

func TestTimelineKeepsCaretForMinuteOnSplitDateAtOrdinaryWidth(t *testing.T) {
	location, err := time.LoadLocation("America/Goose_Bay")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(1988, time.October, 30, 2, 0, 0, 0, time.UTC)
	date := start.In(location)
	schedule := testResolvedSchedule(config.EffectiveConfig{Location: location}, date, worklogs.ContextSettings{DayStart: "08:00", DayEnd: "17:00"})
	if schedule.ScheduleIssue != nil {
		t.Fatal("invalid fixture hours")
	}
	record := worklogs.LocalWorklog{ID: "one-minute", StartedAtUTC: start, DurationSeconds: 60}
	plan, ok := buildTimelinePlan(timelineInput{
		date: date, hours: schedule.Hours, quotaSeconds: 8 * 3600, bookings: []worklogs.LocalWorklog{record}, selected: &record,
	}, timelineLayout{width: 80})
	if !ok || !plan.visibility.selected || len(plan.selected) != 1 || plan.selected[0] != (timelineSpan{first: 0, end: 1}) {
		t.Fatalf("the one-minute selection should have a caret: %+v", plan.selected)
	}
	if plan.cells[0] != timelineOutsideDate {
		t.Fatalf("the bar should still show the intervening date in that column: %v", plan.cells[0])
	}
}
