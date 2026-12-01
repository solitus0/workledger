package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/solitus0/workledger/internal/activity"
	"github.com/solitus0/workledger/internal/config"
	"github.com/solitus0/workledger/internal/presets"
	"github.com/solitus0/workledger/internal/reconcile"
	"github.com/solitus0/workledger/internal/status"
	"github.com/solitus0/workledger/internal/worklogs"
)

const (
	minimumWidth               = 100
	minimumHeight              = 28
	issueSuggestionLimit       = 100
	descriptionSuggestionLimit = 20
	presetSuggestionLimit      = 100
)

type tab int

const (
	statusTab tab = iota
	worklogsTab
	plansTab
	presetsTab
	issuesTab
	trashTab
	tabCount
)

var tabLabels = [tabCount]string{
	statusTab:   "Status",
	worklogsTab: "Worklogs",
	plansTab:    "Plans",
	presetsTab:  "Presets",
	issuesTab:   "Issues",
	trashTab:    "Trash",
}

type worklogView int

const (
	dayWorklogView worklogView = iota
	weekWorklogView
	monthWorklogView
	unassignedWorklogView
)

type statusView int

const (
	statusDiagnosticsView statusView = iota
	statusConfigView
)

type planListView int

const (
	planDayListView planListView = iota
	planWeekListView
)

type overlay int

const (
	noOverlay overlay = iota
	deleteOverlay
	deleteDayOverlay
	forceOverlay
	reloadOverlay
	restoreOverlay
	restoreDayOverlay
	deletePresetOverlay
	reconcilePlanOverlay
	applyPlanOverlay
	retryFailedPlanOverlay
	retryUncertainPlanOverlay
	detailsOverlay
	issueSortOverlay
	epicAssignmentOverlay
	worklogAssignmentOverlay
	discardDraftOverlay
)

type noticeKind int

const (
	noticeInfo noticeKind = iota
	noticeSuccess
	noticeWarning
	noticeError
)

type focusTarget int

const (
	focusWorkspace focusTarget = iota
	focusRail
	focusActivity
	focusIssueHistory
	focusIssueMetadata
)

type runtimeState struct {
	ctx              context.Context
	deps             dependencies
	workspace        *workspace
	workspaceErr     error
	workspaceLoading bool
	workspaceGen     int
}

type shellState struct {
	activeTab    tab
	focus        focusTarget
	width        int
	height       int
	colors       Palette
	colorReady   bool
	selectedDate time.Time
	notice       string
	noticeKind   noticeKind
}

type worklogsScreen struct {
	worklogMarks      map[string]int64
	worklogRange      *worklogRangeState
	assignmentGen     int
	worklogView       worklogView
	worklogs          []worklogs.LocalWorklog
	contextDays       []worklogs.ContextDay
	dayContext        worklogs.ContextDay
	contextSettings   worklogs.ContextSettings
	issueMetadata     map[string]worklogs.IssueMetadata
	worklogSelected   int
	worklogLoading    bool
	worklogGen        int
	issueTotalIssue   string
	issueTotal        int
	issueTotalLoading bool
	issueTotalErr     string
	issueTotalGen     int
	issuePickerGen    int
	issueDetailGen    int
	contextSummary    worklogs.ContextSummary
	selectAfterID     string
	moveGen           int
	deleteSelection   []worklogs.LocalWorklog
	worklogFilter     *worklogFilterState
}

type trashScreen struct {
	trashItems       []worklogs.TrashRecord
	trashWeekItems   []worklogs.TrashRecord
	trashSelected    int
	trashView        worklogView
	trashScope       string
	trashLoading     bool
	trashGen         int
	restoreSelection []worklogs.TrashRecord
}

type statusScreen struct {
	statusView           statusView
	statusItems          []status.Item
	statusSelected       int
	statusConfig         *config.ConfigSummary
	statusConfigIssues   []config.ValidationIssue
	statusConfigSelected int
	statusLoading        bool
	statusGen            int
	statusCtx            context.Context
	statusCancel         context.CancelFunc
	statusChecked        time.Time
	statusErr            string
}

type interactionState struct {
	overlay overlay
	move    *moveState
	worklogDraftState
	planForm          *planFormState
	planOperation     *planOperationState
	planConfirmation  *reconcile.ExecutionReview
	presetForm        *presetFormState
	issueForm         *issueFormState
	epicAssignment    *epicAssignmentState
	worklogAssignment *worklogAssignmentState
	presetPicker      *presetPickerState
	issuePicker       *issuePickerState
	actions           *actionsState
	detailViewport    viewport.Model
	detailTitle       string
	detailContent     string
	detailWorklog     bool
	draftBaseline     []string
	draftReloading    bool
	draftError        string
}

type interactionKind int

const (
	interactionIdle interactionKind = iota
	interactionHelp
	interactionConfirmation
	interactionWorklogForm
	interactionMove
	interactionPresetForm
	interactionIssueForm
	interactionPresetPicker
	interactionIssuePicker
	interactionPlanForm
	interactionPlanOperation
)

func (state interactionState) kind() interactionKind {
	if state.actions != nil {
		return interactionHelp
	}
	if state.overlay != noOverlay {
		return interactionConfirmation
	}
	if state.planOperation != nil {
		return interactionPlanOperation
	}
	if state.presetPicker != nil {
		return interactionPresetPicker
	}
	if state.issuePicker != nil {
		return interactionIssuePicker
	}
	if state.presetForm != nil {
		return interactionPresetForm
	}
	if state.issueForm != nil {
		return interactionIssueForm
	}
	if state.planForm != nil {
		return interactionPlanForm
	}
	if state.move != nil {
		return interactionMove
	}
	if state.form != nil {
		return interactionWorklogForm
	}
	return interactionIdle
}

type presetsScreen struct {
	presets         []presets.Preset
	presetSelected  int
	presetLoading   bool
	presetGen       int
	presetFormError string
	presetDelete    *presets.Preset
}

type activityDrawer struct {
	activities       []activity.Entry
	activitySelected int
	activityOpen     bool
	activityLoading  bool
	activityGen      int
}

