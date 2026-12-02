package tui

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/solitus0/workledger/internal/activity"
	"github.com/solitus0/workledger/internal/config"
	"github.com/solitus0/workledger/internal/presets"
	"github.com/solitus0/workledger/internal/reconcile"
	"github.com/solitus0/workledger/internal/status"
	"github.com/solitus0/workledger/internal/worklogs"
)

type fakeStatus struct {
	report status.Report
	err    error
}

func (f fakeStatus) Check(context.Context) (status.Report, error) { return f.report, f.err }

type fakeTracker struct {
	changed bool
	err     error
}

type fakePlans struct {
	items           []reconcile.ListEntry
	plan            reconcile.Plan
	reconcileResult reconcile.ReconcileResult
	applyResult     reconcile.ApplyResult
	retryResult     reconcile.ApplyResult
	err             error
	rangeCalls      []planRangeCall
}

type planRangeCall struct {
	limit int
	from  time.Time
	to    time.Time
}

func (f *fakePlans) ListPlansInCreatedWindow(window worklogs.DateWindow, limit int) ([]reconcile.ListEntry, error) {
	spans := window.QuerySpans()
	f.rangeCalls = append(f.rangeCalls, planRangeCall{limit: limit, from: *spans[0].FromInclusive, to: *spans[len(spans)-1].ToExclusive})
	items := make([]reconcile.ListEntry, 0, len(f.items))
	for _, item := range f.items {
		if window.Contains(item.CreatedAt) {
			items = append(items, item)
		}
	}
	if len(items) > limit {
		items = items[:limit]
	}
	return items, f.err
}
func (f *fakePlans) LoadPlan(string) (reconcile.Plan, error) { return f.plan, f.err }
func (f *fakePlans) Reconcile(context.Context, config.EffectiveConfig, reconcile.ReconcileRequest, ...reconcile.PlanOptions) (reconcile.ReconcileResult, error) {
	return f.reconcileResult, f.err
}
func (f *fakePlans) ApplyPlan(context.Context, config.EffectiveConfig, string, ...reconcile.ApplyOptions) (reconcile.ApplyResult, error) {
	return f.applyResult, f.err
}
func (f *fakePlans) RetryPlan(context.Context, config.EffectiveConfig, string, string, ...reconcile.ApplyOptions) (reconcile.ApplyResult, error) {
	return f.retryResult, f.err
}

type fakeActivities struct {
	items    []activity.Entry
	started  []activity.StartInput
	finished []activity.FinishInput
}

func (f *fakeActivities) Start(_ context.Context, input activity.StartInput) (activity.Entry, error) {
	f.started = append(f.started, input)
	entry := activity.Entry{ID: input.ID, Source: input.Source, Operation: input.Operation, Summary: input.Summary, Attributes: input.Attributes, State: activity.StateRunning, StartedAt: input.StartedAt}
	f.items = append([]activity.Entry{entry}, f.items...)
	return entry, nil
}
func (f *fakeActivities) Finish(_ context.Context, id string, input activity.FinishInput) (activity.Entry, error) {
	f.finished = append(f.finished, input)
	for index := range f.items {
		if f.items[index].ID == id {
			f.items[index].State = input.State
			f.items[index].FinishedAt = &input.FinishedAt
			f.items[index].ErrorCode = input.ErrorCode
			f.items[index].ErrorMessage = input.ErrorMessage
			return f.items[index], nil
		}
	}
	return activity.Entry{}, errors.New("not found")
}
func (f *fakeActivities) List(context.Context, activity.ListFilters) ([]activity.Entry, error) {
	return append([]activity.Entry(nil), f.items...), nil
}

type fakePresets struct {
	items         []presets.Preset
	created       []presets.CreateInput
	updated       []presets.PatchInput
	deleted       []string
	appliedDrafts []worklogs.AddInput
	err           error
}

type fakeIssues struct {
	items []worklogs.IssueMetadata
	err   error
}

