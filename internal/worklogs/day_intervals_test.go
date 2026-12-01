package worklogs

import (
	"testing"
	"time"
)

func TestDayQuotaConsumesLoggedEffortInChronologicalOrder(t *testing.T) {
	day := time.Date(2026, 10, 7, 0, 0, 0, 0, time.UTC)
	record := func(start, duration time.Duration) LocalWorklog {
		return LocalWorklog{StartedAtUTC: day.Add(start), DurationSeconds: int(duration / time.Second)}
	}
	for _, tc := range []struct {
		name     string
		records  []LocalWorklog
		quota    time.Duration
		want     time.Duration
		overtime bool
	}{
		{"early start and worked lunch", []LocalWorklog{record(7*time.Hour, 10*time.Hour)}, 8 * time.Hour, 15 * time.Hour, true},
		{"worked lunch within workday", []LocalWorklog{record(8*time.Hour, 9*time.Hour)}, 8 * time.Hour, 16 * time.Hour, true},
		{"early start exactly at target", []LocalWorklog{record(7*time.Hour, 8*time.Hour)}, 8 * time.Hour, 0, false},
		{"late work below target", []LocalWorklog{record(17*time.Hour, 2*time.Hour)}, 8 * time.Hour, 0, false},
		{"lunch and gaps excluded", []LocalWorklog{record(13*time.Hour, 5*time.Hour), record(8*time.Hour, 4*time.Hour)}, 8 * time.Hour, 17 * time.Hour, true},
		{"partial later worklog", []LocalWorklog{record(8*time.Hour, 4*time.Hour), record(13*time.Hour, 3*time.Hour+30*time.Minute), record(18*time.Hour, 2*time.Hour)}, 8 * time.Hour, 18*time.Hour + 30*time.Minute, true},
		{"custom target", []LocalWorklog{record(7*time.Hour, 10*time.Hour)}, 6 * time.Hour, 13 * time.Hour, true},
		{"concurrent logs agree with summed balance", []LocalWorklog{record(8*time.Hour, 2*time.Hour), record(8*time.Hour, 8*time.Hour)}, 8 * time.Hour, 14 * time.Hour, true},
		{"carry in contributes only selected day", []LocalWorklog{record(-2*time.Hour, 9*time.Hour), record(8*time.Hour, 2*time.Hour)}, 8 * time.Hour, 9 * time.Hour, true},
		{"carry out excludes next day", []LocalWorklog{record(8*time.Hour, 6*time.Hour), record(22*time.Hour, 4*time.Hour)}, 8 * time.Hour, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start, overtime := AnalyzeDayIntervals(day, tc.records).QuotaCrossing(tc.quota)
			if overtime != tc.overtime || overtime && !start.Equal(day.Add(tc.want)) {
				t.Fatalf("OT begins %s (%t), want %s (%t)", start, overtime, day.Add(tc.want), tc.overtime)
			}
		})
	}
}

func TestDayIntervalsUseElapsedTimeAcrossDST(t *testing.T) {
	location, err := time.LoadLocation("Europe/Vilnius")
	if err != nil {
		t.Fatal(err)
	}
	for _, day := range []time.Time{time.Date(2026, 3, 29, 0, 0, 0, 0, location), time.Date(2026, 10, 25, 0, 0, 0, 0, location)} {
		end := day.AddDate(0, 0, 1)
		records := []LocalWorklog{{StartedAtUTC: day.UTC(), DurationSeconds: int(end.Sub(day) / time.Second)}}
		analysis := AnalyzeDayIntervals(day, records)
		if got := analysis.BookedSeconds(); got != records[0].DurationSeconds {
			t.Fatalf("%s: booked effort is %d seconds, want %d", day, got, records[0].DurationSeconds)
		}
		start, overtime := analysis.QuotaCrossing(8 * time.Hour)
		if !overtime || !start.Equal(day.Add(8*time.Hour)) {
			t.Fatalf("%s: quota followed wall-clock labels instead of logged duration: %s", day, start)
		}
	}
}