type plansScreen struct {
	plans            []reconcile.ListEntry
	plan             *reconcile.Plan
	planSelected     int
	planItemSelected int
	planShowAll      bool
	planListView     planListView
	planLoading      bool
	planGen          int
}

type model struct {
	runtimeState
	shellState
	worklogsScreen
	trashScreen
	statusScreen
	interactionState
	presetsScreen
	issuesScreen
	activityDrawer
	plansScreen
}

func (m *model) setNotice(kind noticeKind, message string) {
	m.noticeKind = kind
	m.notice = message
	m.issueCopyNotice = false
}

func (m *model) clearNotice() {
	m.notice = ""
	m.issueCopyNotice = false
}

type statusResultMsg struct {
	generation int
	report     status.Report
	err        error
	checkedAt  time.Time
}

type worklogResultMsg struct {
	generation  int
	date        time.Time
	items       []worklogs.LocalWorklog
	day         worklogs.ContextDay
	settings    worklogs.ContextSettings
	metadata    map[string]worklogs.IssueMetadata
	summary     worklogs.ContextSummary
	contextDays []worklogs.ContextDay
	err         error
}

type issueTotalResultMsg struct {
	generation   int
	issueKey     string
	totalSeconds int
	err          error
}

type issuePickerReadyMsg struct{ generation int }

type issuePickerResultMsg struct {
	generation int
	mode       worklogs.IssueFindMode
	query      string
	page       int
	items      []worklogs.UsedIssue
	hasMore    bool
	err        error
}

type issueDescriptionsResultMsg struct {
	generation int
	issueKey   string
	offset     int
	items      []worklogs.IssueWorklogDescription
	hasMore    bool
	err        error
}

type trashResultMsg struct {
	generation int
	date       time.Time
	items      []worklogs.TrashRecord
	err        error
}

type workspaceResultMsg struct {
	generation int
	workspace  *workspace
	err        error
}

type pollTickMsg time.Time

type pollResultMsg struct {
	changed         bool
	activityChanged bool
	err             error
}

type trackerConsumedMsg struct {
	err     error
	refresh refreshScope
}

type refreshScope uint8

const (
	refreshWorklogs refreshScope = 1 << iota
	refreshTrash
	refreshPresets
	refreshPlans
	refreshActivity
	refreshIssues
	refreshDateData  = refreshWorklogs | refreshTrash | refreshPlans
	refreshWorkspace = refreshDateData | refreshPresets | refreshActivity | refreshIssues
)

type mutationResultMsg struct {
	draftGeneration int
	kind            string
	records         []worklogs.LocalWorklog
	deleted         int
	refresh         refreshScope
	err             error
}

type presetResultMsg struct {
	generation int
	items      []presets.Preset
	err        error
}

type presetMutationResultMsg struct {
	kind string
	item presets.Preset
	err  error
}

type activityListResultMsg struct {
	generation int
	items      []activity.Entry
	err        error
}

type activityResultMsg struct {
	entry activity.Entry
	inner tea.Msg
}

func newModel(ctx context.Context, deps dependencies, ws *workspace, workspaceErr error) model {
	now := deps.now()
	location := time.Local
	if ws != nil && ws.cfg.Location != nil {
		location = ws.cfg.Location
	}
	selectedDate := now.In(location)
	selectedDate = time.Date(selectedDate.Year(), selectedDate.Month(), selectedDate.Day(), 0, 0, 0, 0, location)
	m := model{
		runtimeState:   runtimeState{ctx: ctx, deps: deps, workspace: ws, workspaceErr: workspaceErr, workspaceLoading: ws == nil && workspaceErr == nil, workspaceGen: 1},
		shellState:     shellState{activeTab: worklogsTab, colors: deps.theme.Dark, colorReady: !deps.waitForBackground, selectedDate: selectedDate},
		statusScreen:   statusScreen{statusLoading: true, statusGen: 1},
		worklogsScreen: worklogsScreen{worklogLoading: ws != nil, worklogGen: 1},
		trashScreen:    trashScreen{trashScope: "", trashLoading: ws != nil, trashGen: 1},
		presetsScreen:  presetsScreen{presetLoading: ws != nil, presetGen: 1},
		issuesScreen:   issuesScreen{issuesLoading: ws != nil, issuesGen: 1, issueSelected: -1, issueSort: sortCreatedAt},
		activityDrawer: activityDrawer{activityLoading: ws != nil, activityGen: 1},
		plansScreen:    plansScreen{planLoading: ws != nil, planGen: 1, planListView: planWeekListView},
	}
	if workspaceErr != nil {
		m.activeTab = statusTab
	}
	statusCtx, cancel := context.WithCancel(ctx)
	m.statusCtx = statusCtx
	m.statusCancel = cancel
	return m
}

func (m model) Init() tea.Cmd {
	cmds := []tea.Cmd{m.statusCmd(m.statusGen), tickCmd()}
	if !m.deps.noColor {
		cmds = append(cmds, tea.RequestBackgroundColor)
	}
	if m.workspace != nil {
		cmds = append(cmds, m.worklogCmd(m.worklogGen, m.selectedDate), m.trashCmd(m.trashGen, m.selectedDate), m.presetCmd(m.presetGen), m.issueListCmd(m.issuesGen), m.planListCmd(m.planGen), m.activityListCmd(m.activityGen))
	} else if m.workspaceLoading {
		cmds = append(cmds, m.workspaceCmd(m.workspaceGen))
	}
	return tea.Batch(cmds...)
}

