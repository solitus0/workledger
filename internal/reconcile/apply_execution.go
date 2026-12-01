package reconcile

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"

	"github.com/solitus0/workledger/internal/adapter/clockify"
	"github.com/solitus0/workledger/internal/config"
	"github.com/solitus0/workledger/internal/progress"
	"github.com/solitus0/workledger/internal/reconcile/model"
)

type pushExecutionSummary struct {
	appliedCount       int
	failedCount        int
	scopeDone          int
	workDone           int
	trashArchivedCount int
	scopeResults       []ApplyScopeResult
}

type pushExecutionGroup struct {
	key   string
	items []PlanItem
}

type pushGroupResult struct {
	outcomes []pushExecutionOutcome
	err      error
}

type pushExecutionOutcome struct {
	preconditionFailed bool
	item               PlanItem
	executed           bool
	failed             bool
	finalState         string
	attemptMessage     string
	applyMessage       string
	workDone           int
	trashArchivedCount int
	warnings           []string
}

type groupedPushOutcomeDetails struct {
	trashArchivedCount int
	warnings           []string
}

func splitPlanExecutionItems(items []PlanItem) (pullItems []PlanItem, pushItems []PlanItem) {
	for _, item := range items {
		if item.PlanDirection == "push" {
			pushItems = append(pushItems, item)
			continue
		}
		pullItems = append(pullItems, item)
	}
	return pullItems, pushItems
}

func totalApplyWorkUnits(items []PlanItem) int {
	total := 0
	for _, item := range items {
		total += applyWorkUnits(item)
	}
	return total
}

func applyWorkUnits(item PlanItem) int {
	switch item.PlannedAction {
	case "create", "merge":
		return len(item.Payload)
	case "replace":
		return item.RemoteRowCount + len(item.Payload)
	case "delete":
		return item.RemoteRowCount
	default:
		return 0
	}
}

func allReadyPushExecutionItems(items []PlanItem) []PlanItem {
	ready := make([]PlanItem, 0)
	for _, item := range items {
		if item.PlanDirection == "push" && item.PlanStatus == "ready" {
			ready = append(ready, item)
		}
	}
	return ready
}

func planItemScopeLabel(item PlanItem) string {
	if item.TargetIssue != "" {
		return item.TargetIssue
	}
	return item.IssueKey
}

