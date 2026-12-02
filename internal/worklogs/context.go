package worklogs

import (
	"context"
	"database/sql"
	"slices"
	"sort"
	"time"

	"github.com/solitus0/workledger/internal/config"
	sqlitestore "github.com/solitus0/workledger/internal/store/sqlite"
)

type IssueMetadata struct {
	IssueKey                 string
	Title                    string
	ManualTitle              string
	CachedTitle              string
	Epic                     string
	LoggedSeconds            int64
	RemainingSeconds         *int64
	OverrunSeconds           int64
	ManualMaxEstimateSeconds *int64
	CachedMaxEstimateSeconds *int64
	EstimateSource           string
	CreatedAt                time.Time
	UpdatedAt                time.Time
	MaxEstimateSeconds       *int64
	SourceAdapterFamily      string
	SourceAdapterInst        string
	RefreshedAt              time.Time
}

type ContextInput struct {
	Issues        []string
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
	DayStart      string
	DayEnd        string
	Lunch         string
	NoLunch       bool
	// AllowInvalidSchedules keeps bookings visible for interactive schedule repair.
	AllowInvalidSchedules bool
}

type ContextFilters struct {
	firstDate, lastDate time.Time
	window              DateWindow
	From                *time.Time
	To                  *time.Time
	Timezone            string
	Issues              []string
}

// DateQuerySpans returns the exact selected date spans for the context snapshot.
func (filters ContextFilters) DateQuerySpans() []DateQuerySpan {
	return filters.window.QuerySpans()
}

type ContextIssueHint struct {
	IssueKey           string
	Title              string
	MaxEstimateSeconds *int64
}

type ContextFreeSlot struct {
	Start           time.Time
	End             time.Time
	DurationSeconds int
}

type ContextCollision struct {
	Start      time.Time
	End        time.Time
	WorklogIDs []string
}

type ContextDay struct {
	ResolvedDaySchedule
	Date     string
	Worklogs []LocalWorklog
	// Complete occupancy for visual consumers, including work carried into this day.
	TimelineWorklogs  []LocalWorklog
	BookedSeconds     int
	UntilQuotaSeconds int
	FreeSlots         []ContextFreeSlot
	Collisions        []ContextCollision
}

type ContextSummary struct {
	DayCount          int
	WorklogCount      int
	BookedSeconds     int
	UntilQuotaSeconds int
	CollisionCount    int
}

type ContextResult struct {
	Filters  ContextFilters
	Settings ContextSettings
	Planning struct {
		IssueOrder             []string
		Issues                 []ContextIssueHint
		MinimumDurationSeconds int
		PayloadContract        string
		PayloadFeatures        []string
		SlotOrder              string
	}
	Summary  ContextSummary
	Days     []ContextDay
	Metadata map[string]IssueMetadata
}

type localInterval struct {
	Start time.Time
	End   time.Time
	ID    string
}

func (s *Service) ListIssueMetadata(ctx context.Context, issueKeys []string) ([]IssueMetadata, error) {
	unique := uniqueIssueKeys(issueKeys)
	if len(unique) == 0 {
		return []IssueMetadata{}, nil
	}

	items, err := s.LookupIssueMetadata(ctx, unique)
	if err != nil {
		return nil, err
	}

	ordered := make([]IssueMetadata, 0, len(items))
	for _, issueKey := range unique {
		item, ok := items[issueKey]
		if !ok {
			continue
		}
		ordered = append(ordered, item)
	}
	return ordered, nil
}

func (s *Service) ShowIssueMetadata(ctx context.Context, issueKey string) (IssueMetadata, error) {
	items, err := s.ListIssueMetadata(ctx, []string{issueKey})
	if err != nil {
		return IssueMetadata{}, err
	}
	if len(items) == 0 {
		return IssueMetadata{}, ErrIssueMetadataNotFound
	}
	return items[0], nil
}

func (s *Service) UpsertIssueMetadataBatch(ctx context.Context, items []IssueMetadata) error {
	_, err := s.store.UpsertIssueCache(ctx, issueCacheEntries(items), true)
	return err
}

