package reconcile

import (
	"context"
	"fmt"

	"github.com/solitus0/workledger/internal/adapter/jiradatacenter"
	"github.com/solitus0/workledger/internal/config"
	"github.com/solitus0/workledger/internal/reconcile/model"
)

// Cloud and Data Center adapters differ at the transport, but expose the same
// owned worklogs and remote mutation operations to saved push execution.
type jiraPushExecutionClient interface {
	CurrentUser(context.Context) (jiradatacenter.User, error)
	ListIssueWorklogs(context.Context, string) ([]jiradatacenter.Worklog, error)
	CreateWorklog(context.Context, string, model.Row) (jiradatacenter.Worklog, error)
	DeleteWorklog(context.Context, string, string) error
}

func (s *Service) openJiraPushTarget(cfg config.EffectiveConfig, item PlanItem) (jiraPushExecutionClient, error) {
	switch item.TargetAdapterFamily {
	case "jira-cloud":
		instance, err := requireJiraCloudInstance(cfg, item.TargetAdapterInstance)
		if err != nil {
			return nil, err
		}
		return s.newJiraCloudClient(instance), nil
	case "jira-data-center":
		instance, err := requireJiraDataInstance(cfg, item.TargetAdapterInstance)
		if err != nil {
			return nil, err
		}
		return s.newJiraDataClient(instance), nil
	default:
		return nil, fmt.Errorf("unsupported target adapter family %q", item.TargetAdapterFamily)
	}
}

func loadOwnedJiraScope(ctx context.Context, client jiraPushExecutionClient, item PlanItem) ([]jiradatacenter.Worklog, error) {
	user, err := client.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	worklogs, err := client.ListIssueWorklogs(ctx, item.TargetIssue)
	if err != nil {
		return nil, err
	}
	return filterJiraWorklogsByUserAndWindow(worklogs, user, item.WindowFromUTC, item.WindowToUTC), nil
}

func (s *Service) loadCurrentJiraScope(ctx context.Context, cfg config.EffectiveConfig, item PlanItem) ([]model.Row, error) {
	client, err := s.openJiraPushTarget(cfg, item)
	if err != nil {
		return nil, err
	}
	scope, err := loadOwnedJiraScope(ctx, client, item)
	if err != nil {
		return nil, err
	}
	return sortRows(normalizeJiraScope(scope)), nil
}

func (s *Service) applyJiraPushItem(ctx context.Context, cfg config.EffectiveConfig, item PlanItem, verify func() error) (pushApplyResult, error) {
	var result pushApplyResult
	client, err := s.openJiraPushTarget(cfg, item)
	if err != nil {
		return result, err
	}
	scope, err := loadOwnedJiraScope(ctx, client, item)
	if err != nil {
		return result, err
	}

	scoped := buildJiraScopedRows(item.TargetIssue, scope)
	var deletes []scopedRemoteRow[jiradatacenter.Worklog]
	var creates []model.Row
	switch item.PlannedAction {
	case "create":
		creates, err = remainingCreateRows(scoped, len(scope), item.Payload)
	case "replace":
		deletes, creates, err = reviewedReplacement(item, scoped, len(scope))
	case "delete":
		deletes = scoped
		err = validateReviewedDeletes(item, scopedRemoteRowValues(deletes), len(scope))
	default:
		return result, fmt.Errorf("unsupported push action %q", item.PlannedAction)
	}
	if err != nil {
		return result, err
	}
	if err := verify(); err != nil {
		return result, err
	}

	if err := deleteReviewedRows(ctx, s, item, deletes, &result, func(row jiradatacenter.Worklog) error {
		return client.DeleteWorklog(ctx, item.TargetIssue, row.ID)
	}); err != nil {
		return result, err
	}
	for _, row := range creates {
		if _, err := client.CreateWorklog(ctx, item.TargetIssue, row); err != nil {
			return result, err
		}
	}
	return result, nil
}