func (s *Service) executeSavedPushGroups(ctx context.Context, cfg config.EffectiveConfig, retryScope string, items []PlanItem, allReadyItems []PlanItem, initialScopeDone, initialWorkDone, scopeTotal, workTotal int, opts ApplyOptions) (pushExecutionSummary, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	selectedGroups := groupPushExecutionItems(items)
	allReadyGroups := groupPushExecutionItems(allReadyItems)
	fullGroupByKey := make(map[string][]PlanItem, len(allReadyGroups))
	for _, group := range allReadyGroups {
		fullGroupByKey[group.key] = group.items
	}

	groups := selectedGroups
	sourceErrors := make(map[string]error, len(groups))
	for _, group := range groups {
		sourceErrors[group.key] = s.validatePushSources(ctx, fullGroupByKey[group.key])
	}
	// Dispatch independent adapters before workers can wait on shared Clockify preparation.
	sort.SliceStable(groups, func(i, j int) bool {
		return groups[i].items[0].TargetAdapterFamily != "clockify" && groups[j].items[0].TargetAdapterFamily == "clockify"
	})
	prepareClockify := sync.OnceValues(func() (*clockifyPushDeps, error) {
		return s.prepareClockifyPushDeps(ctx, cfg)
	})

	jobs := make(chan pushExecutionGroup)
	results := make(chan pushGroupResult, len(groups))
	var wg sync.WaitGroup
	workerCount := min(4, len(groups))
	for range workerCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for group := range jobs {
				itemCtx := ctx
				if err := itemCtx.Err(); err != nil {
					continue
				}
				if len(group.items) < len(fullGroupByKey[group.key]) {
					outcomes, err := s.resolvePartialPushRetryGroup(itemCtx, cfg, group.items, fullGroupByKey[group.key])
					if err != nil {
						outcomes = preparationFailureOutcomes(group.items, err, retryScope)
					}
					if itemCtx.Err() == nil {
						results <- pushGroupResult{outcomes: outcomes}
					}
					continue
				}
				// Verification of an uncertain outcome is read-only and remains
				// useful even after local edits invalidate mutation of this plan.
				if retryScope == "uncertain" {
					merged := mergePushGroupItem(group.items)
					state, message, err := s.reconcileUncertainPushItem(itemCtx, cfg, merged)
					if err == nil && state == "succeeded" {
						results <- pushGroupResult{outcomes: finalizePartialPushRetrySuccess(group.items, message)}
						continue
					}
					if err != nil || state == "uncertain" {
						if err == nil {
							err = errors.New(message)
						}
						results <- pushGroupResult{outcomes: preparationFailureOutcomes(group.items, err, retryScope)}
						continue
					}
				}
				if err := sourceErrors[group.key]; err != nil {
					results <- pushGroupResult{outcomes: preparationFailureOutcomes(group.items, err, retryScope)}
					continue
				}
				if err := s.validatePushSources(itemCtx, fullGroupByKey[group.key]); err != nil {
					results <- pushGroupResult{outcomes: preparationFailureOutcomes(group.items, err, retryScope)}
					continue
				}
				if group.items[0].TargetAdapterFamily == "clockify" {
					var deps *clockifyPushDeps
					var err error
					if retryScope == "uncertain" {
						deps, err = s.prepareClockifyPushDeps(itemCtx, cfg)
					} else {
						deps, err = prepareClockify()
					}
					if err == nil {
						err = deps.checkTagEligibility(group.items)
					}
					if itemCtx.Err() != nil {
						continue
					}
					if err != nil {
						results <- pushGroupResult{outcomes: preparationFailureOutcomes(group.items, err, retryScope)}
						continue
					}
					itemCtx = withClockifyDeps(itemCtx, deps)
				}
				if err := s.validatePushSources(itemCtx, fullGroupByKey[group.key]); err != nil {
					results <- pushGroupResult{outcomes: preparationFailureOutcomes(group.items, err, retryScope)}
					continue
				}
				if err := s.recordPendingGroup(itemCtx, group.items); err != nil {
					cancel()
					results <- pushGroupResult{err: err}
					continue
				}
				if len(group.items) > 1 {
					results <- pushGroupResult{outcomes: s.performPushGroup(itemCtx, cfg, group.items, retryScope)}
					continue
				}
				outcomes := make([]pushExecutionOutcome, 0, len(group.items))
				for _, item := range group.items {
					outcomes = append(outcomes, s.performPushItem(itemCtx, cfg, item, retryScope))
				}
				results <- pushGroupResult{outcomes: outcomes}
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, group := range groups {
			select {
			case <-ctx.Done():
				return
			case jobs <- group:
			}
		}
	}()
	go func() {
		wg.Wait()
		close(results)
	}()

	summary := pushExecutionSummary{scopeDone: initialScopeDone, workDone: initialWorkDone}
	var fatalErr error
	for groupResult := range results {
		if groupResult.err != nil {
			fatalErr = errors.Join(fatalErr, groupResult.err)
			cancel()
		}
		for _, outcome := range groupResult.outcomes {
			if err := s.recordPushExecutionOutcome(&summary, outcome, opts, scopeTotal, workTotal); err != nil {
				fatalErr = errors.Join(fatalErr, err)
				cancel()
			}
		}
	}
	if fatalErr != nil {
		return summary, fatalErr
	}
	return summary, ctx.Err()
}

func preparationFailureOutcomes(items []PlanItem, err error, retryScope string) []pushExecutionOutcome {
	state := "failed"
	if retryScope == "uncertain" {
		state = "uncertain"
	}
	outcomes := make([]pushExecutionOutcome, 0, len(items))
	for _, item := range items {
		message := sharedPushScopeLabel(item) + " preparation failed: " + err.Error()
		outcomes = append(outcomes, pushExecutionOutcome{item: item, failed: true, preconditionFailed: errors.Is(err, ErrPrecondition), finalState: state, attemptMessage: message, applyMessage: message})
	}
	return outcomes
}

