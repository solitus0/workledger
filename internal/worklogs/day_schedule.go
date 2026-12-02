package worklogs

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/solitus0/workledger/internal/config"
	sqlitestore "github.com/solitus0/workledger/internal/store/sqlite"
)

// ScheduleWithoutLunch is a saved instruction to leave lunch unreserved.
const ScheduleWithoutLunch = "none"

type ScheduleField[T any] struct {
	Changed bool
	Value   *T // nil restores inheritance when Changed is true.
}

type DaySchedulePatch struct {
	DayStart     ScheduleField[string]
	DayEnd       ScheduleField[string]
	Lunch        ScheduleField[string]
	QuotaSeconds ScheduleField[int]
}

type DayScheduleOverrides struct {
	DayStart     *string `json:"day_start"`
	DayEnd       *string `json:"day_end"`
	Lunch        *string `json:"lunch"`
	QuotaSeconds *int    `json:"daily_minimum_quota_seconds"`
}

type ContextLunch struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

type ContextSettings struct {
	Timezone                 string        `json:"timezone"`
	DayStart                 string        `json:"day_start"`
	DayEnd                   string        `json:"day_end"`
	DailyMinimumQuotaSeconds int           `json:"daily_minimum_quota_seconds"`
	Lunch                    *ContextLunch `json:"lunch"`
	LunchOmitted             bool          `json:"lunch_omitted,omitempty"`
}

type DaySchedule struct {
	Date      string               `json:"date"`
	Defaults  ContextSettings      `json:"defaults"`
	Overrides DayScheduleOverrides `json:"overrides"`
	Effective ContextSettings      `json:"effective"`
	Issues    []ValidationIssue    `json:"issues"`
	Revision  string               `json:"-"`
}

func ParseScheduleQuota(value string) (int, error) {
	duration, err := time.ParseDuration(value)
	seconds := int64(duration / time.Second)
	if err != nil || duration < 0 || duration%time.Second != 0 || int64(int(seconds)) != seconds {
		return 0, scheduleValidation("quota", "must be a nonnegative whole-second Go duration, e.g. 6h30m or 0h")
	}
	return int(seconds), nil
}

func (s *Service) ShowDaySchedule(ctx context.Context, cfg config.EffectiveConfig, date string) (DaySchedule, error) {
	if err := validateScheduleDate(date); err != nil {
		return DaySchedule{}, err
	}
	days, err := sqlitestore.ReadDayScheduleOverrides(ctx, s.store.DB(), date, date)
	if err != nil {
		return DaySchedule{}, err
	}
	return inspectDaySchedule(cfg, date, days[date]), nil
}

// SetDaySchedule compares a supplied revision inside the write transaction.
// An empty expected revision represents a previously inherited schedule.
func (s *Service) SetDaySchedule(ctx context.Context, cfg config.EffectiveConfig, date string, patch DaySchedulePatch, expected *string) (DaySchedule, error) {
	if err := validateScheduleDate(date); err != nil {
		return DaySchedule{}, err
	}
	if !patch.DayStart.Changed && !patch.DayEnd.Changed && !patch.Lunch.Changed && !patch.QuotaSeconds.Changed {
		return DaySchedule{}, scheduleValidation("schedule", "supply at least one schedule change")
	}
	if err := validateSchedulePatch(patch); err != nil {
		return DaySchedule{}, err
	}
	var result DaySchedule
	err := s.store.WithImmediateTransaction(ctx, func(conn *sql.Conn) error {
		days, err := sqlitestore.ReadDayScheduleOverrides(ctx, conn, date, date)
		if err != nil {
			return err
		}
		current := days[date]
		if expected != nil && *expected != current.Revision {
			return ErrConflict
		}
		next := sqlitestore.DayScheduleOverride{
			Date:         date,
			DayStart:     patchedScheduleField(current.DayStart, patch.DayStart),
			DayEnd:       patchedScheduleField(current.DayEnd, patch.DayEnd),
			Lunch:        patchedScheduleField(current.Lunch, patch.Lunch),
			QuotaSeconds: patchedScheduleField(current.QuotaSeconds, patch.QuotaSeconds),
		}
		hasOverrides := next.DayStart != nil || next.DayEnd != nil || next.Lunch != nil || next.QuotaSeconds != nil
		candidate := inspectDaySchedule(cfg, date, next)
		if hasOverrides && len(candidate.Issues) > 0 {
			return ValidationError{Issues: candidate.Issues}
		}
		if !sameScheduleField(current.DayStart, next.DayStart) || !sameScheduleField(current.DayEnd, next.DayEnd) ||
			!sameScheduleField(current.Lunch, next.Lunch) || !sameScheduleField(current.QuotaSeconds, next.QuotaSeconds) {
			if hasOverrides {
				next.Revision = uuid.NewString()
			}
			if err := sqlitestore.WriteDayScheduleOverride(ctx, conn, next); err != nil {
				return err
			}
			candidate.Revision = next.Revision
		} else {
			candidate.Revision = current.Revision
		}
		result = candidate
		return nil
	})
	return result, err
}

