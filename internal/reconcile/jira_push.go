package reconcile

import (
	"context"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/solitus0/workledger/internal/config"
	"github.com/solitus0/workledger/internal/progress"
	"github.com/solitus0/workledger/internal/reconcile/model"
)

func (s *Service) buildJiraPushPlan(ctx context.Context, cfg config.EffectiveConfig, routeProfile string, windowFrom, windowTo time.Time, adapter jiraPushAdapter, opts PlanOptions) (plan Plan, err error) {
	fingerprint, err := config.FingerprintEffective(cfg)
	if err != nil {
		return Plan{}, err
	}
	routes, err := adapter.resolveRoutes(cfg, routeProfile)
	if err != nil {
		return Plan{}, err
	}
	localRows, err := s.listActiveWindow(windowFrom, windowTo)
	if err != nil {
		return Plan{}, err
	}

	defer func() {
		if err == nil {
			sealPushSnapshot(&plan, localRows, routes)
		}
	}()
	activeRows := worklogsToRows(localRows)
	plan = Plan{
		ID:                uuid.NewString(),
		Direction:         "push",
		AdapterFamily:     adapter.family,
		ConfigFingerprint: fingerprint,
		WindowFromUTC:     windowFrom.UTC(),
		WindowToUTC:       windowTo.UTC(),
		CreatedAt:         s.now().UTC(),
		PlanningStatus:    "ready",
	}
	opts.Reporter.Start(progress.Event{Phase: "fetching", Message: "plan reconcile " + adapter.family + " push"})
	defer func() {
		opts.Reporter.Finish(progress.Event{Phase: "finalizing", Message: "plan reconcile " + adapter.family + " push complete"})
	}()
	if routes.isReportingOnly() {
		return buildJiraReportingPushPlan(ctx, cfg, routeProfile, windowFrom, windowTo, plan, routes, activeRows, adapter, opts)
	}
	remoteOwnedIssues, failedInstances, err := adapter.discoverOwnedIssues(ctx, routes, windowFrom, windowTo, opts.ExcludedRemoteOwnedIssueKeys)
	if err != nil {
		return Plan{}, err
	}
	issueKeys := unionKeys(activeRows, remoteOwnedIssues)
	planned := make([]jiraPlannedScope, 0, len(issueKeys))
	items := make([]PlanItem, 0, len(issueKeys))
	failedScopeInstances := map[string]struct{}{}
	for _, issueKey := range issueKeys {
		activePayload := sortRows(activeRows[issueKey])
		localPayload := activePayload
		route, ok, err := routes.resolve(issueKey)
		if err != nil {
			return Plan{}, err
		}
		if !ok {
			if opts.SuppressMissingRoutes {
				continue
			}
			items = append(items, jiraMissingRouteItem(plan, routeProfile, adapter.label, issueKey, activePayload))
			continue
		}
		if route.reporting {
			if err := validateReportingTargetOwnership(cfg, adapter.family, routeProfile, route.targetIssue); err != nil {
				return Plan{}, err
			}
		}
		if failure, ok := failedInstances[route.targetInstance]; ok {
			item := newPlanItem(plan, issueKey, localPayload)
			item.RouteProfile = routeProfile
			item.TargetAdapterFamily = adapter.family
			item.TargetAdapterInstance = route.targetInstance
			item.TargetIssue = route.targetIssue
			item.InspectionSummary = InspectionSummary{
				LocalRowCount:          len(activePayload),
				LocalTotalSeconds:      sumRows(activePayload),
				SourceIssueKeys:        []string{issueKey},
				PerSourceTotals:        map[string]int{issueKey: sumRows(activePayload)},
				ResolvedTargetInstance: route.targetInstance,
				ResolvedTargetIssue:    route.targetIssue,
			}
			applyActiveLocalMetrics(&item, activePayload)
			applyJiraCheckFailed(&item, failure)
			item.DeliveryKey = buildDeliveryKey(item)
			items = append(items, item)
			failedScopeInstances[route.targetInstance] = struct{}{}
			continue
		}
		if route.reporting {
			for i := range localPayload {
				localPayload[i].IssueKey = route.targetIssue
				localPayload[i].Description = adapter.reportingDescription(issueKey, localPayload[i].Description)
			}
		}
		planned = append(planned, jiraPlannedScope{issueKey: issueKey, activePayload: activePayload, localPayload: localPayload, route: route})
	}
	requests := make([]jiraScopeRequest, 0, len(planned))
	for _, scope := range planned {
		requests = append(requests, jiraScopeRequest{key: scope.issueKey, issue: scope.route.targetIssue, instance: scope.route.targetInstance})
	}
	fetchedScopes, err := adapter.fetchScopes(ctx, requests, windowFrom, windowTo)
	if err != nil {
		return Plan{}, err
	}
	opts.Reporter.Event(progress.Event{Phase: "fetching", ScopeDone: len(fetchedScopes), ScopeTotal: len(planned), Message: "fetched " + adapter.family + " remote scopes"})
	for _, scope := range planned {
		fetched := fetchedScopes[scope.issueKey]
		item := newPlanItem(plan, scope.issueKey, scope.localPayload)
		item.RouteProfile = routeProfile
		item.TargetAdapterFamily = adapter.family
		item.TargetAdapterInstance = scope.route.targetInstance
		item.TargetIssue = scope.route.targetIssue
		item.RemoteRowCount = len(fetched.targetRows)
		item.RemoteTotal = sumRows(fetched.targetRows)
		item.InspectionSummary = InspectionSummary{
			LocalRowCount:          len(scope.activePayload),
			LocalTotalSeconds:      sumRows(scope.activePayload),
			RemoteRowCount:         len(fetched.targetRows),
			RemoteTotalSeconds:     sumRows(fetched.targetRows),
			SourceIssueKeys:        []string{scope.issueKey},
			PerSourceTotals:        map[string]int{scope.issueKey: sumRows(scope.activePayload)},
			ResolvedTargetInstance: scope.route.targetInstance,
			ResolvedTargetIssue:    scope.route.targetIssue,
			ForeignAuthorPresent:   fetched.foreignPresent,
		}
		applyActiveLocalMetrics(&item, scope.activePayload)
		classifyJiraPushItem(&item, adapter.label, scope.localPayload, fetched.targetRows, fetched.failure)
		item.DeliveryKey = buildDeliveryKey(item)
		items = append(items, item)
	}
	for instanceName, failure := range failedInstances {
		if _, ok := failedScopeInstances[instanceName]; ok {
			continue
		}
		item := newPlanItem(plan, instanceName, nil)
		item.RouteProfile = routeProfile
		item.TargetAdapterFamily = adapter.family
		item.TargetAdapterInstance = instanceName
		item.TargetIssue = instanceName
		item.InspectionSummary = InspectionSummary{
			ResolvedTargetInstance: instanceName,
			ResolvedTargetIssue:    instanceName,
		}
		applyJiraCheckFailed(&item, failure)
		item.DeliveryKey = buildDeliveryKey(item)
		items = append(items, item)
	}

	return finishJiraPushPlan(plan, items, opts), nil
}