func (f *fakeIssues) SearchIssues(context.Context, string, string, string) ([]worklogs.IssueMetadata, error) {
	return append([]worklogs.IssueMetadata(nil), f.items...), f.err
}

func (f *fakeIssues) ApplyIssueMetadata(context.Context, []worklogs.IssueMetadataPatch, bool) error {
	return f.err
}

func (f *fakePresets) List(context.Context, string, int) ([]presets.Preset, error) {
	return append([]presets.Preset(nil), f.items...), f.err
}
func (f *fakePresets) Create(_ context.Context, _ config.EffectiveConfig, input presets.CreateInput) (presets.Preset, error) {
	f.created = append(f.created, input)
	return presets.Preset{ID: "new", Name: input.Name, IssueKey: input.IssueKey, StartTime: input.StartTime, Description: input.Description, Revision: 1}, f.err
}
func (f *fakePresets) Update(_ context.Context, _ config.EffectiveConfig, _ string, input presets.PatchInput) (presets.Preset, error) {
	f.updated = append(f.updated, input)
	return presets.Preset{Name: *input.Name, Revision: input.ExpectedRevision + 1}, f.err
}
func (f *fakePresets) Delete(_ context.Context, name string, _ int64) (presets.DeleteResult, error) {
	f.deleted = append(f.deleted, name)
	return presets.DeleteResult{Name: name}, f.err
}
func (f *fakePresets) ApplyDraft(_ context.Context, _ config.EffectiveConfig, _ string, _ int64, input worklogs.AddInput) (worklogs.AddResult, error) {
	f.appliedDrafts = append(f.appliedDrafts, input)
	return worklogs.AddResult{Records: []worklogs.LocalWorklog{{ID: "from-preset"}}}, f.err
}

func (f *fakeTracker) Poll(context.Context) (bool, error) {
	changed := f.changed
	f.changed = false
	return changed, f.err
}
func (*fakeTracker) Close() error { return nil }

type fakeWorklogState struct {
	assignInputs    []worklogs.AssignInput
	assignErr       error
	movePreview     worklogs.MovePreview
	moveErr         error
	moves           []recordedMove
	items           []worklogs.LocalWorklog
	context         worklogs.ContextResult
	contextInputs   []worklogs.ContextInput
	addErr          error
	previewErr      error
	updateErr       error
	deleteErr       error
	addInputs       []worklogs.AddInput
	previewInputs   []worklogs.AddInput
	previewRecords  []worklogs.LocalWorklog
	metadata        map[string]worklogs.IssueMetadata
	issueTotals     map[string]int
	issueTotalErr   error
	issueTotalKeys  []string
	knownIssueKeys  []string
	knownIssueErr   error
	knownIssueCalls int
	usedIssues      []worklogs.UsedIssue
	usedIssueErr    error
	usedIssueCalls  []usedIssueCall
	issueDetails    map[string][]worklogs.IssueWorklogDescription
	issueDetailErr  error
	descriptions    map[string][]string
	descriptionErr  error
	descriptionKeys []string
	addRecords      []worklogs.LocalWorklog
	updates         []recordedUpdate
	deletes         []recordedDelete
	batchDeletes    []recordedBatchDelete
	batchDeleteErr  error
	trashItems      []worklogs.TrashRecord
	restoreErr      error
}

type usedIssueCall struct {
	mode   worklogs.IssueFindMode
	query  string
	limit  int
	offset int
}

type fakeWorklogQueries struct{ state *fakeWorklogState }

func (f *fakeWorklogQueries) List(_ context.Context, _ config.EffectiveConfig, filters worklogs.ListFilters) ([]worklogs.LocalWorklog, worklogs.EffectiveFilters, error) {
	items := []worklogs.LocalWorklog{}
	for _, item := range f.state.items {
		if !filters.Unassigned || item.IssueKey == "" {
			items = append(items, item)
		}
	}
	return items, worklogs.EffectiveFilters{Unassigned: filters.Unassigned}, nil
}