func validateScheduleDate(date string) error {
	if parsed, err := time.Parse(time.DateOnly, date); err != nil || parsed.Format(time.DateOnly) != date {
		return scheduleValidation("date", "date must use YYYY-MM-DD")
	}
	return nil
}

func validateSchedulePatch(patch DaySchedulePatch) error {
	for _, clock := range []struct {
		name  string
		field ScheduleField[string]
	}{{"day_start", patch.DayStart}, {"day_end", patch.DayEnd}} {
		if clock.field.Changed && clock.field.Value != nil && !validScheduleClock(*clock.field.Value) {
			return scheduleValidation(clock.name, timeClockFormatMessage)
		}
	}
	if patch.Lunch.Changed && patch.Lunch.Value != nil && *patch.Lunch.Value != ScheduleWithoutLunch {
		start, end, _ := strings.Cut(*patch.Lunch.Value, "-")
		if !validScheduleClock(start) || !validScheduleClock(end) {
			return scheduleValidation("lunch", "lunch must use HH:MM-HH:MM")
		}
		if start >= end {
			return scheduleValidation("lunch", "lunch must define a positive interval")
		}
	}
	if patch.QuotaSeconds.Changed && patch.QuotaSeconds.Value != nil && *patch.QuotaSeconds.Value < 0 {
		return scheduleValidation("quota", "quota must be nonnegative")
	}
	return nil
}

func validScheduleClock(value string) bool {
	clock, err := time.Parse("15:04", value)
	return err == nil && clock.Format("15:04") == value
}

func patchedScheduleField[T any](current *T, patch ScheduleField[T]) *T {
	if patch.Changed {
		return patch.Value
	}
	return current
}

func sameScheduleField[T comparable](left, right *T) bool {
	if left == nil || right == nil {
		return left == right
	}
	return *left == *right
}

func inspectDaySchedule(cfg config.EffectiveConfig, date string, override sqlitestore.DayScheduleOverride) DaySchedule {
	values := defaultScheduleValues(cfg)
	civil, _ := time.Parse(time.DateOnly, date)
	effective := resolveDaySchedule(values, scheduleFlags{}, civil, cfg.Location, override)
	result := DaySchedule{
		Date: date, Revision: override.Revision, Defaults: values.settings(), Effective: effective.Settings,
		Overrides: DayScheduleOverrides{DayStart: override.DayStart, DayEnd: override.DayEnd, Lunch: override.Lunch, QuotaSeconds: override.QuotaSeconds},
		Issues:    []ValidationIssue{},
	}
	if effective.ScheduleIssue != nil {
		result.Issues = append(result.Issues, *effective.ScheduleIssue)
	}
	return result
}

type scheduleFlags struct {
	dayStart, dayEnd, lunch string
	noLunch                 bool
}

// ResolvedDaySchedule carries both display settings and validated clock instants.
// Hours is empty when ScheduleIssue is present.
type ResolvedDaySchedule struct {
	LocalDate       time.Time
	Settings        ContextSettings
	Hours           WorkdayHours
	QuotaOverridden bool
	ScheduleIssue   *ValidationIssue
}

// DefaultDaySchedule supplies the defaults while a date's saved schedule is loading.
func DefaultDaySchedule(cfg config.EffectiveConfig, date time.Time) ResolvedDaySchedule {
	return resolveDaySchedule(defaultScheduleValues(cfg), scheduleFlags{}, date, cfg.Location, sqlitestore.DayScheduleOverride{})
}

// PlacementDay is the schedule and occupancy used to calculate a placement preview.
type PlacementDay struct {
	ResolvedDaySchedule
	Bookings      []LocalWorklog
	BookedSeconds int
}

type scheduledRange struct {
	defaults ContextSettings
	days     []ResolvedDaySchedule
}

