package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/solitus0/workledger/internal/config"
	"github.com/solitus0/workledger/internal/progress"
	"github.com/solitus0/workledger/internal/reconcile"
	"github.com/solitus0/workledger/internal/worklogs"
)

const planListLimit = 100

type planWindowMode int

const (
	planDayWindow planWindowMode = iota
	planWeekWindow
	planCustomWindow
)

type planFormState struct {
	direction    string
	window       planWindowMode
	targets      []reconcile.ReconcileTarget
	targetIndex  int // -1 selects every valid target.
	profiles     []string
	profileIndex int // -1 uses automatic profile selection.
	dateInputs   [2]textinput.Model
	dateFocus    int
	errorText    string
}

type planOperationState struct {
	kind     string
	planID   string
	cancel   context.CancelFunc
	progress progress.Event
}

type planDateRange struct{ first, last time.Time }

type planListResultMsg struct {
	generation int
	items      []reconcile.ListEntry
	err        error
}

type planLoadResultMsg struct {
	generation int
	plan       reconcile.Plan
	err        error
}

type planProgressMsg struct {
	event progress.Event
	ch    <-chan progress.Event
}

type planProgressClosedMsg struct{}

type planOperationResultMsg struct {
	kind      string
	planID    string
	reconcile reconcile.ReconcileResult
	apply     reconcile.ApplyResult
	err       error
}

type tuiProgressReporter struct {
	ch chan<- progress.Event
}

func (r tuiProgressReporter) Start(event progress.Event)  { r.send(event) }
func (r tuiProgressReporter) Event(event progress.Event)  { r.send(event) }
func (r tuiProgressReporter) Finish(event progress.Event) { r.send(event) }
func (r tuiProgressReporter) send(event progress.Event) {
	select {
	case r.ch <- event:
	default:
	}
}

func (m *model) startPlanLoad() tea.Cmd {
	if m.workspace == nil || m.workspace.plans == nil {
		return nil
	}
	m.deferredRefresh &^= refreshPlans
	dates := m.currentPlanListRange()
	if dates != m.planListRange {
		m.planListRange = dates
		m.plans = nil
		m.planSelected = 0
		m.plan = nil
		m.planItemSelected = 0
		m.cancelPlanDetailLoad()
	}
	m.planListGen++
	m.planLoading = true
	return m.planListCmd(m.planListGen)
}

func (m model) currentPlanListRange() planDateRange {
	date := worklogs.CivilDate(m.selectedDate)
	if m.planListView == planWeekListView {
		first, last := weekBounds(date)
		return planDateRange{first, last}
	}
	return planDateRange{date, date}
}

func (m model) planListCmd(generation int) tea.Cmd {
	if m.workspace == nil || m.workspace.plans == nil {
		return nil
	}
	service := m.workspace.plans
	dates := m.currentPlanListRange()
	location := m.workspace.cfg.Location
	return func() tea.Msg {
		window, err := worklogs.LocalDateWindow(dates.first, dates.last, location)
		if err != nil {
			return planListResultMsg{generation: generation, err: err}
		}
		items, err := service.ListPlansInCreatedWindow(window, planListLimit)
		return planListResultMsg{generation: generation, items: items, err: err}
	}
}

func (m *model) startSelectedPlanLoad() tea.Cmd {
	if m.workspace == nil || m.workspace.plans == nil {
		return nil
	}
	if m.plan != nil {
		return m.startPlanDetailLoad(m.plan.ID)
	}
	if selected := m.selectedPlanEntry(); selected != nil {
		return m.startPlanDetailLoad(selected.ID)
	}
	return nil
}

func (m *model) startPlanDetailLoad(id string) tea.Cmd {
	m.deferredRefresh &^= refreshPlanReview
	m.planDetailGen++
	m.pendingPlanID = id
	m.planDetailDirty = false
	service, generation := m.workspace.plans, m.planDetailGen
	return func() tea.Msg {
		plan, err := service.LoadPlan(id)
		return planLoadResultMsg{generation: generation, plan: plan, err: err}
	}
}

func (m *model) cancelPlanDetailLoad() {
	m.deferredRefresh &^= refreshPlanReview
	m.planDetailGen++
	m.pendingPlanID = ""
	m.planDetailDirty = false
}