func (m model) Update(msg tea.Msg) (next tea.Model, cmd tea.Cmd) {
	defer func() {
		if current, ok := next.(model); ok {
			if historyCmd := current.syncIssueHistory(); historyCmd != nil {
				cmd = tea.Batch(cmd, historyCmd)
			}
			next = current
		}
	}()
	if completed, ok := msg.(activityResultMsg); ok {
		m.upsertActivity(completed.entry)
		msg = completed.inner
		defer func() {
			nextModel, ok := next.(model)
			if !ok {
				return
			}
			nextModel.clearNotice()
			next = nextModel
			cmd = tea.Batch(cmd, nextModel.startActivityLoad())
		}()
	}
	switch msg := msg.(type) {
	case draftReloadedMsg:
		return m.applyDraftReload(msg)
	case tea.BackgroundColorMsg:
		m.colors = m.deps.theme.palette(msg.IsDark())
		m.colorReady = true
		m.restyleFormInputs()
		m.restylePresetInputs()
		m.restyleIssueInputs()
		m.restyleIssuePickerInput()
		m.restyleSearchInputs()
		m.restylePlanInputs()
		m.resizeIssueHistory()
		return m, nil
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.resizeForm()
		m.resizePresetInputs()
		m.resizeIssueInputs()
		m.resizeIssuePickerInput()
		m.resizeSearchInputs()
		m.resizePlanInputs()
		m.refreshDetailViewport()
		m.resizeIssueHistory()
		return m, nil
	case statusResultMsg:
		if msg.generation != m.statusGen {
			return m, nil
		}
		m.statusLoading = false
		m.statusChecked = msg.checkedAt
		if msg.err != nil {
			m.statusErr = msg.err.Error()
			m.statusItems = nil
			m.statusConfig = nil
			m.statusConfigIssues = nil
			m.setNotice(noticeError, msg.err.Error())
		} else {
			m.statusErr = ""
			m.statusItems = msg.report.Items
			m.statusSelected = clampIndex(m.statusSelected, len(m.statusItems))
			m.statusConfig = msg.report.ConfigSummary
			m.statusConfigIssues = append([]config.ValidationIssue(nil), msg.report.ConfigIssues...)
			m.statusConfigSelected = clampIndex(m.statusConfigSelected, len(m.statusConfigRows()))
		}
		return m, nil
	case movePreviewMsg:
		return m.applyMovePreview(msg)
	case worklogAssignmentSuggestionsMsg:
		if a := m.worklogAssignment; a != nil && a.generation == msg.generation && strings.ToUpper(strings.TrimSpace(a.input.Value())) == msg.query {
			a.input.SetSuggestions(msg.items)
			a.title = msg.title
		}
		return m, nil
	case worklogAssignmentLoadedMsg:
		return m.applyWorklogAssignmentLoaded(msg)
	case worklogAssignmentResultMsg:
		return m.applyWorklogAssignmentResult(msg)
	case worklogMarksCheckedMsg:
		return m.applyWorklogMarksChecked(msg)
	case worklogResultMsg:
		if msg.generation != m.worklogGen || !sameDay(msg.date, m.selectedDate) {
			return m, nil
		}
		m.worklogLoading = false
		if msg.err != nil {
			m.setNotice(noticeError, msg.err.Error())
			return m, nil
		}
		selectedID := m.selectedWorklogID()
		if m.selectAfterID != "" {
			selectedID = m.selectAfterID
			m.selectAfterID = ""
		}
		m.worklogs = msg.items
		m.dayContext = msg.day
		m.contextSettings = msg.settings
		m.issueMetadata = msg.metadata
		m.contextSummary = msg.summary
		m.contextDays = msg.contextDays
		m.updateWorklogStartSuggestion()
		m.restoreWorklogSelection(selectedID)
		return m, tea.Batch(m.startIssueTotalLoad(), m.checkWorklogMarks())
	case issueTotalResultMsg:
		selected := m.selectedWorklog()
		if msg.generation != m.issueTotalGen || selected == nil || msg.issueKey != selected.IssueKey {
			return m, nil
		}
		m.issueTotalLoading = false
		if msg.err != nil {
			m.issueTotalErr = msg.err.Error()
			m.refreshDetailViewport()
			return m, nil
		}
		m.issueTotal = msg.totalSeconds
		m.issueTotalErr = ""
		m.refreshDetailViewport()
		return m, nil
	case formMetadataResultMsg, issueSuggestionsResultMsg, issueSuggestionsReadyMsg, descriptionSuggestionsResultMsg, previewReadyMsg, previewResultMsg:
		return m.updateWorklogDraftResult(msg)
	case issuePickerReadyMsg:
		if m.issuePicker == nil || msg.generation != m.issuePicker.generation {
			return m, nil
		}
		return m, m.issuePickerCmd()
	case issuePickerResultMsg:
		return m.applyIssuePickerResult(msg)
	case issueDescriptionsResultMsg:
		return m.applyIssueDescriptionsResult(msg)
	case issueTextSearchReadyMsg:
		if m.issueSearch != nil && m.issueSearch.loading && msg.generation == m.issueSearchGen {
			return m, m.issueTextSearchCmd()
		}
		return m, nil
	case issueTextSearchResultMsg:
		return m.applyIssueTextSearchResult(msg)
	case issueHistoryResultMsg:
		return m.applyIssueHistoryResult(msg)
	case trashResultMsg:
		if msg.generation != m.trashGen || !sameDay(msg.date, m.selectedDate) {
			return m, nil
		}
		m.trashLoading = false
		if msg.err != nil {
			m.setNotice(noticeError, msg.err.Error())
			return m, nil
		}
		selectedID := m.selectedTrashID()
		m.trashWeekItems = msg.items
		m.trashItems = trashForDate(msg.items, m.selectedDate, m.workspace.cfg.Location)
		m.restoreTrashSelection(selectedID)
		return m, nil
	case presetResultMsg:
		if msg.generation != m.presetGen {
			return m, nil
		}
		m.presetLoading = false
		if msg.err != nil {
			m.setNotice(noticeError, msg.err.Error())
			return m, nil
		}
		selectedID := m.selectedPresetID()
		m.presets = msg.items
		m.restorePresetSelection(selectedID)
		if m.presetPicker != nil {
			m.presetPicker.items = append([]presets.Preset(nil), msg.items...)
			m.filterPresetPicker()
		}
		return m, nil
	case planListResultMsg:
		if msg.generation != m.planGen {
			return m, nil
		}
		m.planLoading = false
		if msg.err != nil {
			m.setNotice(noticeError, msg.err.Error())
			return m, nil
		}
		selectedID := ""
		if m.plan != nil {
			selectedID = m.plan.ID
		} else if selected := m.selectedPlanEntry(); selected != nil {
			selectedID = selected.ID
		}
		m.plans = msg.items
		m.restorePlanSelection(selectedID)
		return m, nil
	case planLoadResultMsg:
		if msg.generation != m.planGen {
			return m, nil
		}
		m.planLoading = false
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
	case planProgressMsg:
		if m.planOperation == nil {
			return m, nil
		}
		completedScope := msg.event.ScopeDone > m.planOperation.progress.ScopeDone
		m.planOperation.progress = msg.event
		if completedScope && m.planOperation.planID != "" {
			m.planGen++
			return m, tea.Batch(waitPlanProgressCmd(msg.ch), m.planLoadCmd(m.planGen, m.planOperation.planID))
		}
		return m, waitPlanProgressCmd(msg.ch)
	case planProgressClosedMsg:
		return m, nil
	case planOperationResultMsg:
		if m.planOperation != nil && m.planOperation.cancel != nil {
			m.planOperation.cancel()
		}
		m.planOperation = nil
		m.planForm = nil
		if msg.kind != "plan.reconcile" {
			title, content := planExecutionResultDetails(msg)
			m.openDetails(title, content)
			m.planGen++
			return m, tea.Batch(m.planLoadCmd(m.planGen, msg.planID), m.startWorklogLoad(), m.startTrashLoad(), m.startIssueLoad())
		}
		if msg.err != nil {
			title := "Plan operation failed"
			if errors.Is(msg.err, context.Canceled) {
				title = "Plan operation canceled"
			}
			m.openDetails(title, planOperationErrorMessage(msg.err))
			if msg.planID != "" {
				m.planGen++
				return m, m.planLoadCmd(m.planGen, msg.planID)
			}
			return m, m.startPlanLoad()
		}
		if msg.kind == "plan.reconcile" {
			if msg.reconcile.Plan == nil {
				m.setNotice(noticeInfo, "remote and local worklogs already match; no plan was created")
				if skipped := msg.reconcile.NoPlan; skipped != nil && skipped.SkippedUnassignedCount > 0 {
					m.setNotice(noticeInfo, fmt.Sprintf("No sync changes · skipped %d unassigned worklogs (%s)", skipped.SkippedUnassignedCount, formatDuration(skipped.SkippedUnassignedSeconds)))
				}
				return m, m.startPlanLoad()
			}
			m.plan = msg.reconcile.Plan
			m.planItemSelected = 0
			if failures := planReconcileFailures(msg.reconcile); len(failures) > 0 {
				m.openDetails("Plan saved with inspection failures", "Review this saved plan before applying. No worklogs were changed.\n\n"+strings.Join(failures, "\n\n"))
			} else {
				m.setNotice(noticeSuccess, "saved reconcile plan created; review it before applying")
				if p := msg.reconcile.Plan; p != nil && p.SkippedUnassignedCount > 0 {
					m.setNotice(noticeInfo, fmt.Sprintf("Plan saved · skipped %d unassigned worklogs (%s)", p.SkippedUnassignedCount, formatDuration(p.SkippedUnassignedSeconds)))
				}
			}
			return m, m.startPlanLoad()
		}
	case workspaceResultMsg:
		if msg.generation != m.workspaceGen {
			if msg.workspace != nil && msg.workspace.close != nil {
				_ = msg.workspace.close()
			}
			return m, nil
		}
		m.workspaceLoading = false
		if msg.err != nil {
			m.workspaceErr = msg.err
			m.setNotice(noticeError, msg.err.Error())
			m.activeTab = statusTab
			return m, nil
		}
		m.workspace = msg.workspace
		m.workspaceErr = nil
		m.selectedDate = beginningOfDay(m.deps.now(), m.workspace.cfg.Location)
		m.activeTab = worklogsTab
		cmd := m.refreshCmd(refreshWorkspace)
		return m, cmd
	case pollTickMsg:
		if m.workspace == nil {
			return m, tickCmd()
		}
		return m, m.pollCmd()
	case pollResultMsg:
		cmds := []tea.Cmd{tickCmd()}
		if msg.err != nil {
			m.setNotice(noticeError, msg.err.Error())
			return m, tea.Batch(cmds...)
		}
		if msg.activityChanged {
			cmds = append(cmds, m.startActivityLoad())
		}
		if msg.changed {
			if m.issueHistory != nil {
				cmds = append(cmds, m.reloadIssueHistory())
			}
			if m.planOperation != nil {
				return m, tea.Batch(cmds...)
			}
			if m.move != nil {
				if !m.move.saving {
					cmds = append(cmds, m.loadMove(m.move.preview.Source.Revision))
				}
			} else if m.worklogAssignment != nil {
				m.worklogAssignment.stale = true
				m.worklogAssignment.err = "Worklogs changed externally; cancel and reopen assignment."
			} else if m.epicAssignment != nil {
				m.epicAssignment.stale = true
				m.epicAssignment.err = "Issues changed externally; cancel and reopen before applying."
				cmds = append(cmds, m.startIssueLoad())
			} else if m.issueForm != nil {
				m.issueForm.stale = true
				m.issueFormError = "issues changed externally; cancel and reopen before saving"
				cmds = append(cmds, m.startIssueLoad())
			} else if m.presetForm != nil {
				m.presetForm.stale = true
				m.setNotice(noticeWarning, "presets changed externally; reload before saving")
				cmds = append(cmds, m.startPresetLoad())
			} else if m.form != nil {
				cmds = append(cmds, m.worklogDraftLedgerChanged())
			} else {
				cmds = append(cmds, m.refreshCmd(refreshWorkspace))
				if m.plan != nil && m.workspace.plans != nil {
					m.planGen++
					cmds = append(cmds, m.planLoadCmd(m.planGen, m.plan.ID))
				}
			}
		}
		return m, tea.Batch(cmds...)
	case trackerConsumedMsg:
		if msg.err != nil {
			m.setNotice(noticeError, msg.err.Error())
		}
		if msg.refresh != 0 {
			return m, m.refreshCmd(msg.refresh)
		}
		return m, nil
	case mutationResultMsg:
		return m.handleMutationResult(msg)
	case presetMutationResultMsg:
		return m.handlePresetMutationResult(msg)
	case issueListResultMsg:
		return m.handleIssueListResult(msg)
	case issueMutationResultMsg:
		return m.handleIssueMutationResult(msg)
	case issuePullResultMsg:
		return m.handleIssuePullResult(msg)
	case issueCopyResultMsg:
		return m.handleIssueCopyResult(msg)
	case epicAssignmentResultMsg:
		return m.handleEpicAssignmentResult(msg)
	case activityListResultMsg:
		if msg.generation != m.activityGen {
			return m, nil
		}
		m.activityLoading = false
		if msg.err != nil {
			return m, nil
		}
		selectedID := m.selectedActivityID()
		wasNewest := m.activitySelected == 0
		m.activities = drawerActivities(msg.items)
		if wasNewest {
			m.activitySelected = 0
		} else {
			m.restoreActivitySelection(selectedID)
		}
		return m, nil
	case presetIssueSuggestionsResultMsg:
		if m.presetForm != nil && msg.err == nil {
			m.presetForm.inputs[1].SetSuggestions(msg.items)
		}
		return m, nil
	case presetDescriptionSuggestionsResultMsg:
		if m.presetForm != nil && msg.err == nil && strings.EqualFold(strings.TrimSpace(m.presetForm.inputs[1].Value()), msg.issue) {
			m.presetForm.inputs[4].SetSuggestions(msg.items)
		}
		return m, nil
	case tea.MouseClickMsg:
		return m.updateMouse(msg)
	}

	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		if m.actions != nil {
			return m.updateActions(msg)
		}
		if m.overlay == worklogAssignmentOverlay {
			return m.updateWorklogAssignment(msg)
		}
		if m.overlay == epicAssignmentOverlay {
			return m.updateEpicAssignment(msg)
		}
		if m.worklogFilter != nil && m.worklogFilter.editing && m.activeTab == worklogsTab && m.isWorklogList() && m.interactionState.kind() == interactionIdle {
			return m.updateWorklogFilter(msg)
		}
		if m.interactionState.kind() == interactionIdle && m.activeTab == issuesTab {
			if m.issueView == issueListView && m.issueSearch != nil && m.issueSearch.editing {
				return m.updateIssueSearch(msg)
			}
			if m.issueView == epicListView && m.epicSearch != nil && m.epicSearch.editing {
				return m.updateEpicSearch(msg)
			}
		}
		switch m.interactionState.kind() {
		case interactionIssueForm:
			return m.updateIssueForm(msg)
		case interactionIssuePicker:
			return m.updateIssuePicker(msg)
		case interactionPresetPicker:
			return m.updatePresetPicker(msg)
		case interactionPresetForm:
			return m.updatePresetForm(msg)
		case interactionWorklogForm:
			return m.updateForm(msg)
		case interactionPlanForm:
			return m.updatePlanForm(msg)
		}
		return m, nil
	}
	keyName := key.String()
	if keyName != "y" {
		m.dismissIssueCopyFeedback()
	}
	if keyName == "ctrl+c" {
		return m, tea.Interrupt
	}
	if keyName == "?" {
		if m.actions != nil {
			m.actions = nil
			return m, nil
		}
		return m, m.openActions()
	}
	if m.draftReloading && m.actions == nil {
		return m, nil
	}
	if m.width < minimumWidth || m.height < minimumHeight {
		if keyName == "q" {
			return m, tea.Quit
		}
		return m, nil
	}
	switch m.interactionState.kind() {
	case interactionHelp:
		return m.updateActions(msg)
	case interactionConfirmation:
		if m.overlay == worklogAssignmentOverlay {
			return m.updateWorklogAssignment(msg)
		}
		if m.overlay == epicAssignmentOverlay {
			return m.updateEpicAssignment(msg)
		}
		return m.updateOverlay(keyName)
	case interactionPresetPicker:
		return m.updatePresetPicker(msg)
	case interactionIssuePicker:
		return m.updateIssuePicker(msg)
	case interactionPresetForm:
		return m.updatePresetForm(msg)
	case interactionIssueForm:
		return m.updateIssueForm(msg)
	case interactionPlanForm:
		return m.updatePlanForm(msg)
	case interactionPlanOperation:
		return m.updatePlans(keyName)
	case interactionMove:
		return m.updateMove(keyName)
	case interactionWorklogForm:
		return m.updateForm(msg)
	}
	if m.worklogFilter != nil && m.worklogFilter.editing && m.activeTab == worklogsTab && m.isWorklogList() {
		return m.updateWorklogFilter(msg)
	}
	if m.issueSearch != nil && m.issueSearch.editing && m.activeTab == issuesTab && m.issueView == issueListView {
		return m.updateIssueSearch(msg)
	}
	if m.epicSearch != nil && m.epicSearch.editing && m.activeTab == issuesTab && m.issueView == epicListView {
		return m.updateEpicSearch(msg)
	}
	if keyName == "g" {
		m.activityOpen = !m.activityOpen
		m.resizeIssueHistory()
		m.focus = focusWorkspace
		if m.activityOpen {
			m.focus = focusActivity
		}
		if m.activityOpen {
			return m, m.startActivityLoad()
		}
		return m, nil
	}
	if keyName == "1" {
		m.activateTab(statusTab)
		return m, nil
	}
	if keyName == "2" && m.workspace != nil {
		m.activateTab(worklogsTab)
		return m, nil
	}
	if keyName == "3" && m.workspace != nil {
		m.activateTab(plansTab)
		return m, nil
	}
	if keyName == "4" && m.workspace != nil {
		m.activateTab(presetsTab)
		return m, nil
	}
	if keyName == "5" && m.workspace != nil {
		m.activateTab(issuesTab)
		return m, nil
	}
	if keyName == "6" && m.workspace != nil {
		m.activateTab(trashTab)
		return m, nil
	}
	if keyName == "q" {
		return m, tea.Quit
	}
	if keyName == "tab" || keyName == "shift+tab" {
		m.cyclePanelFocus(keyName == "shift+tab")
		return m, nil
	}
	if m.focus == focusActivity {
		return m.updateActivity(keyName)
	}
	if (m.focus == focusIssueHistory || m.focus == focusIssueMetadata) && m.issueHistory != nil {
		return m.updateIssueHistory(keyName)
	}
	if m.focus == focusRail {
		switch keyName {
		case "up", "k":
			m.issueRange = nil
			m.activeTab = max(statusTab, m.activeTab-1)
		case "down", "j":
			m.issueRange = nil
			if m.workspace != nil {
				m.activeTab = min(tabCount-1, m.activeTab+1)
			}
		case "enter", " ":
			m.focus = focusWorkspace
		}
		return m, nil
	}
	if m.activeTab == statusTab {
		return m.updateStatus(keyName)
	}
	if m.activeTab == trashTab {
		return m.updateTrash(keyName)
	}
	if m.activeTab == presetsTab {
		return m.updatePresets(keyName)
	}
	if m.activeTab == issuesTab {
		return m.updateIssues(keyName)
	}
	if m.activeTab == plansTab {
		return m.updatePlans(keyName)
	}
	return m.updateWorklogs(keyName)
}