// ImportIssueMetadataBatch returns the cache entries created or updated by the batch.
func (s *Service) ImportIssueMetadataBatch(ctx context.Context, items []IssueMetadata) ([]IssueMetadata, error) {
	written, err := s.store.UpsertIssueCache(ctx, issueCacheEntries(items), false)
	if err != nil {
		return nil, err
	}
	changed := make([]IssueMetadata, 0, len(written))
	for _, entry := range written {
		changed = append(changed, IssueMetadata{
			IssueKey: entry.IssueKey, Title: entry.Title, MaxEstimateSeconds: entry.MaxEstimateSeconds,
			SourceAdapterFamily: entry.SourceAdapterFamily, SourceAdapterInst: entry.SourceAdapterInstance, RefreshedAt: entry.RefreshedAt,
		})
	}
	return changed, nil
}

func issueCacheEntries(items []IssueMetadata) []sqlitestore.IssueCacheEntry {
	entries := make([]sqlitestore.IssueCacheEntry, 0, len(items))
	for _, item := range items {
		entries = append(entries, sqlitestore.IssueCacheEntry{
			IssueKey: item.IssueKey, Title: item.Title, MaxEstimateSeconds: item.MaxEstimateSeconds,
			SourceAdapterFamily: item.SourceAdapterFamily, SourceAdapterInstance: item.SourceAdapterInst, RefreshedAt: item.RefreshedAt,
		})
	}
	return entries
}

func uniqueIssueKeys(issueKeys []string) []string {
	unique := make([]string, 0, len(issueKeys))
	seen := map[string]struct{}{}
	for _, issueKey := range issueKeys {
		if issueKey == "" {
			continue
		}
		if _, ok := seen[issueKey]; ok {
			continue
		}
		seen[issueKey] = struct{}{}
		unique = append(unique, issueKey)
	}
	return unique
}

func (s *Service) Context(ctx context.Context, cfg config.EffectiveConfig, input ContextInput) (ContextResult, error) {
	filters, err := normalizeContextFiltersAt(cfg, input, s.now)
	if err != nil {
		return ContextResult{}, err
	}

	flags := scheduleFlags{dayStart: input.DayStart, dayEnd: input.DayEnd, lunch: input.Lunch, noLunch: input.NoLunch}
	snapshot, err := s.store.DB().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ContextResult{}, err
	}
	defer snapshot.Rollback()
	schedule, err := loadScheduledRange(ctx, snapshot, cfg, filters.firstDate, filters.lastDate, flags, input.AllowInvalidSchedules)
	if err != nil {
		return ContextResult{}, err
	}
	active, err := listActiveOverlappingSpans(ctx, filters.window.spans, snapshot)
	if err != nil {
		return ContextResult{}, err
	}
	if err := snapshot.Commit(); err != nil {
		return ContextResult{}, err
	}

	keys := append([]string{}, filters.Issues...)
	for _, item := range active {
		keys = append(keys, item.IssueKey)
	}
	metadata, err := s.LookupIssueMetadata(ctx, keys)
	if err != nil {
		return ContextResult{}, err
	}

	result := ContextResult{
		Filters:  filters,
		Settings: schedule.defaults,
		Metadata: metadata,
	}
	result.Planning.IssueOrder = append(result.Planning.IssueOrder, filters.Issues...)
	result.Planning.MinimumDurationSeconds = minuteMinimum(cfg.MinimumDurationSeconds)
	result.Planning.PayloadContract = "apply_raw_adds_v1"
	result.Planning.PayloadFeatures = []string{"metadata"}
	result.Planning.SlotOrder = "date_asc,start_asc"
	for _, issueKey := range filters.Issues {
		result.Planning.Issues = append(result.Planning.Issues, ContextIssueHint{
			IssueKey:           issueKey,
			Title:              metadata[issueKey].Title,
			MaxEstimateSeconds: metadataMaxEstimate(metadata, issueKey),
		})
	}

	days := make([]ContextDay, 0, len(schedule.days))
	for _, scheduled := range schedule.days {
		selectedDate := scheduled.LocalDate
		analysis := AnalyzeDayIntervals(selectedDate, active)
		worklogsForDay := make([]LocalWorklog, 0)
		year, month, dayOfMonth := selectedDate.Date()
		for _, item := range active {
			startYear, startMonth, startDay := item.StartedAtUTC.In(cfg.Location).Date()
			if startYear == year && startMonth == month && startDay == dayOfMonth {
				worklogsForDay = append(worklogsForDay, item)
			}
		}
		bookedSeconds := analysis.BookedSeconds()
		collisions := buildCollisions(sortIntervals(analysis.intervals))
		var freeSlots []ContextFreeSlot
		if scheduled.ScheduleIssue == nil {
			freeSlots = analysis.freeSlotsUntil(scheduled.Hours, scheduled.Hours.End)
		}
		untilQuotaSeconds := scheduled.Settings.DailyMinimumQuotaSeconds - bookedSeconds

		day := ContextDay{
			ResolvedDaySchedule: scheduled,
			Date:                selectedDate.Format(time.DateOnly),
			Worklogs:            worklogsForDay,
			TimelineWorklogs:    analysis.overlappingWorklogs(active),
			BookedSeconds:       bookedSeconds,
			UntilQuotaSeconds:   untilQuotaSeconds,
			FreeSlots:           freeSlots,
			Collisions:          collisions,
		}
		days = append(days, day)

		result.Summary.BookedSeconds += bookedSeconds
		result.Summary.UntilQuotaSeconds += untilQuotaSeconds
		result.Summary.CollisionCount += len(collisions)
		result.Summary.WorklogCount += len(worklogsForDay)
	}

	result.Days = days
	result.Summary.DayCount = len(days)
	return result, nil
}