func (m *model) invalidatePlanReview() {
	if m.pendingPlanID != "" {
		m.planDetailDirty = true
	} else if m.plan != nil {
		m.deferredRefresh |= refreshPlanReview
	}
}

func (m model) applyPlanDetail(msg planLoadResultMsg) (tea.Model, tea.Cmd) {
	if msg.generation != m.planDetailGen {
		return m, nil
	}
	if m.planDetailDirty {
		return m, m.startPlanDetailLoad(m.pendingPlanID)
	}
	m.pendingPlanID = ""
	if msg.err != nil {
		m.setNotice(noticeError, msg.err.Error())
		return m, nil
	}
	selectedScopeID := ""
	if m.plan != nil && m.plan.ID == msg.plan.ID {
		if item := m.selectedPlanItem(); item != nil {
			selectedScopeID = item.ID
		}
	}
	m.plan = &msg.plan
	m.planItemSelected = 0
	for index, item := range m.visiblePlanItems() {
		if item.ID == selectedScopeID {
			m.planItemSelected = index
			break
		}
	}
	if m.planOperation != nil {
		return m, nil
	}
	return m, m.startPlanLoad()
}

func (m *model) openPlanForm() {
	m.cancelPlanDetailLoad()
	targets := m.resolvePlanTargets("push")
	from := m.searchInput("YYYY-MM-DD")
	from.Prompt = ""
	from.Placeholder = "YYYY-MM-DD"
	from.SetValue(m.selectedDate.Format("2006-01-02"))
	to := m.searchInput("YYYY-MM-DD")
	to.Prompt = ""
	to.Placeholder = "YYYY-MM-DD"
	to.SetValue(m.selectedDate.Format("2006-01-02"))
	m.planForm = &planFormState{direction: "push", window: planDayWindow, targets: targets, targetIndex: -1, profileIndex: -1, dateInputs: [2]textinput.Model{from, to}}
	m.resizePlanInputs()
	m.rememberDraft()
}

func (m model) resolvePlanTargets(direction string) []reconcile.ReconcileTarget {
	if m.workspace == nil {
		return nil
	}
	selection, err := reconcile.ResolveSelection(m.workspace.cfg, reconcile.SelectionRequest{Direction: direction})
	if err != nil {
		return nil
	}
	return selection.Targets
}

func (m model) updatePlanForm(msg tea.Msg) (tea.Model, tea.Cmd) {
	keyMsg, isKey := msg.(tea.KeyPressMsg)
	if !isKey {
		return m, nil
	}
	key := keyMsg.String()
	switch key {
	case "f2":
		m.openDetails("Draft details", m.draftDetails())
		return m, nil

	case "esc":
		return m.cancelDraft()
	case "p":
		m.planForm.direction = "push"
		m.planForm.targets = m.resolvePlanTargets("push")
		m.planForm.targetIndex = -1
		m.resetPlanProfiles()
	case "u":
		m.planForm.direction = "pull"
		m.planForm.targets = m.resolvePlanTargets("pull")
		m.planForm.targetIndex = -1
		m.resetPlanProfiles()
	case "d":
		m.planForm.window = planDayWindow
		m.planForm.errorText = ""
		m.blurPlanDateInputs()
	case "w":
		m.planForm.window = planWeekWindow
		m.planForm.errorText = ""
		m.blurPlanDateInputs()
	case "c":
		m.planForm.window = planCustomWindow
		m.planForm.errorText = ""
		m.focusPlanDateInput()
	case "tab", "shift+tab", "up", "down":
		if m.planForm.window == planCustomWindow {
			m.planForm.dateInputs[m.planForm.dateFocus].Blur()
			m.planForm.dateFocus = 1 - m.planForm.dateFocus
			m.focusPlanDateInput()
		}
	case "x":
		if len(m.planForm.targets) > 0 {
			m.planForm.targetIndex++
			if m.planForm.targetIndex >= len(m.planForm.targets) {
				m.planForm.targetIndex = -1
			}
			m.resetPlanProfiles()
		}
	case "v":
		if len(m.planForm.profiles) > 0 {
			m.planForm.profileIndex++
			if m.planForm.profileIndex >= len(m.planForm.profiles) {
				m.planForm.profileIndex = -1
			}
		}
	case "enter", "ctrl+s":
		if len(m.planForm.targets) == 0 {
			m.setNotice(noticeWarning, "no valid reconcile targets are configured")
			return m, nil
		}
		if _, _, err := m.planFormWindow(); err != nil {
			m.planForm.errorText = err.Error()
			if m.planForm.window == planCustomWindow {
				m.planForm.dateFocus = 0
				if _, err := time.Parse(time.DateOnly, strings.TrimSpace(m.planForm.dateInputs[0].Value())); err == nil {
					m.planForm.dateFocus = 1
				}
				m.focusPlanDateInput()
			}
			return m, nil
		}
		m.planForm.errorText = ""
		m.overlay = reconcilePlanOverlay
	default:
		if m.planForm.window == planCustomWindow {
			input := m.planForm.dateInputs[m.planForm.dateFocus]
			updated, cmd := input.Update(keyMsg)
			if updated.Value() != input.Value() {
				m.planForm.errorText = ""
			}
			m.planForm.dateInputs[m.planForm.dateFocus] = updated
			return m, cmd
		}
	}
	return m, nil
}

