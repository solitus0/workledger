package cli

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/solitus0/workledger/internal/progress"
	"github.com/solitus0/workledger/internal/reconcile"
	"github.com/spf13/cobra"
)

func (a *app) checkPlanExecution(cmd *cobra.Command, service *reconcile.Service, id, confirm, selectedState string) error {
	mode := a.outputMode(cmd)
	plan, err := service.LoadPlan(id)
	if errors.Is(err, reconcile.ErrPlanNotFound) {
		return a.fail(mode, 4, "not_found", "saved plan not found", nil)
	}
	if err != nil {
		return err
	}
	offline, _ := cmd.Flags().GetBool("offline")
	if confirm != "" && confirm != plan.ID {
		return a.fail(mode, 2, "validation_error", "--confirm must equal the requested plan ID", nil)
	}
	type scopeKey struct{ adapter, instance, issue string }
	keyFor := func(item reconcile.PlanItem) scopeKey {
		return scopeKey{item.TargetAdapterFamily, item.TargetAdapterInstance, item.TargetIssue}
	}
	excluded := make(map[scopeKey]bool)
	for _, item := range plan.Items {
		if item.PlanDirection == "push" && item.PlanStatus == "ready" && item.ExecutionState != selectedState {
			excluded[keyFor(item)] = true
		}
	}
	var destructive []reconcile.PlanItem
	for _, item := range plan.Items {
		if item.PlanDirection != "push" || item.PlanStatus != "ready" || item.ExecutionState != selectedState {
			continue
		}
		if offline {
			return a.fail(mode, 5, "offline", "the selected scopes require a tracker connection", nil)
		}
		if !excluded[keyFor(item)] && (item.PlannedAction == "replace" || item.PlannedAction == "delete") {
			destructive = append(destructive, item)
		}
	}
	for _, item := range destructive {
		if item.InspectionSummary.DeleteRowCount > 0 && len(item.InspectionSummary.DeleteRows) == 0 {
			return a.reportDiagnostic(mode, commandDiagnostic{Code: "plan_review_outdated", ExitCode: 5,
				Message: "this plan predates exact remote deletion review. Prepare a fresh push plan",
				Run:     "workledger plan push --help"})
		}
	}
	if len(destructive) != 0 {
		if confirm != plan.ID {
			return a.reportDiagnostic(mode, commandDiagnostic{
				Code: "confirmation_required", ExitCode: 2,
				Message: fmt.Sprintf("%d remote scopes may delete worklogs. Review the saved changes and supply --confirm %s", len(destructive), plan.ID),
				Run:     "workledger plan show " + plan.ID,
			})
		}
		if mode != "json" {
			return renderReviewedDeletions(a.stderr, time.UTC, destructive)
		}
	}
	return nil
}

func renderReviewedDeletions(w io.Writer, location *time.Location, items []reconcile.PlanItem) error {
	var rows [][]string
	for _, item := range items {
		for _, row := range item.InspectionSummary.DeleteRows {
			rows = append(rows, []string{planShowTargetValue(item), item.TargetIssue, row.StartedAtUTC.In(location).Format(time.RFC3339), fmt.Sprint(row.DurationSeconds), row.Description})
		}
	}
	if len(rows) == 0 {
		return nil
	}
	return renderTable(w, []string{"DELETE FROM", "ISSUE", "START", "SECONDS", "DESCRIPTION"}, rows)
}

func (a *app) applyOptions(mode string, reporter progress.Reporter) reconcile.ApplyOptions {
	options := reconcile.ApplyOptions{Reporter: reporter}
	if mode == "plain" {
		options.OnScope = func(scope reconcile.ApplyScopeResult) error {
			if scope.ExecutionState != "succeeded" {
				return nil
			}
			return writePlainRow(a.stdout, []string{scope.PlanItemID, scope.AdapterFamily, scope.AdapterInstance, scope.ScopeLabel, scope.ExecutionState})
		}
	}
	return options
}

func (a *app) completePlanExecution(mode string, result reconcile.ApplyResult, err error) error {
	if err == nil {
		return a.renderPlanExecutionResult(mode, result)
	}
	diagnostic, handled := a.contextDiagnostic(err)
	if !handled {
		diagnostic = commandDiagnostic{Code: "plan_execution_failed", ExitCode: 1, Message: err.Error()}
		var validation reconcile.ValidationError
		switch {
		case errors.Is(err, reconcile.ErrPlanNotFound):
			diagnostic.ExitCode, diagnostic.Code = 4, "not_found"
		case errors.Is(err, reconcile.ErrPrecondition):
			diagnostic.ExitCode, diagnostic.Code = 5, "plan_precondition_failed"
		case errors.As(err, &validation):
			diagnostic.ExitCode, diagnostic.Code = 2, "validation_error"
		}
	}
	if result.PlanID != "" {
		diagnostic.Details = planExecutionJSON(result)
		diagnostic.Run = "workledger plan show " + result.PlanID
		if result.AppliedCount > 0 && mode == "json" {
			if err := a.writeJSON(planExecutionJSON(result)); err != nil {
				return err
			}
		}
	}
	return a.reportDiagnostic(mode, diagnostic)
}