func (f *fakeWorklogQueries) LookupIDs(_ context.Context, ids []string) ([]worklogs.LocalWorklog, error) {
	items := []worklogs.LocalWorklog{}
	for _, id := range ids {
		for _, item := range f.state.items {
			if item.ID == id {
				items = append(items, item)
				break
			}
		}
	}
	return items, nil
}

func (f *fakeWorklogQueries) FindIssuesByWorklogText(_ context.Context, query string) ([]string, error) {
	keys := []string{}
	for key, items := range f.state.issueDetails {
		for _, item := range items {
			if strings.Contains(strings.ToLower(item.Description), strings.ToLower(strings.TrimSpace(query))) {
				keys = append(keys, key)
				break
			}
		}
	}
	return keys, f.state.usedIssueErr
}

func (f *fakeWorklogQueries) ActiveIssueTotalSeconds(_ context.Context, issueKey string) (int, error) {
	f.state.issueTotalKeys = append(f.state.issueTotalKeys, issueKey)
	return f.state.issueTotals[issueKey], f.state.issueTotalErr
}

func (f *fakeWorklogQueries) ListKnownIssueKeys(_ context.Context, _ string, _ int) ([]string, error) {
	f.state.knownIssueCalls++
	return append([]string(nil), f.state.knownIssueKeys...), f.state.knownIssueErr
}

func (f *fakeWorklogQueries) ListUsedIssues(_ context.Context, mode worklogs.IssueFindMode, query string, limit, offset int) ([]worklogs.UsedIssue, bool, error) {
	f.state.usedIssueCalls = append(f.state.usedIssueCalls, usedIssueCall{mode: mode, query: query, limit: limit, offset: offset})
	if f.state.usedIssueErr != nil {
		return nil, false, f.state.usedIssueErr
	}
	items := make([]worklogs.UsedIssue, 0)
	for _, item := range f.state.usedIssues {
		matches := mode == worklogs.IssueFindByPrefix && strings.HasPrefix(item.IssueKey, strings.ToUpper(query))
		if mode == worklogs.IssueFindByTitle {
			matches = strings.Contains(strings.ToLower(item.Title), strings.ToLower(query))
		}
		if mode == worklogs.IssueFindByDescription {
			for _, detail := range f.state.issueDetails[item.IssueKey] {
				if strings.Contains(strings.ToLower(detail.Description), strings.ToLower(query)) {
					matches = true
					break
				}
			}
			if query == "" {
				matches = true
			}
		}
		if matches {
			items = append(items, item)
		}
	}
	if offset >= len(items) {
		return []worklogs.UsedIssue{}, false, nil
	}
	items = items[offset:]
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	return append([]worklogs.UsedIssue(nil), items...), hasMore, nil
}

func (f *fakeWorklogQueries) ListIssueWorklogDescriptions(_ context.Context, issueKey string, limit, offset int) ([]worklogs.IssueWorklogDescription, bool, error) {
	if f.state.issueDetailErr != nil {
		return nil, false, f.state.issueDetailErr
	}
	items := f.state.issueDetails[issueKey]
	if offset >= len(items) {
		return []worklogs.IssueWorklogDescription{}, false, nil
	}
	items = items[offset:]
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	return append([]worklogs.IssueWorklogDescription(nil), items...), hasMore, nil
}

func (f *fakeWorklogQueries) ListRecentDescriptions(_ context.Context, issueKey string, _ int) ([]string, error) {
	f.state.descriptionKeys = append(f.state.descriptionKeys, issueKey)
	return append([]string(nil), f.state.descriptions[issueKey]...), f.state.descriptionErr
}

func (f *fakeWorklogQueries) Context(_ context.Context, _ config.EffectiveConfig, input worklogs.ContextInput) (worklogs.ContextResult, error) {
	f.state.contextInputs = append(f.state.contextInputs, input)
	return f.state.context, nil
}

