package tui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/solitus0/workledger/internal/presets"
	"github.com/solitus0/workledger/internal/worklogs"
)

type worklogDraftState struct {
	form                     *formState
	draftGeneration          int
	previewGen               int
	issueSuggestionGen       int
	formMetadataGen          int
	descriptionSuggestionGen int
	formError                string
	conflict                 *worklogs.ConflictDetail
}

type issueSuggestionsResultMsg struct {
	generation int
	prefix     string
	items      []string
	err        error
}

type formMetadataResultMsg struct {
	generation int
	issueKey   string
	metadata   map[string]worklogs.IssueMetadata
	err        error
}

type issueSuggestionsReadyMsg struct{ generation int }

type descriptionSuggestionsResultMsg struct {
	generation int
	issueKey   string
	items      []string
	err        error
}

type previewReadyMsg struct {
	generation int
}

type previewResultMsg struct {
	generation int
	records    []worklogs.LocalWorklog
	day        *worklogs.PlacementDay
	metadata   map[string]worklogs.IssueMetadata
	err        error
}

func (m model) updateWorklogDraftResult(message tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := message.(type) {
	case formMetadataResultMsg:
		if m.form == nil || msg.generation != m.formMetadataGen || msg.issueKey != strings.TrimSpace(m.form.inputs[issueInput].Value()) {
			return m, nil
		}
		if m.issueMetadata == nil {
			m.issueMetadata = map[string]worklogs.IssueMetadata{}
		}
		delete(m.issueMetadata, msg.issueKey)
		if msg.err == nil {
			if item, ok := msg.metadata[msg.issueKey]; ok {
				m.issueMetadata[msg.issueKey] = item
			}
		}
		return m, nil
	case issueSuggestionsResultMsg:
		if m.form == nil || m.form.editing || msg.generation != m.issueSuggestionGen ||
			msg.prefix != strings.ToUpper(strings.TrimSpace(m.form.inputs[issueInput].Value())) {
			return m, nil
		}
		if msg.err == nil {
			m.form.inputs[issueInput].SetSuggestions(msg.items)
			m.form.suggestedIssue = ""
			if len(msg.items) > 0 {
				m.form.suggestedIssue = msg.items[0]
			}
		}
		return m, nil
	case issueSuggestionsReadyMsg:
		if m.form == nil || m.form.editing || msg.generation != m.issueSuggestionGen {
			return m, nil
		}
		return m, m.issueSuggestionsCmd(msg.generation)
	case descriptionSuggestionsResultMsg:
		if m.form == nil || msg.generation != m.descriptionSuggestionGen ||
			!strings.EqualFold(strings.TrimSpace(m.form.inputs[issueInput].Value()), msg.issueKey) {
			return m, nil
		}
		if msg.err == nil {
			m.form.inputs[descriptionInput].SetSuggestions(msg.items)
			m.form.suggestedDescription = ""
			if len(msg.items) > 0 {
				m.form.suggestedDescription = msg.items[0]
			}
		}
		return m, nil
	case previewReadyMsg:
		if m.form == nil || m.form.editing || msg.generation != m.form.previewGeneration {
			return m, nil
		}
		return m, m.previewCmd(msg.generation)
	case previewResultMsg:
		if m.form == nil || msg.generation != m.form.previewGeneration {
			return m, nil
		}
		m.form.previewLoading = false
		if m.form.errorField == placementField {
			m.formError = ""
		}
		m.form.previewRecords = nil
		m.form.previewDay = msg.day
		m.form.previewError = ""
		m.form.previewConflict = ""
		m.form.previewOvertimeAvailable = false
		if msg.err != nil {
			if m.form.placement == manualPlacement {
				m.form.previewError = msg.err.Error()
				if record, reason, ok := manualConflictPreview(msg.err); ok {
					m.form.previewRecords = []worklogs.LocalWorklog{record}
					m.form.previewConflict = reason
				}
			} else {
				m.form.previewError, m.form.previewOvertimeAvailable = automaticPlacementFeedback(msg.err)
			}
		} else {
			m.form.previewRecords = msg.records
		}
		delete(m.issueMetadata, strings.TrimSpace(m.form.inputs[issueInput].Value()))
		if len(msg.metadata) > 0 {
			if m.issueMetadata == nil {
				m.issueMetadata = make(map[string]worklogs.IssueMetadata)
			}
			for key, metadata := range msg.metadata {
				m.issueMetadata[key] = metadata
			}
		}
		return m, nil
	}
	return m, nil
}