func buildJiraReportingPushPlan(ctx context.Context, cfg config.EffectiveConfig, routeProfile string, windowFrom, windowTo time.Time, plan Plan, routes jiraRouteProfile, activeRows map[string][]model.Row, adapter jiraPushAdapter, opts PlanOptions) (Plan, error) {
	issueKeys := sortedKeys(activeRows)
	items := make([]PlanItem, 0, len(issueKeys))
	groupOrder := make([]string, 0)
	groups := map[string]*reportingScopeGroup{}

	for _, route := range routes.uniqueReportingTargets() {
		groupKey := adapter.family + "\x00" + route.targetInstance + "\x00" + route.targetIssue
		if _, ok := groups[groupKey]; ok {
			continue
		}
		groups[groupKey] = newReportingScopeGroup(adapter.family, route.targetInstance, route.targetIssue)
		groupOrder = append(groupOrder, groupKey)
	}

	for _, issueKey := range issueKeys {
		activePayload := sortRows(activeRows[issueKey])
		route, ok, err := routes.resolve(issueKey)
		if err != nil {
			return Plan{}, err
		}
		if !ok {
			if opts.SuppressMissingRoutes {
				continue
			}
			items = append(items, jiraMissingRouteItem(plan, routeProfile, adapter.label, issueKey, activePayload))
			continue
		}
		if err := validateReportingTargetOwnership(cfg, adapter.family, routeProfile, route.targetIssue); err != nil {
			return Plan{}, err
		}

		groupKey := adapter.family + "\x00" + route.targetInstance + "\x00" + route.targetIssue
		group := groups[groupKey]
		group.addSource(issueKey, activePayload, adapter.reportingDescription)
	}

	requests := make([]jiraScopeRequest, 0, len(groupOrder))
	for _, key := range groupOrder {
		group := groups[key]
		requests = append(requests, jiraScopeRequest{key: key, issue: group.TargetIssue, instance: group.TargetAdapterInstance, inspectCleanup: true})
	}
	fetchedGroups, err := adapter.fetchScopes(ctx, requests, windowFrom, windowTo)
	if err != nil {
		return Plan{}, err
	}
	opts.Reporter.Event(progress.Event{Phase: "fetching", ScopeDone: len(fetchedGroups), ScopeTotal: len(groupOrder), Message: "fetched " + adapter.family + " reporting scopes"})
	for _, groupKey := range groupOrder {
		group := groups[groupKey]
		fetched := fetchedGroups[groupKey]
		desiredRows := sortRows(group.DesiredRows)

		item := newPlanItem(plan, group.TargetIssue, desiredRows)
		item.RouteProfile = routeProfile
		item.TargetAdapterFamily = group.TargetAdapterFamily
		item.TargetAdapterInstance = group.TargetAdapterInstance
		item.TargetIssue = group.TargetIssue
		remoteRows := fetched.targetRows
		if len(desiredRows) == 0 && len(fetched.cleanupRows) > 0 {
			remoteRows = fetched.cleanupRows
		}
		item.RemoteRowCount = len(remoteRows)
		item.RemoteTotal = sumRows(remoteRows)
		item.InspectionSummary = InspectionSummary{
			LocalRowCount:          len(desiredRows),
			LocalTotalSeconds:      sumRows(desiredRows),
			RemoteRowCount:         len(remoteRows),
			RemoteTotalSeconds:     sumRows(remoteRows),
			SourceIssueKeys:        group.sortedSourceIssueKeys(),
			PerSourceTotals:        clonePerSourceTotals(group.PerSourceTotals),
			ResolvedTargetInstance: group.TargetAdapterInstance,
			ResolvedTargetIssue:    group.TargetIssue,
			ForeignAuthorPresent:   fetched.foreignPresent,
		}

		if fetched.failure == nil && len(desiredRows) == 0 {
			classifyEmptyJiraReportingScope(&item, adapter.label, remoteRows, fetched.hasOwnedWorklogs)
		} else {
			classifyJiraPushItem(&item, adapter.label, desiredRows, remoteRows, fetched.failure)
		}

		item.DeliveryKey = buildDeliveryKey(item)
		items = append(items, item)
	}

	return finishJiraPushPlan(plan, items, opts), nil
}