// loadScheduledRange uses the caller's connection so placement saves resolve
// schedules and bookings in the same transaction.
func loadScheduledRange(ctx context.Context, queryer sqlQueryer, cfg config.EffectiveConfig, first, last time.Time, flags scheduleFlags, allowInvalid bool) (scheduledRange, error) {
	if err := validateScheduleFlags(flags); err != nil {
		return scheduledRange{}, err
	}
	defaults := defaultScheduleValues(cfg)
	overrides, err := sqlitestore.ReadDayScheduleOverrides(ctx, queryer, first.Format(time.DateOnly), last.Format(time.DateOnly))
	if err != nil {
		return scheduledRange{}, err
	}
	result := scheduledRange{defaults: defaults.withFlags(flags).settings()}
	for day := first; !day.After(last); day = day.AddDate(0, 0, 1) {
		date, exists := LocalDayStart(day, cfg.Location)
		if !exists {
			continue
		}
		key := date.Format(time.DateOnly)
		override := overrides[key]
		day := resolveDaySchedule(defaults, flags, date, cfg.Location, override)
		if day.ScheduleIssue != nil && !allowInvalid {
			return scheduledRange{}, ValidationError{Issues: []ValidationIssue{*day.ScheduleIssue}}
		}
		result.days = append(result.days, day)
	}
	return result, nil
}

type workdayWindow struct {
	dayStartMinutes int
	dayEndMinutes   int
	lunchStart      *int
	lunchEnd        *int
}

// WorkdayHours holds the effective workday and optional lunch on a local date.
type WorkdayHours struct {
	Start, End           time.Time
	LunchStart, LunchEnd time.Time
}

func (window workdayWindow) onDate(date time.Time, location *time.Location) (WorkdayHours, *ValidationIssue) {
	var hours WorkdayHours
	type clockSpec struct {
		field   string
		minutes int
		instant *time.Time
	}
	clocks := []clockSpec{
		{"day_start", window.dayStartMinutes, &hours.Start},
		{"day_end", window.dayEndMinutes, &hours.End},
	}
	if window.lunchStart != nil {
		clocks = append(clocks,
			clockSpec{"lunch", *window.lunchStart, &hours.LunchStart},
			clockSpec{"lunch", *window.lunchEnd, &hours.LunchEnd})
	}
	for _, clock := range clocks {
		hour, minute := clock.minutes/60, clock.minutes%60
		candidates := matchingLocalCandidates(date.Year(), date.Month(), date.Day(), hour, minute, location)
		if len(candidates) != 1 {
			problem := "does not exist"
			if len(candidates) > 1 {
				problem = "is ambiguous"
			}
			return WorkdayHours{}, &ValidationIssue{Field: clock.field, Message: fmt.Sprintf("%02d:%02d %s in %s", hour, minute, problem, location)}
		}
		*clock.instant = candidates[0].In(location)
	}
	return hours, nil
}

type scheduleValues struct {
	timezone, start, end, lunch string
	quota                       int
}

func scheduleTimezone(cfg config.EffectiveConfig) string {
	if cfg.LocalTimezoneConfig != nil {
		return *cfg.LocalTimezoneConfig
	}
	return cfg.Location.String()
}

func defaultScheduleValues(cfg config.EffectiveConfig) scheduleValues {
	values := scheduleValues{
		timezone: scheduleTimezone(cfg), start: strings.TrimSpace(cfg.DayStart), end: strings.TrimSpace(cfg.DayEnd),
		lunch: strings.TrimSpace(cfg.DailyLunch), quota: cfg.DailyMinimumQuotaSeconds,
	}
	if values.start == "" {
		values.start = config.DefaultWorkdayStart
	}
	if values.end == "" {
		values.end = config.DefaultWorkdayEnd
	}
	if values.lunch == "" {
		values.lunch = config.DefaultDailyLunch
	}
	if values.quota == 0 {
		values.quota = config.DefaultDailyMinimumQuota
	}
	return values
}

func (values scheduleValues) withFlags(input scheduleFlags) scheduleValues {
	if input.dayStart != "" {
		values.start = input.dayStart
	}
	if input.dayEnd != "" {
		values.end = input.dayEnd
	}
	if input.lunch != "" {
		values.lunch = input.lunch
	}
	if input.noLunch {
		values.lunch = ScheduleWithoutLunch
	}
	return values
}

