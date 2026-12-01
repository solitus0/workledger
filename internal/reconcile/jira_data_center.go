package reconcile

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/solitus0/workledger/internal/adapter/jiradatacenter"
	"github.com/solitus0/workledger/internal/config"
)

func (s *Service) CreateJiraDataPullPlan(ctx context.Context, cfg config.EffectiveConfig, instanceName string, windowFrom, windowTo time.Time, options ...PlanOptions) (Plan, error) {
	return s.createJiraPullPlan(ctx, cfg, ReconcileTarget{AdapterFamily: "jira-data-center", Instance: instanceName}, windowFrom, windowTo, options...)
}

func (s *Service) ReconcileJiraDataPushPlan(ctx context.Context, cfg config.EffectiveConfig, routeProfile string, windowFrom, windowTo time.Time, onlyDeleted bool, options ...PlanOptions) (ReconcileResult, error) {
	result, err := s.reconcileJiraDataPushPlanInMemory(ctx, cfg, routeProfile, windowFrom, windowTo, onlyDeleted, options...)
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

func (s *Service) reconcileJiraDataPushPlanInMemory(ctx context.Context, cfg config.EffectiveConfig, routeProfile string, windowFrom, windowTo time.Time, onlyDeleted bool, options ...PlanOptions) (ReconcileResult, error) {
	opts := resolvePlanOptions(options)
	routes, err := resolveJiraDataRouteProfile(cfg, routeProfile)
	if err != nil {
		return ReconcileResult{}, err
	}

	plan, err := s.buildJiraDataPushPlan(ctx, cfg, routeProfile, windowFrom, windowTo, onlyDeleted, options...)
	if err != nil {
		return ReconcileResult{}, err
	}
	if !routes.isReportingOnly() {
		return ReconcileResult{Plan: &plan}, nil
	}

	result := summarizeReportingNoPlan("jira-data-center", routeProfile, windowFrom, windowTo, plan.Items)
	if result != nil {
		if opts.PreserveNonActionableReportingPlan && result.Reason == "exact_match" {
			return ReconcileResult{Plan: &plan, NoPlan: result, PreserveNonActionableReportingPlan: true}, nil
		}
		return ReconcileResult{NoPlan: result}, nil
	}
	return ReconcileResult{Plan: &plan}, nil
}

func (s *Service) CreateJiraDataPushPlan(ctx context.Context, cfg config.EffectiveConfig, routeProfile string, windowFrom, windowTo time.Time, onlyDeleted bool, options ...PlanOptions) (Plan, error) {
	plan, err := s.buildJiraDataPushPlan(ctx, cfg, routeProfile, windowFrom, windowTo, onlyDeleted, options...)
	if err != nil {
		return Plan{}, err
	}
	if err := s.insertPlan(ctx, plan); err != nil {
		return Plan{}, err
	}
	return plan, nil
}

func (s *Service) buildJiraDataPushPlan(ctx context.Context, cfg config.EffectiveConfig, routeProfile string, windowFrom, windowTo time.Time, _ bool, options ...PlanOptions) (Plan, error) {
	adapter := jiraPushAdapter{
		family:               "jira-data-center",
		label:                "Jira Data Center",
		resolveRoutes:        resolveJiraDataRouteProfile,
		reportingDescription: jiradatacenter.ReportingDescription,
		open: func(name string) (jiraPushInstance, error) {
			instance, err := requireJiraDataInstance(cfg, name)
			if err != nil {
				return jiraPushInstance{}, err
			}
			client := s.newJiraDataClient(instance)
			return newJiraPushInstance(client,
				func(ctx context.Context, issue jiradatacenter.IssueBrief) (string, error) {
					return issue.Key, nil
				}, classifyJiraDataFetchFailure,
				func(request jiraScopeRequest, worklogs []jiradatacenter.Worklog, user jiradatacenter.User, from, to time.Time) jiraFetchedScope {
					rows, _ := jiradatacenter.NormalizeIssueWorklogs(request.issue, worklogs, user, from, to)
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

func classifyJiraDataFetchFailure(err error) jiraFetchFailure {
	var requestErr *jiradatacenter.RequestError
	if errors.As(err, &requestErr) {
		switch requestErr.StatusCode {
		case 401, 403:
			return jiraFetchFailure{reasonCode: "auth_error", reasonDetail: "jira data center authentication failed"}
		case 404:
			return jiraFetchFailure{reasonCode: "not_found", reasonDetail: "jira data center resource not found"}
		default:
			return jiraFetchFailure{reasonCode: "remote_error", reasonDetail: requestErr.Error()}
		}
	}
	return jiraFetchFailure{reasonCode: "unexpected_error", reasonDetail: err.Error()}
}

func requireJiraDataInstance(cfg config.EffectiveConfig, instanceName string) (config.JiraDataCenterInstance, error) {
	_, resolved, err := config.ResolveJiraDataInstance(cfg, instanceName)
	if err != nil {
		return config.JiraDataCenterInstance{}, err
	}
	return resolved, nil
}

type jiraResolvedRoute struct {
	targetInstance string
	targetIssue    string
	reporting      bool
}

type jiraRouteProfile struct {
	routes []jiraResolvedRouteRule
}

type jiraResolvedRouteRule struct {
	prefix         string
	targetInstance string
	targetIssue    string
	reporting      bool
}

func resolveJiraDataRouteProfile(cfg config.EffectiveConfig, name string) (jiraRouteProfile, error) {
	if cfg.File.JiraData == nil || len(cfg.File.JiraData.Instances) == 0 {
		return jiraRouteProfile{}, errors.New("jira_data_center routing is required for push")
	}

	targets := make([]jiraRoutingTarget, 0)
	for instanceName, instance := range cfg.File.JiraData.Instances {
		if instance.Routing == nil {
			continue
		}
		targets = append(targets, jiraRoutingTarget{
			target:   ReconcileTarget{AdapterFamily: "jira-data-center", Instance: instanceName},
			profiles: instance.Routing.Profiles,
		})
	}
	return resolveJiraRouteProfileForTargets("jira-data-center", name, targets)
}

func (p jiraRouteProfile) resolve(issueKey string) (jiraResolvedRoute, bool, error) {
	matches := make([]jiraResolvedRoute, 0, 1)
	for _, route := range p.routes {
		if !strings.HasPrefix(issueKey, route.prefix+"-") {
			continue
		}
		targetIssue := issueKey
		if route.reporting {
			targetIssue = route.targetIssue
		}
		matches = append(matches, jiraResolvedRoute{
			targetInstance: route.targetInstance,
			targetIssue:    targetIssue,
			reporting:      route.reporting,
		})
	}
	if len(matches) == 0 {
		return jiraResolvedRoute{}, false, nil
	}
	if len(matches) > 1 {
		return jiraResolvedRoute{}, false, fmt.Errorf("jira_data_center routing is ambiguous for issue %q", issueKey)
	}
	return matches[0], true, nil
}

func filterJiraWorklogsByUserAndWindow(items []jiradatacenter.Worklog, user jiradatacenter.User, from, to time.Time) []jiradatacenter.Worklog {
	filtered := make([]jiradatacenter.Worklog, 0)
	for _, item := range items {
		startedAt, err := time.Parse("2006-01-02T15:04:05.000-0700", item.Started)
		if err != nil {
			continue
		}
		startedAt = startedAt.UTC()
		if startedAt.Before(from.UTC()) || startedAt.After(to.UTC()) {
			continue
		}
		if jiraWorklogAuthorMatchesUser(item.Author, user) {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

func hasForeignJiraWorklogs(items []jiradatacenter.Worklog, user jiradatacenter.User, from, to time.Time) bool {
	for _, item := range items {
		startedAt, err := time.Parse("2006-01-02T15:04:05.000-0700", item.Started)
		if err != nil {
			continue
		}
		startedAt = startedAt.UTC()
		if startedAt.Before(from.UTC()) || startedAt.After(to.UTC()) {
			continue
		}
		if !jiraWorklogAuthorMatchesUser(item.Author, user) {
			return true
		}
	}
	return false
}
