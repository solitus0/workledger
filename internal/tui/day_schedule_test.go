package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/solitus0/workledger/internal/config"
	"github.com/solitus0/workledger/internal/presets"
	"github.com/solitus0/workledger/internal/reconcile"
	sqlitestore "github.com/solitus0/workledger/internal/store/sqlite"
	"github.com/solitus0/workledger/internal/worklogs"
)

func TestDayScheduleEditorSharingAndStaleSave(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "ledger.db")
	store, _, err := sqlitestore.Bootstrap(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	other, err := sqlitestore.OpenExisting(path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	service, writer := worklogs.NewService(store), worklogs.NewService(other)
	ws, deps := testWorkspace(t)
	ws.schedules, ws.worklogs = service, service

	for _, view := range []worklogView{dayWorklogView, weekWorklogView, monthWorklogView} {
		m := newModel(ctx, deps, ws, nil)
		m.width, m.height = minimumWidth, minimumHeight
		m.worklogView = view
		if !m.canEditDaySchedule() {
			t.Fatalf("schedule action missing in view %v", view)
		}
		next, load := m.Update(textKey("s"))
		m = next.(model)
		if load == nil || m.scheduleForm == nil {
			t.Fatalf("s did not open the editor in %v", view)
		}
		next, _ = m.Update(load())
		m = next.(model)
		date := m.selectedDate.Format(time.DateOnly)
		if m.scheduleForm.saved.Date != date {
			t.Fatalf("loaded %s, expected %s", m.scheduleForm.saved.Date, date)
		}
		for _, noColor := range []bool{false, true} {
			m.deps.noColor = noColor
			m.colorReady = true
			rendered := m.render()
			if lipgloss.Width(rendered) != minimumWidth || lipgloss.Height(rendered) != minimumHeight {
				t.Fatalf("editor exceeds minimum viewport: %q", rendered)
			}
			for _, expected := range []string{"Edit day schedule", date, "Day start", "Day end", "Daily quota", "YAML default", "Ctrl+S", "Esc"} {
				if !strings.Contains(stripANSI(rendered), expected) {
					t.Errorf("editor omits %q with noColor=%t", expected, noColor)
				}
			}
		}

		if view != monthWorklogView {
			next, _ = m.Update(specialKey(tea.KeyEsc))
			if next.(model).scheduleForm != nil {
				t.Fatal("Esc did not close the editor")
			}
			continue
		}

		m.scheduleForm.inputs[scheduleStart].SetValue("10:00")
		override := "11:00"
		if _, err := writer.SetDaySchedule(ctx, ws.cfg, date, worklogs.DaySchedulePatch{
			DayStart: worklogs.ScheduleField[string]{Changed: true, Value: &override},
		}, nil); err != nil {
			t.Fatal(err)
		}
		next, save := m.Update(ctrlKey('s'))
		m = next.(model)
		next, _ = m.Update(save())
		m = next.(model)
		if !m.scheduleForm.stale || m.scheduleForm.inputs[scheduleStart].Value() != "10:00" {
			t.Fatalf("stale schedule lost its draft: %+v", m.scheduleForm)
		}
		_, actions := m.dialogActions()
		for _, action := range actions {
			if action.key == "ctrl+s" {
				t.Fatal("stale schedule offered Save in Actions")
			}
		}
		if _, retrySave := m.Update(ctrlKey('s')); retrySave != nil {
			t.Fatal("keyboard bypassed the stale schedule guard")
		}
		footer := stripANSI(m.renderFooter(minimumWidth))
		if !strings.Contains(footer, "Ctrl+R") || strings.Contains(footer, "Ctrl+S") {
			t.Fatalf("stale schedule footer offered the wrong actions: %s", footer)
		}

		next, load = m.Update(ctrlKey('r'))
		m = next.(model)
		next, _ = m.Update(load())
		m = next.(model)
		next, _ = m.Update(specialKey(tea.KeyTab))
		m = next.(model)
		next, _ = m.Update(specialKey(tea.KeyTab))
		m = next.(model)
		next, _ = m.Update(specialKey(tea.KeyLeft))
		m = next.(model)
		if m.scheduleForm.lunch != noLunch || m.scheduleForm.focus != scheduleLunchMode {
			t.Fatal("lunch controls did not cycle to No lunch")
		}
		next, _ = m.Update(specialKey(tea.KeyTab))
		m = next.(model)
		if m.scheduleForm.focus != scheduleQuota {
			t.Fatal("No lunch should skip both clock fields")
		}
		m.scheduleForm.inputs[scheduleQuota].SetValue("0h")
		next, save = m.Update(ctrlKey('s'))
		m = next.(model)
		next, refresh := m.Update(save())
		m = next.(model)
		if m.scheduleForm != nil || refresh == nil {
			t.Fatal("successful save did not close the editor and refresh")
		}
		next, _ = m.Update(refresh())
		m = next.(model)
		saved, err := writer.ShowDaySchedule(ctx, ws.cfg, date)
		if err != nil || saved.Effective.DayStart != "11:00" || saved.Effective.Lunch != nil ||
			m.dailyQuotaSeconds() != 0 || !m.dayContext.QuotaOverridden {
			t.Fatalf("shared schedule was not reflected in the TUI: %+#v, %v", saved, err)
		}
	}
}

func TestMonthAndWeekUseEachDateQuota(t *testing.T) {
	ws, deps := testWorkspace(t)
	deps.now = func() time.Time { return time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC) }
	m := newModel(context.Background(), deps, ws, nil)
	m.selectedDate = time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	for offset, quota := range []int{0, 1800, config.DefaultDailyMinimumQuota} {
		date := time.Date(2026, 12, 4+offset, 0, 0, 0, 0, time.UTC)
		schedule := worklogs.DefaultDaySchedule(ws.cfg, date)
		schedule.QuotaOverridden = offset < 2
		schedule.Settings.DailyMinimumQuotaSeconds = quota
		m.contextDays = append(m.contextDays, worklogs.ContextDay{Date: date.Format(time.DateOnly), ResolvedDaySchedule: schedule})
	}
	if empty, short := m.monthGaps(); empty != 1 || short != 0 {
		t.Fatalf("month gaps = %d empty, %d short", empty, short)
	}
	week := m.renderWeekWorkspace(100, 25)
	for _, want := range []string{"2026-12-04 0h        0 +0m", "2026-12-05 0h        0 -30m", "2026-12-06 0h        0 —"} {
		if !strings.Contains(week, want) {
			t.Fatalf("missing %q in Week:\n%s", want, week)
		}
	}
}