func finishJiraPushPlan(plan Plan, items []PlanItem, opts PlanOptions) Plan {
	sort.Slice(items, func(i, j int) bool {
		if items[i].TargetIssue != items[j].TargetIssue {
			return items[i].TargetIssue < items[j].TargetIssue
		}
		return items[i].IssueKey < items[j].IssueKey
	})
	plan.Items = items
	plan.PlanningStatus = derivePlanningStatus(items, nil)
	normalizePlanSummary(&plan)
	opts.Reporter.Event(progress.Event{Phase: "finalizing", ScopeDone: len(items), ScopeTotal: len(items), Message: "saved " + plan.AdapterFamily + " push plan"})
	return plan
}

type jiraPlannedScope struct {
	issueKey      string
	activePayload []model.Row
	localPayload  []model.Row
	route         jiraResolvedRoute
}

func classifyJiraPushItem(item *PlanItem, label string, desired, remote []model.Row, failure *jiraFetchFailure) {
	if failure != nil {
		applyJiraCheckFailed(item, *failure)
		return
	}
	switch {
	case rowsEqual(desired, remote):
		item.PlanStatus = "skipped"
		item.PlannedAction = "none"
		item.ComparisonStatus = "match"
		item.ReasonCode = "exact_match"
		item.ReasonDetail = label + " rows already match the local ledger"
	case len(remote) == 0:
		item.PlanStatus = "ready"
		item.PlannedAction = "create"
		item.ComparisonStatus = "remote_missing"
		item.ReasonCode = "remote_missing"
		item.ReasonDetail = label + " scope has no normalized remote rows and will be created"
	default:
		item.PlanStatus = "ready"
		item.PlannedAction = "replace"
		item.ComparisonStatus = "remote_diff"
		item.ReasonCode = "remote_diff"
		item.ReasonDetail = label + " scope differs from the saved local payload"
	}
	applyInspectionRowDiffSummary(item, desired, remote)
}

