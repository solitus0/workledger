package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/solitus0/workledger/internal/worklogs"
)

func TestWorklogsScheduleCommands(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)
	if result := runCLI(t, "init", "--json"); result.code != 0 {
		t.Fatalf("init: %+v", result)
	}
	const date = "2026-12-02"
	read := func(command string, args ...string) worklogs.DaySchedule {
		t.Helper()
		prefix := []string{"worklogs", "schedule", command, "--date", date, "--json"}
		result := runCLI(t, append(prefix, args...)...)
		var got worklogs.DaySchedule
		if result.code != 0 || result.stderr != "" || json.Unmarshal([]byte(result.stdout), &got) != nil {
			t.Fatalf("%s: %+v", command, result)
		}
		return got
	}
	initial := read("show")
	if initial.Date != date || initial.Overrides.DayStart != nil || initial.Effective.DayStart != initial.Defaults.DayStart {
		t.Fatalf("inherited schedule: %+v", initial)
	}
	read("set", "--day-start", "10:00", "--day-end", "15:00", "--no-lunch", "--quota", "0h")
	saved := read("show")
	if saved.Effective.DayStart != "10:00" || saved.Effective.DayEnd != "15:00" || saved.Effective.Lunch != nil ||
		saved.Overrides.QuotaSeconds == nil || *saved.Overrides.QuotaSeconds != 0 {
		t.Fatalf("saved schedule: %+v", saved)
	}

	plain := runCLI(t, "worklogs", "schedule", "show", "--date", date, "--plain")
	if plain.code != 0 || !strings.HasPrefix(plain.stdout, date+"\tDay start\t") || strings.Count(plain.stdout, "\n") != 4 {
		t.Fatalf("plain schedule should have four headerless result rows: %+v", plain)
	}

	window := runCLI(t, "worklogs", "context", "--from", date, "--to", "2026-12-03", "--json")
	var payload struct {
		Settings worklogs.ContextSettings
		Days     []struct {
			Settings worklogs.ContextSettings
			Until    int `json:"until_quota_seconds"`
		}
	}
	if window.code != 0 || json.Unmarshal([]byte(window.stdout), &payload) != nil || len(payload.Days) != 2 ||
		payload.Days[0].Settings.DayStart != "10:00" || payload.Days[0].Until != 0 ||
		payload.Days[1].Until != 28800 || payload.Settings.DayStart != "08:00" {
		t.Fatalf("context: %+v", window)
	}

	partial := read("set", "--clear-lunch", "--quota", "4h30m")
	if partial.Effective.DayStart != "10:00" || partial.Effective.Lunch == nil || partial.Effective.DailyMinimumQuotaSeconds != 16200 {
		t.Fatalf("mixed patch: %+v", partial)
	}
	for _, args := range [][]string{
		{"--quota", "1.5s"}, {"--day-start", "9:00"}, {"--lunch", "none"}, {"--lunch", "11:00-11:30", "--no-lunch"},
		{"--quota", "1h", "--clear-quota"}, {"--clear-all", "--day-start", "09:00"}, {},
	} {
		prefix := []string{"worklogs", "schedule", "set", "--date", date, "--json"}
		result := runCLI(t, append(prefix, args...)...)
		if result.code != 2 || result.stdout != "" || !strings.Contains(result.stderr, "validation_error") {
			t.Errorf("set %v: %+v", args, result)
		}
	}
	cleared := read("set", "--clear-all")
	if cleared.Overrides != (worklogs.DayScheduleOverrides{}) || cleared.Effective.DayStart != "08:00" {
		t.Fatalf("clear all: %+v", cleared)
	}
	activity := runCLI(t, "activity", "list", "--json")
	if activity.code != 0 || !strings.Contains(activity.stdout, "worklogs.schedule.set") || strings.Contains(activity.stdout, "worklogs.schedule.show") {
		t.Fatalf("schedule activity: %+v", activity)
	}
}