func (values scheduleValues) settings() ContextSettings {
	settings := ContextSettings{
		Timezone: values.timezone, DayStart: values.start, DayEnd: values.end,
		DailyMinimumQuotaSeconds: values.quota,
	}
	if values.lunch != ScheduleWithoutLunch {
		start, end, _ := strings.Cut(values.lunch, "-")
		settings.Lunch = &ContextLunch{Start: strings.TrimSpace(start), End: strings.TrimSpace(end)}
	}
	return settings
}

func validateScheduleFlags(input scheduleFlags) error {
	if input.noLunch && input.lunch != "" {
		return scheduleValidation("lunch", "lunch and no_lunch are mutually exclusive")
	}
	if input.lunch != "" {
		if err := config.ValidateDailyLunchWindow(strings.TrimSpace(input.lunch)); err != nil {
			return scheduleValidation("lunch", err.Error())
		}
	}
	return nil
}

func resolveDaySchedule(defaults scheduleValues, input scheduleFlags, date time.Time, location *time.Location, override sqlitestore.DayScheduleOverride) ResolvedDaySchedule {
	values := defaults
	if override.DayStart != nil {
		values.start = *override.DayStart
	}
	if override.DayEnd != nil {
		values.end = *override.DayEnd
	}
	if override.QuotaSeconds != nil {
		values.quota = *override.QuotaSeconds
	}
	if override.Lunch != nil {
		values.lunch = *override.Lunch
	}
	settings := values.withFlags(input).settings()
	window, issue := scheduleWindow(settings)
	if issue != nil && window.lunchStart != nil && override.Lunch == nil && input.lunch == "" {
		// Omit inherited lunch only if every offending boundary comes from a date override.
		startAllowsOmission := window.dayStartMinutes < *window.lunchStart || override.DayStart != nil && input.dayStart == ""
		endAllowsOmission := window.dayEndMinutes > *window.lunchEnd || override.DayEnd != nil && input.dayEnd == ""
		if startAllowsOmission && endAllowsOmission {
			settings.Lunch, settings.LunchOmitted = nil, true
			window.lunchStart, window.lunchEnd = nil, nil
			issue = nil
		}
	}
	var hours WorkdayHours
	if issue == nil {
		hours, issue = window.onDate(date, location)
	}
	if issue != nil {
		issue.Message = fmt.Sprintf("%s: %s (%s)", date.Format(time.DateOnly), issue.Message, issue.Field)
		hours = WorkdayHours{}
	}
	return ResolvedDaySchedule{
		LocalDate:       date,
		Settings:        settings,
		Hours:           hours,
		QuotaOverridden: override.QuotaSeconds != nil,
		ScheduleIssue:   issue,
	}
}

func scheduleWindow(settings ContextSettings) (workdayWindow, *ValidationIssue) {
	start, err := parseClockMinutes(settings.DayStart)
	if err != nil {
		return workdayWindow{}, &ValidationIssue{Field: "day_start", Message: err.Error()}
	}
	end, err := parseClockMinutes(settings.DayEnd)
	if err != nil {
		return workdayWindow{}, &ValidationIssue{Field: "day_end", Message: err.Error()}
	}
	if start >= end {
		return workdayWindow{}, &ValidationIssue{Field: "day", Message: "day_start must be earlier than day_end"}
	}

	window := workdayWindow{dayStartMinutes: start, dayEndMinutes: end}
	if lunch := settings.Lunch; lunch != nil {
		lunchStart, startErr := parseClockMinutes(lunch.Start)
		lunchEnd, endErr := parseClockMinutes(lunch.End)
		if startErr != nil || endErr != nil || lunchStart >= lunchEnd {
			return window, &ValidationIssue{Field: "lunch", Message: "lunch must define a positive HH:MM-HH:MM interval"}
		}
		window.lunchStart, window.lunchEnd = &lunchStart, &lunchEnd
		if lunchStart <= start || lunchEnd >= end {
			return window, &ValidationIssue{Field: "lunch", Message: "lunch must fit strictly inside the effective workday"}
		}
	}
	return window, nil
}

func parseClockMinutes(value string) (int, error) {
	var hour, minute int
	if _, err := fmt.Sscanf(value, "%02d:%02d", &hour, &minute); err != nil {
		return 0, fmt.Errorf("%s", timeClockFormatMessage)
	}
	if hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, fmt.Errorf("%s", timeClockFormatMessage)
	}
	return hour*60 + minute, nil
}

func scheduleValidation(field, message string) ValidationError {
	return ValidationError{Issues: []ValidationIssue{{Field: field, Message: message}}}
}