func classifyEmptyJiraReportingScope(item *PlanItem, label string, remote []model.Row, hasOwnedWorklogs bool) {
	if !hasOwnedWorklogs {
		item.PlanStatus = "skipped"
		item.PlannedAction = "none"
		item.ComparisonStatus = "match"
		item.ReasonCode = "exact_match"
		item.ReasonDetail = label + " scope already matches the local empty state"
		applyInspectionRowDiffCounts(item, rowDiffCounts{})
		return
	}
	item.PlanStatus = "ready"
	item.PlannedAction = "delete"
	item.ComparisonStatus = "remote_present"
	item.ReasonCode = "remote_present"
	item.ReasonDetail = label + " scope contains rows that should be deleted"
	applyInspectionRowDiffSummary(item, nil, remote)
}

func applyJiraCheckFailed(item *PlanItem, failure jiraFetchFailure) {
	item.PlanStatus = "check_failed"
	item.PlannedAction = "none"
	item.ComparisonStatus = "check_failed"
	item.ReasonCode = failure.reasonCode
	item.ReasonDetail = failure.reasonDetail
}

func jiraMissingRouteItem(plan Plan, routeProfile, label, issueKey string, active []model.Row) PlanItem {
	item := newPlanItem(plan, issueKey, active)
	item.RouteProfile = routeProfile
	applyActiveLocalMetrics(&item, active)
	item.PlanStatus = "blocked"
	item.PlannedAction = "none"
	item.ComparisonStatus = "not_checked"
	item.ReasonCode = "missing_route"
	item.ReasonDetail = label + " routing is missing for this issue scope"
	item.DeliveryKey = buildDeliveryKey(item)
	return item
}

func (p jiraRouteProfile) groupedTargetInstances() map[string]struct{} {
	grouped := make(map[string]struct{})
	for _, route := range p.routes {
		grouped[route.targetInstance] = struct{}{}
	}
	return grouped
}

func (p jiraRouteProfile) uniqueReportingTargets() []jiraResolvedRoute {
	targets := make([]jiraResolvedRoute, 0)
	seen := make(map[string]struct{})
	for _, route := range p.routes {
		if !route.reporting {
			continue
		}
		key := route.targetInstance + "\x00" + route.targetIssue
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		targets = append(targets, jiraResolvedRoute{
			targetInstance: route.targetInstance,
			targetIssue:    route.targetIssue,
			reporting:      true,
		})
	}
	return targets
}

func (p jiraRouteProfile) isReportingOnly() bool {
	if len(p.routes) == 0 {
		return false
	}
	for _, route := range p.routes {
		if !route.reporting {
			return false
		}
	}
	return true
}
