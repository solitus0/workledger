package reconcile

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/solitus0/workledger/internal/adapter/jiracloud"
	"github.com/solitus0/workledger/internal/adapter/jiradatacenter"
	"github.com/solitus0/workledger/internal/config"
	"github.com/solitus0/workledger/internal/progress"
	"github.com/solitus0/workledger/internal/reconcile/model"
)

type jiraPullSource struct {
	instance, label string
	routing         *config.JiraInstanceRoutes
	prefixes        []string
	client          jiraWorklogReader
	resolve         func(context.Context, jiradatacenter.IssueBrief) (string, string, error)
}

func (s *Service) openJiraPullSource(cfg config.EffectiveConfig, target ReconcileTarget) (jiraPullSource, error) {
	switch target.AdapterFamily {
	case "jira-cloud":
		name, instance, err := config.ResolveJiraCloudInstance(cfg, target.Instance)
		if err != nil {
			return jiraPullSource{}, err
		}
		prefixes, err := config.JiraCloudIssuePrefixes(cfg, name)
		if err != nil {
			return jiraPullSource{}, err
		}
		client := s.newJiraCloudClient(instance)
		return jiraPullSource{
			instance: name, label: "Jira Cloud", routing: instance.Routing, prefixes: prefixes, client: client,
			resolve: func(ctx context.Context, issue jiradatacenter.IssueBrief) (string, string, error) {
				return jiracloud.ResolveIssueReference(ctx, client, issue)
			},
		}, nil
	case "jira-data-center":
		name, instance, err := config.ResolveJiraDataInstance(cfg, target.Instance)
		if err != nil {
			return jiraPullSource{}, err
		}
		prefixes, err := config.JiraDataIssuePrefixes(cfg, name)
		if err != nil {
			return jiraPullSource{}, err
		}
		return jiraPullSource{
			instance: name, label: "Jira Data Center", routing: instance.Routing, prefixes: prefixes, client: s.newJiraDataClient(instance),
			resolve: func(_ context.Context, issue jiradatacenter.IssueBrief) (string, string, error) {
				return issue.Key, issue.Key, nil
			},
		}, nil
	default:
		return jiraPullSource{}, fmt.Errorf("unsupported adapter family %q", target.AdapterFamily)
	}
}