func (m *model) focusPlanDateInput() {
	if m.planForm == nil {
		return
	}
	for index := range m.planForm.dateInputs {
		m.planForm.dateInputs[index].Blur()
	}
	m.planForm.dateInputs[m.planForm.dateFocus].Focus()
}

func (m *model) blurPlanDateInputs() {
	if m.planForm == nil {
		return
	}
	for index := range m.planForm.dateInputs {
		m.planForm.dateInputs[index].Blur()
	}
}

func (m *model) resetPlanProfiles() {
	if m.planForm == nil {
		return
	}
	m.planForm.profiles = nil
	m.planForm.profileIndex = -1
	if m.planForm.direction != "push" || m.planForm.targetIndex < 0 || m.planForm.targetIndex >= len(m.planForm.targets) {
		return
	}
	target := m.planForm.targets[m.planForm.targetIndex]
	var profiles map[string]config.JiraRouteProfile
	switch target.AdapterFamily {
	case "jira-cloud":
		if cfg := m.workspace.cfg.File.JiraCloud; cfg != nil {
			if instance, ok := cfg.Instances[target.Instance]; ok && instance.Routing != nil {
				profiles = instance.Routing.Profiles
			}
		}
	case "jira-data-center":
		if cfg := m.workspace.cfg.File.JiraData; cfg != nil {
			if instance, ok := cfg.Instances[target.Instance]; ok && instance.Routing != nil {
				profiles = instance.Routing.Profiles
			}
		}
	}
	for name := range profiles {
		m.planForm.profiles = append(m.planForm.profiles, name)
	}
	sort.Strings(m.planForm.profiles)
}