func (f *fakeWorklogQueries) LookupIssueMetadata(_ context.Context, issueKeys []string) (map[string]worklogs.IssueMetadata, error) {
	items := make(map[string]worklogs.IssueMetadata)
	for _, key := range issueKeys {
		if item, ok := f.state.metadata[key]; ok {
			items[key] = item
		}
	}
	return items, nil
}

func (f *fakeWorklogQueries) PreviewAdd(_ context.Context, _ config.EffectiveConfig, input worklogs.AddInput) (worklogs.AddResult, error) {
	f.state.previewInputs = append(f.state.previewInputs, input)
	return worklogs.AddResult{DryRun: true, Records: append([]worklogs.LocalWorklog(nil), f.state.previewRecords...)}, f.state.previewErr
}

type recordedUpdate struct {
	id    string
	input worklogs.PatchInput
}

type recordedDelete struct {
	id       string
	revision int64
}

type recordedBatchDelete struct {
	filters  worklogs.ListFilters
	expected []worklogs.DeleteExpectation
}

type fakeWorklogMutations struct{ state *fakeWorklogState }

func (f *fakeWorklogMutations) Assign(_ context.Context, input worklogs.AssignInput, dry bool) (worklogs.AssignResult, error) {
	f.state.assignInputs = append(f.state.assignInputs, input)
	if f.state.assignErr != nil {
		return worklogs.AssignResult{}, f.state.assignErr
	}
	result := worklogs.AssignResult{DryRun: dry}
	for _, id := range input.IDs {
		for i, item := range f.state.items {
			if item.ID == id {
				item.IssueKey = input.IssueKey
				item.Revision++
				result.Records = append(result.Records, item)
				if !dry {
					f.state.items[i] = item
				}
				break
			}
		}
	}
	return result, nil
}

func (f *fakeWorklogMutations) Add(_ context.Context, _ config.EffectiveConfig, input worklogs.AddInput) (worklogs.AddResult, error) {
	f.state.addInputs = append(f.state.addInputs, input)
	return worklogs.AddResult{Records: append([]worklogs.LocalWorklog(nil), f.state.addRecords...)}, f.state.addErr
}

func (f *fakeWorklogMutations) Update(_ context.Context, _ config.EffectiveConfig, id string, input worklogs.PatchInput) (worklogs.LocalWorklog, error) {
	f.state.updates = append(f.state.updates, recordedUpdate{id: id, input: input})
	return worklogs.LocalWorklog{}, f.state.updateErr
}

func (f *fakeWorklogMutations) Delete(_ context.Context, id string, revision int64) (worklogs.DeleteResult, error) {
	f.state.deletes = append(f.state.deletes, recordedDelete{id: id, revision: revision})
	return worklogs.DeleteResult{}, f.state.deleteErr
}

func (f *fakeWorklogMutations) DeleteBatchExpected(_ context.Context, _ config.EffectiveConfig, filters worklogs.ListFilters, expected []worklogs.DeleteExpectation) (worklogs.DeleteBatchResult, error) {
	f.state.batchDeletes = append(f.state.batchDeletes, recordedBatchDelete{filters: filters, expected: append([]worklogs.DeleteExpectation(nil), expected...)})
	if f.state.batchDeleteErr != nil {
		return worklogs.DeleteBatchResult{}, f.state.batchDeleteErr
	}
	deleted := make([]worklogs.DeleteMapping, 0, len(expected))
	for _, item := range expected {
		deleted = append(deleted, worklogs.DeleteMapping{ID: item.ID})
	}
	return worklogs.DeleteBatchResult{Deleted: deleted}, nil
}

type fakeTrashService struct{ state *fakeWorklogState }

func (f *fakeTrashService) ListTrash(_ config.EffectiveConfig, _ worklogs.TrashFilters) ([]worklogs.TrashRecord, worklogs.EffectiveFilters, error) {
	return append([]worklogs.TrashRecord(nil), f.state.trashItems...), worklogs.EffectiveFilters{}, nil
}

