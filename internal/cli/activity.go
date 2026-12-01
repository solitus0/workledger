package cli

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/solitus0/workledger/internal/activity"
	"github.com/solitus0/workledger/internal/config"
	sqlitestore "github.com/solitus0/workledger/internal/store/sqlite"
)

type cliActivityRun struct {
	service *activity.Service
	store   *sqlitestore.Store
	entry   activity.Entry
}

func (a *app) newActivityCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "activity", Short: "Inspect diagnostic activity history", RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }}
	cmd.AddCommand(a.newActivityListCommand())
	return cmd
}

func (a *app) newActivityListCommand() *cobra.Command {
	var limit int
	var source, state string
	cmd := &cobra.Command{
		Example: commandExamples("workledger activity list", "workledger activity list --source cli --limit 20 --json"),
		Use:     "list",
		Short:   "List recent CLI and TUI activity",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			mode := a.outputMode(cmd)
			if limit < 1 || limit > activity.RetentionLimit {
				return a.fail(mode, 2, "validation_error", fmt.Sprintf("activity limit must be between 1 and %d", activity.RetentionLimit), nil)
			}
			if source != "" && source != string(activity.SourceCLI) && source != string(activity.SourceTUI) {
				return a.fail(mode, 2, "validation_error", "activity source must be cli or tui", nil)
			}
			if state != "" && !isActivityState(state) {
				return a.fail(mode, 2, "validation_error", "activity state must be running, succeeded, failed, partial, or canceled", nil)
			}
			_, store, cleanup, err := a.loadStore(mode, false, "activity list")
			if err != nil {
				return err
			}
			defer cleanup()
			items, err := activity.NewService(store).List(cmd.Context(), activity.ListFilters{Limit: limit, Source: activity.Source(source), State: activity.State(state), ExcludeID: a.activeActivityID})
			if err != nil {
				return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
			}
			if mode == "json" {
				return a.writeJSON(map[string]any{"items": items})
			}
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				rows = append(rows, []string{item.StartedAt.Local().Format("2006-01-02 15:04:05"), string(item.Source), item.Operation, string(item.State), activityDuration(item), displayOrDash(item.Summary)})
			}
			return renderTable(a.stdout, []string{"STARTED", "SOURCE", "OPERATION", "STATE", "DURATION", "SUMMARY"}, rows)
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 50, "Maximum entries to return (1-500)")
	cmd.Flags().StringVar(&source, "source", "", "Filter by source: cli or tui")
	cmd.Flags().StringVar(&state, "state", "", "Filter by state")
	mustRegisterFlagCompletion(cmd, "source", fixedCompletion(
		completionCandidate{value: "cli", description: "CLI activity"},
		completionCandidate{value: "tui", description: "TUI activity"},
	))
	mustRegisterFlagCompletion(cmd, "state", fixedCompletion(
		completionCandidate{value: "running", description: "In progress"},
		completionCandidate{value: "succeeded", description: "Completed successfully"},
		completionCandidate{value: "failed", description: "Failed"},
		completionCandidate{value: "partial", description: "Partially succeeded"},
		completionCandidate{value: "canceled", description: "Canceled"},
	))
	return cmd
}

func (a *app) startCLIActivity(ctx context.Context, cmd *cobra.Command) *cliActivityRun {
	path := strings.TrimPrefix(cmd.CommandPath(), cmd.Root().Name()+" ")
	operation := strings.ReplaceAll(path, " ", ".")
	startedAt := time.Now().UTC()
	attributes := safeCLIActivityAttributes(cmd.Flags())
	summary := safeCLIActivitySummary(attributes)
	service, store, ok := openActivityService()
	if !ok {
		return &cliActivityRun{entry: activity.Entry{Operation: operation, Summary: summary, Attributes: attributes, StartedAt: startedAt}}
	}
	entry, err := service.Start(ctx, activity.StartInput{Source: activity.SourceCLI, Operation: operation, Summary: summary, Attributes: attributes, StartedAt: startedAt})
	if err != nil {
		_ = store.Close()
		return &cliActivityRun{entry: activity.Entry{Operation: operation, Summary: summary, Attributes: attributes, StartedAt: startedAt}}
	}
	a.activeActivityID = entry.ID
	return &cliActivityRun{service: service, store: store, entry: entry}
}

