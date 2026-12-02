package tui

import (
	"errors"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/solitus0/workledger/internal/worklogs"
)

type dayScheduleField int

const (
	scheduleStart dayScheduleField = iota
	scheduleEnd
	scheduleLunchMode
	scheduleLunchStart
	scheduleLunchEnd
	scheduleQuota
	scheduleFieldCount
)

type lunchMode int

const (
	inheritLunch lunchMode = iota
	customLunch
	noLunch
	lunchModeCount
)

type dayScheduleForm struct {
	date                   string
	saved                  worklogs.DaySchedule
	inputs                 [scheduleFieldCount]textinput.Model
	focus                  dayScheduleField
	lunch                  lunchMode
	loading, saving, stale bool
	checking, checkNeeded  bool
	checkSeq               int
	err                    string
}

type dayScheduleLoadedMsg struct {
	generation int
	value      worklogs.DaySchedule
	err        error
}

type dayScheduleSavedMsg struct {
	err error
}

type dayScheduleRevisionMsg struct {
	generation, sequence int
	revision             string
	err                  error
}

func (msg dayScheduleSavedMsg) trackedOutcome() trackedOutcomeKind {
	return classifyTrackedOutcome(msg.err, false)
}

func (m model) canEditDaySchedule() bool {
	return m.workspace != nil && m.workspace.schedules != nil && m.worklogView != unassignedWorklogView
}

func (m *model) loadDaySchedule(date string) tea.Cmd {
	m.scheduleGen++
	m.clearNotice()
	m.scheduleForm = &dayScheduleForm{date: date, loading: true}
	service, cfg, ctx, generation := m.workspace.schedules, m.workspace.cfg, m.ctx, m.scheduleGen
	return func() tea.Msg {
		value, err := service.ShowDaySchedule(ctx, cfg, date)
		return dayScheduleLoadedMsg{generation: generation, value: value, err: err}
	}
}

func (m model) applyDayScheduleLoaded(msg dayScheduleLoadedMsg) (tea.Model, tea.Cmd) {
	form := m.scheduleForm
	if form == nil || msg.generation != m.scheduleGen {
		return m, nil
	}
	form.loading = false
	if msg.err != nil {
		form.err = msg.err.Error()
		return m, nil
	}
	form.saved = msg.value
	saved := msg.value.Overrides
	values := [scheduleFieldCount]string{scheduleText(saved.DayStart), scheduleText(saved.DayEnd)}
	if saved.QuotaSeconds != nil {
		values[scheduleQuota] = formatEstimateDuration(int64(*saved.QuotaSeconds))
	}
	switch scheduleText(saved.Lunch) {
	case "":
		form.lunch = inheritLunch
	case worklogs.ScheduleWithoutLunch:
		form.lunch = noLunch
	default:
		form.lunch = customLunch
		values[scheduleLunchStart], values[scheduleLunchEnd], _ = strings.Cut(*saved.Lunch, "-")
	}
	for index, value := range values {
		if index == int(scheduleLunchMode) {
			continue
		}
		input := textinput.New()
		if m.deps.noColor {
			input.SetStyles(textinput.Styles{})
			input.SetVirtualCursor(false)
		} else {
			input.SetStyles(m.colors.textInputStyles())
		}
		input.Prompt = ""
		input.SetWidth(15)
		input.CharLimit = 5
		input.Placeholder = "Inherit"
		switch dayScheduleField(index) {
		case scheduleLunchStart, scheduleLunchEnd:
			input.Placeholder = "HH:MM"
		case scheduleQuota:
			input.CharLimit = 24
		}
		input.SetValue(value)
		form.inputs[index] = input
	}
	if len(msg.value.Issues) > 0 {
		form.err = msg.value.Issues[0].Message
	}
	cmd := form.inputs[form.focus].Focus()
	if form.checkNeeded {
		cmd = tea.Batch(cmd, m.checkDayScheduleRevision())
	}
	return m, cmd
}

func (m *model) checkDayScheduleRevision() tea.Cmd {
	form := m.scheduleForm
	if form.stale {
		return nil
	}
	form.checkNeeded = true
	if form.loading || form.saving || form.saved.Date == "" {
		return nil
	}
	form.checkNeeded, form.checking = false, true
	form.checkSeq++
	generation, sequence := m.scheduleGen, form.checkSeq
	ws, ctx, date := m.workspace, m.ctx, form.date
	return func() tea.Msg {
		current, err := ws.schedules.ShowDaySchedule(ctx, ws.cfg, date)
		return dayScheduleRevisionMsg{generation: generation, sequence: sequence, revision: current.Revision, err: err}
	}
}