func normalizeContextFilters(cfg config.EffectiveConfig, input ContextInput) (ContextFilters, error) {
	return normalizeContextFiltersAt(cfg, input, time.Now)
}

func normalizeContextFiltersAt(cfg config.EffectiveConfig, input ContextInput, now func() time.Time) (ContextFilters, error) {
	first, last, err := selectedCivilRange(cfg.Location, DateWindowSelection{
		Today:         input.Today,
		Yesterday:     input.Yesterday,
		Tomorrow:      input.Tomorrow,
		Monday:        input.Monday,
		Tuesday:       input.Tuesday,
		Wednesday:     input.Wednesday,
		Thursday:      input.Thursday,
		Friday:        input.Friday,
		Saturday:      input.Saturday,
		Sunday:        input.Sunday,
		CurrentWeek:   input.CurrentWeek,
		LastWeek:      input.LastWeek,
		CurrentMonth:  input.CurrentMonth,
		LastMonth:     input.LastMonth,
		From:          input.From,
		To:            input.To,
		WeekOffset:    input.WeekOffset,
		WeekOffsetSet: input.WeekOffsetSet,
	}, now)
	if err != nil {
		return ContextFilters{}, ValidationError{Issues: []ValidationIssue{{Field: "date", Message: err.Error()}}}
	}

	filters := ContextFilters{Timezone: scheduleTimezone(cfg)}

	for _, issueKey := range input.Issues {
		if !issueKeyPattern.MatchString(issueKey) {
			return ContextFilters{}, ValidationError{Issues: []ValidationIssue{{Field: "issue", Message: "must match <PROJECTKEY>-<NUMBER>"}}}
		}
		filters.Issues = append(filters.Issues, issueKey)
	}

	if first == nil || last == nil {
		today := CivilDate(now().In(cfg.Location))
		first, last = &today, &today
	}
	window, err := LocalDateWindow(*first, *last, cfg.Location)
	if err != nil {
		return ContextFilters{}, ValidationError{Issues: []ValidationIssue{{Field: "date", Message: err.Error()}}}
	}
	filters.From, filters.To = window.InclusiveBounds()
	filters.firstDate, filters.lastDate = *first, *last
	filters.window = window

	return filters, nil
}