func (m model) submitFormCmd() tea.Cmd {
	form := *m.form
	ws := m.workspace
	checkWritable := m.deps.checkWritable
	selectedDate := m.selectedDate
	return func() tea.Msg {
		result := mutationResultMsg{draftGeneration: form.generation, kind: "save"}
		if err := checkWritable(ws.sqlitePath, "tui worklog save"); err != nil {
			result.err = err
			return result
		}
		description := form.inputs[descriptionInput].Value()
		if form.editing {
			issue := strings.TrimSpace(form.inputs[issueInput].Value())
			started := normalizeFormStart(form.inputs[startInput].Value())
			duration := normalizeTUIDuration(form.inputs[durationInput].Value())
			result.kind = "edit"
			_, result.err = ws.mutations.Update(form.ctx, ws.cfg, form.id, worklogs.PatchInput{
				IssueKey: &issue, Started: &started, Duration: &duration, Description: &description,
				Force: form.force, ExpectedRevision: form.revision,
			})
			return result
		}

		input := form.addInput(selectedDate, ws.cfg.Location, description)
		if form.automaticPlacement() {
			input.ExpectedPlacement = placementExpectations(form.previewRecords)
		} else {
			input.Force = form.force
		}
		result.kind = "add"
		var added worklogs.AddResult
		if form.sourcePresetID != "" {
			result.refresh = refreshPresets
			added, result.err = ws.presets.ApplyDraft(form.ctx, ws.cfg, form.sourcePresetID, form.sourcePresetRevision, input)
			if errors.Is(result.err, presets.ErrConflict) {
				result.kind = "preset-source"
			}
		} else {
			added, result.err = ws.mutations.Add(form.ctx, ws.cfg, input)
		}
		result.records = added.Records
		return result
	}
}

func (form formState) addInput(date time.Time, location *time.Location, description string) worklogs.AddInput {
	issue := strings.TrimSpace(form.inputs[issueInput].Value())
	duration := normalizeTUIDuration(form.inputs[durationInput].Value())
	if form.automaticPlacement() {
		return automaticAddInput(date, form.placement, form.overtime, form.noLunch, issue, duration, description)
	}
	return worklogs.AddInput{
		IssueKey: issue, Duration: duration, Description: description,
		Started: manualAddStart(date, location, form.inputs[startInput].Value()),
	}
}

func (m *model) openAddForm() tea.Cmd {
	form := m.newForm(false, "", 0, "", "", "", "")
	form.suggestedStart = suggestedManualStart(m.worklogs, m.selectedDate, m.workspace.cfg.Location)
	m.openWorklogDraft(form)
	return m.scheduleIssueSuggestions(false)
}

func (m *model) openEditForm(item worklogs.LocalWorklog) {
	local := item.StartedAtUTC.In(m.workspace.cfg.Location)
	form := m.newForm(true, item.ID, item.Revision, item.IssueKey, local.Format("2006-01-02 15:04"), formatDurationInput(item.DurationSeconds), item.Description)
	m.openWorklogDraft(form)
}

func (m model) newForm(editing bool, id string, revision int64, issue, started, duration, description string) formState {
	values := []string{issue, started, duration, description}
	startPlaceholder := "HH:MM"
	if editing {
		startPlaceholder = "YYYY-MM-DD HH:MM"
	}
	placeholders := []string{"Optional, e.g. PROJ-123", startPlaceholder, "1h30m", "What was done"}
	var inputs [4]textinput.Model
	for index := range inputs {
		input := textinput.New()
		if m.deps.noColor {
			input.SetVirtualCursor(false)
			input.SetStyles(textinput.Styles{})
		} else {
			input.SetStyles(m.colors.textInputStyles())
		}
		input.Prompt = ""
		input.Placeholder = placeholders[index]
		input.SetValue(values[index])
		input.SetWidth(48)
		inputs[index] = input
	}
	inputs[0].CharLimit = 64
	inputs[0].ShowSuggestions = true
	inputs[1].CharLimit = 5
	if editing {
		inputs[1].CharLimit = 32
	}
	inputs[2].CharLimit = 24
	inputs[3].CharLimit = 240
	inputs[3].ShowSuggestions = true
	placement := fillPlacement
	if editing {
		placement = manualPlacement
	}
	form := formState{inputs: inputs, focus: issueField, errorField: issueField, editing: editing, id: id, revision: revision, placement: placement}
	form.inputs[issueInput].Focus()
	return form
}