func (m model) updatePlans(key string) (tea.Model, tea.Cmd) {
	if m.planOperation != nil {
		if key == "esc" {
			m.planOperation.cancel()
			m.setNotice(noticeInfo, "canceling plan operation…")
		}
		return m, nil
	}
	if m.plan != nil {
		switch key {
		case "enter":
			if item := m.selectedPlanItem(); item != nil {
				m.openDetails("Scope details", m.renderPlanScopeDetails(*item))
			}
		case "esc":
			m.cancelPlanDetailLoad()
			m.plan = nil
			m.planItemSelected = 0
		case "up", "k":
			m.planItemSelected = max(0, m.planItemSelected-1)
		case "down", "j":
			m.planItemSelected = min(max(0, len(m.visiblePlanItems())-1), m.planItemSelected+1)
		case "a":
			m.planShowAll = !m.planShowAll
			m.planItemSelected = clampIndex(m.planItemSelected, len(m.visiblePlanItems()))
		case "r":
			return m, m.startSelectedPlanLoad()
		case "A":
			review := m.plan.ReviewExecution("not_attempted")
			if review.ScopeCount == 0 {
				m.setNotice(noticeInfo, "this plan has no unapplied ready scopes")
				return m, nil
			}
			m.planConfirmation = &review
			m.overlay = applyPlanOverlay
		case "f":
			review := m.plan.ReviewExecution("failed")
			if review.ScopeCount == 0 {
				m.setNotice(noticeInfo, "this plan has no failed ready scopes")
				return m, nil
			}
			m.planConfirmation = &review
			m.overlay = retryFailedPlanOverlay
		case "u":
			review := m.plan.ReviewExecution("uncertain")
			if review.ScopeCount == 0 {
				m.setNotice(noticeInfo, "this plan has no uncertain ready scopes")
				return m, nil
			}
			m.planConfirmation = &review
			m.overlay = retryUncertainPlanOverlay
		}
		return m, nil
	}

	switch key {
	case "d":
		if m.planListView == planDayListView {
			return m, nil
		}
		m.planListView = planDayListView
		return m, m.startPlanLoad()
	case "w":
		if m.planListView == planWeekListView {
			return m, nil
		}
		m.planListView = planWeekListView
		return m, m.startPlanLoad()
	case "up", "k":
		m.planSelected = max(0, m.planSelected-1)
	case "down", "j":
		m.planSelected = min(max(0, len(m.plans)-1), m.planSelected+1)
	case "left", "h":
		days := -1
		if m.planListView == planWeekListView {
			days = -7
		}
		m.selectedDate = m.shiftSelectedDate(days)
		return m, m.refreshCmd(refreshDateData)
	case "right", "l":
		days := 1
		if m.planListView == planWeekListView {
			days = 7
		}
		m.selectedDate = m.shiftSelectedDate(days)
		return m, m.refreshCmd(refreshDateData)
	case "t":
		m.selectedDate = beginningOfDay(m.deps.now(), m.workspace.cfg.Location)
		return m, m.refreshCmd(refreshDateData)
	case "enter":
		return m, m.startSelectedPlanLoad()
	case "esc":
		m.cancelPlanDetailLoad()
	case "n":
		m.openPlanForm()
	case "r":
		return m, m.startPlanLoad()
	}
	return m, nil
}

func (m *model) startPlanOperation(kind, retryScope string) tea.Cmd {
	m.cancelPlanDetailLoad()
	ctx, cancel := context.WithCancel(m.ctx)
	progressCh := make(chan progress.Event, 32)
	planID, token := "", ""
	if m.planConfirmation != nil {
		planID, token = m.planConfirmation.PlanID, m.planConfirmation.Token
	} else if m.plan != nil {
		planID = m.plan.ID
	}
	m.planOperation = &planOperationState{kind: kind, planID: planID, cancel: cancel}
	operation := m.planOperationCmd(ctx, kind, retryScope, planID, token, progressCh)
	m.planConfirmation = nil
	summary := planID
	if kind == "plan.reconcile" && m.planForm != nil {
		summary = m.planForm.direction + " · " + m.planFormWindowLabel()
	}
	return tea.Batch(m.beginActivity(kind, summary, operation), waitPlanProgressCmd(progressCh))
}