func (s *Service) recordPushExecutionOutcome(summary *pushExecutionSummary, outcome pushExecutionOutcome, opts ApplyOptions, scopeTotal, workTotal int) error {
	persistErr := s.recordDeliveryAttempt(outcome.item.PlanID, outcome.item.ID, outcome.finalState, outcome.attemptMessage)
	if persistErr != nil {
		outcome.warnings = append(outcome.warnings, "could not save execution result: "+persistErr.Error())
	}
	if outcome.executed {
		summary.appliedCount++
	}
	if outcome.failed {
		summary.failedCount++
	}
	summary.trashArchivedCount += outcome.trashArchivedCount
	scopeResult := ApplyScopeResult{
		PreconditionFailed: outcome.preconditionFailed,
		PlanItemID:         outcome.item.ID,
		ScopeLabel:         planItemScopeLabel(outcome.item),
		AdapterFamily:      outcome.item.TargetAdapterFamily,
		AdapterInstance:    outcome.item.TargetAdapterInstance,
		ExecutionState:     outcome.finalState,
		Message:            outcome.applyMessage,
		PlanDirection:      outcome.item.PlanDirection,
		PlannedAction:      outcome.item.PlannedAction,
		TrashArchivedCount: outcome.trashArchivedCount,
		Warnings:           append([]string(nil), outcome.warnings...),
	}
	summary.scopeResults = append(summary.scopeResults, scopeResult)
	if opts.OnScope != nil && persistErr == nil {
		persistErr = errors.Join(persistErr, opts.OnScope(scopeResult))
	}
	summary.scopeDone++
	summary.workDone += outcome.workDone
	opts.Reporter.Event(progress.Event{
		Phase:         "applying",
		ScopeLabel:    planItemScopeLabel(outcome.item),
		PlannedAction: outcome.item.PlannedAction,
		ScopeDone:     summary.scopeDone,
		ScopeTotal:    scopeTotal,
		WorkDone:      summary.workDone,
		WorkTotal:     workTotal,
		Failed:        summary.failedCount,
		Message:       outcome.applyMessage,
	})
	return persistErr
}

func groupPushExecutionItems(items []PlanItem) []pushExecutionGroup {
	grouped := map[string][]PlanItem{}
	keys := make([]string, 0)
	for _, item := range items {
		key := pushExecutionGroupKey(item)
		if _, ok := grouped[key]; !ok {
			keys = append(keys, key)
		}
		grouped[key] = append(grouped[key], item)
	}
	sort.Strings(keys)
	groups := make([]pushExecutionGroup, 0, len(keys))
	for _, key := range keys {
		groupItems := grouped[key]
		sort.Slice(groupItems, func(i, j int) bool {
			if !groupItems[i].WindowFromUTC.Equal(groupItems[j].WindowFromUTC) {
				return groupItems[i].WindowFromUTC.Before(groupItems[j].WindowFromUTC)
			}
			return groupItems[i].ID < groupItems[j].ID
		})
		groups = append(groups, pushExecutionGroup{key: key, items: groupItems})
	}
	return groups
}

func pushExecutionGroupKey(item PlanItem) string {
	return item.TargetAdapterFamily + "\x00" + item.TargetAdapterInstance + "\x00" + item.TargetIssue
}

func (s *Service) performPushGroup(ctx context.Context, cfg config.EffectiveConfig, items []PlanItem, retryScope string) []pushExecutionOutcome {
	if len(items) == 0 {
		return nil
	}
	if len(items) == 1 {
		return []pushExecutionOutcome{s.performPushItem(ctx, cfg, items[0], retryScope)}
	}

	merged := mergePushGroupItem(items)
	if retryScope == "uncertain" {
		reconciledState, message, err := s.reconcileUncertainPushItem(ctx, cfg, merged)
		if err == nil {
			switch reconciledState {
			case "succeeded":
				return buildPushGroupOutcomes(items, pushExecutionOutcome{
					item:           merged,
					executed:       true,
					finalState:     "succeeded",
					attemptMessage: message,
					applyMessage:   message,
				})
			case "uncertain":
				return buildPushGroupOutcomes(items, pushExecutionOutcome{
					item:           merged,
					failed:         true,
					finalState:     "uncertain",
					attemptMessage: message,
					applyMessage:   message,
				})
			}
		}
		if err != nil {
			return buildPushGroupOutcomes(items, pushExecutionOutcome{
				item:           merged,
				failed:         true,
				finalState:     "uncertain",
				attemptMessage: err.Error(),
				applyMessage:   err.Error(),
			})
		}
	}

	pushResult, err := s.applyPushItem(ctx, cfg, merged, items)
	if err != nil {
		finalState := pushFailureState(err, retryScope)
		return buildPushGroupOutcomes(items, pushExecutionOutcome{
			item:               merged,
			failed:             true,
			finalState:         finalState,
			preconditionFailed: errors.Is(err, ErrPrecondition),
			attemptMessage:     err.Error(),
			applyMessage:       err.Error(),
			trashArchivedCount: pushResult.trashArchivedCount,
			warnings:           append([]string(nil), pushResult.warnings...),
		})
	}
	return finalizeSuccessfulPushGroup(items, merged.TargetAdapterFamily, pushResult)
}

