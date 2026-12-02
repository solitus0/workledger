package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/solitus0/workledger/internal/worklogs"
)

func TestTimelineEarlyAndLateWorkBelowQuotaRemainsRegular(t *testing.T) {
	for _, start := range []int{7, 18} {
		ws, deps := testWorkspace(t)
		m := newModel(t.Context(), deps, ws, nil)
		m.width, m.height = 160, 36
		m.worklogs = []worklogs.LocalWorklog{{ID: "short-day", StartedAtUTC: m.selectedDate.Add(time.Duration(start) * time.Hour), DurationSeconds: 3600}}
		_, visibility := m.renderTimelineState(nil, "short-day", 140)
		_, _, band, _ := timelineParts(t, m.renderDayTimelineWidth(nil, "short-day", 140))
		if visibility.overtime || strings.Contains(band, "▒") || strings.Contains(m.renderTimelineLegend(nil, "short-day"), "overtime") {
			t.Fatalf("%02d:00 below-quota work is classified as OT: %q", start, band)
		}
		if !strings.Contains(timelineAnnotation(t, m.renderDayTimelineWidth(nil, "short-day", 140)), "┌") {
			t.Fatalf("regular early/late selection lost its highlight: %q", band)
		}
	}
}

func TestLunchPreviewReclassifiesLaterBookingAndCancelRestoresQuota(t *testing.T) {
	ws, deps := testWorkspace(t)
	m := newModel(t.Context(), deps, ws, nil)
	m.width, m.height = 600, 36
	m.setTestDaySettings(worklogs.ContextSettings{DayStart: "08:00", DayEnd: "17:00", Lunch: &worklogs.ContextLunch{Start: "12:00", End: "13:00"}})
	m.worklogs = []worklogs.LocalWorklog{
		{ID: "morning", StartedAtUTC: m.selectedDate.Add(8 * time.Hour), DurationSeconds: 4 * 3600},
		{ID: "afternoon", StartedAtUTC: m.selectedDate.Add(13 * time.Hour), DurationSeconds: 4 * 3600},
	}
	before := m.renderDayTimelineWidth(nil, "afternoon", 544)
	m.openAddForm()
	m.form.noLunch = true
	settings := m.dayContext.Settings
	settings.Lunch = nil
	m.form.previewDay = &worklogs.PlacementDay{
		ResolvedDaySchedule: testResolvedSchedule(ws.cfg, m.selectedDate, settings),
		Bookings:            m.worklogs,
		BookedSeconds:       8 * 3600,
	}
	m.form.previewRecords = []worklogs.LocalWorklog{{StartedAtUTC: m.selectedDate.Add(12 * time.Hour), DurationSeconds: 3600}}
	_, _, band, _ := timelineParts(t, m.renderDayTimelineWidth(m.form.previewRecords, "", 544))
	cells := []rune(band)
	if !strings.Contains(string(cells[240:300]), "░") || strings.Contains(string(cells[:480]), "▒") || !strings.Contains(string(cells[480:540]), "▒") {
		t.Fatalf("working-lunch proposal did not put OT on the later 16:00–17:00 booking: %q", band)
	}
	if !strings.Contains(m.renderProjectedDayBalance(), "9h total") || !strings.Contains(m.renderProjectedDayBalance(), "1h over") {
		t.Fatalf("projected balance disagrees with timeline OT: %q", m.renderProjectedDayBalance())
	}
	next, _ := m.Update(specialKey(tea.KeyEsc))
	m = next.(model)
	if m.overlay == discardDraftOverlay {
		next, _ = m.Update(specialKey(tea.KeyEnter))
		m = next.(model)
	}
	if m.form != nil || m.renderDayTimelineWidth(nil, "afternoon", 544) != before || m.worklogs[1].DurationSeconds != 4*3600 {
		t.Fatal("cancel failed to restore exact-target quarter grid, lunch and unchanged bookings")
	}
}