func (m *model) cyclePanelFocus(backward bool) {
	panels := []focusTarget{focusRail, focusWorkspace}
	if m.activeTab == issuesTab && m.issueView == issueListView && m.selectedIssue() != nil {
		panels = append(panels, focusIssueMetadata, focusIssueHistory)
	}
	if m.activityOpen {
		panels = append(panels, focusActivity)
	}
	step := 1
	if backward {
		step = -1
	}
	m.focus = panels[(max(0, slices.Index(panels, m.focus))+step+len(panels))%len(panels)]
}

func (m *model) activateTab(destination tab) {
	m.dismissIssueCopyFeedback()
	if destination != m.activeTab {
		m.issueRange = nil
	}
	m.activeTab = destination
	m.focus = focusWorkspace
}

func (m model) updateMouse(msg tea.MouseClickMsg) (tea.Model, tea.Cmd) {
	if msg.Button != tea.MouseLeft || m.width < minimumWidth || m.height < minimumHeight || m.interactionState.kind() != interactionIdle {
		return m, nil
	}

	layout := calculateLayout(m.width, m.height, m.activityVisible())
	_, railCards := m.renderRailLayout(layout.rail.height)
	if layout.activity.contains(msg.X, msg.Y) {
		m.dismissIssueCopyFeedback()
		m.focus = focusActivity
		row := msg.Y - layout.activity.y - 2
		if row >= 0 {
			start, end := visibleRange(m.activitySelected, len(m.activities), activityDrawerListRows)
			if index := start + row; index < end {
				m.activitySelected = index
			}
		}
		return m, nil
	}
	if !layout.body.contains(msg.X, msg.Y) {
		return m, nil
	}
	if layout.rail.contains(msg.X, msg.Y) {
		switch {
		case railCards[0].contains(msg.X, msg.Y):
			m.activateTab(statusTab)
		case railCards[1].contains(msg.X, msg.Y) && m.workspace != nil:
			m.activateTab(worklogsTab)
		case railCards[2].contains(msg.X, msg.Y) && m.workspace != nil:
			m.activateTab(plansTab)
		case railCards[3].contains(msg.X, msg.Y) && m.workspace != nil:
			m.activateTab(presetsTab)
		case railCards[4].contains(msg.X, msg.Y) && m.workspace != nil:
			m.activateTab(issuesTab)
		case railCards[5].contains(msg.X, msg.Y) && m.workspace != nil:
			m.activateTab(trashTab)
		}
		return m, nil
	}
	if layout.workspace.contains(msg.X, msg.Y) {
		if m.focus != focusWorkspace {
			m.dismissIssueCopyFeedback()
		}
		m.focus = focusWorkspace
		if m.activeTab == worklogsTab && m.worklogView == monthWorklogView {
			compact := monthCalendarCompact(m.selectedDate, layout.workspace.height)
			rowHeight := 2
			if compact {
				rowHeight = 1
			}
			x, y := msg.X-layout.workspace.x-1, msg.Y-layout.workspace.y-4
			cellWidth := min(14, (layout.workspace.width-2)/7)
			if x >= 0 && x < cellWidth*7 && y >= 0 && y < monthCalendarWeeks(m.selectedDate)*rowHeight {
				start, _ := monthBounds(m.selectedDate)
				offset := (int(start.Weekday()) + 6) % 7
				return m.selectMonthDate(start.AddDate(0, 0, y/rowHeight*7+x/cellWidth-offset))
			}
		}
	}
	return m, nil
}