func TestWorklogsPlacementValidatesDSTScheduleClocks(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)
	if result := runCLI(t, "init", "--json"); result.code != 0 {
		t.Fatalf("init: %+v", result)
	}
	const spring = "2026-03-08"
	// Simulate an existing override created under a different timezone.
	saved := runCLI(t, "worklogs", "schedule", "set", "--date", spring, "--day-start", "02:30", "--no-lunch", "--json")
	if saved.code != 0 {
		t.Fatalf("save before timezone change: %+v", saved)
	}

	t.Setenv("WORKLEDGER_TIMEZONE", "America/New_York")
	assertInvalid := func(date, field, reason string, args ...string) {
		t.Helper()
		result := runCLI(t, args...)
		if result.code != 2 || result.stdout != "" || !strings.Contains(result.stderr, date) ||
			!strings.Contains(result.stderr, field) || !strings.Contains(result.stderr, reason) {
			t.Fatalf("expected dated validation error: %+v", result)
		}
	}
	const fall = "2026-11-01"
	assertInvalid(fall, "day_start", "ambiguous", "worklogs", "schedule", "set", "--date", fall, "--day-start", "01:30", "--json")
	assertInvalid(spring, "day_end", "does not exist", "worklogs", "schedule", "set", "--date", spring, "--day-start", "00:30", "--day-end", "02:45", "--json")
	assertInvalid(spring, "lunch", "does not exist", "worklogs", "schedule", "set", "--date", spring, "--day-start", "00:30", "--lunch", "02:45-03:30", "--json")

	show := runCLI(t, "worklogs", "schedule", "show", "--date", spring, "--json")
	var schedule worklogs.DaySchedule
	if show.code != 0 || json.Unmarshal([]byte(show.stdout), &schedule) != nil || len(schedule.Issues) != 1 ||
		schedule.Issues[0].Field != "day_start" || schedule.Effective.DayStart != "02:30" {
		t.Fatalf("existing override should remain visible for repair: %+v", show)
	}
	for _, mode := range []string{"fit", "fill"} {
		args := []string{"worklogs", mode, "--from", spring, "--to", spring, "--duration", "30m", "--description", "DST fixture", "--json"}
		assertInvalid(spring, "day_start", "does not exist", append(args, "--preview")...)
		assertInvalid(spring, "day_start", "does not exist", args...)
	}
	placed := runCLI(t, "worklogs", "fit", "--from", spring, "--to", spring, "--day-start", "03:30", "--duration", "30m", "--description", "Valid DST fixture", "--preview", "--json")
	if placed.code != 0 || !strings.Contains(placed.stdout, spring+"T03:30:00-04:00") {
		t.Fatalf("valid clock should stay at 03:30: %+v", placed)
	}

	// A midnight jump must not redirect an explicit date to the previous day.
	t.Setenv("WORKLEDGER_TIMEZONE", "America/Santiago")
	const midnightJump = "2026-09-06"
	saved = runCLI(t, "worklogs", "schedule", "set", "--date", midnightJump, "--day-start", "10:00", "--json")
	if saved.code != 0 {
		t.Fatalf("save after midnight jump: %+v", saved)
	}
	placed = runCLI(t, "worklogs", "fit", "--from", midnightJump, "--to", midnightJump, "--duration", "30m", "--description", "Midnight DST fixture", "--preview", "--json")
	if placed.code != 0 || !strings.Contains(placed.stdout, midnightJump+"T10:00:00-03:00") {
		t.Fatalf("midnight jump used the wrong date or schedule: %+v", placed)
	}
}

func TestWorklogsPlacementAcrossTimezoneTransitions(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)
	if result := runCLI(t, "init", "--json"); result.code != 0 {
		t.Fatalf("init: %+v", result)
	}

	t.Run("extrapolated leap year", func(t *testing.T) {
		t.Setenv("WORKLEDGER_TIMEZONE", "America/New_York")
		const date = "2040-12-31"
		saved := runCLI(t, "worklogs", "schedule", "set", "--date", date, "--day-start", "09:00", "--json")
		if saved.code != 0 {
			t.Fatalf("save on extrapolated leap day boundary: %+v", saved)
		}
		placement := runCLI(t, "worklogs", "fit", "--from", date, "--to", date, "--duration", "30m", "--description", "Year-end fixture", "--preview", "--json")
		if placement.code != 0 || !strings.Contains(placement.stdout, date+"T09:00:00-05:00") {
			t.Fatalf("year-end placement: %+v", placement)
		}
	})

	t.Run("23-hour fold", func(t *testing.T) {
		t.Setenv("WORKLEDGER_TIMEZONE", "Pacific/Kwajalein")
		result := runCLI(t, "worklogs", "schedule", "set", "--date", "1969-09-30", "--day-start", "08:00", "--no-lunch", "--json")
		if result.code != 2 || !strings.Contains(result.stderr, "day_start") || !strings.Contains(result.stderr, "ambiguous") {
			t.Fatalf("expected ambiguity across both offsets: %+v", result)
		}
	})

	t.Run("skipped range endpoints", func(t *testing.T) {
		t.Setenv("WORKLEDGER_TIMEZONE", "Pacific/Apia")
		const skipped = "2011-12-30"
		for _, test := range []struct{ from, to, start string }{
			{skipped, "2011-12-31", "2011-12-31T08:00:00+14:00"},
			{"2011-12-29", skipped, "2011-12-29T08:00:00-10:00"},
		} {
			placement := runCLI(t, "worklogs", "fit", "--from", test.from, "--to", test.to, "--duration", "30m", "--description", "Skipped date fixture", "--preview", "--json")
			if placement.code != 0 || !strings.Contains(placement.stdout, test.start) {
				t.Fatalf("placement from %s to %s: %+v", test.from, test.to, placement)
			}
		}
		result := runCLI(t, "worklogs", "context", "--from", skipped, "--to", skipped, "--json")
		if result.code != 2 || !strings.Contains(result.stderr, "no local dates exist") {
			t.Fatalf("expected an error for an empty local date range: %+v", result)
		}
	})
}

