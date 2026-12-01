package reconcile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/solitus0/workledger/internal/worklogs"
)

// ExecutionReview describes the eligible scopes and their saved impact for
// one apply or retry. A partial push group only verifies remote state.
type ExecutionReview struct {
	PlanID           string
	Direction        string
	ScopeCount       int
	RemoteScopeCount int
	VerifyOnlyCount  int
	CreateCount      int
	DeleteCount      int
	DiffComplete     bool
	RemoteCleanup    []PlanItem
	Token            string
}

type planExecution struct {
	selected []PlanItem
	pulls    []PlanItem
	pushes   []pushExecutionGroup
}

// ReviewExecution projects a saved plan's impact using the rules used by apply
// and retry. The state is "not_attempted", "failed", or "uncertain".
func (p Plan) ReviewExecution(state string) ExecutionReview {
	return p.selectExecution(state).review(p.ID, p.Direction)
}

func (p Plan) selectExecution(state string) planExecution {
	var execution planExecution
	var readyPushes, selectedPushes []PlanItem
	for _, item := range p.Items {
		if item.PlanStatus != "ready" {
			continue
		}
		if item.PlanDirection == "push" {
			readyPushes = append(readyPushes, item)
		}
		if item.ExecutionState != state {
			continue
		}
		execution.selected = append(execution.selected, item)
		if item.PlanDirection == "push" {
			selectedPushes = append(selectedPushes, item)
		} else {
			execution.pulls = append(execution.pulls, item)
		}
	}

	fullByKey := make(map[string][]PlanItem)
	for _, group := range groupPushExecutionItems(readyPushes) {
		fullByKey[group.key] = group.items
	}
	execution.pushes = groupPushExecutionItems(selectedPushes)
	for index := range execution.pushes {
		group := &execution.pushes[index]
		group.fullItems = fullByKey[group.key]
	}
	return execution
}

func (execution planExecution) review(planID, direction string) ExecutionReview {
	review := ExecutionReview{PlanID: planID, Direction: direction, ScopeCount: len(execution.selected), DiffComplete: true}
	hash := sha256.New()
	encoder := json.NewEncoder(hash)
	_ = encoder.Encode(planID)
	for _, item := range execution.pulls {
		_ = encoder.Encode(item.ID)
		review.addDiff(item)
	}
	for _, group := range execution.pushes {
		review.RemoteScopeCount += len(group.items)
		_ = encoder.Encode(group.verifyOnly())
		if group.verifyOnly() {
			review.VerifyOnlyCount += len(group.items)
		}
		for _, item := range group.items {
			_ = encoder.Encode(item.ID)
			if !group.verifyOnly() {
				review.addDiff(item)
				if item.PlannedAction == "replace" || item.PlannedAction == "delete" {
					review.RemoteCleanup = append(review.RemoteCleanup, item)
				}
			}
		}
	}
	review.Token = hex.EncodeToString(hash.Sum(nil))
	return review
}

func (review *ExecutionReview) addDiff(item PlanItem) {
	review.DiffComplete = review.DiffComplete && item.HasDiffMetrics()
	review.CreateCount += item.InspectionSummary.CreateRowCount
	review.DeleteCount += item.InspectionSummary.DeleteRowCount
}

func (execution planExecution) validateTiming() error {
	for _, item := range execution.pulls {
		if err := validatePlanItemTiming(item); err != nil {
			return err
		}
	}
	for _, group := range execution.pushes {
		for _, item := range group.fullItems {
			if err := validatePlanItemTiming(item); err != nil {
				return err
			}
		}
	}
	return nil
}

func validatePlanItemTiming(item PlanItem) error {
	for _, row := range item.Payload {
		if !worklogs.HasMinutePrecision(row.StartedAtUTC, row.DurationSeconds) {
			return ValidationError{Message: "saved plan contains second-precision timing; run 'workledger plan reconcile' to generate a new plan"}
		}
	}
	return nil
}

func (review ExecutionReview) requireToken(token string) error {
	if token != "" && review.Token != token {
		return fmt.Errorf("%w: saved plan execution changed; review the plan again", ErrPrecondition)
	}
	return nil
}