func (day DayIntervals) freeSlotsUntil(hours WorkdayHours, end time.Time) []ContextFreeSlot {
	var base []localInterval
	for _, span := range day.spans {
		if portion, ok := span.intersect(hours.Start, end); ok {
			base = append(base, localInterval{Start: portion.Start, End: portion.End})
		}
	}
	if !hours.LunchStart.IsZero() {
		base = subtractIntervalSet(base, localInterval{Start: hours.LunchStart, End: hours.LunchEnd})
	}

	mergedOccupied := mergeIntervals(day.intervals)
	for _, item := range mergedOccupied {
		base = subtractIntervalSet(base, item)
	}

	slots := make([]ContextFreeSlot, 0, len(base))
	for _, item := range base {
		slot, ok := minuteSlot(item.Start, item.End)
		if !ok {
			continue
		}
		slots = append(slots, slot)
	}
	return slots
}

func buildCollisions(occupied []localInterval) []ContextCollision {
	if len(occupied) < 2 {
		return nil
	}

	points := make([]time.Time, 0, len(occupied)*2)
	for _, item := range occupied {
		points = append(points, item.Start, item.End)
	}
	sort.Slice(points, func(i, j int) bool { return points[i].Before(points[j]) })
	points = dedupeTimes(points)

	collisions := make([]ContextCollision, 0)
	for i := 0; i < len(points)-1; i++ {
		start := points[i]
		end := points[i+1]
		if !start.Before(end) {
			continue
		}

		ids := make([]string, 0)
		for _, item := range occupied {
			if item.Start.Before(end) && start.Before(item.End) {
				ids = append(ids, item.ID)
			}
		}
		if len(ids) < 2 {
			continue
		}
		slices.Sort(ids)

		if len(collisions) > 0 {
			last := &collisions[len(collisions)-1]
			if last.End.Equal(start) && slices.Equal(last.WorklogIDs, ids) {
				last.End = end
				continue
			}
		}
		collisions = append(collisions, ContextCollision{
			Start:      start,
			End:        end,
			WorklogIDs: ids,
		})
	}
	return collisions
}

func subtractIntervalSet(base []localInterval, remove localInterval) []localInterval {
	out := make([]localInterval, 0, len(base)+1)
	for _, item := range base {
		if !remove.Start.Before(item.End) || !item.Start.Before(remove.End) {
			out = append(out, item)
			continue
		}
		if item.Start.Before(remove.Start) {
			out = append(out, localInterval{Start: item.Start, End: minTime(item.End, remove.Start)})
		}
		if remove.End.Before(item.End) {
			out = append(out, localInterval{Start: maxTime(item.Start, remove.End), End: item.End})
		}
	}
	return sortIntervals(out)
}

func mergeIntervals(items []localInterval) []localInterval {
	if len(items) == 0 {
		return nil
	}
	sorted := sortIntervals(items)
	merged := []localInterval{sorted[0]}
	for _, item := range sorted[1:] {
		last := &merged[len(merged)-1]
		if !last.End.Before(item.Start) {
			if item.End.After(last.End) {
				last.End = item.End
			}
			continue
		}
		merged = append(merged, item)
	}
	return merged
}

func sortIntervals(items []localInterval) []localInterval {
	sorted := append([]localInterval(nil), items...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Start.Equal(sorted[j].Start) {
			if sorted[i].End.Equal(sorted[j].End) {
				return sorted[i].ID < sorted[j].ID
			}
			return sorted[i].End.Before(sorted[j].End)
		}
		return sorted[i].Start.Before(sorted[j].Start)
	})
	return sorted
}

func dedupeTimes(items []time.Time) []time.Time {
	if len(items) == 0 {
		return nil
	}
	out := []time.Time{items[0]}
	for _, item := range items[1:] {
		if item.Equal(out[len(out)-1]) {
			continue
		}
		out = append(out, item)
	}
	return out
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func metadataMaxEstimate(items map[string]IssueMetadata, issueKey string) *int64 {
	item, ok := items[issueKey]
	if !ok {
		return nil
	}
	return item.MaxEstimateSeconds
}
