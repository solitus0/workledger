package tui

import (
	"errors"
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/solitus0/workledger/internal/worklogs"
)

func (m model) handleMutationResult(msg mutationResultMsg) (tea.Model, tea.Cmd) {
	if msg.draftGeneration != 0 {
		if m.form != nil && msg.draftGeneration == m.form.generation {
			return m.applyWorklogSaveResult(msg)
		}
		if msg.err == nil {
			return m, m.consumeTrackerCmd(refreshForMutation(msg.kind) | msg.refresh)
		}
		return m, nil
	}
	if msg.kind == "move" && m.move != nil {
		m.move.saving = false
		if msg.err != nil {
			m.move.err = msg.err.Error()
			m.move.preview.Positions = nil
			if errors.Is(msg.err, worklogs.ErrPlacementChanged) {
				return m, m.loadMove(m.move.preview.Source.Revision)
			}
			return m, nil
		}
		m.selectAfterID = m.move.preview.Source.ID
		m.move = nil
	}
	if msg.err != nil {
		restoring := msg.kind == "restore" || msg.kind == "restore-day"
		var validation worklogs.ValidationError
		switch {
		case restoring && errors.As(msg.err, &validation) && validation.Conflict != nil:
			m.setNotice(noticeError, "restore conflict; no worklogs were restored")
		case restoring && errors.Is(msg.err, worklogs.ErrConflict):
			m.setNotice(noticeWarning, "trash changed externally; nothing was restored")
		case errors.Is(msg.err, worklogs.ErrConflict):
			m.setNotice(noticeWarning, "worklog changed externally; list reloaded")
		default:
			m.setNotice(noticeError, msg.err.Error())
			return m, nil
		}
		return m, m.refreshCmd(refreshWorkspace)
	}
	m.overlay = noOverlay
	m.setNotice(noticeSuccess, msg.kind+" succeeded")
	if msg.kind == "delete-day" {
		m.setNotice(noticeSuccess, fmt.Sprintf("deleted %s from %s", pluralizeWorklogs(msg.deleted), m.selectedDate.Format("2006-01-02")))
	}
	if msg.kind == "restore" {
		m.setNotice(noticeSuccess, "restored worklog from trash")
	}
	if msg.kind == "restore-day" {
		m.setNotice(noticeSuccess, fmt.Sprintf("restored %s on %s", pluralizeWorklogs(msg.deleted), m.selectedDate.Format("2006-01-02")))
	}
	return m, m.consumeTrackerCmd(refreshForMutation(msg.kind) | msg.refresh)
}