func (s *Service) resolvePartialPushRetryGroup(ctx context.Context, cfg config.EffectiveConfig, selectedItems []PlanItem, fullGroupItems []PlanItem) ([]pushExecutionOutcome, error) {
	merged := mergePushGroupItem(fullGroupItems)
	reconciledState, message, err := s.reconcileUncertainPushItem(ctx, cfg, merged)
	if err != nil {
		return nil, err
	}
	if reconciledState == "succeeded" {
		return finalizePartialPushRetrySuccess(selectedItems, message), nil
	}

	detail := strings.TrimSpace(message)
	if detail == "" {
		detail = "shared push scope no longer matches the saved full-group target state"
	}
	return nil, errors.New(sharedPushScopeLabel(merged) + ": " + detail + "; rerun 'workledger plan reconcile' instead of retrying a subset")
}

func mergePushGroupItem(items []PlanItem) PlanItem {
	merged := items[0]
	merged.InspectionSummary.DeleteRows = nil
	payload := make([]model.Row, 0)
	createOnly := true
	for _, item := range items {
		createOnly = createOnly && item.PlannedAction == "create"
		merged.InspectionSummary.DeleteRows = append(merged.InspectionSummary.DeleteRows, item.InspectionSummary.DeleteRows...)
		if item.PlannedAction == "delete" {
			continue
		}
		payload = append(payload, item.Payload...)
	}
	merged.Payload = sortRows(payload)
	if len(merged.Payload) == 0 {
		merged.PlannedAction = "delete"
	} else if createOnly {
		merged.PlannedAction = "create"
	} else {
		merged.PlannedAction = "replace"
	}
	return merged
}

func sharedPushScopeLabel(item PlanItem) string {
	scope := item.TargetAdapterFamily
	if item.TargetAdapterInstance != "" {
		scope += "/" + item.TargetAdapterInstance
	}
	if item.TargetIssue != "" {
		scope += "/" + item.TargetIssue
	}
	return scope
}

func buildPushGroupOutcomes(items []PlanItem, base pushExecutionOutcome) []pushExecutionOutcome {
	outcomes := make([]pushExecutionOutcome, 0, len(items))
	for i, item := range items {
		outcome := pushExecutionOutcome{
			item:           item,
			executed:       base.executed,
			failed:         base.failed,
			finalState:     base.finalState,
			attemptMessage: base.attemptMessage,
			applyMessage:   base.applyMessage,
			workDone:       applyWorkUnits(item),
		}
		if i == 0 {
			outcome.trashArchivedCount = base.trashArchivedCount
			outcome.warnings = append([]string(nil), base.warnings...)
		}
		outcomes = append(outcomes, outcome)
	}
	return outcomes
}

func finalizeSuccessfulPushGroup(items []PlanItem, adapterFamily string, pushResult pushApplyResult) []pushExecutionOutcome {
	message := pushApplySuccessMessage(adapterFamily)
	if len(pushResult.warnings) > 0 {
		message += " with warnings"
	}

	detailsByItem := allocateGroupedPushOutcomeDetails(items, pushResult)
	outcomes := make([]pushExecutionOutcome, 0, len(items))
	for _, item := range items {
		details := detailsByItem[item.ID]
		outcome := pushExecutionOutcome{
			item:               item,
			executed:           true,
			finalState:         "succeeded",
			attemptMessage:     "push delivery succeeded",
			applyMessage:       message,
			workDone:           applyWorkUnits(item),
			trashArchivedCount: details.trashArchivedCount,
			warnings:           append([]string(nil), details.warnings...),
		}
		outcomes = append(outcomes, outcome)
	}
	return outcomes
}

func finalizePartialPushRetrySuccess(items []PlanItem, message string) []pushExecutionOutcome {
	outcomes := make([]pushExecutionOutcome, 0, len(items))
	for _, item := range items {
		outcome := pushExecutionOutcome{
			item:           item,
			executed:       true,
			finalState:     "succeeded",
			attemptMessage: message,
			applyMessage:   message,
			workDone:       applyWorkUnits(item),
		}
		outcomes = append(outcomes, outcome)
	}
	return outcomes
}

