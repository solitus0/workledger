package tui

import (
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/solitus0/workledger/internal/presets"
	"github.com/solitus0/workledger/internal/worklogs"
)

func (m model) updateForm(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.form.saving {
		return m, nil
	}
	key, isKey := msg.(tea.KeyPressMsg)
	if isKey {
		switch key.String() {
		case "esc":
			return m.cancelDraft()
		case "f2":
			m.openDetails("Worklog preview", m.draftDetails())
			return m, nil
		case "ctrl+s":
			return m.beginFormSubmit()
		case "ctrl+k":
			if m.canOpenFormIssuePicker() {
				return m, m.openIssuePicker()
			}
		case "tab":
			if inputCmd, accepted := m.acceptFormSuggestion(msg); accepted {
				return m, inputCmd
			}
			return m, m.moveFormFocus(1)
		case "enter":
			if m.form.focus == descriptionField {
				return m.beginFormSubmit()
			}
			return m, m.moveFormFocus(1)
		case "down":
			return m, m.moveFormFocus(1)
		case "shift+tab", "up":
			return m, m.moveFormFocus(-1)
		case "ctrl+p":
			if !m.form.editing {
				return m.changePlacement(1)
			}
		case "ctrl+o":
			if m.form.automaticPlacement() {
				m.form.overtime = !m.form.overtime
				m.formError = ""
				return m, m.schedulePreview()
			}
		case "ctrl+l":
			if m.form.automaticPlacement() {
				m.form.noLunch = !m.form.noLunch
				m.formError = ""
				return m, m.schedulePreview()
			}
		}
		if m.form.focus == placementField {
			switch key.String() {
			case "left", "h":
				return m.changePlacement(-1)
			case "right", "l", " ":
				return m.changePlacement(1)
			}
			return m, nil
		}
	}
	inputIndex, ok := inputIndexForField(m.form.focus)
	if !ok {
		return m, nil
	}
	before := m.form.inputs[inputIndex].Value()
	var inputCmd tea.Cmd
	input := m.form.inputs[inputIndex]
	input, inputCmd = input.Update(msg)
	m.form.inputs[inputIndex] = input
	cmds := []tea.Cmd{inputCmd}
	if before != input.Value() {
		m.formError = ""
		if m.form.focus == issueField {
			m.invalidateDescriptionSuggestions()
			cmds = append(cmds, m.scheduleIssueSuggestions(true))
			if m.form.editing {
				cmds = append(cmds, m.formMetadataCmd())
			}
		}
		if !m.form.editing && m.previewInputField(m.form.focus) {
			cmds = append(cmds, m.schedulePreview())
		}
	}
	return m, tea.Batch(cmds...)
}

func (m model) beginFormSubmit() (tea.Model, tea.Cmd) {
	if m.form.saving {
		return m, nil
	}
	m.draftError = ""
	m.normalizeDurationInput()
	if m.form.stale {
		m.overlay = reloadOverlay
		return m, nil
	}
	if m.form.automaticPlacement() {
		if m.form.previewLoading {
			m.formError = "wait for the placement preview"
			return m, nil
		}
		if len(m.form.previewRecords) == 0 {
			m.formError = firstText(m.form.previewError, "Enter a duration such as 1h30m or 90m.")
			m.form.errorField = durationField
			m.focusForm(durationField)
			return m, nil
		}
	}
	operation := "worklogs.add"
	if m.form.editing {
		operation = "worklogs.update"
	}
	summary := tuiActivitySummary("issue="+strings.ToUpper(strings.TrimSpace(m.form.inputs[issueInput].Value())), durationSummary(m.form.inputs[durationInput].Value()), "date="+m.selectedDate.Format("2006-01-02"), "placement="+strings.ToLower(m.form.placement.String()))
	m.form.saving = true
	return m, m.beginActivity(operation, summary, m.submitFormCmd())
}

func (m *model) acceptFormSuggestion(msg tea.Msg) (tea.Cmd, bool) {
	index, explicit := 0, ""
	switch m.form.focus {
	case issueField:
		index = issueInput
		explicit = m.form.suggestedIssue
	case startField:
		if m.form.editing || m.form.placement != manualPlacement {
			return nil, false
		}
		index = startInput
		explicit = m.form.suggestedStart
	case descriptionField:
		index = descriptionInput
		explicit = m.form.suggestedDescription
	default:
		return nil, false
	}

	input := m.form.inputs[index]
	before := input.Value()
	if before == "" && explicit != "" {
		input.SetValue(explicit)
	} else if input.CurrentSuggestion() != "" && input.CurrentSuggestion() != before {
		var inputCmd tea.Cmd
		input, inputCmd = input.Update(msg)
		m.form.inputs[index] = input
		if m.form.focus == issueField {
			m.invalidateDescriptionSuggestions()
			return tea.Batch(inputCmd, m.scheduleIssueSuggestions(false), m.schedulePreview()), true
		}
		return inputCmd, true
	} else {
		return nil, false
	}

	m.form.inputs[index] = input
	m.formError = ""
	if m.form.focus == issueField {
		m.invalidateDescriptionSuggestions()
		return tea.Batch(m.scheduleIssueSuggestions(false), m.schedulePreview()), true
	}
	if m.form.focus == startField {
		return m.schedulePreview(), true
	}
	return nil, true
}

func (m model) applyWorklogSaveResult(msg mutationResultMsg) (tea.Model, tea.Cmd) {
	m.form.saving = false
	if msg.err != nil {
		if msg.kind == "preset-source" && errors.Is(msg.err, presets.ErrConflict) {
			m.form.sourcePresetID = ""
			m.form.sourcePresetRevision = 0
			m.formError = "preset changed or was deleted; review this detached draft and save again"
			m.setNotice(noticeError, m.formError)
			return m, m.startPresetLoad()
		}
		if errors.Is(msg.err, worklogs.ErrPlacementChanged) {
			m.formError = "availability changed; review the updated placement"
			m.form.errorField = placementField
			m.setNotice(noticeError, m.formError)
			return m, m.schedulePreview()
		}
		var validation worklogs.ValidationError
		if errors.As(msg.err, &validation) && validation.Conflict != nil {
			if m.form.automaticPlacement() {
				m.formError = "availability changed; recalculating placement"
				m.form.errorField = placementField
				return m, m.schedulePreview()
			}
			m.conflict = validation.Conflict
			m.overlay = forceOverlay
			return m, nil
		}
		if errors.Is(msg.err, worklogs.ErrConflict) {
			m.form.stale = true
			m.overlay = reloadOverlay
			return m, nil
		}
		m.worklogValidation(msg.err)
		return m, nil
	}
	m.clearWorklogDraft()
	m.overlay = noOverlay
	m.setNotice(noticeSuccess, msg.kind+" succeeded")
	if msg.kind == "add" && len(msg.records) > 0 {
		m.selectAfterID = msg.records[0].ID
		if len(msg.records) == 1 {
			local := msg.records[0].StartedAtUTC.In(m.workspace.cfg.Location)
			m.setNotice(noticeSuccess, "added worklog at "+local.Format("15:04"))
		} else {
			m.setNotice(noticeSuccess, fmt.Sprintf("added %d worklogs", len(msg.records)))
		}
	}
	return m, m.refreshCmd(refreshForMutation(msg.kind) | msg.refresh)
}