func TestTimelineIncludesCarryInAndClipsProjectedCarryOut(t *testing.T) {
	ws, deps := testWorkspace(t)
	m := newModel(t.Context(), deps, ws, nil)
	m.width, m.height = 160, 36
	today := worklogs.LocalWorklog{ID: "today", StartedAtUTC: m.selectedDate.Add(8 * time.Hour), DurationSeconds: 2 * 3600}
	carry := worklogs.LocalWorklog{ID: "carry", StartedAtUTC: m.selectedDate.Add(-2 * time.Hour), DurationSeconds: 9 * 3600}
	m.worklogs = []worklogs.LocalWorklog{today}
	m.dayContext = worklogs.ContextDay{Date: m.selectedDate.Format("2006-01-02"), Worklogs: m.worklogs, TimelineWorklogs: []worklogs.LocalWorklog{carry, today}, BookedSeconds: 9 * 3600}
	ruler, _, band, _ := timelineParts(t, m.renderDayTimelineWidth(nil, "today", 140))
	if !strings.HasPrefix(ruler, "00:00") || !strings.Contains(timelineWithoutDividers(band), "█▒") || !strings.Contains(m.renderTimelineLegend(nil, "today"), "▒ overtime") {
		t.Fatalf("carried-over hours were omitted from the quota or selected-day axis: %q", band)
	}
	m.openAddForm()
	m.form.previewRecords = []worklogs.LocalWorklog{{StartedAtUTC: m.selectedDate.Add(23 * time.Hour), DurationSeconds: 2 * 3600}}
	if balance := m.renderProjectedDayBalance(); !strings.Contains(balance, "10h total") {
		t.Fatalf("projected balance included next-day work: %q", balance)
	}
	ruler, _, _, _ = timelineParts(t, m.renderDayTimelineWidth(m.form.previewRecords, "", 140))
	if !strings.HasSuffix(ruler, "24:00") {
		t.Fatalf("day axis leaked into tomorrow: %q", ruler)
	}
}

func TestTimelinePaintsLastTwoHoursAfterEarlyStartAndWorkedLunch(t *testing.T) {
	ws, deps := testWorkspace(t)
	m := newModel(t.Context(), deps, ws, nil)
	m.width, m.height = 600, 36
	m.setTestDaySettings(worklogs.ContextSettings{DayStart: "08:00", DayEnd: "17:00", DailyMinimumQuotaSeconds: 8 * 3600, Lunch: &worklogs.ContextLunch{Start: "12:00", End: "13:00"}})
	m.worklogs = []worklogs.LocalWorklog{{ID: "all", StartedAtUTC: m.selectedDate.Add(7 * time.Hour), DurationSeconds: 10 * 3600}}
	// One minute per column makes the target boundary inspectable at 15:00.
	ruler, _, band, _ := timelineParts(t, m.renderDayTimelineWidth(nil, "", 604))
	cells := []rune(band)
	if !strings.HasPrefix(ruler, "07:00") || !strings.HasSuffix(ruler, "17:00") || len(cells) != 600 {
		t.Fatalf("quota classification changed chronology: %q", ruler)
	}
	if strings.Contains(string(cells[:480]), "▒") || !strings.Contains(string(cells[480:]), "▒") || strings.Contains(band, "╱") {
		t.Fatalf("OT is not on the final two logged hours or worked lunch is excluded: %q", band)
	}
	if strings.Count(band, "▏") != 39 {
		t.Fatalf("actual OT did not retain the quarter-hour grid: %q", band)
	}
}

func TestTimelineUsesScheduleClockInterpretation(t *testing.T) {
	ws, deps := testWorkspace(t)
	m := newModel(t.Context(), deps, ws, nil)
	m.width, m.height = 140, 38
	// These existing config and CLI forms retain their original spelling while
	// the schedule calculation interprets the clock prefix.
	m.setTestDaySettings(worklogs.ContextSettings{
		DayStart: "08:05suffix", DayEnd: "17:00",
		Lunch: &worklogs.ContextLunch{Start: "12:04suffix", End: "12:45"},
	})
	timeline := m.renderTimeline(m.selectedDayTimeline(nil, ""), 120, false, false)
	ruler, _, band, _ := timelineParts(t, timeline.bar)
	if !strings.HasPrefix(ruler, "08:05") || !strings.Contains(band, "╱") || !strings.Contains(timeline.legend, "╱ lunch") {
		t.Fatalf("timeline diverged from the effective workday: ruler=%q band=%q legend=%q", ruler, band, timeline.legend)
	}
}