func allocateGroupedPushOutcomeDetails(items []PlanItem, pushResult pushApplyResult) map[string]groupedPushOutcomeDetails {
	detailsByItem := make(map[string]groupedPushOutcomeDetails, len(items))
	if len(items) == 0 {
		return detailsByItem
	}

	affectedIDs := make([]string, 0, len(items))
	affectedSet := make(map[string]struct{}, len(items))
	for _, deletedRow := range pushResult.deletedRows {
		itemID := groupedDeletedRowOwner(items, deletedRow)
		details := detailsByItem[itemID]
		details.trashArchivedCount++
		detailsByItem[itemID] = details
		if _, ok := affectedSet[itemID]; !ok {
			affectedSet[itemID] = struct{}{}
			affectedIDs = append(affectedIDs, itemID)
		}
	}

	if len(affectedIDs) == 0 && len(pushResult.warnings) > 0 {
		affectedIDs = append(affectedIDs, items[0].ID)
	}
	for _, itemID := range affectedIDs {
		details := detailsByItem[itemID]
		details.warnings = append([]string(nil), pushResult.warnings...)
		detailsByItem[itemID] = details
	}

	return detailsByItem
}

func groupedDeletedRowOwner(items []PlanItem, deletedRow model.Row) string {
	for _, item := range items {
		if deletedRowMatchesPlanItem(item, deletedRow) {
			return item.ID
		}
	}
	return items[0].ID
}

func deletedRowMatchesPlanItem(item PlanItem, deletedRow model.Row) bool {
	sourceIssueKeys := item.InspectionSummary.SourceIssueKeys
	if len(sourceIssueKeys) == 0 && item.IssueKey != "" {
		sourceIssueKeys = []string{item.IssueKey}
	}
	for _, sourceIssueKey := range sourceIssueKeys {
		if deletedRow.IssueKey == sourceIssueKey {
			return true
		}
		if strings.HasPrefix(deletedRow.Description, sourceIssueKey+" | ") {
			return true
		}
	}
	return false
}

func (s *Service) performPushItem(ctx context.Context, cfg config.EffectiveConfig, item PlanItem, retryScope string) pushExecutionOutcome {
	outcome := pushExecutionOutcome{
		item:           item,
		failed:         false,
		finalState:     "succeeded",
		attemptMessage: "push delivery succeeded",
		applyMessage:   pushApplySuccessMessage(item.TargetAdapterFamily),
		workDone:       applyWorkUnits(item),
	}

	if retryScope == "uncertain" {
		reconciledState, message, err := s.reconcileUncertainPushItem(ctx, cfg, item)
		if err == nil {
			switch reconciledState {
			case "succeeded":
				outcome.executed = true
				outcome.attemptMessage = message
				outcome.applyMessage = message
				return outcome
			case "uncertain":
				outcome.failed = true
				outcome.finalState = "uncertain"
				outcome.attemptMessage = message
				outcome.applyMessage = message
				return outcome
			}
		}
		if err != nil {
			outcome.failed = true
			outcome.finalState = "uncertain"
			outcome.attemptMessage = err.Error()
			outcome.applyMessage = err.Error()
			return outcome
		}
	}

	pushResult, err := s.applyPushItem(ctx, cfg, item, []PlanItem{item})
	if err != nil {
		outcome.failed = true
		outcome.finalState = pushFailureState(err, retryScope)
		outcome.preconditionFailed = errors.Is(err, ErrPrecondition)
		outcome.attemptMessage = err.Error()
		outcome.applyMessage = err.Error()
		outcome.trashArchivedCount = pushResult.trashArchivedCount
		outcome.warnings = append([]string(nil), pushResult.warnings...)
		return outcome
	}
	if len(pushResult.warnings) > 0 {
		outcome.applyMessage = outcome.applyMessage + " with warnings"
	}
	outcome.executed = true
	outcome.trashArchivedCount = pushResult.trashArchivedCount
	outcome.warnings = append([]string(nil), pushResult.warnings...)
	return outcome
}

func pushFailureState(err error, retryScope string) string {
	var unconfirmed *clockify.MutationError
	if retryScope == "uncertain" || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.As(err, &unconfirmed) {
		return "uncertain"
	}
	return "failed"
}