func (m *model) restyleFormInputs() {
	if m.form == nil || m.deps.noColor {
		return
	}
	styles := m.colors.textInputStyles()
	for index := range m.form.inputs {
		m.form.inputs[index].SetStyles(styles)
	}
}

func (m model) issueSuggestionsCmd(generation int) tea.Cmd {
	ws := m.workspace
	ctx := m.form.ctx
	prefix := strings.ToUpper(strings.TrimSpace(m.form.inputs[issueInput].Value()))
	return func() tea.Msg {
		used, _, err := ws.worklogs.ListUsedIssues(ctx, worklogs.IssueFindByPrefix, prefix, issueSuggestionLimit, 0)
		items := make([]string, 0, len(used))
		for _, item := range used {
			items = append(items, item.IssueKey)
		}
		return issueSuggestionsResultMsg{generation: generation, prefix: prefix, items: items, err: err}
	}
}

func (m *model) scheduleIssueSuggestions(debounce bool) tea.Cmd {
	if m.form == nil || m.form.editing {
		return nil
	}
	m.issueSuggestionGen++
	m.form.inputs[issueInput].SetSuggestions(nil)
	m.form.suggestedIssue = ""
	generation := m.issueSuggestionGen
	if debounce {
		return tea.Tick(120*time.Millisecond, func(time.Time) tea.Msg {
			return issueSuggestionsReadyMsg{generation: generation}
		})
	}
	return m.issueSuggestionsCmd(generation)
}

func (m *model) descriptionSuggestionsCmd() tea.Cmd {
	issueKey := strings.ToUpper(strings.TrimSpace(m.form.inputs[issueInput].Value()))
	m.descriptionSuggestionGen++
	m.form.inputs[descriptionInput].SetSuggestions(nil)
	m.form.suggestedDescription = ""
	if issueKey == "" {
		return nil
	}
	generation := m.descriptionSuggestionGen
	ws := m.workspace
	ctx := m.form.ctx
	return func() tea.Msg {
		items, err := ws.worklogs.ListRecentDescriptions(ctx, issueKey, descriptionSuggestionLimit)
		return descriptionSuggestionsResultMsg{generation: generation, issueKey: issueKey, items: items, err: err}
	}
}

func (m *model) invalidateDescriptionSuggestions() {
	m.descriptionSuggestionGen++
	m.form.inputs[descriptionInput].SetSuggestions(nil)
	m.form.suggestedDescription = ""
}

func (m *model) focusForm(field formField) {
	for i := range m.form.inputs {
		m.form.inputs[i].Blur()
	}
	m.form.focus = field
	if index, ok := inputIndexForField(field); ok {
		m.form.inputs[index].Focus()
	}
}

func (m *model) moveFormFocus(delta int) tea.Cmd {
	fields := m.formFields()
	current := 0
	for index, field := range fields {
		if field == m.form.focus {
			current = index
			break
		}
	}
	currentField := fields[current]
	if currentField == durationField {
		m.normalizeDurationInput()
	}
	next := (current + delta + len(fields)) % len(fields)
	m.focusForm(fields[next])
	if currentField == issueField {
		return m.descriptionSuggestionsCmd()
	}
	return nil
}

func (m *model) normalizeDurationInput() {
	input := m.form.inputs[durationInput]
	input.SetValue(normalizeTUIDuration(input.Value()))
	m.form.inputs[durationInput] = input
}