func (m model) applyPlanOperationResult(msg planOperationResultMsg) (tea.Model, tea.Cmd) {
	if operation := m.planOperation; operation != nil && operation.cancel != nil {
		operation.cancel()
	}
	m.planOperation = nil
	m.planForm = nil
	if msg.kind != "plan.reconcile" {
		title, content := planExecutionResultDetails(msg)
		m.openDetails(title, content)
		return m, tea.Batch(m.startPlanDetailLoad(msg.planID), m.refreshCmd(refreshWorklogs|refreshTrash|refreshIssues))
	}
	if msg.err != nil {
		title := "Plan operation failed"
		if errors.Is(msg.err, context.Canceled) {
			title = "Plan operation canceled"
		}
		m.openDetails(title, planOperationErrorMessage(msg.err))
		if msg.planID != "" {
			return m, m.startPlanDetailLoad(msg.planID)
		}
		return m, m.startPlanLoad()
	}
	if msg.reconcile.Plan == nil {
		if noPlan := msg.reconcile.NoPlan; noPlan != nil {
			details := "Remote and local worklogs already match."
			if noPlan.Reason == "no_matching_routes" {
				details = "No worklogs matched the selected routes."
			}
			if noPlan.SkippedUnassignedCount > 0 {
				details += fmt.Sprintf("\n\nSkipped %d unassigned worklogs (%s).", noPlan.SkippedUnassignedCount, formatDuration(noPlan.SkippedUnassignedSeconds))
			}
			m.openDetails("No reconcile plan created", details)
		}
		return m, m.startPlanLoad()
	}
	plan := msg.reconcile.Plan
	if failures := planReconcileFailures(msg.reconcile); len(failures) > 0 {
		m.openDetails("Plan saved with inspection failures", "Review this saved plan before applying. No worklogs were changed.\n\n"+strings.Join(failures, "\n\n"))
	} else {
		m.setNotice(noticeSuccess, "saved reconcile plan created; review it before applying")
		if plan.SkippedUnassignedCount > 0 {
			m.setNotice(noticeInfo, fmt.Sprintf("Plan saved · skipped %d unassigned worklogs (%s)", plan.SkippedUnassignedCount, formatDuration(plan.SkippedUnassignedSeconds)))
		}
	}
	externallyChanged := m.deferredRefresh&refreshPlans != 0
	list := m.startPlanLoad()
	if externallyChanged {
		m.plan = nil
		return m, tea.Batch(list, m.startPlanDetailLoad(plan.ID))
	}
	m.plan = plan
	m.planItemSelected = 0
	return m, list
}

func (m model) planOperationCmd(ctx context.Context, kind, retryScope, planID, token string, progressCh chan progress.Event) tea.Cmd {
	service, cfg := m.workspace.plans, m.workspace.cfg
	var request reconcile.ReconcileRequest
	if m.planForm != nil {
		request = m.planReconcileRequest()
	}
	return func() tea.Msg {
		defer close(progressCh)
		reporter := tuiProgressReporter{ch: progressCh}
		switch kind {
		case "plan.reconcile":
			result, err := service.Reconcile(ctx, cfg, request, reconcile.PlanOptions{Reporter: reporter})
			return planOperationResultMsg{kind: kind, reconcile: result, err: err}
		case "plan.apply":
			result, err := service.ApplyPlan(ctx, cfg, planID, reconcile.ApplyOptions{Reporter: reporter, ReviewToken: token})
			return planOperationResultMsg{kind: kind, planID: planID, apply: result, err: err}
		default:
			result, err := service.RetryPlan(ctx, cfg, planID, retryScope, reconcile.ApplyOptions{Reporter: reporter, ReviewToken: token})
			return planOperationResultMsg{kind: kind, planID: planID, apply: result, err: err}
		}
	}
}

func waitPlanProgressCmd(ch <-chan progress.Event) tea.Cmd {
	return func() tea.Msg {
		event, ok := <-ch
		if !ok {
			return planProgressClosedMsg{}
		}
		return planProgressMsg{event: event, ch: ch}
	}
}

func (m model) planReconcileRequest() reconcile.ReconcileRequest {
	from, to, _ := m.planFormWindow()
	request := reconcile.ReconcileRequest{Direction: m.planForm.direction, WindowFrom: from.UTC(), WindowTo: to.UTC()}
	if m.planForm.targetIndex >= 0 && m.planForm.targetIndex < len(m.planForm.targets) {
		target := m.planForm.targets[m.planForm.targetIndex]
		request.Adapters = []string{target.AdapterFamily}
		request.Instances = []string{target.Instance}
	}
	if m.planForm.profileIndex >= 0 && m.planForm.profileIndex < len(m.planForm.profiles) {
		request.RouteProfile = m.planForm.profiles[m.planForm.profileIndex]
	}
	return request
}

func (m model) planFormDates() (planDateRange, error) {
	first := worklogs.CivilDate(m.selectedDate)
	last := first
	if m.planForm != nil && m.planForm.window == planWeekWindow {
		first, last = weekBounds(first)
	}
	if m.planForm != nil && m.planForm.window == planCustomWindow {
		from, fromErr := time.Parse(time.DateOnly, strings.TrimSpace(m.planForm.dateInputs[0].Value()))
		to, toErr := time.Parse(time.DateOnly, strings.TrimSpace(m.planForm.dateInputs[1].Value()))
		if fromErr != nil || toErr != nil {
			return planDateRange{}, errors.New("custom plan dates must use YYYY-MM-DD")
		}
		if to.Before(from) {
			from, to = to, from
		}
		first, last = from, to
	}
	return planDateRange{first, last}, nil
}