func (m model) applyDayScheduleRevision(msg dayScheduleRevisionMsg) (tea.Model, tea.Cmd) {
	form := m.scheduleForm
	if form == nil || msg.generation != m.scheduleGen || msg.sequence != form.checkSeq {
		return m, nil
	}
	form.checking = false
	if msg.err != nil {
		form.checkNeeded = true
	} else if msg.revision != form.saved.Revision {
		form.markStale()
	}
	return m, nil
}

func (form *dayScheduleForm) markStale() {
	form.stale = true
	form.err = "This date changed elsewhere. Your draft is still here."
}

type dayScheduleControls struct {
	cancel, fields, lunch, save bool
	reload                      string
}

func (form *dayScheduleForm) controls() dayScheduleControls {
	if form.saving {
		return dayScheduleControls{}
	}
	controls := dayScheduleControls{cancel: true}
	switch {
	case form.loading:
	case form.saved.Date == "":
		controls.reload = "Retry"
	default:
		controls.fields = true
		controls.lunch = form.focus == scheduleLunchMode
		controls.save = !form.stale && !form.checking && !form.checkNeeded
		if form.stale {
			controls.reload = "Reload and discard draft"
		}
	}
	return controls
}

func (controls dayScheduleControls) menuActions() []commandAction {
	var actions []commandAction
	if controls.reload != "" {
		actions = append(actions, commandAction{"ctrl+r", "Ctrl+R", controls.reload})
	}
	if controls.fields {
		actions = append(actions, commandAction{"tab", "Tab", "Next field"}, commandAction{"shift+tab", "Shift+Tab", "Previous field"})
	}
	if controls.lunch {
		actions = append(actions, commandAction{"left", "←", "Previous lunch mode"}, commandAction{"right", "→", "Next lunch mode"})
	}
	if controls.save {
		actions = append(actions, commandAction{"ctrl+s", "Ctrl+S", "Save"})
	}
	if controls.cancel {
		actions = append(actions, commandAction{"esc", "Esc", "Cancel"})
	}
	return actions
}

func (controls dayScheduleControls) footerHints() []actionHint {
	var hints []actionHint
	if controls.reload != "" {
		hints = append(hints, actionHint{"Ctrl+R", controls.reload})
	} else if controls.fields {
		hints = append(hints, actionHint{"Tab", "Fields"})
		if controls.save {
			hints = append(hints, actionHint{"Ctrl+S", "Save"})
		}
		if controls.lunch {
			hints = append(hints, actionHint{"←/→", "Lunch mode"})
		}
	}
	if controls.cancel {
		hints = append(hints, actionHint{"Esc", "Cancel"})
	}
	return hints
}

func (m model) updateDayScheduleForm(msg tea.Msg, key string) (tea.Model, tea.Cmd) {
	form := m.scheduleForm
	controls := form.controls()
	if !controls.cancel {
		return m, nil
	}
	switch key {
	case "esc":
		m.scheduleForm = nil
		return m, nil
	case "ctrl+r":
		if controls.reload != "" {
			cmd := m.loadDaySchedule(form.date)
			return m, cmd
		}
	}
	if !controls.fields {
		return m, nil
	}
	switch key {
	case "tab", "shift+tab":
		if form.focus != scheduleLunchMode {
			form.inputs[form.focus].Blur()
		}
		step := dayScheduleField(1)
		if key == "shift+tab" {
			step = -1
		}
		form.focus = (form.focus + step + scheduleFieldCount) % scheduleFieldCount
		if form.lunch != customLunch {
			switch form.focus {
			case scheduleLunchStart:
				form.focus = scheduleQuota
			case scheduleLunchEnd:
				form.focus = scheduleLunchMode
			}
		}
		if form.focus == scheduleLunchMode {
			return m, nil
		}
		cmd := form.inputs[form.focus].Focus()
		return m, cmd
	case "ctrl+s":
		if !controls.save {
			return m, nil
		}
		patch, err := form.schedulePatch()
		if err != nil {
			form.err = err.Error()
			return m, nil
		}
		form.saving, form.err = true, ""
		ws, ctx, writable := m.workspace, m.ctx, m.deps.checkWritable
		date, revision := form.date, form.saved.Revision
		cmd := m.beginActivity("worklogs.schedule.set", date, func() tea.Msg {
			if err := writable(ws.sqlitePath, "tui day schedule save"); err != nil {
				return dayScheduleSavedMsg{err: err}
			}
			_, err := ws.schedules.SetDaySchedule(ctx, ws.cfg, date, patch, &revision)
			return dayScheduleSavedMsg{err: err}
		})
		return m, cmd
	}
	if controls.lunch {
		switch key {
		case "left":
			form.lunch = (form.lunch + lunchModeCount - 1) % lunchModeCount
		case "right", "space", " ":
			form.lunch = (form.lunch + 1) % lunchModeCount
		}
		return m, nil
	}
	input, cmd := form.inputs[form.focus].Update(msg)
	form.inputs[form.focus] = input
	return m, cmd
}

