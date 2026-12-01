package reconcile

import (
	"fmt"
	"strconv"
	"time"

	"github.com/solitus0/workledger/internal/adapter/clockify"
	"github.com/solitus0/workledger/internal/adapter/jiracloud"
	"github.com/solitus0/workledger/internal/adapter/jiradatacenter"
	"github.com/solitus0/workledger/internal/reconcile/model"
	"github.com/solitus0/workledger/internal/worklogs"
)

type scopedRemoteRow[T any] struct {
	raw T
	row model.Row
}

func diffScopedRemoteRows[T any](remoteRows []scopedRemoteRow[T], desiredRows []model.Row) ([]scopedRemoteRow[T], []model.Row) {
	remainingDesired := make(map[string][]model.Row, len(desiredRows))
	for _, row := range desiredRows {
		key := pushRowKey(row)
		remainingDesired[key] = append(remainingDesired[key], row)
	}

	deleteRows := make([]scopedRemoteRow[T], 0)
	for _, remote := range remoteRows {
		key := pushRowKey(remote.row)
		candidates := remainingDesired[key]
		if len(candidates) > 0 {
			remainingDesired[key] = candidates[1:]
			continue
		}
		deleteRows = append(deleteRows, remote)
	}

	createRows := make([]model.Row, 0)
	for _, rows := range remainingDesired {
		createRows = append(createRows, rows...)
	}

	return deleteRows, sortRows(createRows)
}

func pushRowKey(row model.Row) string {
	return row.IssueKey + "\x00" + row.StartedAtUTC.UTC().Format(time.RFC3339) + "\x00" + strconv.Itoa(row.DurationSeconds) + "\x00" + row.Description
}

func scopedRemoteRowValues[T any](rows []scopedRemoteRow[T]) []model.Row {
	items := make([]model.Row, 0, len(rows))
	for _, row := range rows {
		items = append(items, row.row)
	}
	return sortRows(items)
}

func buildClockifyScopedRows(entries []clockify.TimeEntry, tagsByID map[string]clockify.Tag, fallbackIssueKey string) []scopedRemoteRow[clockify.TimeEntry] {
	rows := make([]scopedRemoteRow[clockify.TimeEntry], 0, len(entries))
	for _, entry := range entries {
		row, ok := buildClockifyScopedRow(entry, tagsByID, fallbackIssueKey)
		if !ok {
			continue
		}
		rows = append(rows, scopedRemoteRow[clockify.TimeEntry]{raw: entry, row: row})
	}
	return rows
}

func buildClockifyScopedRow(entry clockify.TimeEntry, tagsByID map[string]clockify.Tag, fallbackIssueKey string) (model.Row, bool) {
	valid, _ := clockify.NormalizeEntries([]clockify.TimeEntry{entry}, tagsByID)
	if len(valid) == 1 {
		row := valid[0]
		if row.IssueKey == "" {
			row.IssueKey = fallbackIssueKey
		}
		return row, true
	}
	return fallbackClockifyTrashRow(entry, fallbackIssueKey)
}

func buildJiraDataScopedRows(issueKey string, scope []jiradatacenter.Worklog) []scopedRemoteRow[jiradatacenter.Worklog] {
	rows := make([]scopedRemoteRow[jiradatacenter.Worklog], 0, len(scope))
	for _, item := range scope {
		row, ok := buildJiraDataScopedRow(issueKey, item)
		if !ok {
			continue
		}
		rows = append(rows, scopedRemoteRow[jiradatacenter.Worklog]{raw: item, row: row})
	}
	return rows
}

func buildJiraDataScopedRow(issueKey string, item jiradatacenter.Worklog) (model.Row, bool) {
	startedAt, err := time.Parse("2006-01-02T15:04:05.000-0700", item.Started)
	if err != nil {
		return model.Row{}, false
	}
	description, normalizeErr := worklogs.NormalizeDescription(remoteCommentText(item.Comment))
	if normalizeErr != nil {
		description = remoteCommentText(item.Comment)
	}
	return model.Row{
		IssueKey:        issueKey,
		StartedAtUTC:    startedAt.UTC(),
		DurationSeconds: item.TimeSpentSeconds,
		Description:     description,
		SourceRowID:     item.ID,
	}, true
}

func buildJiraCloudScopedRows(issueKey string, scope []jiracloud.Worklog) []scopedRemoteRow[jiracloud.Worklog] {
	rows := make([]scopedRemoteRow[jiracloud.Worklog], 0, len(scope))
	for _, item := range scope {
		row, ok := buildJiraCloudScopedRow(issueKey, item)
		if !ok {
			continue
		}
		rows = append(rows, scopedRemoteRow[jiracloud.Worklog]{raw: item, row: row})
	}
	return rows
}

func buildJiraCloudScopedRow(issueKey string, item jiracloud.Worklog) (model.Row, bool) {
	startedAt, err := time.Parse("2006-01-02T15:04:05.000-0700", item.Started)
	if err != nil {
		return model.Row{}, false
	}
	description, normalizeErr := worklogs.NormalizeDescription(remoteCommentText(item.Comment))
	if normalizeErr != nil {
		description = remoteCommentText(item.Comment)
	}
	return model.Row{
		IssueKey:        issueKey,
		StartedAtUTC:    startedAt.UTC(),
		DurationSeconds: item.TimeSpentSeconds,
		Description:     description,
		SourceRowID:     item.ID,
	}, true
}

func normalizedRemoteDescription(text string) string {
	if normalized, err := worklogs.NormalizeDescription(text); err == nil {
		return normalized
	}
	return text
}

func validateReviewedDeletes(item PlanItem, actual []model.Row, count int) error {
	if count == 0 {
		return nil
	}
	reviewed := make(map[string]string, len(item.InspectionSummary.DeleteRows))
	for _, row := range item.InspectionSummary.DeleteRows {
		if row.SourceRowID != "" {
			reviewed[row.SourceRowID] = pushRowKey(row)
		}
	}
	if len(actual) == count {
		for _, row := range actual {
			if key, ok := reviewed[row.SourceRowID]; !ok || key != pushRowKey(row) {
				return fmt.Errorf("%w: remote deletion set changed for %s. Prepare a fresh push plan", ErrPrecondition, item.TargetIssue)
			}
			delete(reviewed, row.SourceRowID)
		}
		return nil
	}
	return fmt.Errorf("%w: remote deletion scope for %s contains unreviewable rows. Prepare a fresh push plan", ErrPrecondition, item.TargetIssue)
}

func remainingCreateRows[T any](remote []scopedRemoteRow[T], count int, desired []model.Row) ([]model.Row, error) {
	deletes, creates := diffScopedRemoteRows(remote, desired)
	if len(remote) != count || len(deletes) != 0 {
		return nil, fmt.Errorf("%w: create-only scope contains unexpected remote rows. Prepare a fresh push plan", ErrPrecondition)
	}
	return creates, nil
}

func reviewedReplacement[T any](item PlanItem, remote []scopedRemoteRow[T], count int) ([]scopedRemoteRow[T], []model.Row, error) {
	deletes, creates := diffScopedRemoteRows(remote, item.Payload)
	if len(remote) != count {
		return nil, nil, fmt.Errorf("%w: remote scope contains unreviewable rows. Prepare a fresh push plan", ErrPrecondition)
	}
	if err := validateReviewedDeletes(item, scopedRemoteRowValues(deletes), len(deletes)); err != nil {
		return nil, nil, err
	}
	return deletes, creates, nil
}