func (m model) planFormWindow() (time.Time, time.Time, error) {
	dates, err := m.planFormDates()
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	span, err := worklogs.ContinuousLocalDateSpan(dates.first, dates.last, m.workspace.cfg.Location)
	var split worklogs.SplitLocalDateWindowError
	if errors.As(err, &split) {
		return time.Time{}, time.Time{}, fmt.Errorf("a clock rollback splits the plan window. Try Custom from %s to %s",
			split.First.Format(time.DateOnly), split.Last.Format(time.DateOnly))
	}
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	return span.Start, span.End.Add(-time.Nanosecond), nil
}

func (m model) planFormWindowLabel() string {
	dates, err := m.planFormDates()
	if err != nil {
		return "invalid custom range"
	}
	if dates.first != dates.last {
		return dates.first.Format(time.DateOnly) + "–" + dates.last.Format(time.DateOnly)
	}
	return dates.first.Format(time.DateOnly)
}

func (m model) planFormTargetLabel() string {
	if m.planForm != nil && m.planForm.targetIndex >= 0 && m.planForm.targetIndex < len(m.planForm.targets) {
		return planTargetLabel(m.planForm.targets[m.planForm.targetIndex])
	}
	return "all valid configured targets"
}

func (m model) planFormProfileLabel() string {
	if m.planForm != nil && m.planForm.profileIndex >= 0 && m.planForm.profileIndex < len(m.planForm.profiles) {
		return m.planForm.profiles[m.planForm.profileIndex]
	}
	return "automatic"
}

func planApplyImpact(review reconcile.ExecutionReview) string {
	if review.Direction == "pull" {
		return "Local rows may be replaced. Removed rows will be archived to Trash."
	}
	if review.VerifyOnlyCount == review.ScopeCount && review.ScopeCount > 0 {
		return "This operation verifies the remote worklogs in the selected shared scopes."
	}
	impact := "Remote worklogs may be created or deleted."
	if review.VerifyOnlyCount > 0 {
		impact += " Some shared scopes will only be verified."
	}
	return impact
}

func (m model) selectedPlanEntry() *reconcile.ListEntry {
	if m.planSelected < 0 || m.planSelected >= len(m.plans) {
		return nil
	}
	return &m.plans[m.planSelected]
}

func (m model) visiblePlanItems() []reconcile.PlanItem {
	if m.plan == nil {
		return nil
	}
	items := make([]reconcile.PlanItem, 0, len(m.plan.Items))
	for _, item := range m.plan.Items {
		if m.planShowAll || item.PlanStatus == "ready" {
			items = append(items, item)
		}
	}
	rank := map[string]int{"not_attempted": 0, "failed": 1, "uncertain": 2, "succeeded": 3}
	slices.SortStableFunc(items, func(a, b reconcile.PlanItem) int {
		return rank[a.ExecutionState] - rank[b.ExecutionState]
	})
	return items
}

func (m model) selectedPlanItem() *reconcile.PlanItem {
	items := m.visiblePlanItems()
	if m.planItemSelected < 0 || m.planItemSelected >= len(items) {
		return nil
	}
	return &items[m.planItemSelected]
}

func (m model) planExecutableCount(state string) int {
	if m.plan == nil {
		return 0
	}
	return m.plan.ReviewExecution(state).ScopeCount
}

func (m model) displayedPlanReview(state string) reconcile.ExecutionReview {
	if m.planConfirmation != nil {
		return *m.planConfirmation
	}
	if m.plan != nil {
		return m.plan.ReviewExecution(state)
	}
	return reconcile.ExecutionReview{}
}

func (m *model) restorePlanSelection(id string) {
	for index := range m.plans {
		if m.plans[index].ID == id {
			m.planSelected = index
			return
		}
	}
	m.planSelected = clampIndex(m.planSelected, len(m.plans))
}