func (form dayScheduleForm) schedulePatch() (worklogs.DaySchedulePatch, error) {
	patch := worklogs.DaySchedulePatch{
		DayStart:     scheduleInput(form.inputs[scheduleStart].Value()),
		DayEnd:       scheduleInput(form.inputs[scheduleEnd].Value()),
		QuotaSeconds: worklogs.ScheduleField[int]{Changed: true},
		Lunch:        worklogs.ScheduleField[string]{Changed: true},
	}
	switch form.lunch {
	case customLunch:
		patch.Lunch = scheduleInput(strings.TrimSpace(form.inputs[scheduleLunchStart].Value()) + "-" + strings.TrimSpace(form.inputs[scheduleLunchEnd].Value()))
	case noLunch:
		patch.Lunch = scheduleInput(worklogs.ScheduleWithoutLunch)
	}
	if value := strings.TrimSpace(form.inputs[scheduleQuota].Value()); value != "" {
		quota, err := worklogs.ParseScheduleQuota(value)
		if err != nil {
			return worklogs.DaySchedulePatch{}, err
		}
		patch.QuotaSeconds.Value = &quota
	}
	return patch, nil
}

func scheduleInput(value string) worklogs.ScheduleField[string] {
	value = strings.TrimSpace(value)
	field := worklogs.ScheduleField[string]{Changed: true}
	if value != "" {
		field.Value = &value
	}
	return field
}

func scheduleText(value *string) string {
	if value != nil {
		return *value
	}
	return ""
}

func (m model) applyDayScheduleSaved(msg dayScheduleSavedMsg) (tea.Model, tea.Cmd) {
	form := m.scheduleForm
	if form == nil {
		return m, nil
	}
	form.saving = false
	if msg.err != nil {
		form.err = msg.err.Error()
		if errors.Is(msg.err, worklogs.ErrConflict) {
			form.markStale()
		}
		return m, nil
	}
	m.scheduleForm = nil
	m.setNotice(noticeSuccess, "Day schedule saved")
	cmd := m.startWorklogLoad()
	return m, cmd
}

func (m model) renderDaySchedule(width, height int) string {
	form := m.scheduleForm
	lines := []string{m.paintBold("Edit day schedule · "+form.date, m.colors.Focus), ""}
	if form.loading || form.saved.Date == "" {
		lines = append(lines, firstText(form.err, "Loading saved schedule…"))
		return m.pane(strings.Join(lines, "\n"), width, height)
	}
	lines = append(lines, m.muted("Use HH:MM for clocks and a duration like 6h30m for quota."),
		m.muted("Clear day start, day end, or quota to inherit its YAML default."), "",
		"  Field            Override          YAML default")
	column := lipgloss.NewStyle().Width(18)
	row := func(field dayScheduleField, name, value, fallback string) {
		prefix := "  "
		if field == form.focus {
			prefix = m.paint("> ", m.colors.Focus)
		}
		lines = append(lines, prefix+name+strings.Repeat(" ", 17-len(name))+column.Render(value)+fallback)
	}
	defaults := form.saved.Defaults
	row(scheduleStart, "Day start", form.inputs[scheduleStart].View(), defaults.DayStart)
	row(scheduleEnd, "Day end", form.inputs[scheduleEnd].View(), defaults.DayEnd)
	mode := [...]string{"Inherit", "Custom", "No lunch"}[form.lunch]
	defaultLunch := "None"
	if defaults.Lunch != nil {
		defaultLunch = defaults.Lunch.Start + "–" + defaults.Lunch.End
	}
	row(scheduleLunchMode, "Lunch", mode, defaultLunch)
	if form.lunch == customLunch {
		row(scheduleLunchStart, "Lunch start", form.inputs[scheduleLunchStart].View(), "")
		row(scheduleLunchEnd, "Lunch end", form.inputs[scheduleLunchEnd].View(), "")
	}
	row(scheduleQuota, "Daily quota", form.inputs[scheduleQuota].View(), formatEstimateDuration(int64(defaults.DailyMinimumQuotaSeconds)))
	if form.saved.Effective.LunchOmitted && form.lunch == inheritLunch {
		lines = append(lines, "", m.muted("Saved boundaries leave inherited lunch outside the workday."))
	}
	if form.err != "" {
		lines = append(lines, "")
		lines = append(lines, wrapIssueDescription(form.err, width-2)...)
	}
	return m.pane(strings.Join(lines, "\n"), width, height)
}