func normalizeTUIDuration(value string) string {
	trimmed := strings.TrimSpace(value)
	compact := strings.Join(strings.Fields(trimmed), "")
	if hoursText, minutesText, found := strings.Cut(compact, ":"); found &&
		strings.Count(compact, ":") == 1 && decimalDigits(hoursText) && decimalDigits(minutesText) {
		hours, hoursErr := strconv.Atoi(hoursText)
		minutes, minutesErr := strconv.Atoi(minutesText)
		if hoursErr == nil && minutesErr == nil && minutes < 60 {
			switch {
			case hours == 0:
				return fmt.Sprintf("%dm", minutes)
			case minutes == 0:
				return fmt.Sprintf("%dh", hours)
			default:
				return fmt.Sprintf("%dh%dm", hours, minutes)
			}
		}
	}
	if _, err := time.ParseDuration(compact); err == nil {
		return compact
	}
	return trimmed
}

func decimalDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

func suggestedManualStart(items []worklogs.LocalWorklog, selectedDate time.Time, location *time.Location) string {
	if location == nil {
		location = selectedDate.Location()
	}
	var latestEnd time.Time
	for _, item := range items {
		if item.DurationSeconds <= 0 || !sameDay(item.StartedAtUTC.In(location), selectedDate.In(location)) {
			continue
		}
		end := item.StartedAtUTC.Add(time.Duration(item.DurationSeconds) * time.Second)
		if latestEnd.IsZero() || end.After(latestEnd) {
			latestEnd = end
		}
	}
	if latestEnd.IsZero() {
		return ""
	}
	if truncated := latestEnd.Truncate(time.Minute); !latestEnd.Equal(truncated) {
		latestEnd = truncated.Add(time.Minute)
	}
	localEnd := latestEnd.In(location)
	if !sameDay(localEnd, selectedDate.In(location)) || ambiguousLocalMinute(latestEnd, location) {
		return ""
	}
	return localEnd.Format("15:04")
}

func ambiguousLocalMinute(value time.Time, location *time.Location) bool {
	local := value.In(location)
	matches := 0
	for offset := -4 * time.Hour; offset <= 4*time.Hour; offset += time.Minute {
		candidate := value.Add(offset).In(location)
		if candidate.Year() == local.Year() && candidate.Month() == local.Month() && candidate.Day() == local.Day() &&
			candidate.Hour() == local.Hour() && candidate.Minute() == local.Minute() {
			matches++
			if matches > 1 {
				return true
			}
		}
	}
	return false
}

func (m model) formFields() []formField {
	if m.form.editing {
		return []formField{issueField, startField, durationField, descriptionField}
	}
	if m.form.placement == manualPlacement {
		return []formField{issueField, startField, durationField, descriptionField}
	}
	return []formField{issueField, durationField, descriptionField}
}

func inputIndexForField(field formField) (int, bool) {
	switch field {
	case issueField:
		return issueInput, true
	case startField:
		return startInput, true
	case durationField:
		return durationInput, true
	case descriptionField:
		return descriptionInput, true
	default:
		return 0, false
	}
}

func (m model) changePlacement(delta int) (tea.Model, tea.Cmd) {
	placements := []placementMode{manualPlacement, fitPlacement, fillPlacement}
	index := 0
	for candidate, placement := range placements {
		if placement == m.form.placement {
			index = candidate
			break
		}
	}
	m.form.placement = placements[(index+delta+len(placements))%len(placements)]
	m.formError = ""
	return m, m.schedulePreview()
}

func (m *model) resizeForm() {
	if m.form == nil {
		return
	}
	width := max(12, m.formContentWidth()-15)
	for index := range m.form.inputs {
		m.form.inputs[index].SetWidth(width)
	}
}

func (m *model) invalidatePreview() {
	m.previewGen++
	m.form.previewGeneration = m.previewGen
	m.formMetadataGen++
	m.form.previewLoading = false
	m.form.previewRecords = nil
	m.form.previewDay = nil
	m.form.previewError = ""
	m.form.previewConflict = ""
	m.form.previewOvertimeAvailable = false
}

func (m *model) schedulePreview() tea.Cmd {
	if m.form == nil {
		return nil
	}
	m.invalidatePreview()
	if m.form.editing {
		return m.formMetadataCmd()
	}
	if strings.TrimSpace(m.form.inputs[durationInput].Value()) == "" ||
		(m.form.placement == manualPlacement && strings.TrimSpace(m.form.inputs[startInput].Value()) == "") {
		return m.formMetadataCmd()
	}
	m.form.previewLoading = true
	generation := m.form.previewGeneration
	return tea.Tick(150*time.Millisecond, func(time.Time) tea.Msg {
		return previewReadyMsg{generation: generation}
	})
}

