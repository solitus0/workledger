package reconcile

import (
	"context"
	"errors"
	"fmt"

	"github.com/solitus0/workledger/internal/adapter/clockify"
	"github.com/solitus0/workledger/internal/config"
	"github.com/solitus0/workledger/internal/reconcile/model"
)

type clockifyPushDeps struct {
	client   clockifyClient
	cfg      *config.ClockifyConfig
	projects []clockify.Project
	tagsByID map[string]clockify.Tag
}

type clockifyCtxKey int

const clockifyDepsCtxKey clockifyCtxKey = iota

func withClockifyDeps(ctx context.Context, deps *clockifyPushDeps) context.Context {
	return context.WithValue(ctx, clockifyDepsCtxKey, deps)
}

func clockifyDepsFromCtx(ctx context.Context) (*clockifyPushDeps, bool) {
	d, ok := ctx.Value(clockifyDepsCtxKey).(*clockifyPushDeps)
	return d, ok
}

// prepareClockifyPushDeps performs read-only setup shared by the Clockify workers.
func (s *Service) prepareClockifyPushDeps(ctx context.Context, cfg config.EffectiveConfig) (*clockifyPushDeps, error) {
	clockifyCfg, err := config.ResolveClockifyConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("resolve Clockify configuration: %w", err)
	}

	client := s.newClockifyClient(*clockifyCfg)

	projects, err := client.ListProjects(ctx, clockifyCfg.WorkspaceID)
	if err != nil {
		return nil, fmt.Errorf("list Clockify projects: %w", err)
	}

	tagsByID, err := client.ListTags(ctx, clockifyCfg.WorkspaceID)
	if err != nil {
		return nil, fmt.Errorf("list Clockify tags: %w", err)
	}

	return &clockifyPushDeps{client: client, cfg: clockifyCfg, projects: projects, tagsByID: tagsByID}, nil
}

func (deps *clockifyPushDeps) checkTagEligibility(items []PlanItem) error {
	if clockifyCreateIssueTagIfMissing(deps.cfg) {
		return nil
	}
	for _, item := range items {
		if item.PlannedAction == "delete" {
			continue
		}
		if _, exists := findTagByName(deps.tagsByID, item.TargetIssue); !exists {
			return fmt.Errorf("%w: issue tag %q is missing and configuration forbids creating it", ErrPrecondition, item.TargetIssue)
		}
	}
	return nil
}

func (s *Service) applyClockifyPushItemWithDeps(ctx context.Context, item PlanItem, deps *clockifyPushDeps, verify func() error) (result pushApplyResult, err error) {
	mutated := false
	defer func() {
		var unconfirmed *clockify.MutationError
		if err != nil && mutated && !errors.As(err, &unconfirmed) {
			err = &clockify.MutationError{Err: err}
		}
	}()
	remove := func(entry clockify.TimeEntry) error {
		if err := deps.client.DeleteTimeEntry(ctx, deps.cfg.WorkspaceID, entry.ID); err != nil {
			return err
		}
		mutated = true
		return nil
	}
	projectMatches := matchingProjects(deps.projects, item.InspectionSummary.ProjectName)
	if len(projectMatches) != 1 {
		return pushApplyResult{}, fmt.Errorf("saved target project %q is no longer resolvable", item.InspectionSummary.ProjectName)
	}
	project := projectMatches[0]

	if item.InspectionSummary.ProjectID != "" && item.InspectionSummary.ProjectID != project.ID {
		return result, fmt.Errorf("%w: saved Clockify project changed. Prepare a fresh push plan", ErrPrecondition)
	}
	switch item.PlannedAction {
	case "create", "replace", "delete":
	default:
		return result, fmt.Errorf("unsupported push action %q", item.PlannedAction)
	}

	entries, err := deps.client.ListUserTimeEntries(ctx, deps.cfg.WorkspaceID, deps.cfg.UserID, item.WindowFromUTC, item.WindowToUTC)
	if err != nil {
		return result, err
	}
	scope := filterEntriesByProject(filterEntriesByIssue(entries, deps.tagsByID, item.TargetIssue), project.ID)
	scoped := buildClockifyScopedRows(scope, deps.tagsByID, item.TargetIssue)
	var deletes []scopedRemoteRow[clockify.TimeEntry]
	var creates []model.Row
	switch item.PlannedAction {
	case "create":
		creates, err = remainingCreateRows(scoped, len(scope), item.Payload)
	case "replace":
		deletes, creates, err = reviewedReplacement(item, scoped, len(scope))
	case "delete":
		deletes = scoped
		err = validateReviewedDeletes(item, scopedRemoteRowValues(deletes), len(scope))
	}
	if err != nil {
		return result, err
	}
	if err := verify(); err != nil {
		return result, err
	}

	var tag clockify.Tag
	if len(creates) != 0 {
		var exists bool
		tag, exists = findTagByName(deps.tagsByID, item.TargetIssue)
		if !exists {
			if !clockifyCreateIssueTagIfMissing(deps.cfg) {
				return result, fmt.Errorf("%w: issue tag %q is missing and configuration forbids creating it", ErrPrecondition, item.TargetIssue)
			}
			tag, err = deps.client.CreateTag(ctx, deps.cfg.WorkspaceID, item.TargetIssue)
			if err != nil {
				return result, fmt.Errorf("create Clockify issue tag: %w", err)
			}
			mutated = true
		}
	}
	if err := deleteReviewedRows(ctx, s, item, deletes, &result, remove); err != nil {
		return result, err
	}
	for _, row := range creates {
		if _, err := deps.client.CreateTimeEntry(ctx, deps.cfg.WorkspaceID, row, project.ID, []string{tag.ID}); err != nil {
			return result, err
		}
		mutated = true
	}
	return result, nil
}