func (a *app) finishCLIActivity(run *cliActivityRun, exitCode int) {
	if run == nil {
		return
	}
	if run.service == nil && exitCode == 0 {
		service, store, ok := openActivityService()
		if ok {
			entry, err := service.Start(context.Background(), activity.StartInput{Source: activity.SourceCLI, Operation: run.entry.Operation, Summary: run.entry.Summary, Attributes: run.entry.Attributes, StartedAt: run.entry.StartedAt})
			if err == nil {
				run.service, run.store, run.entry = service, store, entry
			} else {
				_ = store.Close()
			}
		}
	}
	if run.service == nil {
		return
	}
	defer run.store.Close()
	state := activity.StateSucceeded
	switch exitCode {
	case 0:
	case 6:
		state = activity.StatePartial
	case 130, 143:
		state = activity.StateCanceled
	default:
		state = activity.StateFailed
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = run.service.Finish(ctx, run.entry.ID, activity.FinishInput{State: state, ExitCode: &exitCode, ErrorCode: a.activityErrorCode, ErrorMessage: a.activityErrorMessage})
}

func openActivityService() (*activity.Service, *sqlitestore.Store, bool) {
	cfg, err := config.LoadEffective()
	if err != nil {
		return nil, nil, false
	}
	store, err := sqlitestore.OpenExisting(cfg.SQLitePath)
	if err != nil {
		return nil, nil, false
	}
	return activity.NewService(store), store, true
}

var safeValueActivityFlags = map[string]struct{}{
	"adapter": {}, "created-within": {}, "duration": {}, "field": {}, "from": {}, "instance": {}, "issue": {}, "issue-prefix": {}, "limit": {}, "only": {}, "route-profile": {}, "scope": {}, "source": {}, "state": {}, "to": {}, "trashed-within": {}, "week-offset": {},
}

var safeBoolActivityFlags = map[string]struct{}{
	"all": {}, "current-month": {}, "current-week": {}, "details": {}, "dry": {}, "fill": {}, "fit": {}, "force": {}, "fri": {}, "last-month": {}, "last-week": {}, "mon": {}, "no-lunch": {}, "overtime": {}, "pull": {}, "push": {}, "sat": {}, "sun": {}, "thu": {}, "today": {}, "tomorrow": {}, "tue": {}, "wed": {}, "yes": {}, "yesterday": {},
}

func safeCLIActivityAttributes(flags *pflag.FlagSet) map[string]string {
	result := make(map[string]string)
	flags.Visit(func(flag *pflag.Flag) {
		if _, ok := safeBoolActivityFlags[flag.Name]; ok {
			if flag.Value.String() == "true" {
				result[flag.Name] = "true"
			}
			return
		}
		if _, ok := safeValueActivityFlags[flag.Name]; !ok {
			return
		}
		value := flag.Value.String()
		if values, ok := flag.Value.(pflag.SliceValue); ok {
			value = strings.Join(values.GetSlice(), ",")
		}
		if value != "" {
			result[flag.Name] = value
		}
	})
	return result
}

func safeCLIActivitySummary(attributes map[string]string) string {
	keys := make([]string, 0, len(attributes))
	for key := range attributes {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+attributes[key])
	}
	return strings.Join(parts, " ")
}

func safeActivityErrorMessage(code string) string {
	switch code {
	case "validation_error":
		return "validation failed"
	case "not_found":
		return "requested item was not found"
	case "authentication_error":
		return "authentication failed"
	case "external_error":
		return "external operation failed"
	case "conflict":
		return "operation conflicted with current state"
	case "":
		return ""
	default:
		return strings.ReplaceAll(code, "_", " ")
	}
}

func activityDuration(item activity.Entry) string {
	if item.DurationMS == nil {
		return "-"
	}
	return (time.Duration(*item.DurationMS) * time.Millisecond).Round(time.Millisecond).String()
}

func isActivityState(value string) bool {
	switch activity.State(value) {
	case activity.StateRunning, activity.StateSucceeded, activity.StateFailed, activity.StatePartial, activity.StateCanceled:
		return true
	default:
		return false
	}
}