func (s *Service) createJiraPullPlan(ctx context.Context, cfg config.EffectiveConfig, target ReconcileTarget, from, to time.Time, options ...PlanOptions) (Plan, error) {
	plan, err := s.buildJiraPullPlan(ctx, cfg, target, from, to, options...)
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

func (s *Service) buildJiraPullPlan(ctx context.Context, cfg config.EffectiveConfig, target ReconcileTarget, windowFrom, windowTo time.Time, options ...PlanOptions) (Plan, error) {
	opts := resolvePlanOptions(options)
	source, err := s.openJiraPullSource(cfg, target)
	if err != nil {
		return Plan{}, err
	}
	fingerprint, err := config.FingerprintEffective(cfg)
	if err != nil {
		return Plan{}, err
	}
	exclusions, err := config.JiraExcludedIssuesForInstance(cfg, target.AdapterFamily, source.instance)
	if err != nil {
		return Plan{}, err
	}
	excluded := stringSet(exclusions)
	if source.routing != nil {
		for _, profile := range source.routing.Profiles {
			for _, targetIssue := range profile.ReportingTargets {
				excluded[targetIssue] = struct{}{}
			}
		}
	}

	opts.Reporter.Start(progress.Event{Phase: "fetching", Message: "plan reconcile " + target.AdapterFamily + " pull"})
	defer opts.Reporter.Finish(progress.Event{Phase: "finalizing", Message: "plan reconcile " + target.AdapterFamily + " pull complete"})
	jql := fmt.Sprintf("worklogAuthor = currentUser() AND worklogDate >= \"%s\" AND worklogDate <= \"%s\"", windowFrom.Format("2006-01-02"), windowTo.Format("2006-01-02"))
	user, issues, err := discoverJiraPullIssues(ctx, source, jql)
	if err != nil {
		return Plan{}, err
	}

	plan := Plan{
		ID:                uuid.NewString(),
		Direction:         "pull",
		AdapterFamily:     target.AdapterFamily,
		ConfigFingerprint: fingerprint,
		WindowFromUTC:     windowFrom.UTC(),
		WindowToUTC:       windowTo.UTC(),
		CreatedAt:         s.now().UTC(),
		PlanningStatus:    "ready",
	}

	results, err := fetchJiraPullScopes(ctx, source, issues, excluded)
	if err != nil {
		return Plan{}, err
	}
	grouped := map[string][]model.Row{}
	findings := make([]PlanFinding, 0)
	fetched := 0
	for _, result := range results {
		if result.issueKey == "" {
			continue
		}
		fetched++
		valid, invalid := jiradatacenter.NormalizeIssueWorklogs(result.issueKey, result.rows, user, windowFrom, windowTo)
		grouped[result.issueKey] = append(grouped[result.issueKey], valid...)
		for _, invalidRow := range invalid {
			findings = append(findings, PlanFinding{
				ID: uuid.NewString(), PlanID: plan.ID, SourceRowID: invalidRow.SourceRowID,
				ReasonCode: invalidRow.ReasonCode, ReasonDetail: invalidRow.ReasonDetail, Payload: invalidRow,
			})
		}
	}
	opts.Reporter.Event(progress.Event{Phase: "fetching", ScopeDone: fetched, ScopeTotal: len(issues), Message: "fetched " + target.AdapterFamily + " issue worklogs"})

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
		item.TargetAdapterInstance = source.instance
		item.TargetIssue = issueKey
		item.Payload = remoteRows
		item.RemoteRowCount = len(remoteRows)
		item.RemoteTotal = sumRows(remoteRows)
		item.PlanStatus = "ready"
		item.PlannedAction = "merge"
		item.ComparisonStatus = "merge_needed"
		item.ReasonCode = "remote_diff"
		item.ReasonDetail = source.label + " rows differ from the local ledger"
		item.InspectionSummary = InspectionSummary{
			LocalRowCount:          len(localPayload),
			LocalTotalSeconds:      sumRows(localPayload),
			RemoteRowCount:         len(remoteRows),
			RemoteTotalSeconds:     sumRows(remoteRows),
			SourceIssueKeys:        []string{issueKey},
			PerSourceTotals:        map[string]int{issueKey: sumRows(remoteRows)},
			ResolvedTargetInstance: source.instance,
			ResolvedTargetIssue:    issueKey,
		}
		applyInspectionRowDiffSummary(&item, remoteRows, localPayload)
		if rowsEqual(remoteRows, localPayload) {
			item.PlanStatus = "skipped"
			item.PlannedAction = "none"
			item.ComparisonStatus = "match"
			item.ReasonCode = "exact_match"
			item.ReasonDetail = source.label + " rows already match the local ledger"
		}
		item.DeliveryKey = buildDeliveryKey(item)
		items = append(items, item)
	}
	plan.Items = items
	plan.Findings = findings
	plan.PlanningStatus = derivePlanningStatus(items, findings)
	normalizePlanSummary(&plan)
	opts.Reporter.Event(progress.Event{Phase: "finalizing", ScopeDone: len(items), ScopeTotal: len(items), Message: "built " + target.AdapterFamily + " pull plan"})
	return plan, nil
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

func discoverJiraPullIssues(ctx context.Context, source jiraPullSource, jql string) (jiradatacenter.User, []jiradatacenter.IssueBrief, error) {
	release, err := reservePlanningRead(ctx)
	if err != nil {
		return jiradatacenter.User{}, nil, err
	}
	defer release()
	user, err := source.client.CurrentUser(ctx)
	if err != nil {
		return jiradatacenter.User{}, nil, err
	}
	issues, err := source.client.SearchIssues(ctx, jql, nil)
	return user, issues, err
}

type jiraPullScope struct {
	issueKey string
	rows     []jiradatacenter.Worklog
	err      error
}

func fetchJiraPullScopes(ctx context.Context, source jiraPullSource, issues []jiradatacenter.IssueBrief, excluded map[string]struct{}) ([]jiraPullScope, error) {
	results := make([]jiraPullScope, len(issues))
	workers := min(planningReadLimit, len(issues))
	var group sync.WaitGroup
	for offset := range workers {
		group.Go(func() {
			for index := offset; index < len(issues) && ctx.Err() == nil; index += workers {
				results[index] = fetchJiraPullScope(ctx, source, issues[index], excluded)
			}
		})
	}
	group.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, result := range results {
		if result.err != nil {
			return nil, result.err
		}
	}
	return results, nil
}

func fetchJiraPullScope(ctx context.Context, source jiraPullSource, issue jiradatacenter.IssueBrief, excluded map[string]struct{}) jiraPullScope {
	release, err := reservePlanningRead(ctx)
	if err != nil {
		return jiraPullScope{err: err}
	}
	defer release()
	key, ref, err := source.resolve(ctx, issue)
	if err != nil {
		return jiraPullScope{err: err}
	}
	if _, skip := excluded[key]; skip || !matchesJiraPullIssuePrefixes(key, source.prefixes) {
		return jiraPullScope{}
	}
	rows, err := source.client.ListIssueWorklogs(ctx, ref)
	if err != nil {
		return jiraPullScope{err: fmt.Errorf("issue %s: %w", key, err)}
	}
	return jiraPullScope{issueKey: key, rows: rows}
}
