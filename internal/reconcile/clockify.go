package reconcile

import (
	"context"
	"errors"
	"time"

	"github.com/solitus0/workledger/internal/adapter/clockify"
	"github.com/solitus0/workledger/internal/config"
	"github.com/solitus0/workledger/internal/progress"
)

func (s *Service) CreateClockifyPullPlan(ctx context.Context, cfg config.EffectiveConfig, windowFrom, windowTo time.Time, options ...PlanOptions) (Plan, error) {
	plan, err := s.buildClockifyPullPlan(ctx, cfg, windowFrom, windowTo, options...)
	if err != nil {
		return Plan{}, err
	}
	if err := s.normalizePullPlan(ctx, &plan); err != nil {
		return Plan{}, err
	}
	if err := s.insertPlan(ctx, plan); err != nil {
		return Plan{}, err
	}
	return plan, nil
}

func (s *Service) buildClockifyPullPlan(ctx context.Context, cfg config.EffectiveConfig, windowFrom, windowTo time.Time, options ...PlanOptions) (Plan, error) {
	opts := resolvePlanOptions(options)
	opts.Reporter.Start(progress.Event{Phase: "fetching", Message: "plan reconcile clockify pull"})
	defer func() {
		opts.Reporter.Finish(progress.Event{Phase: "finalizing", Message: "plan reconcile clockify pull complete"})
	}()

	if cfg.File.Clockify == nil {
		return Plan{}, errors.New("clockify config is required")
	}

	clockifyCfg, err := config.ResolveClockifyConfig(cfg)
	if err != nil {
		return Plan{}, err
	}

	remote, err := s.readClockifyPlanInputs(ctx, *clockifyCfg, windowFrom, windowTo, false)
	if err != nil {
		return Plan{}, err
	}

	opts.Reporter.Event(progress.Event{Phase: "fetching", ScopeDone: 2, ScopeTotal: 2, Message: "fetched clockify entries and tags"})
	valid, invalid := clockify.NormalizeEntries(remote.entries, remote.tags)
	plan, err := s.buildClockifyPullPlanFromRows(ctx, cfg, windowFrom, windowTo, valid, invalid)
	if err != nil {
		return Plan{}, err
	}
	opts.Reporter.Event(progress.Event{Phase: "finalizing", ScopeDone: len(plan.Items), ScopeTotal: len(plan.Items), Message: "built clockify pull plan"})
	return plan, nil
}

type clockifyPlanInputs struct {
	entries  []clockify.TimeEntry
	tags     map[string]clockify.Tag
	projects []clockify.Project
}

func (s *Service) readClockifyPlanInputs(ctx context.Context, cfg config.ClockifyConfig, from, to time.Time, includeProjects bool) (clockifyPlanInputs, error) {
	release, err := reservePlanningRead(ctx)
	if err != nil {
		return clockifyPlanInputs{}, err
	}
	defer release()
	client := s.newClockifyClient(cfg)
	var remote clockifyPlanInputs
	remote.entries, err = client.ListUserTimeEntries(ctx, cfg.WorkspaceID, cfg.UserID, from, to)
	if err != nil {
		return clockifyPlanInputs{}, err
	}
	remote.tags, err = client.ListTags(ctx, cfg.WorkspaceID)
	if err != nil {
		return clockifyPlanInputs{}, err
	}
	if includeProjects {
		remote.projects, err = client.ListProjects(ctx, cfg.WorkspaceID)
	}
	return remote, err
}
