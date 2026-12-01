package reconcile

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/solitus0/workledger/internal/adapter/jiracloud"
	"github.com/solitus0/workledger/internal/config"
	"github.com/solitus0/workledger/internal/progress"
	"github.com/solitus0/workledger/internal/reconcile/model"
)

func (s *Service) CreateJiraCloudPullPlan(ctx context.Context, cfg config.EffectiveConfig, instanceName string, windowFrom, windowTo time.Time, options ...PlanOptions) (Plan, error) {
	plan, err := s.buildJiraCloudPullPlan(ctx, cfg, instanceName, windowFrom, windowTo, options...)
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

func (s *Service) buildJiraCloudPullPlan(ctx context.Context, cfg config.EffectiveConfig, instanceName string, windowFrom, windowTo time.Time, options ...PlanOptions) (Plan, error) {
	opts := resolvePlanOptions(options)
	instance, err := resolvePullJiraCloudInstance(cfg, instanceName)
	if err != nil {
		return Plan{}, err
	}
	issuePrefixes, err := config.JiraCloudIssuePrefixes(cfg, instance.name)
	if err != nil {
		return Plan{}, err
	}
	fingerprint, err := config.FingerprintEffective(cfg)
	if err != nil {
		return Plan{}, err
	}
	client := s.newJiraCloudClient(instance.cfg)
	opts.Reporter.Start(progress.Event{Phase: "fetching", Message: "plan reconcile jira-cloud pull"})
	defer func() {
		opts.Reporter.Finish(progress.Event{Phase: "finalizing", Message: "plan reconcile jira-cloud pull complete"})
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
		AdapterFamily:     "jira-cloud",
		ConfigFingerprint: fingerprint,
		WindowFromUTC:     windowFrom.UTC(),
		WindowToUTC:       windowTo.UTC(),
		CreatedAt:         s.now().UTC(),
		PlanningStatus:    "ready",
	}

	exclusions, err := config.JiraExcludedIssuesForInstance(cfg, "jira-cloud", instance.name)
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
			issueKey, issueRef, err := resolveJiraCloudIssueReference(ctx, client, issue)
			if err != nil {
				results <- pullResult{err: err}
				return
			}
			if _, ok := excluded[issueKey]; ok {
				results <- pullResult{}
				return
			}
			if !matchesJiraPullIssuePrefixes(issueKey, issuePrefixes) {
				results <- pullResult{}
				return
			}
			worklogItems, err := client.ListIssueWorklogs(ctx, issueRef)
			if err != nil {
				results <- pullResult{err: err}
				return
			}
			valid, invalid := jiracloud.NormalizeIssueWorklogs(issueKey, worklogItems, user, windowFrom, windowTo)
			results <- pullResult{issueKey: issueKey, valid: valid, invalid: invalid}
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
	opts.Reporter.Event(progress.Event{Phase: "fetching", ScopeDone: fetched, ScopeTotal: len(issues), Message: "fetched jira-cloud issue worklogs"})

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
		item.ReasonDetail = "Jira Cloud rows differ from the local ledger"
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
			item.ReasonDetail = "Jira Cloud rows already match the local ledger"
		}
		item.DeliveryKey = buildDeliveryKey(item)
		items = append(items, item)
	}
	plan.Items = items
	plan.Findings = findings
	plan.PlanningStatus = derivePlanningStatus(items, findings)
	normalizePlanSummary(&plan)
	opts.Reporter.Event(progress.Event{Phase: "finalizing", ScopeDone: len(items), ScopeTotal: len(items), Message: "built jira-cloud pull plan"})
	return plan, nil
}

func resolveJiraCloudIssueReference(ctx context.Context, client jiraCloudClient, issue jiracloud.IssueBrief) (issueKey string, issueRef string, err error) {
	if issue.Key != "" {
		return issue.Key, issue.Key, nil
	}
	if issue.ID == "" {
		return "", "", errors.New("jira cloud search result is missing both issue key and issue id")
	}
	resolved, err := client.GetIssue(ctx, issue.ID, nil)
	if err != nil {
		return "", "", err
	}
	if resolved.Key == "" {
		return "", "", fmt.Errorf("jira cloud issue lookup returned no key for issue id %s", issue.ID)
	}
	return resolved.Key, issue.ID, nil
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
					key, _, err := resolveJiraCloudIssueReference(ctx, client, issue)
					return key, err
				}, classifyJiraCloudFetchFailure,
				func(request jiraScopeRequest, worklogs []jiracloud.Worklog, user jiracloud.User, from, to time.Time) jiraFetchedScope {
					rows, _ := jiracloud.NormalizeIssueWorklogs(request.issue, worklogs, user, from, to)
					scope := jiraFetchedScope{
						targetRows:     sortRows(rows),
						foreignPresent: hasForeignJiraCloudWorklogs(worklogs, user, from, to),
					}
					if request.inspectCleanup {
						owned := filterJiraCloudWorklogsByUserAndWindow(worklogs, user, from, to)
						scope.hasOwnedWorklogs = len(owned) > 0
						scope.cleanupRows = normalizeDeletedJiraCloudRows(request.issue, owned)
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

type resolvedJiraCloudPullInstance struct {
	name string
	cfg  config.JiraCloudInstance
}

func resolvePullJiraCloudInstance(cfg config.EffectiveConfig, instanceName string) (resolvedJiraCloudPullInstance, error) {
	name, item, err := config.ResolveJiraCloudInstance(cfg, instanceName)
	if err != nil {
		return resolvedJiraCloudPullInstance{}, err
	}
	return resolvedJiraCloudPullInstance{name: name, cfg: item}, nil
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

func filterJiraCloudWorklogsByUserAndWindow(items []jiracloud.Worklog, user jiracloud.User, from, to time.Time) []jiracloud.Worklog {
	filtered := make([]jiracloud.Worklog, 0)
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

func hasForeignJiraCloudWorklogs(items []jiracloud.Worklog, user jiracloud.User, from, to time.Time) bool {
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