func TestDayNavigationUsesLoadedScheduleWhileRefreshing(t *testing.T) {
	ws, deps := testWorkspace(t)
	m := newModel(context.Background(), deps, ws, nil)
	m.width, m.height = minimumWidth, minimumHeight
	m.contextDays = testWeekDays()
	m.selectContextDate(m.selectedDate)
	for index := range m.contextDays {
		if m.contextDays[index].Date == "2026-05-22" {
			date, _ := time.ParseInLocation(time.DateOnly, m.contextDays[index].Date, ws.cfg.Location)
			m.contextDays[index].ResolvedDaySchedule = testResolvedSchedule(ws.cfg, date, worklogs.ContextSettings{Timezone: "UTC", DayStart: "10:00", DailyMinimumQuotaSeconds: 1800})
		}
	}
	next, _ := m.Update(textKey("l"))
	m = next.(model)
	if m.dayContext.Date != "2026-05-22" || m.dayContext.Settings.DayStart != "10:00" || m.dailyQuotaSeconds() != 1800 {
		t.Fatalf("navigation retained the previous schedule: %+v", m.dayContext)
	}
	next, _ = m.Update(textKey("l"))
	m = next.(model)
	if m.dayContext.Date != "2026-05-23" || m.dayContext.Settings.DayStart == "10:00" || m.dailyQuotaSeconds() != config.DefaultDailyMinimumQuota {
		t.Fatalf("missing day settings retained the previous schedule: %+v", m.dayContext)
	}
}

func dayScheduleFixture(t *testing.T) (model, *worklogs.Service) {
	t.Helper()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "ledger.db")
	store, _, err := sqlitestore.Bootstrap(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	tracker, err := store.NewExternalChangeTracker(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tracker.Close() })
	service := worklogs.NewService(store)
	ws, deps := testWorkspace(t)
	ws.schedules, ws.worklogs, ws.tracker, ws.sqlitePath = service, service, tracker, path
	ws.presets = presets.NewService(store)
	deps.checkWritable = sqlitestore.CheckWritable
	m := newModel(ctx, deps, ws, nil)
	m.width, m.height = 140, 38
	return m, service
}

func openScheduleFixture(t *testing.T, m model) model {
	t.Helper()
	next, cmd := m.Update(textKey("s"))
	if cmd == nil {
		t.Fatal("schedule editor did not open")
	}
	next, _ = next.(model).Update(cmd())
	return next.(model)
}

func TestDayScheduleSaveRechecksWritableLedger(t *testing.T) {
	m, service := dayScheduleFixture(t)
	m = openScheduleFixture(t, m)
	m.scheduleForm.inputs[scheduleStart].SetValue("10:00")
	path := m.workspace.sqlitePath
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	next, save := m.Update(ctrlKey('s'))
	next, _ = next.(model).Update(save())
	m = next.(model)
	if m.scheduleForm == nil || !strings.Contains(m.scheduleForm.err, "SQLite file is not writable") ||
		m.scheduleForm.inputs[scheduleStart].Value() != "10:00" {
		t.Fatalf("read-only save should fail and retain the draft: %+v", m.scheduleForm)
	}
	current, err := service.ShowDaySchedule(t.Context(), m.workspace.cfg, m.selectedDate.Format(time.DateOnly))
	if err != nil || current.Overrides.DayStart != nil {
		t.Fatalf("read-only save wrote an override: %+v, %v", current, err)
	}
}

