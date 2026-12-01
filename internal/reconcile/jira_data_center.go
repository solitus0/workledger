package reconcile

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/solitus0/workledger/internal/adapter/jiradatacenter"
	"github.com/solitus0/workledger/internal/config"
	"github.com/solitus0/workledger/internal/progress"
	"github.com/solitus0/workledger/internal/reconcile/model"
)

func (s *Service) CreateJiraDataPullPlan(ctx context.Context, cfg config.EffectiveConfig, instanceName string, windowFrom, windowTo time.Time, options ...PlanOptions) (Plan, error) {
	plan, err := s.buildJiraDataPullPlan(ctx, cfg, instanceName, windowFrom, windowTo, options...)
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

func (s *Service) buildJiraDataPullPlan(ctx context.Context, cfg config.EffectiveConfig, instanceName string, windowFrom, windowTo time.Time, options ...PlanOptions) (Plan, error) {
	opts := resolvePlanOptions(options)
	instance, err := resolvePullJiraDataInstance(cfg, instanceName)
	if err != nil {
		return Plan{}, err
	}
	issuePrefixes, err := config.JiraDataIssuePrefixes(cfg, instance.name)
	if err != nil {
		return Plan{}, err
	}
	fingerprint, err := config.FingerprintEffective(cfg)
	if err != nil {
		return Plan{}, err
	}
	client := s.newJiraDataClient(instance.cfg)
	opts.Reporter.Start(progress.Event{Phase: "fetching", Message: "plan reconcile jira-data-center pull"})
	defer func() {
		opts.Reporter.Finish(progress.Event{Phase: "finalizing", Message: "plan reconcile jira-data-center pull complete"})
	}()
	user, err := client.CurrentUser(ctx)
	if err != nil {
		return Plan{}, err
	}
	jql := fmt.Sprintf("worklogAuthor = currentUser() AND worklogDate >= \"%s\" AND worklogDate <= \"%s\"", windowFrom.Format("2006-01-02"), windowTo.Format("2006-01-02"))
	issues, err := client.SearchIssues(ctx, jql, nil)
	if err != nil {
		return Plan{}, err
	}

	plan := Plan{
		ID:                uuid.NewString(),
		Direction:         "pull",
		AdapterFamily:     "jira-data-center",
		ConfigFingerprint: fingerprint,
		WindowFromUTC:     windowFrom.UTC(),
		WindowToUTC:       windowTo.UTC(),
		CreatedAt:         s.now().UTC(),
		PlanningStatus:    "ready",
	}

	exclusions, err := config.JiraExcludedIssuesForInstance(cfg, "jira-data-center", instance.name)
	if err != nil {
		return Plan{}, err
	}
	excluded := map[string]struct{}{}
	for _, issue := range exclusions {
		excluded[issue] = struct{}{}
	}
	if instance.cfg.Routing != nil {
		for _, profile := range instance.cfg.Routing.Profiles {
			for _, targetIssue := range profile.ReportingTargets {
				excluded[targetIssue] = struct{}{}
			}
		}
	}

	grouped := map[string][]model.Row{}
	findings := make([]PlanFinding, 0)
	type pullResult struct {
		issueKey string
		valid    []model.Row
		invalid  []model.InvalidRow
		err      error
	}
	results := make(chan pullResult, len(issues))
	var wg sync.WaitGroup
	for _, issue := range issues {
		issue := issue
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, ok := excluded[issue.Key]; ok {
				results <- pullResult{}
				return
			}
			if !matchesJiraPullIssuePrefixes(issue.Key, issuePrefixes) {
				results <- pullResult{}
				return
			}
			worklogItems, err := client.ListIssueWorklogs(ctx, issue.Key)
			if err != nil {
				results <- pullResult{err: fmt.Errorf("issue %s: %w", issue.Key, err)}
				return
			}
			valid, invalid := jiradatacenter.NormalizeIssueWorklogs(issue.Key, worklogItems, user, windowFrom, windowTo)
			results <- pullResult{issueKey: issue.Key, valid: valid, invalid: invalid}
		}()
	}
	wg.Wait()
	close(results)
	fetched := 0
	for result := range results {
		if result.err != nil {
			return Plan{}, result.err
		}
		if result.issueKey == "" {
			continue
		}
		fetched++
		grouped[result.issueKey] = append(grouped[result.issueKey], result.valid...)
		for _, invalidRow := range result.invalid {
			findings = append(findings, PlanFinding{
				ID:           uuid.NewString(),
				PlanID:       plan.ID,
				SourceRowID:  invalidRow.SourceRowID,
				ReasonCode:   invalidRow.ReasonCode,
				ReasonDetail: invalidRow.ReasonDetail,
				Payload:      invalidRow,
			})
		}
	}
	opts.Reporter.Event(progress.Event{Phase: "fetching", ScopeDone: fetched, ScopeTotal: len(issues), Message: "fetched jira-data-center issue worklogs"})

	issueKeys := sortedKeys(grouped)
	items := make([]PlanItem, 0, len(issueKeys))
	for _, issueKey := range issueKeys {
		remoteRows := sortRows(grouped[issueKey])
		localRows, err := s.listLocalScope(ctx, issueKey, windowFrom, windowTo)
		if err != nil {
			return Plan{}, err
		}
		localPayload := localToRows(localRows)
		item := newPlanItem(plan, issueKey, localPayload)
		item.TargetAdapterInstance = instance.name
		item.TargetIssue = issueKey
		item.Payload = remoteRows
		item.RemoteRowCount = len(remoteRows)
		item.RemoteTotal = sumRows(remoteRows)
		item.PlanStatus = "ready"
		item.PlannedAction = "merge"
		item.ComparisonStatus = "merge_needed"
		item.ReasonCode = "remote_diff"
		item.ReasonDetail = "Jira Data Center rows differ from the local ledger"
		item.InspectionSummary = InspectionSummary{
			LocalRowCount:          len(localPayload),
			LocalTotalSeconds:      sumRows(localPayload),
			RemoteRowCount:         len(remoteRows),
			RemoteTotalSeconds:     sumRows(remoteRows),
			SourceIssueKeys:        []string{issueKey},
			PerSourceTotals:        map[string]int{issueKey: sumRows(remoteRows)},
			ResolvedTargetInstance: instance.name,
			ResolvedTargetIssue:    issueKey,
		}
		applyInspectionRowDiffSummary(&item, remoteRows, localPayload)
		if rowsEqual(remoteRows, localPayload) {
			item.PlanStatus = "skipped"
			item.PlannedAction = "none"
			item.ComparisonStatus = "match"
			item.ReasonCode = "exact_match"
			item.ReasonDetail = "Jira Data Center rows already match the local ledger"
		}
		item.DeliveryKey = buildDeliveryKey(item)
		items = append(items, item)
	}
	plan.Items = items
	plan.Findings = findings
	plan.PlanningStatus = derivePlanningStatus(items, findings)
	normalizePlanSummary(&plan)
	opts.Reporter.Event(progress.Event{Phase: "finalizing", ScopeDone: len(items), ScopeTotal: len(items), Message: "built jira-data-center pull plan"})
	return plan, nil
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
						scope.cleanupRows = normalizeDeletedJiraDataRows(request.issue, owned)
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

type resolvedJiraPullInstance struct {
	name string
	cfg  config.JiraDataCenterInstance
}

func resolvePullJiraDataInstance(cfg config.EffectiveConfig, instanceName string) (resolvedJiraPullInstance, error) {
	name, item, err := config.ResolveJiraDataInstance(cfg, instanceName)
	if err != nil {
		return resolvedJiraPullInstance{}, err
	}
	return resolvedJiraPullInstance{name: name, cfg: item}, nil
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

func matchesJiraPullIssuePrefixes(issueKey string, issuePrefixes []string) bool {
	if len(issuePrefixes) == 0 {
		return false
	}
	for _, prefix := range issuePrefixes {
		if strings.HasPrefix(issueKey, prefix) {
			return true
		}
	}
	return false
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