func (f *fakeTrashService) RestoreTrash(_ context.Context, _ config.EffectiveConfig, id string) (worklogs.TrashRestoreItem, error) {
	return worklogs.TrashRestoreItem{TrashID: id}, f.state.restoreErr
}

func (f *fakeTrashService) RestoreTrashBatchExpected(_ context.Context, _ config.EffectiveConfig, _ worklogs.TrashFilters, ids []string) (worklogs.TrashRestoreResult, error) {
	items := make([]worklogs.TrashRestoreItem, len(ids))
	for i, id := range ids {
		items[i].TrashID = id
	}
	return worklogs.TrashRestoreResult{Items: items}, f.state.restoreErr
}

var ansiSequence = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func stripANSI(value string) string { return ansiSequence.ReplaceAllString(value, "") }

func testWorkspace(t *testing.T) (*workspace, dependencies) {
	t.Helper()
	now := time.Date(2026, 5, 21, 13, 42, 0, 0, time.UTC)
	state := &fakeWorklogState{}
	state.context.Summary = worklogs.ContextSummary{BookedSeconds: 84600, WorklogCount: 9}
	ws := &workspace{
		cfg: config.EffectiveConfig{
			Location: time.UTC, DayStart: "08:00", SQLitePath: "/tmp/workledger.db",
			File: config.FileConfig{Clockify: &config.ClockifyConfig{WorkspaceID: "workspace", UserID: "user", Auth: config.ClockifyAuthConfig{APIKey: "secret"}}},
		},
		worklogs:        &fakeWorklogQueries{state: state},
		mutations:       &fakeWorklogMutations{state: state},
		trash:           &fakeTrashService{state: state},
		presets:         &fakePresets{},
		issues:          &fakeIssues{},
		plans:           &fakePlans{},
		tracker:         &fakeTracker{},
		activityTracker: &fakeTracker{},
		sqlitePath:      "/tmp/workledger.db",
		close:           func() error { return nil },
	}
	deps := dependencies{
		status: fakeStatus{report: status.Report{Items: []status.Item{{Category: "local", Target: "config", Status: "ok"}}}},
		openWorkspace: func(context.Context) (*workspace, error) {
			return ws, nil
		},
		checkWritable: func(string, string) error { return nil },
		now:           func() time.Time { return now },
		noColor:       true,
		theme:         DefaultTheme(),
	}
	return ws, deps
}

func loadedWorklogRows(generation int, date time.Time, records []worklogs.LocalWorklog) worklogResultMsg {
	return worklogResultMsg{
		generation: generation,
		date:       date,
		context:    worklogs.ContextResult{Days: []worklogs.ContextDay{{Date: date.Format(time.DateOnly), Worklogs: records}}},
	}
}

func worklogState(ws *workspace) *fakeWorklogState {
	return ws.worklogs.(*fakeWorklogQueries).state
}

func testRows() []worklogs.LocalWorklog {
	return []worklogs.LocalWorklog{{
		ID: "row-1", IssueKey: "WL-1234", StartedAtUTC: time.Date(2026, 5, 21, 9, 0, 0, 0, time.UTC),
		DurationSeconds: 7200, Description: "Implement ledger export", Revision: 3,
	}}
}

func testResolvedSchedule(cfg config.EffectiveConfig, date time.Time, settings worklogs.ContextSettings) worklogs.ResolvedDaySchedule {
	cfg.DayStart = firstText(settings.DayStart, cfg.DayStart)
	cfg.DayEnd = firstText(settings.DayEnd, cfg.DayEnd)
	cfg.DailyLunch = worklogs.ScheduleWithoutLunch
	if settings.Lunch != nil {
		cfg.DailyLunch = settings.Lunch.Start + "-" + settings.Lunch.End
	}
	if settings.DailyMinimumQuotaSeconds != 0 {
		cfg.DailyMinimumQuotaSeconds = settings.DailyMinimumQuotaSeconds
	}
	return worklogs.DefaultDaySchedule(cfg, date)
}