func (m model) previewCmd(generation int) tea.Cmd {
	ws, ctx := m.workspace, m.form.ctx
	date := m.selectedDate
	input := m.form.addInput(date, ws.cfg.Location, "placement preview")
	return func() tea.Msg {
		result, err := ws.worklogs.PreviewAdd(ctx, ws.cfg, input)
		metadata, metadataErr := ws.worklogs.LookupIssueMetadata(ctx, []string{input.IssueKey})
		if metadataErr != nil {
			metadata = nil
		}
		return previewResultMsg{generation: generation, records: result.Records, day: result.PlacementDay, metadata: metadata, err: err}
	}
}

func (m model) previewInputField(field formField) bool {
	if field == issueField || field == durationField {
		return true
	}
	return m.form.placement == manualPlacement && field == startField
}

func manualConflictPreview(err error) (worklogs.LocalWorklog, string, bool) {
	var validation worklogs.ValidationError
	if !errors.As(err, &validation) || validation.Conflict == nil {
		return worklogs.LocalWorklog{}, "", false
	}
	attempted := validation.Conflict.Attempted
	startedAt, parseErr := time.Parse(time.RFC3339, attempted.StartedAtUTC)
	if parseErr != nil || attempted.DurationSeconds <= 0 {
		return worklogs.LocalWorklog{}, "", false
	}
	reason := validation.Conflict.Reason
	if reason == "" {
		reason = "conflict"
	}
	return worklogs.LocalWorklog{
		IssueKey:        attempted.IssueKey,
		StartedAtUTC:    startedAt,
		DurationSeconds: attempted.DurationSeconds,
		Description:     attempted.Description,
	}, reason, true
}

func automaticAddInput(date time.Time, placement placementMode, overtime, noLunch bool, issue, duration, description string) worklogs.AddInput {
	dateValue := date.Format("2006-01-02")
	return worklogs.AddInput{
		IssueKey:    issue,
		Fit:         placement == fitPlacement,
		Fill:        placement == fillPlacement,
		Overtime:    overtime,
		NoLunch:     noLunch,
		From:        dateValue,
		To:          dateValue,
		Duration:    duration,
		Description: description,
	}
}

func placementExpectations(records []worklogs.LocalWorklog) []worklogs.PlacementExpectation {
	expected := make([]worklogs.PlacementExpectation, 0, len(records))
	for _, record := range records {
		expected = append(expected, worklogs.PlacementExpectation{
			StartedAtUTC:    record.StartedAtUTC,
			DurationSeconds: record.DurationSeconds,
		})
	}
	return expected
}

func automaticPlacementFeedback(err error) (message string, laterStartAvailable bool) {
	if field, message := validationFeedback(err); field == "duration" {
		return message, false
	}
	var validation worklogs.ValidationError
	if errors.As(err, &validation) {
		switch validation.PlacementAvailability {
		case worklogs.PlacementAvailableWithLaterStart:
			return "No eligible placement is available; allowing later starts can succeed.", true
		case worklogs.PlacementUnavailable:
			return "No free slot is available on the selected day.", false
		}
	}
	return err.Error(), false
}

func normalizeFormStart(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 10 && value[10] == ' ' {
		return value[:10] + "T" + value[11:]
	}
	return value
}

func manualAddStart(selectedDate time.Time, location *time.Location, value string) string {
	if location == nil {
		location = selectedDate.Location()
	}
	return selectedDate.In(location).Format("2006-01-02") + "T" + strings.TrimSpace(value)
}

// Form metadata remains available before duration or placement is entered.
func (m *model) formMetadataCmd() tea.Cmd {
	m.formMetadataGen++
	if m.form == nil || m.workspace == nil {
		return nil
	}
	issue := strings.TrimSpace(m.form.inputs[issueInput].Value())
	if !worklogs.IsValidIssueKey(issue) {
		return nil
	}
	generation, ws, ctx := m.formMetadataGen, m.workspace, m.form.ctx
	return func() tea.Msg {
		metadata, err := ws.worklogs.LookupIssueMetadata(ctx, []string{issue})
		return formMetadataResultMsg{generation: generation, issueKey: issue, metadata: metadata, err: err}
	}
}