func planTargetLabel(target reconcile.ReconcileTarget) string {
	return strings.ReplaceAll(target.AdapterFamily, "-", " ") + "/" + target.Instance
}

func planOperationErrorMessage(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.Canceled) {
		return "plan operation canceled; review the plan for uncertain outcomes"
	}
	return fmt.Sprintf("plan operation failed: %v", err)
}

func planExecutionResultDetails(msg planOperationResultMsg) (string, string) {
	r := msg.apply
	title := "Plan sync complete"
	switch {
	case errors.Is(msg.err, context.Canceled):
		title = "Plan sync canceled"
	case r.AppliedCount > 0 && (r.FailedCount > 0 || msg.err != nil || r.UnattemptedCount > 0):
		title = "Plan sync partially completed"
	case r.FailedCount > 0 || msg.err != nil:
		title = "Plan sync failed"
	}
	lines := []string{"Results for this execution attempt.", "", fmt.Sprintf("Applied %d · Failed or uncertain %d", r.AppliedCount, r.FailedCount),
		fmt.Sprintf("Not started %d · Excluded %d", r.UnattemptedCount, r.SkippedCount)}
	if msg.err != nil {
		lines = append(lines, "", planOperationErrorMessage(msg.err))
	}
	type counts struct{ applied, failed, uncertain int }
	byTarget := map[string]*counts{}
	var failures []string
	for _, scope := range r.ScopeResults {
		target := scope.AdapterFamily + "/" + scope.AdapterInstance
		if byTarget[target] == nil {
			byTarget[target] = &counts{}
		}
		c := byTarget[target]
		switch scope.ExecutionState {
		case "succeeded":
			c.applied++
		case "uncertain":
			c.uncertain++
		default:
			c.failed++
		}
		if scope.ExecutionState == "failed" || scope.ExecutionState == "uncertain" {
			failures = append(failures, fmt.Sprintf("%s/%s · %s\n%s", target, scope.ScopeLabel, scope.ExecutionState, scope.Message))
		}
	}
	var targets []string
	for target := range byTarget {
		targets = append(targets, target)
	}
	sort.Strings(targets)
	for _, target := range targets {
		c := byTarget[target]
		lines = append(lines, "", fmt.Sprintf("%s\nApplied %d · Failed %d · Uncertain %d", target, c.applied, c.failed, c.uncertain))
	}
	sort.Strings(failures)
	for _, failure := range failures {
		lines = append(lines, "", failure)
	}
	for _, scope := range r.ScopeResults {
		for _, warning := range scope.Warnings {
			lines = append(lines, "", scope.AdapterInstance+"/"+scope.ScopeLabel+" warning: "+warning)
		}
	}
	if len(failures) > 0 {
		lines = append(lines, "", "Completed scopes remain saved. Review failed and uncertain scopes before retrying.")
	}
	return title, strings.Join(lines, "\n")
}

func planReconcileFailures(result reconcile.ReconcileResult) []string {
	var failures []string
	for _, target := range result.SkippedTargets {
		failures = append(failures, target.AdapterFamily+"/"+target.Instance+": "+target.Reason)
	}
	if result.Plan != nil {
		for _, scope := range result.Plan.Items {
			if scope.PlanStatus == "check_failed" {
				failures = append(failures, scope.TargetAdapterFamily+"/"+scope.TargetAdapterInstance+"/"+scope.TargetIssue+": "+scope.ReasonDetail)
			}
		}
	}
	return failures
}

func (m *model) restylePlanInputs() {
	if m.planForm == nil {
		return
	}
	styles := m.colors.textInputStyles()
	if m.deps.noColor {
		styles = textinput.Styles{}
	}
	for i := range m.planForm.dateInputs {
		m.planForm.dateInputs[i].SetStyles(styles)
		if m.deps.noColor {
			m.planForm.dateInputs[i].SetVirtualCursor(false)
		}
	}
}
func (m *model) resizePlanInputs() {
	if m.planForm == nil {
		return
	}
	for i := range m.planForm.dateInputs {
		m.planForm.dateInputs[i].SetWidth(max(10, m.width-navigationWidth-18))
	}
}