func TestWorklogsScheduleClearAllOnSkippedDate(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)
	if result := runCLI(t, "init", "--json"); result.code != 0 {
		t.Fatalf("init: %+v", result)
	}
	const date = "2011-12-30"
	if result := runCLI(t, "worklogs", "schedule", "set", "--date", date, "--day-start", "10:00", "--quota", "2h", "--json"); result.code != 0 {
		t.Fatalf("save: %+v", result)
	}
	t.Setenv("WORKLEDGER_TIMEZONE", "Pacific/Apia")
	cleared := runCLI(t, "worklogs", "schedule", "set", "--date", date, "--clear-all", "--json")
	var schedule worklogs.DaySchedule
	if cleared.code != 0 || json.Unmarshal([]byte(cleared.stdout), &schedule) != nil ||
		schedule.Overrides.DayStart != nil || schedule.Overrides.QuotaSeconds != nil ||
		len(schedule.Issues) == 0 || schedule.Effective.DayStart != schedule.Defaults.DayStart {
		t.Fatalf("reset should remove the overrides and report invalid defaults: %+v", cleared)
	}
	shown := runCLI(t, "worklogs", "schedule", "show", "--date", date, "--json")
	if shown.code != 0 || shown.stdout != cleared.stdout {
		t.Fatalf("reset did not persist: %+v", shown)
	}
}

func TestWorklogsPlacementAcrossMidnightRollback(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)
	if result := runCLI(t, "init", "--json"); result.code != 0 {
		t.Fatalf("init: %+v", result)
	}
	t.Setenv("WORKLEDGER_TIMEZONE", "America/Goose_Bay")
	const date, nextDate = "1988-10-29", "1988-10-30"
	if result := runCLI(t, "worklogs", "schedule", "set", "--date", date, "--day-start", "21:00", "--day-end", "21:30", "--no-lunch", "--json"); result.code != 0 {
		t.Fatalf("save: %+v", result)
	}
	place := func(mode, duration string, flags ...string) cliResult {
		args := []string{"worklogs", mode, "--from", date, "--to", date, "--overtime", "--duration", duration, "--description", "Rollback fixture", "--json"}
		return runCLI(t, append(args, flags...)...)
	}
	const resumed = date + "T22:01:00-04:00"
	fill := place("fill", "4h", "--preview")
	if fill.code != 0 || !strings.Contains(fill.stdout, date+"T21:00:00-02:00") || !strings.Contains(fill.stdout, resumed) {
		t.Fatalf("fill should split at the intervening date: %+v", fill)
	}
	if result := runCLI(t, "worklogs", "add", "--started-utc", "1988-10-29T23:00:00Z", "--duration", "3h", "--description", "Book the first span", "--json"); result.code != 0 {
		t.Fatalf("add: %+v", result)
	}
	if result := place("fit", "2h", "--preview"); result.code != 2 || !strings.Contains(result.stderr, "no free slot") {
		t.Fatalf("fit must stay within the remaining 119 minutes: %+v", result)
	}
	if result := place("fit", "30m"); result.code != 0 || !strings.Contains(result.stdout, resumed) {
		t.Fatalf("fit missed the resumed date: %+v", result)
	}
	for _, to := range []string{date, nextDate} {
		result := runCLI(t, "worklogs", "context", "--from", date, "--to", to, "--json")
		if result.code != 0 {
			t.Fatalf("context through %s: %+v", to, result)
		}
		days := decodeJSONMap(t, []byte(result.stdout))["days"].([]any)
		first := days[0].(map[string]any)
		if first["date"] != date || first["booked_seconds"] != float64(12600) {
			t.Fatalf("context omitted booked time on the resumed date: %v", days)
		}
		if to == nextDate && (len(days) != 2 || days[1].(map[string]any)["booked_seconds"] != float64(0)) {
			t.Fatalf("context attributed resumed work to the other date: %v", days)
		}
	}
}