func (m *model) setTestDaySettings(settings worklogs.ContextSettings) {
	m.dayContext.ResolvedDaySchedule = testResolvedSchedule(m.workspace.cfg, m.selectedDate, settings)
}

func (m *model) setTestDayLunch(lunch *worklogs.ContextLunch) {
	settings := m.dayContext.Settings
	settings.Lunch = lunch
	m.setTestDaySettings(settings)
}

func testWeekDays() []worklogs.ContextDay {
	days := make([]worklogs.ContextDay, 0, 7)
	for offset := 0; offset < 7; offset++ {
		date := time.Date(2026, 5, 18+offset, 0, 0, 0, 0, time.UTC)
		day := worklogs.ContextDay{Date: date.Format("2006-01-02")}
		switch offset {
		case 3:
			day.BookedSeconds = 2 * 3600
			day.Worklogs = []worklogs.LocalWorklog{{
				ID: "thu", IssueKey: "WL-1234", StartedAtUTC: date.Add(9 * time.Hour), DurationSeconds: 2 * 3600, Description: "Implement week view",
			}}
		case 4:
			day.BookedSeconds = 8 * 3600
			day.Worklogs = []worklogs.LocalWorklog{{
				ID: "fri", IssueKey: "WL-1256", StartedAtUTC: date.Add(8 * time.Hour), DurationSeconds: 8 * 3600, Description: "Verify weekly view",
			}}
			day.Collisions = []worklogs.ContextCollision{{Start: date.Add(9 * time.Hour), End: date.Add(10 * time.Hour)}}
		default:
			if offset < 5 {
				day.BookedSeconds = 7*3600 + 30*60
			}
		}
		days = append(days, day)
	}
	return days
}

func textKey(value string) tea.KeyPressMsg {
	runes := []rune(value)
	return tea.KeyPressMsg(tea.Key{Text: value, Code: runes[0]})
}

func specialKey(code rune) tea.KeyPressMsg { return tea.KeyPressMsg(tea.Key{Code: code}) }

func ctrlKey(code rune) tea.KeyPressMsg {
	return tea.KeyPressMsg(tea.Key{Code: code, Mod: tea.ModCtrl})
}

func mouseClick(x, y int, button tea.MouseButton) tea.MouseClickMsg {
	return tea.MouseClickMsg{X: x, Y: y, Button: button}
}

func resolvePreview(t *testing.T, m model, scheduled tea.Cmd) model {
	t.Helper()
	if scheduled == nil {
		t.Fatal("expected scheduled preview")
	}
	message := scheduled()
	ready, ok := message.(previewReadyMsg)
	if !ok {
		t.Fatalf("scheduled preview message = %T", message)
	}
	next, cmd := m.Update(ready)
	m = next.(model)
	if cmd == nil {
		t.Fatal("preview command was not started")
	}
	message = cmd()
	result, ok := message.(previewResultMsg)
	if !ok {
		t.Fatalf("preview result message = %T", message)
	}
	next, _ = m.Update(result)
	return next.(model)
}

func (f *fakeWorklogQueries) PreviewMove(_ context.Context, _ config.EffectiveConfig, _ string, _ int64) (worklogs.MovePreview, error) {
	return f.state.movePreview, f.state.moveErr
}
func (f *fakeWorklogMutations) Move(_ context.Context, _ config.EffectiveConfig, id string, revision int64, destination time.Time) (worklogs.LocalWorklog, error) {
	f.state.moves = append(f.state.moves, recordedMove{id, revision, destination})
	record := f.state.movePreview.Source
	record.StartedAtUTC = destination
	return record, f.state.updateErr
}

type recordedMove struct {
	id          string
	revision    int64
	destination time.Time
}

func (f *fakePresets) LookupID(_ context.Context, id string) (presets.Preset, error) {
	for _, p := range f.items {
		if p.ID == id {
			return p, f.err
		}
	}
	return presets.Preset{}, presets.ErrNotFound
}
