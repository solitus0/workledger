package reconcile

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/solitus0/workledger/internal/adapter/jiracloud"
	"github.com/solitus0/workledger/internal/config"
)

func (s *Service) CreateJiraCloudPullPlan(ctx context.Context, cfg config.EffectiveConfig, instanceName string, windowFrom, windowTo time.Time, options ...PlanOptions) (Plan, error) {
	return s.createJiraPullPlan(ctx, cfg, ReconcileTarget{AdapterFamily: "jira-cloud", Instance: instanceName}, windowFrom, windowTo, options...)
}

func (s *Service) ReconcileJiraCloudPushPlan(ctx context.Context, cfg config.EffectiveConfig, routeProfile string, windowFrom, windowTo time.Time, onlyDeleted bool, options ...PlanOptions) (ReconcileResult, error) {
	result, err := s.reconcileJiraCloudPushPlanInMemory(ctx, cfg, routeProfile, windowFrom, windowTo, onlyDeleted, options...)
	if err != nil {
		return ReconcileResult{}, err
	}
	if result.NoPlan != nil {
		return result, nil
	}
	if result.Plan != nil {
		if err := s.insertPlan(ctx, *result.Plan); err != nil {
			return ReconcileResult{}, err
		}
	}
	return result, nil
}

func (s *Service) reconcileJiraCloudPushPlanInMemory(ctx context.Context, cfg config.EffectiveConfig, routeProfile string, windowFrom, windowTo time.Time, onlyDeleted bool, options ...PlanOptions) (ReconcileResult, error) {
	opts := resolvePlanOptions(options)
	routes, err := resolveJiraCloudRouteProfile(cfg, routeProfile)
	if err != nil {
		return ReconcileResult{}, err
	}

	plan, err := s.buildJiraCloudPushPlan(ctx, cfg, routeProfile, windowFrom, windowTo, onlyDeleted, options...)
	if err != nil {
		return ReconcileResult{}, err
	}
	if !routes.isReportingOnly() {
		return ReconcileResult{Plan: &plan}, nil
	}

	result := summarizeReportingNoPlan("jira-cloud", routeProfile, windowFrom, windowTo, plan.Items)
	if result != nil {
		if opts.PreserveNonActionableReportingPlan && result.Reason == "exact_match" {
			return ReconcileResult{Plan: &plan, NoPlan: result, PreserveNonActionableReportingPlan: true}, nil
		}
		return ReconcileResult{NoPlan: result}, nil
	}
	return ReconcileResult{Plan: &plan}, nil
}

func (s *Service) CreateJiraCloudPushPlan(ctx context.Context, cfg config.EffectiveConfig, routeProfile string, windowFrom, windowTo time.Time, onlyDeleted bool, options ...PlanOptions) (Plan, error) {
	plan, err := s.buildJiraCloudPushPlan(ctx, cfg, routeProfile, windowFrom, windowTo, onlyDeleted, options...)
	if err != nil {
		return Plan{}, err
	}
	if err := s.insertPlan(ctx, plan); err != nil {
		return Plan{}, err
	}
	return plan, nil
}

func (s *Service) buildJiraCloudPushPlan(ctx context.Context, cfg config.EffectiveConfig, routeProfile string, windowFrom, windowTo time.Time, _ bool, options ...PlanOptions) (Plan, error) {
	adapter := jiraPushAdapter{
		family:               "jira-cloud",
		label:                "Jira Cloud",
		resolveRoutes:        resolveJiraCloudRouteProfile,
		reportingDescription: jiracloud.ReportingDescription,
		open: func(name string) (jiraPushInstance, error) {
			instance, err := requireJiraCloudInstance(cfg, name)
			if err != nil {
				return jiraPushInstance{}, err
			}
			client := s.newJiraCloudClient(instance)
			return newJiraPushInstance(client,
				func(ctx context.Context, issue jiracloud.IssueBrief) (string, error) {
					key, _, err := jiracloud.ResolveIssueReference(ctx, client, issue)
					return key, err
				}, classifyJiraCloudFetchFailure,
				func(request jiraScopeRequest, worklogs []jiracloud.Worklog, user jiracloud.User, from, to time.Time) jiraFetchedScope {
					rows, _ := jiracloud.NormalizeIssueWorklogs(request.issue, worklogs, user, from, to)
					scope := jiraFetchedScope{
						targetRows:     sortRows(rows),
						foreignPresent: hasForeignJiraWorklogs(worklogs, user, from, to),
					}
					if request.inspectCleanup {
						owned := filterJiraWorklogsByUserAndWindow(worklogs, user, from, to)
						scope.hasOwnedWorklogs = len(owned) > 0
						scope.cleanupRows = normalizeDeletedJiraRows(request.issue, owned)
					}
					return scope
				}), nil
		},
	}
	return s.buildJiraPushPlan(ctx, cfg, routeProfile, windowFrom, windowTo, adapter, resolvePlanOptions(options))
}

func classifyJiraCloudFetchFailure(err error) jiraFetchFailure {
	var requestErr *jiracloud.RequestError
	if errors.As(err, &requestErr) {
		switch requestErr.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return jiraFetchFailure{reasonCode: "auth_error", reasonDetail: "jira cloud authentication failed"}
		case http.StatusNotFound:
			return jiraFetchFailure{reasonCode: "not_found", reasonDetail: "jira cloud resource not found"}
		default:
			return jiraFetchFailure{reasonCode: "remote_error", reasonDetail: requestErr.Error()}
		}
	}
	return jiraFetchFailure{reasonCode: "unexpected_error", reasonDetail: err.Error()}
}

func requireJiraCloudInstance(cfg config.EffectiveConfig, instanceName string) (config.JiraCloudInstance, error) {
	_, resolved, err := config.ResolveJiraCloudInstance(cfg, instanceName)
	if err != nil {
		return config.JiraCloudInstance{}, err
	}
	return resolved, nil
}

func resolveJiraCloudRouteProfile(cfg config.EffectiveConfig, name string) (jiraRouteProfile, error) {
	if cfg.File.JiraCloud == nil || len(cfg.File.JiraCloud.Instances) == 0 {
		return jiraRouteProfile{}, errors.New("jira_cloud routing is required for push")
	}

	targets := make([]jiraRoutingTarget, 0)
	for instanceName, instance := range cfg.File.JiraCloud.Instances {
		if instance.Routing == nil {
			continue
		}
		targets = append(targets, jiraRoutingTarget{
			target:   ReconcileTarget{AdapterFamily: "jira-cloud", Instance: instanceName},
			profiles: instance.Routing.Profiles,
		})
	}
	return resolveJiraRouteProfileForTargets("jira-cloud", name, targets)
}