func (m *model) startStatusRefresh() tea.Cmd {
	if m.statusCancel != nil {
		m.statusCancel()
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.statusCtx = ctx
	m.statusCancel = cancel
	m.statusGen++
	m.statusLoading = true
	return m.statusCmd(m.statusGen)
}

func (m model) statusCmd(generation int) tea.Cmd {
	ctx := m.statusCtx
	return func() tea.Msg {
		report, err := m.deps.status.Check(ctx)
		return statusResultMsg{generation: generation, report: report, err: err, checkedAt: m.deps.now()}
	}
}

func (m *model) startWorklogLoad() tea.Cmd {
	if m.workspace == nil {
		return nil
	}
	m.worklogRange = nil
	m.clearContextOutsideSelection()
	m.worklogGen++
	m.worklogLoading = true
	return m.worklogCmd(m.worklogGen, m.selectedDate)
}

func (m *model) startIssueTotalLoad() tea.Cmd {
	m.issueTotalGen++
	m.issueTotal = 0
	m.issueTotalErr = ""
	selected := m.selectedWorklog()
	if m.workspace == nil || m.worklogView != dayWorklogView || selected == nil || selected.IssueKey == "" {
		m.issueTotalIssue = ""
		m.issueTotalLoading = false
		return nil
	}

	m.issueTotalIssue = selected.IssueKey
	m.issueTotalLoading = true
	return m.issueTotalCmd(m.issueTotalGen, selected.IssueKey)
}

func (m model) issueTotalCmd(generation int, issueKey string) tea.Cmd {
	ws := m.workspace
	ctx := m.ctx
	return func() tea.Msg {
		total, err := ws.worklogs.ActiveIssueTotalSeconds(ctx, issueKey)
		return issueTotalResultMsg{generation: generation, issueKey: issueKey, totalSeconds: total, err: err}
	}
}

func (m *model) refreshCmd(scope refreshScope) tea.Cmd {
	cmds := make([]tea.Cmd, 0, 5)
	if scope&refreshWorklogs != 0 {
		cmds = append(cmds, m.startWorklogLoad())
	}
	if scope&refreshTrash != 0 {
		cmds = append(cmds, m.startTrashLoad())
	}
	if scope&refreshPresets != 0 {
		cmds = append(cmds, m.startPresetLoad())
	}
	if scope&refreshPlans != 0 {
		cmds = append(cmds, m.startPlanLoad())
	}
	if scope&refreshActivity != 0 {
		cmds = append(cmds, m.startActivityLoad())
	}
	if scope&refreshIssues != 0 {
		cmds = append(cmds, m.startIssueLoad())
	}
	return tea.Batch(cmds...)
}

func (m *model) startTrashLoad() tea.Cmd {
	if m.workspace == nil {
		return nil
	}
	m.trashGen++
	m.trashLoading = true
	return m.trashCmd(m.trashGen, m.selectedDate)
}

func (m model) trashCmd(generation int, date time.Time) tea.Cmd {
	ws := m.workspace
	weekStart, weekEnd := weekBounds(date)
	scope := m.trashScope
	return func() tea.Msg {
		items, _, err := ws.trash.ListTrash(ws.cfg, worklogs.TrashFilters{ListFilters: worklogs.ListFilters{From: weekStart.Format("2006-01-02"), To: weekEnd.Format("2006-01-02")}, StorageScope: scope})
		return trashResultMsg{generation: generation, date: date, items: items, err: err}
	}
}

func (m *model) clearContextOutsideSelection() {
	if len(m.contextDays) == 0 {
		return
	}
	rangeStart, rangeEnd := m.worklogBounds(m.selectedDate)
	firstDate, firstErr := time.ParseInLocation("2006-01-02", m.contextDays[0].Date, m.workspace.cfg.Location)
	lastDate, lastErr := time.ParseInLocation("2006-01-02", m.contextDays[len(m.contextDays)-1].Date, m.workspace.cfg.Location)
	if firstErr == nil && lastErr == nil && sameDay(firstDate, rangeStart) && sameDay(lastDate, rangeEnd) {
		return
	}
	m.contextDays = nil
	m.contextSummary = worklogs.ContextSummary{}
	m.worklogs = nil
	m.dayContext = worklogs.ContextDay{Date: m.selectedDate.Format("2006-01-02")}
	m.worklogSelected = 0
}

func (m model) worklogCmd(generation int, date time.Time) tea.Cmd {
	ws := m.workspace
	ctx := m.ctx
	dateValue := date.Format("2006-01-02")
	rangeStart, rangeEnd := m.worklogBounds(date)
	unassigned := m.worklogView == unassignedWorklogView
	return func() tea.Msg {
		var backlog []worklogs.LocalWorklog
		if unassigned {
			var err error
			backlog, _, err = ws.worklogs.List(ctx, ws.cfg, worklogs.ListFilters{Unassigned: true})
			if err != nil {
				return worklogResultMsg{generation: generation, date: date, err: err}
			}
		}
		result, err := ws.worklogs.Context(ctx, ws.cfg, worklogs.ContextInput{
			From: rangeStart.Format("2006-01-02"),
			To:   rangeEnd.Format("2006-01-02"),
		})
		if err != nil {
			return worklogResultMsg{generation: generation, date: date, err: err}
		}
		selectedDay := worklogs.ContextDay{Date: dateValue}
		for _, day := range result.Days {
			if day.Date == dateValue {
				selectedDay = day
				break
			}
		}
		items := selectedDay.Worklogs
		if unassigned {
			items = backlog
		}
		return worklogResultMsg{
			generation:  generation,
			date:        date,
			items:       items,
			day:         selectedDay,
			settings:    result.Settings,
			metadata:    result.Metadata,
			summary:     result.Summary,
			contextDays: result.Days,
		}
	}
}

func (m *model) startWorkspaceOpen() tea.Cmd {
	m.workspaceGen++
	m.workspaceLoading = true
	return m.workspaceCmd(m.workspaceGen)
}

func (m model) workspaceCmd(generation int) tea.Cmd {
	return func() tea.Msg {
		ws, err := m.deps.openWorkspace(m.ctx)
		return workspaceResultMsg{generation: generation, workspace: ws, err: err}
	}
}

func tickCmd() tea.Cmd {
	return tea.Tick(time.Second, func(value time.Time) tea.Msg { return pollTickMsg(value) })
}

func (m model) pollCmd() tea.Cmd {
	return func() tea.Msg {
		changed, err := m.workspace.tracker.Poll(m.ctx)
		if err != nil {
			return pollResultMsg{err: err}
		}
		activityChanged, err := m.workspace.activityTracker.Poll(m.ctx)
		return pollResultMsg{changed: changed, activityChanged: activityChanged, err: err}
	}
}

func (m model) consumeTrackerCmd(refresh refreshScope) tea.Cmd {
	if m.workspace == nil {
		return nil
	}
	return func() tea.Msg {
		_, err := m.workspace.tracker.Poll(m.ctx)
		return trackerConsumedMsg{err: err, refresh: refresh}
	}
}

func refreshForMutation(kind string) refreshScope {
	switch kind {
	case "restore", "restore-day", "delete", "delete-day":
		return refreshWorklogs | refreshTrash | refreshIssues
	case "add", "edit", "move":
		return refreshWorklogs | refreshIssues
	default:
		return refreshWorkspace
	}
}

func (m model) deleteCmd(item worklogs.LocalWorklog) tea.Cmd {
	ws := m.workspace
	ctx := m.ctx
	return func() tea.Msg {
		if err := m.deps.checkWritable(ws.sqlitePath, "tui worklog delete"); err != nil {
			return mutationResultMsg{kind: "delete", err: err}
		}
		_, err := ws.mutations.Delete(ctx, item.ID, item.Revision)
		return mutationResultMsg{kind: "delete", err: err}
	}
}

func (m model) deleteDayCmd(date time.Time, items []worklogs.LocalWorklog) tea.Cmd {
	ws := m.workspace
	checkWritable := m.deps.checkWritable
	ctx := m.ctx
	dateValue := date.Format("2006-01-02")
	expected := make([]worklogs.DeleteExpectation, 0, len(items))
	for _, item := range items {
		expected = append(expected, worklogs.DeleteExpectation{ID: item.ID, Revision: item.Revision})
	}
	return func() tea.Msg {
		if err := checkWritable(ws.sqlitePath, "tui worklog day delete"); err != nil {
			return mutationResultMsg{kind: "delete-day", err: err}
		}
		result, err := ws.mutations.DeleteBatchExpected(ctx, ws.cfg, worklogs.ListFilters{From: dateValue, To: dateValue}, expected)
		return mutationResultMsg{kind: "delete-day", deleted: len(result.Deleted), err: err}
	}
}

func (m model) restoreTrashCmd(item worklogs.TrashRecord) tea.Cmd {
	ws := m.workspace
	ctx := m.ctx
	return func() tea.Msg {
		if err := m.deps.checkWritable(ws.sqlitePath, "tui trash restore"); err != nil {
			return mutationResultMsg{kind: "restore", err: err}
		}
		_, err := ws.trash.RestoreTrash(ctx, ws.cfg, item.ID)
		return mutationResultMsg{kind: "restore", deleted: 1, err: err}
	}
}

func (m model) restoreTrashDayCmd(date time.Time, items []worklogs.TrashRecord) tea.Cmd {
	ws := m.workspace
	ctx := m.ctx
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	dateValue := date.Format("2006-01-02")
	return func() tea.Msg {
		if err := m.deps.checkWritable(ws.sqlitePath, "tui trash day restore"); err != nil {
			return mutationResultMsg{kind: "restore-day", err: err}
		}
		result, err := ws.trash.RestoreTrashBatchExpected(ctx, ws.cfg, worklogs.TrashFilters{ListFilters: worklogs.ListFilters{From: dateValue, To: dateValue}, StorageScope: worklogs.TrashScopeLocal}, ids)
		return mutationResultMsg{kind: "restore-day", deleted: len(result.Items), err: err}
	}
}

func firstText(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func (m model) selectedWorklog() *worklogs.LocalWorklog {
	if m.worklogSelected < 0 || m.worklogSelected >= len(m.worklogs) {
		return nil
	}
	if m.worklogFilter != nil && m.isWorklogList() && !slices.Contains(m.visibleWorklogIndices(), m.worklogSelected) {
		return nil
	}
	return &m.worklogs[m.worklogSelected]
}

func (m model) selectedWorklogID() string {
	if selected := m.selectedWorklog(); selected != nil {
		return selected.ID
	}
	return ""
}

func (m *model) restoreWorklogSelection(id string) {
	visible := m.visibleWorklogIndices()
	if id != "" {
		for _, index := range visible {
			if m.worklogs[index].ID == id {
				m.worklogSelected = index
				return
			}
		}
	}
	if m.worklogFilter != nil && m.isWorklogList() {
		m.worklogSelected = -1
		if len(visible) > 0 {
			m.worklogSelected = visible[0]
		}
		return
	}
	m.worklogSelected = clampIndex(m.worklogSelected, len(m.worklogs))
}

func (m model) selectedTrash() *worklogs.TrashRecord {
	if m.trashSelected < 0 || m.trashSelected >= len(m.trashItems) {
		return nil
	}
	return &m.trashItems[m.trashSelected]
}

func (m model) selectedTrashID() string {
	if item := m.selectedTrash(); item != nil {
		return item.ID
	}
	return ""
}

func (m *model) restoreTrashSelection(id string) {
	for index := range m.trashItems {
		if m.trashItems[index].ID == id {
			m.trashSelected = index
			return
		}
	}
	m.trashSelected = clampIndex(m.trashSelected, len(m.trashItems))
}

func trashForDate(items []worklogs.TrashRecord, date time.Time, location *time.Location) []worklogs.TrashRecord {
	result := make([]worklogs.TrashRecord, 0)
	for _, item := range items {
		if sameDay(item.StartedAtUTC.In(location), date) {
			result = append(result, item)
		}
	}
	return result
}

func restorableLocalTrash(items []worklogs.TrashRecord) []worklogs.TrashRecord {
	result := make([]worklogs.TrashRecord, 0, len(items))
	for _, item := range items {
		if item.StorageScope == worklogs.TrashScopeLocal && item.SourceWorklogID != nil {
			result = append(result, item)
		}
	}
	return result
}

func (m model) close() {
	if m.issuePull != nil {
		m.issuePull.cancel()
	}
	if m.statusCancel != nil {
		m.statusCancel()
	}
	if m.planOperation != nil && m.planOperation.cancel != nil {
		m.planOperation.cancel()
	}
	if m.workspace != nil && m.workspace.close != nil {
		_ = m.workspace.close()
	}
}

func formatDurationInput(seconds int) string {
	duration := time.Duration(seconds) * time.Second
	hours := int(duration / time.Hour)
	minutes := int(duration%time.Hour) / int(time.Minute)
	if hours > 0 && minutes > 0 {
		return fmt.Sprintf("%dh%dm", hours, minutes)
	}
	if hours > 0 {
		return fmt.Sprintf("%dh", hours)
	}
	return fmt.Sprintf("%dm", minutes)
}

func beginningOfDay(value time.Time, location *time.Location) time.Time {
	local := value.In(location)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location)
}

func weekBounds(date time.Time) (time.Time, time.Time) {
	day := beginningOfDay(date, date.Location())
	daysSinceMonday := (int(day.Weekday()) + 6) % 7
	start := day.AddDate(0, 0, -daysSinceMonday)
	return start, start.AddDate(0, 0, 6)
}

func sameDay(left, right time.Time) bool {
	return left.Year() == right.Year() && left.Month() == right.Month() && left.Day() == right.Day()
}

func clampIndex(index, length int) int {
	if length == 0 {
		return 0
	}
	return min(max(index, 0), length-1)
}