func (m *model) updateWorklogStartSuggestion() {
	if m.form != nil && !m.form.editing {
		m.form.suggestedStart = suggestedManualStart(m.worklogs, m.selectedDate, m.workspace.cfg.Location)
	}
}

func (m *model) worklogDraftLedgerChanged() tea.Cmd {
	var cmds []tea.Cmd
	cmds = append(cmds, m.descriptionSuggestionsCmd())
	if m.issuePicker != nil {
		cmds = append(cmds, m.loadIssuePickerPage(m.issuePicker.page, false))
	}
	if m.form.editing {
		cmds = append(cmds, m.formMetadataCmd())
		m.form.stale = true
		m.setNotice(noticeWarning, "worklogs changed externally; reload before saving")
	} else {
		m.setNotice(noticeInfo, "availability changed; recalculating placement")
		cmds = append(cmds, m.scheduleIssueSuggestions(false), m.startWorklogLoad(), m.schedulePreview())
	}
	return tea.Batch(cmds...)
}

type formState struct {
	ctx                      context.Context
	cancel                   context.CancelFunc
	generation               int
	inputs                   [4]textinput.Model
	focus                    formField
	editing                  bool
	id                       string
	revision                 int64
	stale                    bool
	saving                   bool
	errorField               formField
	force                    bool
	placement                placementMode
	overtime                 bool
	noLunch                  bool
	previewGeneration        int
	previewLoading           bool
	previewRecords           []worklogs.LocalWorklog
	previewDay               *worklogs.PlacementDay
	previewError             string
	previewConflict          string
	previewOvertimeAvailable bool
	suggestedIssue           string
	suggestedStart           string
	suggestedDescription     string
	sourcePresetID           string
	sourcePresetRevision     int64
}

type placementMode int

const (
	manualPlacement placementMode = iota
	fitPlacement
	fillPlacement
)

func (p placementMode) String() string {
	switch p {
	case fitPlacement:
		return "Fit"
	case fillPlacement:
		return "Fill"
	default:
		return "Manual"
	}
}

type formField int

const (
	placementField formField = iota
	issueField
	startField
	durationField
	descriptionField
)

const (
	issueInput = iota
	startInput
	durationInput
	descriptionInput
)

func (m *model) openAddFromPreset(item presets.Preset) tea.Cmd {
	form := m.newForm(false, "", 0, item.IssueKey, item.StartTime, formatDurationInput(item.DurationSeconds), item.Description)
	form.placement = manualPlacement
	form.sourcePresetID = item.ID
	form.sourcePresetRevision = item.Revision
	m.openWorklogDraft(form)
	return tea.Batch(m.scheduleIssueSuggestions(false), m.descriptionSuggestionsCmd(), m.schedulePreview())
}

func (m *model) openWorklogDraft(form formState) {
	m.clearWorklogDraft()
	m.draftGeneration++
	form.generation = m.draftGeneration
	form.ctx, form.cancel = context.WithCancel(m.ctx)
	m.form = &form
	m.invalidatePreview()
	m.issueSuggestionGen++
	m.descriptionSuggestionGen++
	m.resizeForm()
	m.rememberDraft()
}

func (m *model) clearWorklogDraft() {
	if m.form != nil {
		m.form.cancel()
		m.form = nil
		m.issuePicker = nil
	}
	m.formError = ""
	m.conflict = nil
}

func (form formState) automaticPlacement() bool {
	return !form.editing && form.placement != manualPlacement
}

func (m *model) selectDraftIssue(issue string) tea.Cmd {
	if m.form == nil {
		return nil
	}
	m.form.inputs[issueInput].SetValue(issue)
	m.formError = ""
	m.invalidateDescriptionSuggestions()
	return tea.Batch(m.scheduleIssueSuggestions(false), m.schedulePreview())
}

func (m model) worklogDraftActions(add func(string, string, string)) {
	if m.canOpenFormIssuePicker() {
		add("ctrl+k", "Ctrl+K", "Open issue history picker")
	}
	if !m.form.editing {
		add("ctrl+p", "Ctrl+P", "Cycle placement")
	}
	if m.form.automaticPlacement() {
		add("ctrl+o", "Ctrl+O", "Toggle late-start eligibility")
		add("ctrl+l", "Ctrl+L", "Toggle lunch availability")
	}
}