func TestWorklogsDeleteOpenDateBoundsAcrossMidnightRollback(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)
	if result := runCLI(t, "init", "--json"); result.code != 0 {
		t.Fatalf("init: %+v", result)
	}
	t.Setenv("WORKLEDGER_TIMEZONE", "America/Goose_Bay")
	for _, booking := range []struct{ start, description string }{
		{"1988-10-29T23:00:00Z", "First October 29"},
		{"1988-10-30T02:00:00Z", "First October 30"},
		{"1988-10-30T03:00:00Z", "Resumed October 29"},
		{"1988-10-30T04:30:00Z", "Resumed October 30"},
	} {
		result := runCLI(t, "worklogs", "add", "--started-utc", booking.start, "--duration", "30m", "--description", booking.description, "--json")
		if result.code != 0 {
			t.Fatalf("add %s: %+v", booking.description, result)
		}
	}
	for _, test := range []struct{ flag, date, wantFirst, wantLast, excluded string }{
		{"--from", "1988-10-30", "First October 30", "Resumed October 30", "October 29"},
		{"--to", "1988-10-29", "First October 29", "Resumed October 29", "October 30"},
	} {
		result := runCLI(t, "worklogs", "delete", test.flag, test.date, "--preview", "--json")
		if result.code != 0 || !strings.Contains(result.stdout, test.wantFirst) || !strings.Contains(result.stdout, test.wantLast) ||
			strings.Contains(result.stdout, test.excluded) {
			t.Fatalf("delete preview %s %s: %+v", test.flag, test.date, result)
		}
	}
	lower := [][2]any{{"1988-10-30T02:00:00Z", "1988-10-30T02:01:00Z"}, {"1988-10-30T04:00:00Z", nil}}
	upper := [][2]any{{nil, "1988-10-30T02:00:00Z"}, {"1988-10-30T02:01:00Z", "1988-10-30T04:00:00Z"}}
	bounded := [][2]any{{"1988-10-30T02:00:00Z", "1988-10-30T02:01:00Z"}, {"1988-10-30T04:00:00Z", "1988-10-31T04:00:00Z"}}
	for _, test := range []struct {
		args  []string
		spans [][2]any
	}{
		{[]string{"worklogs", "list", "--from", "1988-10-30"}, lower},
		{[]string{"worklogs", "search", "October", "--to", "1988-10-29"}, upper},
		{[]string{"worklogs", "delete", "--from", "1988-10-30", "--preview"}, lower},
		{[]string{"worklogs", "shift", "--to", "1988-10-29", "--by", "15m", "--preview"}, upper},
		{[]string{"worklogs", "context", "--from", "1988-10-30", "--to", "1988-10-30"}, bounded},
		{[]string{"trash", "list", "--from", "1988-10-30"}, lower},
	} {
		result := runCLI(t, append(test.args, "--json")...)
		if result.code != 0 {
			t.Fatalf("%v: %+v", test.args, result)
		}
		filters := decodeJSONMap(t, []byte(result.stdout))["filters"].(map[string]any)["effective"].(map[string]any)
		spans, ok := filters["date_spans"].([]any)
		if !ok || len(spans) != len(test.spans) {
			t.Fatalf("%v should expose exact spans: %+v", test.args, filters)
		}
		for i, want := range test.spans {
			span := spans[i].(map[string]any)
			if span["from_inclusive"] != want[0] || span["to_exclusive"] != want[1] {
				t.Fatalf("%v span %d = %v, want %v", test.args, i, span, want)
			}
		}
	}
	if result := runCLI(t, "worklogs", "delete", "--from", "1988-10-30", "--yes", "--json"); result.code != 0 {
		t.Fatalf("delete: %+v", result)
	}
	left := runCLI(t, "worklogs", "list", "--unassigned", "--json")
	if left.code != 0 || !strings.Contains(left.stdout, "First October 29") || !strings.Contains(left.stdout, "Resumed October 29") ||
		strings.Contains(left.stdout, "October 30") {
		t.Fatalf("delete left the wrong dates: %+v", left)
	}
}

func TestLastRFC3339DateIncludesItsWorklogs(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)
	if result := runCLI(t, "init", "--json"); result.code != 0 {
		t.Fatalf("init: %+v", result)
	}
	const date = "9999-12-31"
	const description = "Last representable booking date"
	added := runCLI(t, "worklogs", "add", "--started-utc", date+"T09:00:00Z",
		"--duration", "30m", "--description", description, "--json")
	if added.code != 0 {
		t.Fatalf("add: %+v", added)
	}
	for _, args := range [][]string{
		{"worklogs", "list", "--from", date, "--to", date},
		{"worklogs", "list", "--to", date},
		{"worklogs", "context", "--from", date, "--to", date},
	} {
		result := runCLI(t, append(args, "--json")...)
		if result.code != 0 || !strings.Contains(result.stdout, description) {
			t.Errorf("%v omitted the booking: %+v", args, result)
		}
	}
}