func TestDayScheduleSaveDoesNotStaleNextWorklogEdit(t *testing.T) {
	m, service := dayScheduleFixture(t)
	date := m.selectedDate.Format(time.DateOnly)
	if _, err := service.Add(t.Context(), m.workspace.cfg, worklogs.AddInput{Started: date + "T10:00", Duration: "30m", Description: "Existing worklog"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.workspace.tracker.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	next, _ := m.Update(m.startWorklogLoad()())
	m = openScheduleFixture(t, next.(model))
	m.scheduleForm.inputs[scheduleStart].SetValue("09:00")
	next, save := m.Update(ctrlKey('s'))
	saved := save()
	// Poll observes the commit while the save result is still queued.
	pendingPoll := m.pollCmd()()
	next, refresh := next.(model).Update(saved)
	m = next.(model)
	if m.scheduleForm != nil || refresh == nil {
		t.Fatal("expected a successful schedule save with a pending refresh")
	}
	// The user can open a draft before the background refresh finishes.
	next, _ = m.Update(textKey("e"))
	m = next.(model)
	if m.form == nil || !m.form.editing {
		t.Fatal("existing worklog was unavailable for editing")
	}
	next, _ = m.Update(pendingPoll)
	m = next.(model)
	if m.form.stale {
		t.Fatal("own schedule save incorrectly marked a subsequent draft stale")
	}

	other, err := sqlitestore.OpenExisting(m.workspace.sqlitePath)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	override := "08:30"
	if _, err := worklogs.NewService(other).SetDaySchedule(t.Context(), m.workspace.cfg, date, worklogs.DaySchedulePatch{
		DayStart: worklogs.ScheduleField[string]{Changed: true, Value: &override},
	}, nil); err != nil {
		t.Fatal(err)
	}
	next, _ = m.Update(m.pollCmd()())
	if !next.(model).form.stale {
		t.Fatal("external schedule changes should still reach the edit guard")
	}
}

func TestPresetSavePreservesExternalSchedulePollOrdering(t *testing.T) {
	for _, pendingPoll := range []bool{false, true} {
		name := "poll after acknowledgment"
		if pendingPoll {
			name = "poll sampled before acknowledgment"
		}
		t.Run(name, func(t *testing.T) {
			m, _ := dayScheduleFixture(t)
			load := m.startWorklogLoad()
			m = settleAssignment(t, m, load)
			savedPreset, err := m.workspace.presets.Create(t.Context(), m.workspace.cfg, presets.CreateInput{
				Name: "local-preset", StartTime: "09:00", Duration: "30m", Description: "Created in this workspace",
			})
			if err != nil {
				t.Fatal(err)
			}
			other, err := sqlitestore.OpenExisting(m.workspace.sqlitePath)
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			date, override := m.selectedDate.Format(time.DateOnly), "10:00"
			if _, err := worklogs.NewService(other).SetDaySchedule(t.Context(), m.workspace.cfg, date, worklogs.DaySchedulePatch{
				DayStart: worklogs.ScheduleField[string]{Changed: true, Value: &override},
			}, nil); err != nil {
				t.Fatal(err)
			}
			var poll tea.Msg
			if pendingPoll {
				poll = m.pollCmd()()
			}
			next, refresh := m.Update(presetMutationResultMsg{kind: "added preset", item: savedPreset})
			m = next.(model)
			next, _ = m.Update(refresh())
			m = next.(model)
			if !pendingPoll {
				poll = m.pollCmd()()
			}
			next, reload := m.Update(poll)
			m = settleAssignment(t, next.(model), reload)
			if m.dayContext.Settings.DayStart != override {
				t.Fatalf("Worklogs kept %q after the external schedule commit", m.dayContext.Settings.DayStart)
			}
		})
	}
}

func TestPollDeliveredDuringPresetSaveRefreshesSchedule(t *testing.T) {
	m, _ := dayScheduleFixture(t)
	load := m.startWorklogLoad()
	m = settleAssignment(t, m, load)
	m.activeTab = presetsTab
	m.openPresetForm(nil)
	for index, value := range []string{"local-preset", "", "09:00", "30m", "Preset fixture"} {
		m.presetForm.inputs[index].SetValue(value)
	}
	next, save := m.Update(ctrlKey('s'))
	m = next.(model)
	if save == nil || !m.presetForm.saving {
		t.Fatal("preset save did not start")
	}
	saved := save()
	externalScheduleStart(t, m, "10:00")
	next, pollRefresh := m.Update(m.pollCmd()())
	next, saveRefresh := next.(model).Update(saved)
	m = settleAssignment(t, next.(model), tea.Batch(pollRefresh, saveRefresh))
	if m.presetForm != nil || m.dayContext.Settings.DayStart != "10:00" {
		t.Fatalf("preset acknowledgment lost the schedule refresh: %+v", m.dayContext.Settings)
	}
}

func TestPresetPollRefreshPreservesPendingPlanReview(t *testing.T) {
	for _, listFirst := range []bool{false, true} {
		name := "detail first"
		if listFirst {
			name = "list first"
		}
		t.Run(name, func(t *testing.T) {
			m, _ := dayScheduleFixture(t)
			m.activeTab = plansTab
			plans := m.workspace.plans.(*fakePlans)
			plans.items = []reconcile.ListEntry{{ID: "saved-plan", CreatedAt: m.selectedDate.Add(time.Hour)}}
			plans.plan = reconcile.Plan{ID: "saved-plan"}
			list := m.startPlanLoad()
			next, _ := m.Update(list())
			next, detail := next.(model).Update(actionKey("enter"))
			if detail == nil {
				t.Fatal("review did not start")
			}
			next, _ = next.(model).Update(textKey("4"))
			m = next.(model)
			m.openPresetForm(nil)
			for index, value := range []string{"local-preset", "", "09:00", "30m", "Preset fixture"} {
				m.presetForm.inputs[index].SetValue(value)
			}
			next, save := m.Update(ctrlKey('s'))
			m = next.(model)
			if save == nil {
				t.Fatal("preset save did not start")
			}
			saved := save()
			externalScheduleStart(t, m, "10:00")
			before := m.planListGen
			next, _ = m.Update(m.pollCmd()())
			m = next.(model)
			if m.planListGen == before {
				t.Fatal("external poll did not request a list refresh")
			}
			refreshedList := m.planListCmd(m.planListGen)()
			next, _ = m.Update(saved)
			m = next.(model)
			if listFirst {
				next, _ = m.Update(refreshedList)
				m = next.(model)
			}
			next, refreshedDetail := m.Update(detail())
			m = next.(model)
			if refreshedDetail == nil || m.plan != nil {
				t.Fatal("poll should request fresh detail for the pending review")
			}
			if !listFirst {
				next, _ = m.Update(refreshedList)
				m = next.(model)
			}
			next, _ = m.Update(refreshedDetail())
			m = next.(model)
			next, _ = m.Update(textKey("3"))
			m = next.(model)
			if m.activeTab != plansTab || m.plan == nil || m.plan.ID != "saved-plan" {
				t.Fatalf("the preset poll lost the pending review: %+v", m.plan)
			}
		})
	}
}

func TestCancelStaleAssignmentRefreshesSchedule(t *testing.T) {
	m, service := dayScheduleFixture(t)
	date := m.selectedDate.Format(time.DateOnly)
	added, err := service.Add(t.Context(), m.workspace.cfg, worklogs.AddInput{Started: date + "T09:00", Duration: "30m", Description: "Assignment fixture"})
	if err != nil {
		t.Fatal(err)
	}
	load := m.startWorklogLoad()
	m = settleAssignment(t, m, load)
	item := added.Records[0]
	m.worklogMarks = map[string]int64{item.ID: item.Revision}
	next, open := m.Update(textKey("b"))
	m = settleAssignment(t, next.(model), open)
	externalScheduleStart(t, m, "10:00")
	next, _ = m.Update(m.pollCmd()())
	m = next.(model)
	if m.worklogAssignment == nil || !m.worklogAssignment.stale {
		t.Fatal("external schedule change did not invalidate the draft")
	}
	next, refresh := m.Update(actionKey("esc"))
	m = settleAssignment(t, next.(model), refresh)
	if m.worklogAssignment != nil || m.dayContext.Settings.DayStart != "10:00" || m.worklogMarks[item.ID] != item.Revision {
		t.Fatalf("cancel did not refresh Worklogs and preserve the marked row: %+v", m.dayContext.Settings)
	}
}

func TestPendingPlanReviewReloadsAfterExternalDeliveryCommit(t *testing.T) {
	m, _ := dayScheduleFixture(t)
	writer, err := sqlitestore.OpenExisting(m.workspace.sqlitePath)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	ctx := t.Context()
	start := sqlitestore.RFC3339UTC(m.selectedDate)
	end := sqlitestore.RFC3339UTC(m.selectedDate.Add(time.Hour))
	if _, err := writer.DB().ExecContext(ctx, `INSERT INTO saved_plans
		(id, plan_direction, adapter_family, config_fingerprint, window_from_utc, window_to_utc, created_at, aggregate_status)
		VALUES('saved-plan', 'push', 'clockify', 'fixture', ?, ?, ?, 'ready')`, start, end, start); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.DB().ExecContext(ctx, `INSERT INTO saved_plan_items
		(id, plan_id, issue_key, plan_direction, target_adapter_family, window_from_utc, window_to_utc,
		 plan_status, planned_action, comparison_status, reason_code, reason_detail, payload_json,
		 content_hash, local_row_count, local_total_seconds, remote_row_count, remote_total_seconds)
		VALUES('scope', 'saved-plan', 'APP-1', 'push', 'clockify', ?, ?, 'ready', 'replace', 'remote_diff',
		       '', '', '[]', 'fixture', 0, 0, 0, 0)`, start, end); err != nil {
		t.Fatal(err)
	}
	m.activeTab = plansTab
	m.workspace.plans = reconcile.NewService(writer)
	list := m.startPlanLoad()
	next, _ := m.Update(list())
	next, read := next.(model).Update(actionKey("enter"))
	m = next.(model)
	if read == nil {
		t.Fatal("review did not start")
	}
	older := read().(planLoadResultMsg)
	if older.err != nil || len(older.plan.Items) != 1 || older.plan.Items[0].ExecutionState != "not_attempted" {
		t.Fatalf("initial review: %+v", older)
	}
	if _, err := writer.DB().ExecContext(ctx, `INSERT INTO delivery_attempts
		(id, plan_id, plan_item_id, attempt_state, message, created_at)
		VALUES('delivery', 'saved-plan', 'scope', 'succeeded', '', ?)`, end); err != nil {
		t.Fatal(err)
	}
	next, _ = m.Update(m.pollCmd()())
	m = next.(model)
	next, _ = m.Update(m.planListCmd(m.planListGen)())
	m = next.(model)
	if len(m.plans) != 1 || m.plans[0].ExecutionState != "succeeded" {
		t.Fatalf("list did not pick up the external delivery: %+v", m.plans)
	}
	next, reload := m.Update(older)
	m = next.(model)
	if reload == nil || m.plan != nil {
		t.Fatalf("pre-commit result opened instead of reloading the same review: %+v", m.plan)
	}
	next, _ = m.Update(reload())
	m = next.(model)
	if m.plan == nil || m.plan.ID != "saved-plan" || m.plan.ExecutionState != "succeeded" {
		t.Fatalf("pending review did not open with refreshed delivery state: %+v", m.plan)
	}
}

func TestCancelStaleEpicAssignmentRefreshesSchedule(t *testing.T) {
	m, _ := dayScheduleFixture(t)
	m.activeTab = issuesTab
	m.workspace.issues.(*fakeIssues).items = []worklogs.IssueMetadata{{IssueKey: "APP-1"}}
	issues := m.startIssueLoad()
	m = settleAssignment(t, m, issues)
	load := m.startWorklogLoad()
	m = settleAssignment(t, m, load)
	next, _ := m.Update(textKey("space"))
	next, _ = next.(model).Update(textKey("b"))
	m = next.(model)
	if m.epicAssignment == nil {
		t.Fatal("epic assignment did not open")
	}
	externalScheduleStart(t, m, "10:00")
	next, refresh := m.Update(m.pollCmd()())
	m = settleAssignment(t, next.(model), refresh)
	if !m.epicAssignment.stale {
		t.Fatal("external schedule change did not invalidate the draft")
	}
	next, reload := m.Update(actionKey("esc"))
	m = settleAssignment(t, next.(model), reload)
	if m.epicAssignment != nil || m.dayContext.Settings.DayStart != "10:00" || len(m.issueMarks) != 1 {
		t.Fatalf("cancel should refresh Worklogs and retain the selection: %+v", m.dayContext.Settings)
	}
}

func TestPollDuringReconcileRefreshesScheduleAfterCompletion(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
	}{
		{"no plan", nil},
		{"canceled", context.Canceled},
	} {
		t.Run(test.name, func(t *testing.T) {
			m, _ := dayScheduleFixture(t)
			load := m.startWorklogLoad()
			m = settleAssignment(t, m, load)
			m.planOperation = &planOperationState{kind: "plan.reconcile"}
			externalScheduleStart(t, m, "10:00")
			next, _ := m.Update(m.pollCmd()())
			m = next.(model)
			next, refresh := m.Update(planOperationResultMsg{kind: "plan.reconcile", err: test.err})
			m = settleAssignment(t, next.(model), refresh)
			if m.planOperation != nil || m.dayContext.Settings.DayStart != "10:00" {
				t.Fatalf("reconcile lost the schedule refresh: %+v", m.dayContext.Settings)
			}
		})
	}
}

func externalScheduleStart(t *testing.T, m model, start string) {
	t.Helper()
	other, err := sqlitestore.OpenExisting(m.workspace.sqlitePath)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	date := m.selectedDate.Format(time.DateOnly)
	if _, err = worklogs.NewService(other).SetDaySchedule(t.Context(), m.workspace.cfg, date, worklogs.DaySchedulePatch{
		DayStart: worklogs.ScheduleField[string]{Changed: true, Value: &start},
	}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestDaySchedulePollMarksOnlyTheEditedDateStale(t *testing.T) {
	m, _ := dayScheduleFixture(t)
	m = openScheduleFixture(t, m)
	m.scheduleForm.inputs[scheduleStart].SetValue("09:00")
	other, err := sqlitestore.OpenExisting(m.workspace.sqlitePath)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	writer := worklogs.NewService(other)
	for _, current := range []bool{false, true} {
		date := m.selectedDate
		if !current {
			date = date.AddDate(0, 0, 1)
		}
		override := "10:00"
		if _, err := writer.SetDaySchedule(t.Context(), m.workspace.cfg, date.Format(time.DateOnly), worklogs.DaySchedulePatch{
			DayStart: worklogs.ScheduleField[string]{Changed: true, Value: &override},
		}, nil); err != nil {
			t.Fatal(err)
		}
		next, commands := m.Update(m.pollCmd()())
		m = settleAssignment(t, next.(model), commands)
		if form := m.scheduleForm; form.stale != current || form.controls().save == current || form.inputs[scheduleStart].Value() != "09:00" {
			t.Fatalf("unexpected draft state after editing %s: %+v", date, form)
		}
	}
	if _, save := m.Update(ctrlKey('s')); save != nil {
		t.Fatal("stale schedule still accepts Save")
	}
}

func TestMonthVerticalNavigationKeepsWeekdayAcrossSkippedDate(t *testing.T) {
	ws, deps := testWorkspace(t)
	location, err := time.LoadLocation("Pacific/Apia")
	if err != nil {
		t.Fatal(err)
	}
	ws.cfg.Location = location
	deps.now = func() time.Time { return time.Date(2011, 12, 23, 12, 0, 0, 0, location) }
	m := newModel(t.Context(), deps, ws, nil)
	m.width, m.height, m.worklogView = 140, 38, monthWorklogView
	next, _ := m.Update(textKey("j"))
	m = next.(model)
	if got := m.selectedDate.Format(time.DateOnly); got != "2011-12-23" {
		t.Fatalf("down from Friday crossed into a different weekday or month: %s", got)
	}
	next, _ = m.Update(textKey("k"))
	if got := next.(model).selectedDate.Format(time.DateOnly); got != "2011-12-16" {
		t.Fatalf("up did not select the previous Friday: %s", got)
	}
}

func TestDayScheduleSavePreservesExternalCommitInSamePoll(t *testing.T) {
	m, _ := dayScheduleFixture(t)
	m = openScheduleFixture(t, m)
	m.scheduleForm.inputs[scheduleStart].SetValue("09:00")

	other, err := sqlitestore.OpenExisting(m.workspace.sqlitePath)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := presets.NewService(other).Create(t.Context(), m.workspace.cfg, presets.CreateInput{
		Name: "external-preset", StartTime: "09:00", Duration: "30m", Description: "Created outside the TUI",
	}); err != nil {
		t.Fatal(err)
	}

	next, save := m.Update(ctrlKey('s'))
	next, _ = next.(model).Update(save())
	m = next.(model)
	if m.scheduleForm != nil {
		t.Fatalf("schedule save failed: %+v", m.scheduleForm)
	}
	next, _ = m.Update(m.pollCmd()())
	if refreshed := next.(model); refreshed.presetGen <= m.presetGen {
		t.Fatal("the poll containing both commits did not refresh presets")
	}
}

func TestWorklogDateNavigationAcrossTimezoneTransitions(t *testing.T) {
	tests := []struct {
		name, zone, from, to, start, weekEnd string
	}{
		{"midnight DST jump", "America/Santiago", "2026-09-05", "2026-09-06", "01:00", "2026-09-06"},
		{"skipped date", "Pacific/Apia", "2011-12-29", "2011-12-31", "00:00", "2012-01-01"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			location, err := time.LoadLocation(test.zone)
			if err != nil {
				t.Fatal(err)
			}
			m, service := dayScheduleFixture(t)
			m.workspace.cfg.Location = location
			now, err := time.ParseInLocation(time.DateOnly+" 15:04", test.from+" 12:00", location)
			if err != nil {
				t.Fatal(err)
			}
			m.deps.now = func() time.Time { return now }
			start := "10:00"
			if _, err := service.SetDaySchedule(t.Context(), m.workspace.cfg, test.to, worklogs.DaySchedulePatch{
				DayStart: worklogs.ScheduleField[string]{Changed: true, Value: &start},
			}, nil); err != nil {
				t.Fatal(err)
			}
			for _, view := range []struct {
				mode     worklogView
				nextKey  string
				priorKey string
			}{
				{dayWorklogView, "l", "h"},
				{weekWorklogView, "j", "k"},
				{monthWorklogView, "l", "h"},
			} {
				current := newModel(t.Context(), m.deps, m.workspace, nil)
				current.width, current.height = m.width, m.height
				current.worklogView = view.mode
				loaded := current.worklogCmd(current.worklogGen, current.selectedDate)().(worklogResultMsg)
				if loaded.err != nil {
					t.Fatal(loaded.err)
				}
				if view.mode != monthWorklogView && loaded.context.Days[len(loaded.context.Days)-1].Date != test.weekEnd {
					t.Fatalf("week missed its final date: %+v", loaded.context.Filters)
				}
				next, _ := current.Update(loaded)
				next, _ = next.(model).Update(textKey(view.nextKey))
				current = next.(model)
				if date := current.selectedDate.Format(time.DateOnly + " 15:04"); date != test.to+" "+test.start ||
					current.dayContext.Date != test.to || current.dayContext.Settings.DayStart != start {
					t.Fatalf("view %v selected %s with schedule %+v, want %s at %s", view.mode, date, current.dayContext, test.to, test.start)
				}
				next, _ = current.Update(textKey(view.priorKey))
				if date := next.(model).selectedDate.Format(time.DateOnly); date != test.from {
					t.Fatalf("view %v selected %s navigating back, want %s", view.mode, date, test.from)
				}
			}
			now = now.Add(24 * time.Hour)
			today := newModel(t.Context(), m.deps, m.workspace, nil)
			if date := today.selectedDate.Format(time.DateOnly); date != test.to {
				t.Fatalf("startup selected %s, want today's date %s", date, test.to)
			}
		})
	}
}

func TestWeekNavigationRefreshesScheduleForNewSelection(t *testing.T) {
	ws, deps := testWorkspace(t)
	state := worklogState(ws)
	m := newModel(t.Context(), deps, ws, nil)
	m.width, m.height, m.worklogView = 120, 32, weekWorklogView
	m.contextDays = testWeekDays()
	m.selectContextDate(m.selectedDate)
	state.context.Days = testWeekDays()
	target := m.selectedDate.AddDate(0, 0, 1)
	for index := range state.context.Days {
		if state.context.Days[index].Date == target.Format(time.DateOnly) {
			date, _ := time.ParseInLocation(time.DateOnly, state.context.Days[index].Date, ws.cfg.Location)
			state.context.Days[index].ResolvedDaySchedule = testResolvedSchedule(ws.cfg, date, worklogs.ContextSettings{Timezone: "UTC", DayStart: "10:00", DayEnd: "16:00", DailyMinimumQuotaSeconds: 3600})
		}
	}
	oldLoad := m.startWorklogLoad()
	next, newLoad := m.Update(textKey("j"))
	m = next.(model)
	if newLoad == nil || !sameDay(m.selectedDate, target) {
		t.Fatal("moving within Week did not replace the pending refresh")
	}
	next, _ = m.Update(oldLoad())
	m = next.(model)
	if !m.worklogLoading {
		t.Fatal("previous date's result ended the replacement load")
	}
	next, _ = m.Update(newLoad())
	m = next.(model)
	if m.worklogLoading || m.dayContext.Settings.DayStart != "10:00" || m.dailyQuotaSeconds() != 3600 {
		t.Fatalf("new selection missed refreshed schedule: %+v", m.dayContext)
	}
}

func TestOpeningDayFromMonthKeepsSelectedScheduleWhileLoading(t *testing.T) {
	m := testMonthModel(t, time.Date(2026, 5, 21, 0, 0, 0, 0, time.UTC))
	m.width, m.height = 140, 38
	for index := range m.contextDays {
		if m.contextDays[index].Date == m.selectedDate.Format(time.DateOnly) {
			date, _ := time.ParseInLocation(time.DateOnly, m.contextDays[index].Date, m.workspace.cfg.Location)
			m.contextDays[index].ResolvedDaySchedule = testResolvedSchedule(m.workspace.cfg, date, worklogs.ContextSettings{Timezone: "UTC", DayStart: "10:00", DayEnd: "16:00"})
			m.contextDays[index].QuotaOverridden = true
			m.contextDays[index].Settings.DailyMinimumQuotaSeconds = 0
		}
	}
	m.selectContextDate(m.selectedDate)
	selected := m.selectedWorklogID()
	next, load := m.Update(specialKey(tea.KeyEnter))
	m = next.(model)
	if load == nil || !m.worklogLoading || m.worklogView != dayWorklogView ||
		m.dayContext.Settings.DayStart != "10:00" || m.selectedWorklogID() != selected ||
		!strings.Contains(stripANSI(m.render()), "0h target") {
		t.Fatalf("Day lost the loaded schedule or worklogs during the range reload: %+v", m.dayContext)
	}
}

func TestNoLunchDraftRendersTimelineWhenSavedLunchIsInvalid(t *testing.T) {
	m, service := dayScheduleFixture(t)
	date := m.selectedDate.Format(time.DateOnly)
	lunch := "16:00-16:30"
	if _, err := service.SetDaySchedule(t.Context(), m.workspace.cfg, date, worklogs.DaySchedulePatch{
		Lunch: worklogs.ScheduleField[string]{Changed: true, Value: &lunch},
	}, nil); err != nil {
		t.Fatal(err)
	}
	m.workspace.cfg.DayEnd = "15:00"
	next, _ := m.Update(m.startWorklogLoad()())
	m = next.(model)
	if m.dayContext.ScheduleIssue == nil {
		t.Fatal("expected invalid lunch after a YAML change")
	}
	m.openAddForm()
	m.form.inputs[durationInput].SetValue("30m")
	next, _ = m.Update(ctrlKey('l'))
	m = next.(model)
	next, _ = m.Update(m.previewCmd(m.form.previewGeneration)())
	m = next.(model)
	if len(m.form.previewRecords) != 1 || m.form.previewError != "" {
		t.Fatalf("no-lunch preview failed: %s", m.form.previewError)
	}
	view := stripANSI(m.render())
	if strings.Contains(view, "Workday unavailable") || strings.Contains(view, "╱ lunch") || !strings.Contains(view, "░ proposed") {
		t.Fatalf("timeline diverged from the no-lunch preview:\n%s", view)
	}
}

func TestPlacementPreviewUsesScheduleAndBookingsFromTheSameRead(t *testing.T) {
	for _, mode := range []placementMode{fitPlacement, fillPlacement} {
		t.Run(mode.String(), func(t *testing.T) {
			m, _ := dayScheduleFixture(t)
			load := m.startWorklogLoad()
			m = settleAssignment(t, m, load)
			date := m.selectedDate.Format(time.DateOnly)
			if m.dayContext.Settings.DayStart != "08:00" || m.dayContext.BookedSeconds != 0 {
				t.Fatalf("unexpected initial browsing day: %+v", m.dayContext)
			}
			m.openAddForm()
			m.form.placement = mode
			m.form.inputs[durationInput].SetValue("30m")
			m.schedulePreview()

			other, err := sqlitestore.OpenExisting(m.workspace.sqlitePath)
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			start, quota := "10:00", 0
			external := worklogs.NewService(other)
			if _, err := external.SetDaySchedule(t.Context(), m.workspace.cfg, date, worklogs.DaySchedulePatch{
				DayStart:     worklogs.ScheduleField[string]{Changed: true, Value: &start},
				QuotaSeconds: worklogs.ScheduleField[int]{Changed: true, Value: &quota},
			}, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := external.Add(t.Context(), m.workspace.cfg, worklogs.AddInput{
				Started: date + "T10:00", Duration: "30m", Description: "Externally booked",
			}); err != nil {
				t.Fatal(err)
			}

			next, _ := m.Update(m.previewCmd(m.form.previewGeneration)())
			m = next.(model)
			view := stripANSI(m.render())
			for _, text := range []string{"10:00", "10:30–11:00", "30m logged / 0h target", "1h total · 1h over daily target"} {
				if !strings.Contains(view, text) {
					t.Fatalf("preview missed %q while browsing still has the old snapshot:\n%s", text, view)
				}
			}
			if m.dayContext.Settings.DayStart != "08:00" || m.dayContext.BookedSeconds != 0 {
				t.Fatalf("preview overwrote the browsing snapshot: %+v", m.dayContext)
			}
		})
	}
}

func TestAutomaticSaveRefreshesPreviewWhenNoSlotRemains(t *testing.T) {
	m, service := dayScheduleFixture(t)
	m.workspace.mutations = service
	date := m.selectedDate.Format(time.DateOnly)
	end, lunch := "09:00", worklogs.ScheduleWithoutLunch
	if _, err := service.SetDaySchedule(t.Context(), m.workspace.cfg, date, worklogs.DaySchedulePatch{
		DayEnd: worklogs.ScheduleField[string]{Changed: true, Value: &end},
		Lunch:  worklogs.ScheduleField[string]{Changed: true, Value: &lunch},
	}, nil); err != nil {
		t.Fatal(err)
	}
	m.openAddForm()
	m.form.inputs[durationInput].SetValue("30m")
	m.form.inputs[descriptionInput].SetValue("Keep this draft")
	m.schedulePreview()
	next, _ := m.Update(m.previewCmd(m.form.previewGeneration)())
	m = next.(model)
	if len(m.form.previewRecords) != 1 {
		t.Fatalf("initial preview: %s", m.form.previewError)
	}

	other, err := sqlitestore.OpenExisting(m.workspace.sqlitePath)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := worklogs.NewService(other).Add(t.Context(), m.workspace.cfg, worklogs.AddInput{
		Started: date + "T08:00", Duration: "1h", Description: "External booking",
	}); err != nil {
		t.Fatal(err)
	}
	next, save := m.Update(ctrlKey('s'))
	m = next.(model)
	if save == nil {
		t.Fatal("automatic save did not start")
	}
	next, refresh := m.Update(save())
	m = next.(model)
	if m.form == nil || refresh == nil || !m.form.previewLoading || len(m.form.previewRecords) != 0 ||
		m.form.inputs[descriptionInput].Value() != "Keep this draft" {
		t.Fatal("rejected save did not invalidate the proposal and keep the draft")
	}
	next, _ = m.Update(m.previewCmd(m.form.previewGeneration)())
	m = next.(model)
	if m.form.previewLoading || len(m.form.previewRecords) != 0 || !m.form.previewOvertimeAvailable {
		t.Fatalf("updated preview did not report exhausted regular slots: %+v", m.form)
	}
	if view := stripANSI(m.renderPlacementInspector(64, 24)); !strings.Contains(view, "No eligible placement is available") {
		t.Fatalf("the inspector hid the updated placement error:\n%s", view)
	}
	rows, _, err := service.List(t.Context(), m.workspace.cfg, worklogs.ListFilters{From: date, To: date})
	if err != nil || len(rows) != 1 || rows[0].Description != "External booking" {
		t.Fatalf("stale draft changed worklogs: %+v, %v", rows, err)
	}
}
