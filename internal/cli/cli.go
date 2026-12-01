package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	clockifyadapter "github.com/solitus0/workledger/internal/adapter/clockify"
	jiracloudadapter "github.com/solitus0/workledger/internal/adapter/jiracloud"
	jiradcadapter "github.com/solitus0/workledger/internal/adapter/jiradatacenter"
	"github.com/solitus0/workledger/internal/config"
	"github.com/solitus0/workledger/internal/issues"
	"github.com/solitus0/workledger/internal/progress"
	"github.com/solitus0/workledger/internal/reconcile"
	reconcilemodel "github.com/solitus0/workledger/internal/reconcile/model"
	sqlitestore "github.com/solitus0/workledger/internal/store/sqlite"
	"github.com/solitus0/workledger/internal/totals"
	"github.com/solitus0/workledger/internal/worklogs"
)

const listDescriptionMaxWidth = 80

var Version = "dev"

const (
	dateSelectorHelp       = "Date selector: YYYY-MM-DD, today, yesterday, tomorrow, mon, tue, wed, thu, fri, sat, sun, +Nd, or -Nd"
	fromDateHelp           = "From " + dateSelectorHelp + ", e.g. 2026-05-14 or -7d"
	toDateHelp             = "To " + dateSelectorHelp + ", e.g. 2026-05-14 or today"
	localTimestampHelp     = "Local started timestamp: YYYY-MM-DDTHH:MM, todayTHH:MM, yesterdayTHH:MM, tomorrowTHH:MM, monTHH:MM, tueTHH:MM, wedTHH:MM, thuTHH:MM, friTHH:MM, satTHH:MM, sunTHH:MM, +NdTHH:MM, or -NdTHH:MM"
	utcTimestampHelp       = "UTC started timestamp in RFC3339, e.g. 2026-05-14T09:00:00Z"
	clockHelp              = "Clock time in HH:MM, e.g. 09:00"
	lunchWindowHelp        = "Lunch exclusion window in HH:MM-HH:MM, e.g. 12:00-13:00"
	worklogsAddExample     = "  workledger worklogs add --issue PROJ-123 --started todayT09:00 --duration 2h --description \"Implement reconciliation\"\n  workledger worklogs add --issue PROJ-123 --started monT09:00 --duration 2h --description \"Implement reconciliation\"\n  workledger worklogs add --issue PROJ-123 --started-utc 2026-05-14T09:00:00Z --duration 2h --description \"Implement reconciliation\"\n  workledger worklogs add --issue PROJ-123 --fit --today --duration 2h --description \"Implement reconciliation\"\n  workledger worklogs add --issue PROJ-123 --fill --today --duration 2h --description \"Implement reconciliation\"\n  workledger worklogs add --issue PROJ-123 --fill --today --overtime --duration 2h --description \"Implement reconciliation\""
	worklogsUpdateExample  = "  workledger worklogs update <id> --started 2026-05-14T09:00 --duration 1h30m\n  workledger worklogs update <id> --started-utc 2026-05-14T09:00:00Z"
	worklogsContextExample = "  workledger worklogs context --today --day-start 09:00 --day-end 17:30\n  workledger worklogs context --from 2026-05-14 --to 2026-05-14 --lunch 12:00-13:00"
	worklogsApplyExample   = "  workledger worklogs apply --file payload.json\n  workledger worklogs apply --stdin\n\nPayload timestamps:\n  started_at uses the same local timestamp grammar as --started\n  started_at_utc uses RFC3339 UTC, e.g. 2026-05-14T09:00:00Z"
	totalsExample          = "  workledger totals --today\n  workledger totals --from 2026-05-14 --to 2026-05-16 --adapter clockify"
	planReconcileExample   = "  workledger plan reconcile --today\n  workledger plan reconcile --pull --current-week"
	planListExample        = "  workledger plan list --today\n  workledger plan list --from 2026-05-14 --to 2026-05-16"
	weekOffsetHelp         = "Shift weekday filters by N weeks; only valid with --mon..--sun"
)

const groupedDateFlagUsageTemplate = `{{with (or .Long .Short)}}{{. | trimTrailingWhitespaces}}{{end}}

Usage:
  {{if .Runnable}}{{.UseLine}}{{end}}{{if .HasAvailableSubCommands}}{{.CommandPath}} [command]{{end}}

{{if .Example}}Examples:
{{.Example}}

{{end}}{{if otherFlagUsages .}}Flags:
{{otherFlagUsages .}}
{{end}}{{if dateFilterFlagUsages .}}Date filters:
{{dateFilterFlagUsages .}}
{{end}}{{if weekdayFilterFlagUsages .}}Weekday filters:
{{weekdayFilterFlagUsages .}}
{{end}}{{if dateModifierFlagUsages .}}Date filter modifiers:
{{dateModifierFlagUsages .}}
{{end}}{{if .HasInheritedFlags}}Global Flags:
{{.InheritedFlags.FlagUsagesWrapped 80}}{{end}}`

type exitError struct {
	code int
}

func (e exitError) Error() string {
	return fmt.Sprintf("exit %d", e.code)
}

type app struct {
	context              context.Context
	helpErr              error
	args                 []string
	stdin                io.Reader
	stdout               io.Writer
	stderr               io.Writer
	terminalOutput       bool
	command              *cobra.Command
	noInput              bool
	forceInteractive     bool
	quiet                bool
	started              bool
	diagnosticWritten    bool
	verbose              bool
	cancel               context.CancelFunc
	activityRun          *cliActivityRun
	activeActivityID     string
	activityErrorCode    string
	activityErrorMessage string
}

type dateWindowFlagValues struct {
	Today        *bool
	Yesterday    *bool
	Tomorrow     *bool
	Monday       *bool
	Tuesday      *bool
	Wednesday    *bool
	Thursday     *bool
	Friday       *bool
	Saturday     *bool
	Sunday       *bool
	CurrentWeek  *bool
	LastWeek     *bool
	CurrentMonth *bool
	LastMonth    *bool
	From         *string
	To           *string
	WeekOffset   *int
}

type dateWindowHelpSet struct {
	Today           string
	Yesterday       string
	Tomorrow        string
	WeekdayTemplate string
	CurrentWeek     string
	LastWeek        string
	CurrentMonth    string
	LastMonth       string
}

var (
	dateFilterFlagNames    = []string{"today", "yesterday", "tomorrow", "current-week", "last-week", "current-month", "last-month", "from", "to"}
	weekdayFilterFlagNames = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}
	dateModifierFlagNames  = []string{"week-offset"}

	filterDateWindowHelp = dateWindowHelpSet{
		Today:           "Filter to today",
		Yesterday:       "Filter to yesterday",
		Tomorrow:        "Filter to tomorrow",
		WeekdayTemplate: "Filter to %s in the selected week",
		CurrentWeek:     "Filter to the current week",
		LastWeek:        "Filter to the previous week",
		CurrentMonth:    "Filter to the current month",
		LastMonth:       "Filter to the previous month",
	}
	useDateWindowHelp = dateWindowHelpSet{
		Today:           "Use today",
		Yesterday:       "Use yesterday",
		Tomorrow:        "Use tomorrow",
		WeekdayTemplate: "Use %s in the selected week",
		CurrentWeek:     "Use the current week",
		LastWeek:        "Use the previous week",
		CurrentMonth:    "Use the current month",
		LastMonth:       "Use the previous month",
	}
	addDateWindowHelp = dateWindowHelpSet{
		Today:           "Use the current local day",
		Yesterday:       "Use the previous local day",
		Tomorrow:        "Use the next local day",
		WeekdayTemplate: "Use %s in the selected week",
		CurrentWeek:     "Use the current local week",
		LastWeek:        "Use the previous local week",
		CurrentMonth:    "Use the current local month",
		LastMonth:       "Use the previous local month",
	}
)

func init() {
	cobra.AddTemplateFunc("otherFlagUsages", otherFlagUsages)
	cobra.AddTemplateFunc("dateFilterFlagUsages", func(cmd *cobra.Command) string {
		return namedFlagUsages(cmd, dateFilterFlagNames)
	})
	cobra.AddTemplateFunc("weekdayFilterFlagUsages", func(cmd *cobra.Command) string {
		return namedFlagUsages(cmd, weekdayFilterFlagNames)
	})
	cobra.AddTemplateFunc("dateModifierFlagUsages", func(cmd *cobra.Command) string {
		return namedFlagUsages(cmd, dateModifierFlagNames)
	})
}

func applyGroupedDateFlagUsage(cmd *cobra.Command) {
	cmd.LocalFlags().SortFlags = false
	cmd.SetUsageTemplate(groupedDateFlagUsageTemplate)
}

func addDateWindowFlags(cmd *cobra.Command, values dateWindowFlagValues, help dateWindowHelpSet) {
	cmd.Flags().BoolVar(values.Today, "today", false, help.Today)
	cmd.Flags().BoolVar(values.Yesterday, "yesterday", false, help.Yesterday)
	cmd.Flags().BoolVar(values.Tomorrow, "tomorrow", false, help.Tomorrow)
	cmd.Flags().BoolVar(values.Monday, "mon", false, fmt.Sprintf(help.WeekdayTemplate, "Monday"))
	cmd.Flags().BoolVar(values.Tuesday, "tue", false, fmt.Sprintf(help.WeekdayTemplate, "Tuesday"))
	cmd.Flags().BoolVar(values.Wednesday, "wed", false, fmt.Sprintf(help.WeekdayTemplate, "Wednesday"))
	cmd.Flags().BoolVar(values.Thursday, "thu", false, fmt.Sprintf(help.WeekdayTemplate, "Thursday"))
	cmd.Flags().BoolVar(values.Friday, "fri", false, fmt.Sprintf(help.WeekdayTemplate, "Friday"))
	cmd.Flags().BoolVar(values.Saturday, "sat", false, fmt.Sprintf(help.WeekdayTemplate, "Saturday"))
	cmd.Flags().BoolVar(values.Sunday, "sun", false, fmt.Sprintf(help.WeekdayTemplate, "Sunday"))
	cmd.Flags().BoolVar(values.CurrentWeek, "current-week", false, help.CurrentWeek)
	cmd.Flags().BoolVar(values.LastWeek, "last-week", false, help.LastWeek)
	cmd.Flags().BoolVar(values.CurrentMonth, "current-month", false, help.CurrentMonth)
	cmd.Flags().BoolVar(values.LastMonth, "last-month", false, help.LastMonth)
	cmd.Flags().StringVar(values.From, "from", "", fromDateHelp)
	cmd.Flags().StringVar(values.To, "to", "", toDateHelp)
	cmd.Flags().IntVar(values.WeekOffset, "week-offset", 0, weekOffsetHelp)
	applyGroupedDateFlagUsage(cmd)
}

func otherFlagUsages(cmd *cobra.Command) string {
	excluded := map[string]struct{}{}
	for _, name := range dateFilterFlagNames {
		excluded[name] = struct{}{}
	}
	for _, name := range weekdayFilterFlagNames {
		excluded[name] = struct{}{}
	}
	for _, name := range dateModifierFlagNames {
		excluded[name] = struct{}{}
	}

	flags := pflag.NewFlagSet(cmd.Name(), pflag.ContinueOnError)
	flags.SortFlags = false
	cmd.LocalFlags().VisitAll(func(flag *pflag.Flag) {
		if _, skip := excluded[flag.Name]; skip {
			return
		}
		flags.AddFlag(flag)
	})
	return trimmedUsages(flags)
}

func namedFlagUsages(cmd *cobra.Command, names []string) string {
	flags := pflag.NewFlagSet(cmd.Name(), pflag.ContinueOnError)
	flags.SortFlags = false
	for _, name := range names {
		flag := cmd.LocalFlags().Lookup(name)
		if flag == nil {
			continue
		}
		flags.AddFlag(flag)
	}
	return trimmedUsages(flags)
}

func trimmedUsages(flags *pflag.FlagSet) string {
	usage := strings.TrimRight(flags.FlagUsagesWrapped(80), "\n")
	if usage == "" {
		return ""
	}
	return usage + "\n"
}

func Run(ctx context.Context, args []string, stdout, stderr io.Writer) (code int) {
	a := &app{context: ctx, args: args, stdin: os.Stdin, stdout: stdout, stderr: stderr, terminalOutput: isTTYWriter(stdout)}
	defer func() {
		if recovered := recover(); recovered != nil {
			code = a.reportCrash()
			a.finishCLIActivity(a.activityRun, code)
		}
	}()
	cmd := a.newRootCommand()
	cmd.SetArgs(args)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	executed, err := cmd.ExecuteContextC(ctx)
	if err == nil {
		err = a.helpErr
	}
	if err == nil {
		err = ctx.Err()
	}
	if a.cancel != nil {
		defer a.cancel()
	}
	if a.command == nil {
		a.command = executed
	}
	if err != nil {
		var exitErr exitError
		if errors.As(err, &exitErr) {
			code = exitErr.code
		} else {
			diagnostic, handled := a.contextDiagnostic(err)
			if !handled {
				diagnostic = commandDiagnostic{Code: "unexpected_error", ExitCode: 1, Message: err.Error()}
				if !a.started {
					diagnostic.Code, diagnostic.ExitCode = "validation_error", 2
				}
			}
			code = a.reportDiagnostic(a.defaultOutputMode(diagnosticOutputFlag(args)), diagnostic).(exitError).code
		}
		if a.activityErrorCode == "" {
			a.activityErrorCode = "unexpected_error"
			a.activityErrorMessage = "operation failed"
		}
	}
	if code != 0 && !a.diagnosticWritten {
		reason, message := "operation_failed", "operation failed"
		switch code {
		case 6:
			reason, message = "partial_success", "operation completed with failures"
		case 130:
			reason, message = "interrupted", "operation was interrupted"
		}
		mode := a.defaultOutputMode(diagnosticOutputFlag(args))
		code = a.fail(mode, code, reason, message, nil).(exitError).code
	}
	a.finishCLIActivity(a.activityRun, code)
	return code
}

func (a *app) newRootCommand() *cobra.Command {
	var showVersion bool

	root := &cobra.Command{
		Example:           commandExamples("workledger status", "workledger worklogs list --json", "workledger help worklogs add --json"),
		Use:               "workledger",
		Short:             "Agent-friendly CLI for local worklogs",
		Long:              "Workledger is an agent-friendly CLI for local worklogs, daily planning,\nand reviewed sync with Jira and Clockify.\n\nUse structured JSON output, previews, and batch payloads in agent and\nscripted workflows. Open the optional TUI with 'workledger tui' for\ninteractive review.",
		SilenceErrors:     true,
		SilenceUsage:      true,
		PersistentPreRunE: a.prepareCommand,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if showVersion {
				return a.runVersion(cmd)
			}
			return cmd.Help()
		},
	}

	flags := root.PersistentFlags()
	flags.StringP("output", "o", "", "Output format: table, json, or plain")
	mustRegisterFlagCompletion(root, "output", fixedCompletion(outputCompletionCandidates...))
	flags.Bool("json", false, "Write structured JSON")
	flags.Bool("plain", false, "Write headerless records")
	flags.BoolP("quiet", "q", false, "Suppress progress")
	flags.BoolP("verbose", "v", false, "Show verbose diagnostics")
	flags.Bool("no-input", false, "Disable prompts")
	flags.Bool("interactive", false, "Allow prompts in a terminal")
	flags.Bool("no-color", false, "Disable terminal color")
	flags.Bool("offline", false, "Disallow tracker connections")
	flags.Bool("no-telemetry", false, "Disable telemetry (Workledger sends none)")
	flags.Duration("timeout", 0, "Maximum command duration")
	root.Flags().BoolVar(&showVersion, "version", false, "Print version")
	root.CompletionOptions.DisableDefaultCmd = true

	root.AddCommand(a.newVersionCommand())
	root.AddCommand(a.newInitCommand())
	root.AddCommand(a.newConfigCommand())
	root.AddCommand(a.newSetupCommand())
	for _, adapter := range []struct {
		name string
		add  *cobra.Command
	}{
		{"jira-cloud", a.newSetupJiraCloudCommand("add <instance>")},
		{"jira-data-center", a.newSetupJiraDataCommand("add <instance>")},
	} {
		group := &cobra.Command{
			Use: adapter.name, Short: "Configure " + adapter.name,
			Annotations: commandAnnotations("configuration.md", 0), Example: adapter.add.Example,
		}
		group.AddCommand(adapter.add)
		root.AddCommand(group)
	}
	root.AddCommand(a.newWorklogsCommand())
	root.AddCommand(a.newPresetsCommand())
	root.AddCommand(a.newTrashCommand())
	root.AddCommand(a.newTotalsCommand())
	root.AddCommand(a.newStatusCommand())
	doctor := a.statusCommand("doctor", true)
	doctor.Hidden = true
	root.AddCommand(doctor)
	root.AddCommand(a.newRoutingCommand())
	root.AddCommand(a.newRouteCommand())
	root.AddCommand(a.newClockifyCommand())
	root.AddCommand(a.newIssuesCommand())
	root.AddCommand(a.newPlanCommand())
	root.AddCommand(a.newCompletionCommand())
	root.AddCommand(a.newActivityCommand())
	root.AddCommand(a.newTUICommand())
	a.addCommandContracts(root)

	return root
}

func (a *app) newVersionCommand() *cobra.Command {
	return &cobra.Command{
		Example: commandExamples("workledger version", "workledger version --json"),
		Use:     "version",
		Short:   "Print version",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.runVersion(cmd)
		},
	}
}

func (a *app) runVersion(cmd *cobra.Command) error {
	mode := a.outputMode(cmd)
	if mode == "json" {
		return a.writeJSON(map[string]string{"version": Version})
	}
	_, _ = fmt.Fprintln(a.stdout, Version)
	return nil
}

func (a *app) newInitCommand() *cobra.Command {
	return &cobra.Command{
		Annotations: commandAnnotations("configuration.md#configuration-and-storage", recordActivity),
		Example:     commandExamples("workledger init", "workledger init --json"),
		Use:         "init",
		Short:       "Bootstrap local config and SQLite storage",
		RunE: func(cmd *cobra.Command, _ []string) error {
			mode := a.outputMode(cmd)
			configPath, err := config.ConfigPath()
			if err != nil {
				return a.fail(mode, 1, "unexpected_error", "resolve config path", nil)
			}

			if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
				return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
			}
			if os.Getenv("WORKLEDGER_CONFIG") == "" {
				if err := config.TightenDir(filepath.Dir(configPath)); err != nil {
					return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
				}
			}

			configStatus := "reused"
			created, err := config.WriteInitial(configPath)
			if err != nil {
				return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
			}
			if created {
				configStatus = "created"
			}
			if err := config.TightenFile(configPath); err != nil {
				return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
			}

			effective, validationIssues, err := config.ValidateExisting()
			if err != nil {
				return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
			}
			if len(validationIssues) > 0 {
				return a.fail(mode, 2, "validation_error", "config validation failed", validationIssues)
			}

			if err := os.MkdirAll(filepath.Dir(effective.SQLitePath), 0o700); err != nil {
				return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
			}

			store, sqliteStatus, err := sqlitestore.Bootstrap(effective.SQLitePath)
			if err != nil {
				var bootstrapErr *sqlitestore.BootstrapError
				if errors.As(err, &bootstrapErr) {
					return a.failUnrecoverableSQLite(mode, bootstrapErr.Path)
				}
				return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
			}
			defer store.Close()

			if err := config.TightenFile(effective.SQLitePath); err != nil {
				return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
			}

			payload := map[string]any{
				"config":      configStatus,
				"sqlite":      string(sqliteStatus),
				"config_path": effective.ConfigPath,
				"sqlite_path": effective.SQLitePath,
			}
			if mode == "json" {
				return a.writeJSON(payload)
			}

			return renderTable(a.stdout, []string{"RESOURCE", "STATUS", "PATH"}, [][]string{
				{"config", initConfigStatusLabel(configStatus), effective.ConfigPath},
				{"sqlite", string(sqliteStatus), effective.SQLitePath},
			})
		},
	}
}

func initConfigStatusLabel(status string) string {
	switch status {
	case "created":
		return "created new config"
	case "reused":
		return "reused existing valid config"
	default:
		return status
	}
}

func (a *app) newConfigCommand() *cobra.Command {
	var origin bool
	cmd := &cobra.Command{
		Annotations: commandAnnotations("configuration.md#configuration-and-storage", 0),
		Example:     commandExamples("workledger config", "workledger config --origin --json"),
		Use:         "config",
		Short:       "Show effective config",
		RunE: func(cmd *cobra.Command, _ []string) error {
			mode := a.outputMode(cmd)
			effective, issues, err := config.ValidateExisting()
			if err != nil {
				return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
			}
			if len(issues) > 0 {
				return a.fail(mode, 2, "validation_error", "config validation failed", issues)
			}
			summary := config.Summary(effective)
			if origin {
				return a.renderConfigOrigins(cmd, mode, effective)
			}
			if mode == "json" {
				return a.writeJSON(map[string]any{
					"config_path":                 summary.ConfigPath,
					"default_output":              summary.DefaultOutput,
					"sqlite_path":                 summary.SQLitePath,
					"local_timezone":              emptyToNil(summary.LocalTimezone),
					"minimum_duration_seconds":    summary.MinimumDurationSeconds,
					"daily_minimum_quota_seconds": summary.DailyMinimumQuotaSeconds,
					"day_start":                   summary.DayStart,
					"day_end":                     summary.DayEnd,
					"daily_lunch":                 summary.DailyLunch,
					"jira_instance_count":         summary.JiraInstanceCount,
					"unique_env_var_count":        summary.UniqueEnvVarCount,
					"missing_env_var_count":       summary.MissingEnvVarCount,
					"unique_routed_prefix_count":  summary.UniqueRoutedPrefixCount,
					"reporting_target_count":      summary.ReportingTargetCount,
					"clockify_mapping_count":      summary.ClockifyMappingCount,
				})
			}
			rows := [][]string{
				{"config_path", summary.ConfigPath},
				{"default_output", summary.DefaultOutput},
				{"sqlite_path", summary.SQLitePath},
				{"local_timezone", displayOrDash(summary.LocalTimezone)},
				{"minimum_duration_seconds", fmt.Sprint(summary.MinimumDurationSeconds)},
				{"daily_minimum_quota_seconds", fmt.Sprint(summary.DailyMinimumQuotaSeconds)},
				{"day_start", summary.DayStart},
				{"day_end", summary.DayEnd},
				{"daily_lunch", summary.DailyLunch},
				{"jira_instance_count", fmt.Sprint(summary.JiraInstanceCount)},
				{"unique_env_var_count", fmt.Sprint(summary.UniqueEnvVarCount)},
				{"missing_env_var_count", fmt.Sprint(summary.MissingEnvVarCount)},
				{"unique_routed_prefix_count", fmt.Sprint(summary.UniqueRoutedPrefixCount)},
				{"reporting_target_count", fmt.Sprint(summary.ReportingTargetCount)},
				{"clockify_mapping_count", fmt.Sprint(summary.ClockifyMappingCount)},
			}
			return renderTable(a.stdout, []string{"FIELD", "VALUE"}, rows)
		},
	}
	cmd.Flags().BoolVar(&origin, "origin", false, "Show the origin of effective settings")
	for _, name := range []string{"validate", "summary"} {
		cmd.AddCommand(&cobra.Command{Use: name, Hidden: true, Args: cobra.NoArgs, RunE: cmd.RunE})
	}
	cmd.AddCommand(a.newConfigEnvCommand())
	return cmd
}

func (a *app) newConfigEnvCommand() *cobra.Command {
	return &cobra.Command{
		Use: "env", Hidden: true, Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			mode := a.outputMode(cmd)
			cfg, issues, err := config.ValidateExisting()
			if err != nil {
				return err
			}
			if len(issues) != 0 {
				return a.fail(mode, 2, "validation_error", "config validation failed", issues)
			}
			references := config.EnvReferences(cfg)
			items := make([]map[string]any, 0, len(references))
			rows := make([][]string, 0, len(references))
			for _, ref := range references {
				items = append(items, map[string]any{"name": ref.Name, "set": ref.IsSet})
				rows = append(rows, []string{ref.Name, strconv.FormatBool(ref.IsSet)})
			}
			if mode == "json" {
				return a.writeJSON(map[string]any{"items": items})
			}
			return renderTable(a.stdout, []string{"NAME", "SET"}, rows)
		},
	}
}

func (a *app) newWorklogsCommand() *cobra.Command {
	worklogsCmd := &cobra.Command{
		Use:   "worklogs",
		Short: "Manage local worklogs",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}

	worklogsCmd.AddCommand(a.newWorklogsListCommand())
	worklogsCmd.AddCommand(a.newWorklogsSearchCommand())
	worklogsCmd.AddCommand(a.newWorklogsContextCommand())
	worklogsCmd.AddCommand(a.newWorklogsShiftCommand())
	worklogsCmd.AddCommand(a.newWorklogsApplyCommand())
	worklogsCmd.AddCommand(a.newWorklogsAddCommand("add"), a.newWorklogsAddCommand("fit"), a.newWorklogsAddCommand("fill"), a.newWorklogsShowCommand())
	worklogsCmd.AddCommand(a.newWorklogsUpdateCommand())
	worklogsCmd.AddCommand(a.newWorklogsAssignCommand())
	worklogsCmd.AddCommand(a.newWorklogsDeleteCommand())

	return worklogsCmd
}

func (a *app) newWorklogsShowCommand() *cobra.Command {
	return &cobra.Command{
		Example:           commandExamples("workledger worklogs show WORKLOG_ID", "workledger worklogs show WORKLOG_ID --json"),
		ValidArgsFunction: a.completeWorklogIDs,
		Use:               "show <id>", Short: "Show one local worklog", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			mode := a.outputMode(cmd)
			config, service, close, err := a.loadService(mode, false, "")
			if err != nil {
				return err
			}
			defer close()
			item, err := service.Show(cmd.Context(), args[0])
			if err != nil {
				return a.handleWorklogError(mode, config, err)
			}
			if mode == "json" {
				return a.writeJSON(includeWorklogMetadata(worklogRecordJSON(item, config.Location), item.Metadata))
			}
			fields := []string{"id", "issue_key", "started_at", "duration_seconds", "description"}
			return renderTable(a.stdout, []string{"ID", "ISSUE", "WINDOW", "DURATION", "DESCRIPTION"}, activeRows([]worklogs.LocalWorklog{item}, config.Location, fields, 0))
		},
	}
}

func (a *app) newWorklogsListCommand() *cobra.Command {
	var unassigned bool
	var issue string
	var issuePrefix string
	var epic string
	var today bool
	var yesterday bool
	var tomorrow bool
	var monday bool
	var tuesday bool
	var wednesday bool
	var thursday bool
	var friday bool
	var saturday bool
	var sunday bool
	var currentWeek bool
	var lastWeek bool
	var currentMonth bool
	var lastMonth bool
	var from string
	var to string
	var weekOffset int
	var fields string
	var metadataPath, metadataValue string

	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List local worklogs",
		Example: "  workledger worklogs list --today\n  workledger worklogs list --unassigned\n  workledger worklogs list --epic \"SBA-october-work\"\n  workledger worklogs list --epic \"SBA-october-work\" --current-month\n  workledger worklogs list --from 2026-05-14 --to 2026-05-16\n  workledger worklogs list --mon --week-offset -1\n  workledger worklogs list --metadata-path /codex/thread_ids --metadata-value '\"THREAD_ID\"' --output json",
		RunE: func(cmd *cobra.Command, _ []string) error {
			mode := a.outputMode(cmd)
			var metadataFilter *worklogs.MetadataFilter
			pathSet := cmd.Flags().Changed("metadata-path")
			valueSet := cmd.Flags().Changed("metadata-value")
			if pathSet != valueSet {
				return a.worklogMetadataInputError(mode, errors.New("provide --metadata-path and --metadata-value together"))
			}
			if pathSet {
				var err error
				metadataFilter, err = worklogs.NewMetadataFilter(metadataPath, metadataValue)
				if err != nil {
					return a.worklogMetadataInputError(mode, err)
				}
			}
			effective, service, cleanup, err := a.loadService(mode, false, "")
			if err != nil {
				return err
			}
			defer cleanup()

			fieldList := splitFields(fields)
			weekOffsetSet := cmd.Flags().Changed("week-offset")
			raw := worklogs.ListFilters{
				Unassigned:    unassigned,
				Issue:         issue,
				IssuePrefix:   issuePrefix,
				Today:         today,
				Yesterday:     yesterday,
				Tomorrow:      tomorrow,
				Monday:        monday,
				Tuesday:       tuesday,
				Wednesday:     wednesday,
				Thursday:      thursday,
				Friday:        friday,
				Saturday:      saturday,
				Sunday:        sunday,
				CurrentWeek:   currentWeek,
				LastWeek:      lastWeek,
				CurrentMonth:  currentMonth,
				LastMonth:     lastMonth,
				From:          from,
				To:            to,
				WeekOffset:    weekOffset,
				WeekOffsetSet: weekOffsetSet,
				Fields:        fieldList,
				Metadata:      metadataFilter,
			}
			if cmd.Flags().Changed("epic") {
				raw.Epic = &epic
			}
			if !hasSelector(raw) && !raw.WeekOffsetSet && raw.Epic == nil && !raw.Unassigned && raw.Metadata == nil {
				raw.Today = true
			}
			if mode == "plain" {
				_, err := service.WalkList(cmd.Context(), effective, raw, func(filters worklogs.EffectiveFilters, item worklogs.LocalWorklog) error {
					return writePlainRow(a.stdout, plainWorklogRow(item, effective.Location, filters.Fields))
				})
				if err != nil {
					return a.handleWorklogError(mode, effective, err)
				}
				return nil
			}
			active, effectiveFilters, err := service.List(cmd.Context(), effective, raw)
			if err != nil {
				return a.handleWorklogError(mode, effective, err)
			}

			if mode == "json" {
				return a.renderListJSON(effective, raw, effectiveFilters, active)
			}

			if a.terminalOutput && mode == "table" && len(active) == 0 {
				_, err := fmt.Fprintln(a.stdout, "No worklogs match.")
				return err
			}
			columns := []string{"id", "issue_key", "started_at", "duration_seconds", "description"}
			if len(effectiveFilters.Fields) > 0 {
				columns = effectiveFilters.Fields
			}
			if err := renderTable(a.stdout, tableHeaders(columns), activeRows(active, effective.Location, columns, listDescriptionMaxWidth)); err != nil {
				return err
			}
			return renderListTotalsFooter(a.stdout, len(active), sumActiveDurationSeconds(active), "worklogs")
		},
	}

	cmd.Flags().BoolVar(&unassigned, "unassigned", false, "List worklogs without an issue key; includes all dates unless date selectors are supplied")
	cmd.Flags().StringVar(&issue, "issue", "", "Filter by issue key")
	cmd.Flags().StringVar(&issuePrefix, "issue-prefix", "", "Filter by issue prefix")
	cmd.Flags().StringVar(&epic, "epic", "", "Filter by exact local epic name; includes all dates unless date selectors are supplied")
	addDateWindowFlags(cmd, dateWindowFlagValues{
		Today:        &today,
		Yesterday:    &yesterday,
		Tomorrow:     &tomorrow,
		Monday:       &monday,
		Tuesday:      &tuesday,
		Wednesday:    &wednesday,
		Thursday:     &thursday,
		Friday:       &friday,
		Saturday:     &saturday,
		Sunday:       &sunday,
		CurrentWeek:  &currentWeek,
		LastWeek:     &lastWeek,
		CurrentMonth: &currentMonth,
		LastMonth:    &lastMonth,
		From:         &from,
		To:           &to,
		WeekOffset:   &weekOffset,
	}, filterDateWindowHelp)
	cmd.Flags().StringVar(&metadataPath, "metadata-path", "", "Select a metadata value with a JSON Pointer (empty selects the root)")
	cmd.Flags().StringVar(&metadataValue, "metadata-value", "", "Match a JSON scalar or an immediate array member at --metadata-path")
	a.setWorklogMetadataFlagErrors(cmd)
	cmd.Flags().StringVar(&fields, "fields", "", "Comma-separated field list")
	return cmd
}

func (a *app) newWorklogsSearchCommand() *cobra.Command {
	var issue string
	var issuePrefix string
	var today bool
	var yesterday bool
	var tomorrow bool
	var monday bool
	var tuesday bool
	var wednesday bool
	var thursday bool
	var friday bool
	var saturday bool
	var sunday bool
	var currentWeek bool
	var lastWeek bool
	var currentMonth bool
	var lastMonth bool
	var from string
	var to string
	var weekOffset int
	var fields string

	cmd := &cobra.Command{
		Use:     "search <query>",
		Short:   "Search local worklogs by description",
		Args:    cobra.ExactArgs(1),
		Example: "  workledger worklogs search review --today\n  workledger worklogs search docs --from 2026-05-14 --to 2026-05-16",
		RunE: func(cmd *cobra.Command, args []string) error {
			mode := a.outputMode(cmd)
			effective, service, cleanup, err := a.loadService(mode, false, "")
			if err != nil {
				return err
			}
			defer cleanup()

			fieldList := splitFields(fields)
			weekOffsetSet := cmd.Flags().Changed("week-offset")
			rawFilters := worklogs.ListFilters{
				Issue:         issue,
				IssuePrefix:   issuePrefix,
				Today:         today,
				Yesterday:     yesterday,
				Tomorrow:      tomorrow,
				Monday:        monday,
				Tuesday:       tuesday,
				Wednesday:     wednesday,
				Thursday:      thursday,
				Friday:        friday,
				Saturday:      saturday,
				Sunday:        sunday,
				CurrentWeek:   currentWeek,
				LastWeek:      lastWeek,
				CurrentMonth:  currentMonth,
				LastMonth:     lastMonth,
				From:          from,
				To:            to,
				WeekOffset:    weekOffset,
				WeekOffsetSet: weekOffsetSet,
				Fields:        fieldList,
			}
			active, effectiveFilters, normalizedQuery, err := service.Search(cmd.Context(), effective, worklogs.SearchInput{
				Query:       args[0],
				ListFilters: rawFilters,
			})
			if err != nil {
				return a.handleWorklogError(mode, effective, err)
			}

			if mode == "json" {
				return a.renderSearchJSON(effective, args[0], rawFilters, effectiveFilters, normalizedQuery, active)
			}

			if a.terminalOutput && mode == "table" && len(active) == 0 {
				_, err := fmt.Fprintln(a.stdout, "No worklogs match.")
				return err
			}
			columns := []string{"id", "issue_key", "started_at", "duration_seconds", "description"}
			if len(effectiveFilters.Fields) > 0 {
				columns = effectiveFilters.Fields
			}
			if err := renderTable(a.stdout, tableHeaders(columns), activeRows(active, effective.Location, columns, listDescriptionMaxWidth)); err != nil {
				return err
			}
			return renderListTotalsFooter(a.stdout, len(active), sumActiveDurationSeconds(active), "worklogs")
		},
	}

	cmd.Flags().StringVar(&issue, "issue", "", "Filter by issue key")
	cmd.Flags().StringVar(&issuePrefix, "issue-prefix", "", "Filter by issue prefix")
	addDateWindowFlags(cmd, dateWindowFlagValues{
		Today:        &today,
		Yesterday:    &yesterday,
		Tomorrow:     &tomorrow,
		Monday:       &monday,
		Tuesday:      &tuesday,
		Wednesday:    &wednesday,
		Thursday:     &thursday,
		Friday:       &friday,
		Saturday:     &saturday,
		Sunday:       &sunday,
		CurrentWeek:  &currentWeek,
		LastWeek:     &lastWeek,
		CurrentMonth: &currentMonth,
		LastMonth:    &lastMonth,
		From:         &from,
		To:           &to,
		WeekOffset:   &weekOffset,
	}, filterDateWindowHelp)
	cmd.Flags().StringVar(&fields, "fields", "", "Comma-separated field list")
	return cmd
}

func (a *app) newWorklogsContextCommand() *cobra.Command {
	var issues []string
	var today bool
	var yesterday bool
	var tomorrow bool
	var monday bool
	var tuesday bool
	var wednesday bool
	var thursday bool
	var friday bool
	var saturday bool
	var sunday bool
	var currentWeek bool
	var lastWeek bool
	var currentMonth bool
	var lastMonth bool
	var from string
	var to string
	var weekOffset int
	var dayStart string
	var dayEnd string
	var lunch string
	var noLunch bool

	cmd := &cobra.Command{
		Use:     "context",
		Short:   "Inspect planning context for local worklogs",
		Example: worklogsContextExample,
		RunE: func(cmd *cobra.Command, _ []string) error {
			mode := a.outputMode(cmd)
			effective, service, cleanup, err := a.loadService(mode, false, "")
			if err != nil {
				return err
			}
			defer cleanup()

			weekOffsetSet := cmd.Flags().Changed("week-offset")
			result, err := service.Context(cmd.Context(), effective, worklogs.ContextInput{
				Issues:        issues,
				Today:         today,
				Yesterday:     yesterday,
				Tomorrow:      tomorrow,
				Monday:        monday,
				Tuesday:       tuesday,
				Wednesday:     wednesday,
				Thursday:      thursday,
				Friday:        friday,
				Saturday:      saturday,
				Sunday:        sunday,
				CurrentWeek:   currentWeek,
				LastWeek:      lastWeek,
				CurrentMonth:  currentMonth,
				LastMonth:     lastMonth,
				From:          from,
				To:            to,
				WeekOffset:    weekOffset,
				WeekOffsetSet: weekOffsetSet,
				DayStart:      dayStart,
				DayEnd:        dayEnd,
				Lunch:         lunch,
				NoLunch:       noLunch,
			})
			if err != nil {
				return a.handleWorklogError(mode, effective, err)
			}

			if mode == "json" {
				return a.renderContextJSON(worklogs.ContextInput{
					Issues:        issues,
					Today:         today,
					Yesterday:     yesterday,
					Tomorrow:      tomorrow,
					Monday:        monday,
					Tuesday:       tuesday,
					Wednesday:     wednesday,
					Thursday:      thursday,
					Friday:        friday,
					Saturday:      saturday,
					Sunday:        sunday,
					CurrentWeek:   currentWeek,
					LastWeek:      lastWeek,
					CurrentMonth:  currentMonth,
					LastMonth:     lastMonth,
					From:          from,
					To:            to,
					WeekOffset:    weekOffset,
					WeekOffsetSet: weekOffsetSet,
					DayStart:      dayStart,
					DayEnd:        dayEnd,
					Lunch:         lunch,
					NoLunch:       noLunch,
				}, result, effective.Location)
			}

			return renderTable(a.stdout, []string{"DATE", "WORKLOGS", "BOOKED", "UNTIL_QUOTA", "COLLISIONS"}, contextRows(result))
		},
	}

	cmd.Flags().StringArrayVar(&issues, "issue", nil, "Planning issue key")
	addDateWindowFlags(cmd, dateWindowFlagValues{
		Today:        &today,
		Yesterday:    &yesterday,
		Tomorrow:     &tomorrow,
		Monday:       &monday,
		Tuesday:      &tuesday,
		Wednesday:    &wednesday,
		Thursday:     &thursday,
		Friday:       &friday,
		Saturday:     &saturday,
		Sunday:       &sunday,
		CurrentWeek:  &currentWeek,
		LastWeek:     &lastWeek,
		CurrentMonth: &currentMonth,
		LastMonth:    &lastMonth,
		From:         &from,
		To:           &to,
		WeekOffset:   &weekOffset,
	}, filterDateWindowHelp)
	cmd.Flags().StringVar(&dayStart, "day-start", "", "Workday start "+clockHelp)
	cmd.Flags().StringVar(&dayEnd, "day-end", "", "Workday end "+clockHelp)
	cmd.Flags().StringVar(&lunch, "lunch", "", lunchWindowHelp)
	cmd.Flags().BoolVar(&noLunch, "no-lunch", false, "Disable lunch exclusion")
	return cmd
}

func (a *app) newWorklogsShiftCommand() *cobra.Command {
	var issue string
	var issuePrefix string
	var today bool
	var yesterday bool
	var tomorrow bool
	var monday bool
	var tuesday bool
	var wednesday bool
	var thursday bool
	var friday bool
	var saturday bool
	var sunday bool
	var currentWeek bool
	var lastWeek bool
	var currentMonth bool
	var lastMonth bool
	var from string
	var to string
	var weekOffset int
	var by string
	var dry bool
	var ifMatch string

	cmd := &cobra.Command{
		Annotations: commandAnnotations("", recordActivity),
		Use:         "shift",
		Short:       "Shift local worklog timestamps",
		Example:     "  workledger worklogs shift --issue PROJ-123 --today --by 15m\n  workledger worklogs shift --from 2026-05-14 --to 2026-05-16 --by -30m --preview",
		RunE: func(cmd *cobra.Command, _ []string) error {
			mode := a.outputMode(cmd)
			effective, service, cleanup, err := a.loadService(mode, !dry, "worklogs shift")
			if err != nil {
				return err
			}
			defer cleanup()

			weekOffsetSet := cmd.Flags().Changed("week-offset")
			result, err := service.Shift(cmd.Context(), effective, worklogs.ListFilters{
				Issue:         issue,
				IssuePrefix:   issuePrefix,
				Today:         today,
				Yesterday:     yesterday,
				Tomorrow:      tomorrow,
				Monday:        monday,
				Tuesday:       tuesday,
				Wednesday:     wednesday,
				Thursday:      thursday,
				Friday:        friday,
				Saturday:      saturday,
				Sunday:        sunday,
				CurrentWeek:   currentWeek,
				LastWeek:      lastWeek,
				CurrentMonth:  currentMonth,
				LastMonth:     lastMonth,
				From:          from,
				To:            to,
				WeekOffset:    weekOffset,
				WeekOffsetSet: weekOffsetSet,
			}, by, dry, ifMatch)
			if err != nil {
				return a.handleWorklogError(mode, effective, err)
			}

			if mode == "json" {
				return a.renderShiftJSON(worklogs.ListFilters{
					Issue:         issue,
					IssuePrefix:   issuePrefix,
					Today:         today,
					Yesterday:     yesterday,
					Tomorrow:      tomorrow,
					Monday:        monday,
					Tuesday:       tuesday,
					Wednesday:     wednesday,
					Thursday:      thursday,
					Friday:        friday,
					Saturday:      saturday,
					Sunday:        sunday,
					CurrentWeek:   currentWeek,
					LastWeek:      lastWeek,
					CurrentMonth:  currentMonth,
					LastMonth:     lastMonth,
					From:          from,
					To:            to,
					WeekOffset:    weekOffset,
					WeekOffsetSet: weekOffsetSet,
				}, result, effective.Location)
			}

			if dry {
				fmt.Fprintln(a.stderr, "Review token:", result.ReviewToken)
				return renderTable(a.stdout, []string{"ID", "ISSUE", "WINDOW_BEFORE", "WINDOW_AFTER", "DURATION", "DESCRIPTION"}, shiftPreviewRows(result.PreviewItems, effective.Location))
			}

			return renderTable(a.stdout, []string{"ID", "ISSUE", "WINDOW", "DURATION", "DESCRIPTION"}, activeRows(result.Items, effective.Location, []string{"id", "issue_key", "started_at", "duration_seconds", "description"}, 0))
		},
	}

	cmd.Flags().StringVar(&issue, "issue", "", "Filter by issue key")
	cmd.Flags().StringVar(&issuePrefix, "issue-prefix", "", "Filter by issue prefix")
	addDateWindowFlags(cmd, dateWindowFlagValues{
		Today:        &today,
		Yesterday:    &yesterday,
		Tomorrow:     &tomorrow,
		Monday:       &monday,
		Tuesday:      &tuesday,
		Wednesday:    &wednesday,
		Thursday:     &thursday,
		Friday:       &friday,
		Saturday:     &saturday,
		Sunday:       &sunday,
		CurrentWeek:  &currentWeek,
		LastWeek:     &lastWeek,
		CurrentMonth: &currentMonth,
		LastMonth:    &lastMonth,
		From:         &from,
		To:           &to,
		WeekOffset:   &weekOffset,
	}, filterDateWindowHelp)
	cmd.Flags().StringVar(&by, "by", "", "Signed Go duration, e.g. 15m, 1h30m, -45m")
	cmd.Flags().StringVar(&ifMatch, "if-match", "", "Require the revision token from a shift preview")
	cmd.Flags().BoolVar(&dry, "dry", false, "Preview shifted worklogs")
	return cmd
}

func (a *app) newWorklogsApplyCommand() *cobra.Command {
	var filePath string
	var stdin bool
	var dry bool
	var force bool

	cmd := &cobra.Command{
		Annotations: commandAnnotations("", recordActivity),
		Use:         "apply",
		Short:       "Apply raw batch worklog additions",
		Example:     worklogsApplyExample + "\n\nEach add may include a metadata field with any JSON value.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			mode := a.outputMode(cmd)
			if (filePath == "" && !stdin) || (filePath != "" && stdin) {
				return a.fail(mode, 2, "validation_error", "apply requires exactly one of file or stdin", nil)
			}

			var data []byte
			var err error
			if stdin || filePath == "-" {
				data, err = readPayload(cmd.Context(), cmd.InOrStdin())
			} else {
				data, err = os.ReadFile(filePath)
			}
			if err != nil {
				return a.payloadError(mode, err)
			}

			payload, err := worklogs.ParseRawApplyPayload(data)
			if err != nil {
				return a.payloadError(mode, err)
			}

			effective, store, cleanup, err := a.loadStore(mode, !dry, "worklogs apply", func(cfg config.EffectiveConfig, empty *sqlitestore.Store) error {
				_, err := worklogs.NewService(empty).Apply(cmd.Context(), cfg, payload, force, true)
				if err != nil {
					return a.handleWorklogError(mode, cfg, err)
				}
				return nil
			})
			if err != nil {
				return err
			}
			defer cleanup()

			result, err := worklogs.NewService(store).Apply(cmd.Context(), effective, payload, force, dry)
			if err != nil {
				return a.handleWorklogError(mode, effective, err)
			}

			if mode == "json" {
				return a.renderApplyJSON(result, effective.Location)
			}

			return renderTable(a.stdout, []string{"ID", "ISSUE", "WINDOW", "DURATION", "DESCRIPTION"}, activeRows(result.Records, effective.Location, []string{"id", "issue_key", "started_at", "duration_seconds", "description"}, 0))
		},
	}

	cmd.Flags().StringVarP(&filePath, "file", "f", "", "Path to raw apply payload JSON")
	cmd.Flags().BoolVar(&stdin, "stdin", false, "Read raw apply payload JSON from stdin")
	cmd.Flags().BoolVar(&dry, "dry", false, "Validate without writing")
	cmd.Flags().BoolVar(&force, "force", false, "Bypass duplicate and overlap validation")
	return cmd
}

func (a *app) newWorklogsAddCommand(name string) *cobra.Command {
	var issue string
	var started string
	var startedUTC string
	fit, fill := name == "fit", name == "fill"
	var overtime bool
	var today bool
	var yesterday bool
	var tomorrow bool
	var monday bool
	var tuesday bool
	var wednesday bool
	var thursday bool
	var friday bool
	var saturday bool
	var sunday bool
	var currentWeek bool
	var lastWeek bool
	var currentMonth bool
	var lastMonth bool
	var from string
	var to string
	var weekOffset int
	var dayStart string
	var dayEnd string
	var lunch string
	var noLunch bool
	var duration string
	var description string
	var dry bool
	var ifMatch string
	var force bool
	var metadataFlags worklogMetadataFlags

	cmd := &cobra.Command{
		Annotations: commandAnnotations("", recordActivity),
		Use:         name,
		Short:       "Add a local worklog",
		Example:     worklogsAddExample + "\n  workledger worklogs add --fit --today --duration 20m --description 'Review changes' --metadata-file - --preview < metadata.json",
		RunE: func(cmd *cobra.Command, _ []string) error {
			mode := a.outputMode(cmd)
			metadata, err := metadataFlags.read(cmd)
			if err != nil {
				return a.worklogMetadataInputError(mode, err)
			}
			prompts := a.newPrompt(cmd.Context(), mode)
			defer prompts.close()
			prompted := duration == "" || description == ""
			duration, err = prompts.require(duration, "duration")
			if err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}
			description, err = prompts.require(description, "description")
			if err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}
			if started == "" && startedUTC == "" && !fit && !fill {
				fit = true
			}
			if prompted {
				if command := reusableWorklogCommand(cmd, a.args, duration, description); command != "" {
					fmt.Fprintln(a.stderr, "Run:", command)
				} else {
					fmt.Fprintln(a.stderr, "Next time pass --duration and --description with your metadata input.")
				}
			}
			effective, service, cleanup, err := a.loadService(mode, !dry, "worklogs add")
			if err != nil {
				return err
			}
			defer cleanup()

			weekOffsetSet := cmd.Flags().Changed("week-offset")
			input := worklogs.AddInput{
				IssueKey:      issue,
				Started:       started,
				StartedUTC:    startedUTC,
				Fit:           fit,
				Fill:          fill,
				Overtime:      overtime,
				Today:         today,
				Yesterday:     yesterday,
				Tomorrow:      tomorrow,
				Monday:        monday,
				Tuesday:       tuesday,
				Wednesday:     wednesday,
				Thursday:      thursday,
				Friday:        friday,
				Saturday:      saturday,
				Sunday:        sunday,
				CurrentWeek:   currentWeek,
				LastWeek:      lastWeek,
				CurrentMonth:  currentMonth,
				LastMonth:     lastMonth,
				From:          from,
				To:            to,
				WeekOffset:    weekOffset,
				WeekOffsetSet: weekOffsetSet,
				DayStart:      dayStart,
				DayEnd:        dayEnd,
				Lunch:         lunch,
				NoLunch:       noLunch,
				Duration:      duration,
				Description:   description,
				Force:         force,
				IfMatch:       ifMatch,
			}

			if metadata != nil {
				input.Metadata = *metadata
			}
			var result worklogs.AddResult
			if dry {
				result, err = service.PreviewAdd(cmd.Context(), effective, input)
			} else {
				result, err = service.Add(cmd.Context(), effective, input)
			}
			if err != nil {
				return a.handleWorklogError(mode, effective, err)
			}

			if fit || fill {
				if mode == "json" {
					records := worklogRecordsJSON(result.Records, effective.Location, dry)
					for i, record := range result.Records {
						includeWorklogMetadata(records[i], record.Metadata)
					}
					payload := map[string]any{
						"records": records,
					}
					if dry {
						payload["dry_run"] = true
						payload["review_token"] = result.ReviewToken
					}
					return a.writeJSON(payload)
				}
				if dry {
					fmt.Fprintln(a.stderr, "Review token:", result.ReviewToken)
					return renderTable(a.stdout, []string{"ISSUE", "WINDOW", "DURATION", "DESCRIPTION"}, activeRows(result.Records, effective.Location, []string{"issue_key", "started_at", "duration_seconds", "description"}, 0))
				}
				return renderTable(a.stdout, []string{"ID", "ISSUE", "WINDOW", "DURATION", "DESCRIPTION"}, activeRows(result.Records, effective.Location, []string{"id", "issue_key", "started_at", "duration_seconds", "description"}, 0))
			}

			record := result.Records[0]
			if mode == "json" {
				if dry {
					return a.writeJSON(map[string]any{
						"dry_run": true,
						"record":  includeWorklogMetadata(worklogPreviewJSON(record, effective.Location), record.Metadata),
					})
				}
				return a.writeJSON(includeWorklogMetadata(worklogRecordJSON(record, effective.Location), record.Metadata))
			}
			if dry {
				return renderTable(a.stdout, []string{"ISSUE", "WINDOW", "DURATION", "DESCRIPTION"}, activeRows([]worklogs.LocalWorklog{record}, effective.Location, []string{"issue_key", "started_at", "duration_seconds", "description"}, 0))
			}
			return renderTable(a.stdout, []string{"ID", "ISSUE", "WINDOW", "DURATION", "DESCRIPTION"}, activeRows([]worklogs.LocalWorklog{record}, effective.Location, []string{"id", "issue_key", "started_at", "duration_seconds", "description"}, 0))
		},
	}

	cmd.Flags().StringVar(&issue, "issue", "", "Issue key (optional; empty clears assignment)")
	if name == "add" {
		cmd.Flags().StringVar(&started, "started", "", localTimestampHelp)
		cmd.Flags().StringVar(&startedUTC, "started-utc", "", utcTimestampHelp)
		cmd.Flags().BoolVar(&fit, "fit", false, "Place the full duration in the earliest continuous free slot")
		cmd.Flags().BoolVar(&fill, "fill", false, "Fill the duration across earliest free slots")
		cmd.Flags().Var(cmd.Flags().Lookup("fit").Value, "snap", "Legacy spelling of --fit")
		cmd.Flags().Lookup("snap").NoOptDefVal = "true"
		_ = cmd.Flags().MarkHidden("snap")
	} else {
		cmd.Short = "Place an activity into free time"
		cmd.Example = "  workledger worklogs " + name + " --duration 45m --description 'Review changes'\n  workledger worklogs " + name + " --duration 45m --description 'Review changes' --preview --json"
	}
	cmd.Flags().BoolVar(&overtime, "overtime", false, "Allow automatic placement to start at or after workday end")
	addDateWindowFlags(cmd, dateWindowFlagValues{
		Today:        &today,
		Yesterday:    &yesterday,
		Tomorrow:     &tomorrow,
		Monday:       &monday,
		Tuesday:      &tuesday,
		Wednesday:    &wednesday,
		Thursday:     &thursday,
		Friday:       &friday,
		Saturday:     &saturday,
		Sunday:       &sunday,
		CurrentWeek:  &currentWeek,
		LastWeek:     &lastWeek,
		CurrentMonth: &currentMonth,
		LastMonth:    &lastMonth,
		From:         &from,
		To:           &to,
		WeekOffset:   &weekOffset,
	}, addDateWindowHelp)
	cmd.Flags().StringVar(&dayStart, "day-start", "", clockHelp)
	cmd.Flags().StringVar(&dayEnd, "day-end", "", clockHelp)
	cmd.Flags().StringVar(&lunch, "lunch", "", lunchWindowHelp)
	cmd.Flags().BoolVar(&noLunch, "no-lunch", false, "Disable lunch exclusion for automatic placement")
	cmd.Flags().StringVar(&duration, "duration", "", "Worklog duration")
	cmd.Flags().StringVar(&description, "description", "", "Description")
	cmd.Flags().StringVar(&ifMatch, "if-match", "", "Require the token from an automatic placement preview")
	cmd.Flags().BoolVar(&dry, "dry", false, "Validate without writing")
	cmd.Flags().BoolVar(&force, "force", false, "Bypass duplicate and overlap validation")
	metadataFlags.register(cmd, false)
	a.setWorklogMetadataFlagErrors(cmd)
	return cmd
}

func (a *app) newWorklogsUpdateCommand() *cobra.Command {
	var issue string
	var started string
	var startedUTC string
	var duration string
	var description string
	var force, dry bool
	var metadataFlags worklogMetadataFlags

	cmd := &cobra.Command{
		Annotations:       commandAnnotations("", recordActivity),
		ValidArgsFunction: a.completeWorklogIDs,
		Use:               "update <id>",
		Short:             "Update a local worklog",
		Args:              cobra.ExactArgs(1),
		Example:           worklogsUpdateExample + "\n  workledger worklogs update <id> --metadata null --preview\n  workledger worklogs update <id> --clear-metadata --preview",
		RunE: func(cmd *cobra.Command, args []string) error {
			mode := a.outputMode(cmd)
			metadata, err := metadataFlags.read(cmd)
			if err != nil {
				return a.worklogMetadataInputError(mode, err)
			}
			effective, service, cleanup, err := a.loadService(mode, !dry, "worklogs update")
			if err != nil {
				return err
			}
			defer cleanup()

			patch := worklogs.PatchInput{Force: force, Metadata: metadata}
			if cmd.Flags().Changed("issue") {
				patch.IssueKey = &issue
			}
			if cmd.Flags().Changed("started") {
				patch.Started = &started
			}
			if cmd.Flags().Changed("started-utc") {
				patch.StartedUTC = &startedUTC
			}
			if cmd.Flags().Changed("duration") {
				patch.Duration = &duration
			}
			if cmd.Flags().Changed("description") {
				patch.Description = &description
			}

			current, err := service.Show(cmd.Context(), args[0])
			if err != nil {
				return a.handleWorklogError(mode, effective, err)
			}
			patch.ExpectedRevision = current.Revision
			if dry {
				before, after, err := service.PreviewUpdate(cmd.Context(), effective, args[0], patch)
				if err != nil {
					return a.handleWorklogError(mode, effective, err)
				}
				if mode == "json" {
					return a.writeJSON(map[string]any{
						"dry_run": true,
						"before":  includeWorklogMetadata(worklogRecordJSON(before, effective.Location), before.Metadata),
						"after":   includeWorklogMetadata(worklogRecordJSON(after, effective.Location), after.Metadata),
					})
				}
				fields := []string{"id", "issue_key", "started_at", "duration_seconds", "description"}
				if metadata != nil {
					fields = append(fields, "metadata")
				}
				rows := activeRows([]worklogs.LocalWorklog{before, after}, effective.Location, fields, 0)
				rows[0] = append([]string{"Before"}, rows[0]...)
				rows[1] = append([]string{"After"}, rows[1]...)
				return renderTable(a.stdout, append([]string{"STATE"}, tableHeaders(fields)...), rows)
			}
			record, err := service.Update(cmd.Context(), effective, args[0], patch)
			if err != nil {
				return a.handleWorklogError(mode, effective, err)
			}

			if mode == "json" {
				return a.writeJSON(includeWorklogMetadata(worklogRecordJSON(record, effective.Location), record.Metadata))
			}
			return renderTable(a.stdout, []string{"ID", "ISSUE", "WINDOW", "DURATION", "DESCRIPTION"}, activeRows([]worklogs.LocalWorklog{record}, effective.Location, []string{"id", "issue_key", "started_at", "duration_seconds", "description"}, 0))
		},
	}

	cmd.Flags().StringVar(&issue, "issue", "", "Issue key (optional; empty clears assignment)")
	cmd.Flags().StringVar(&started, "started", "", localTimestampHelp)
	cmd.Flags().StringVar(&startedUTC, "started-utc", "", utcTimestampHelp)
	cmd.Flags().StringVar(&duration, "duration", "", "Worklog duration")
	cmd.Flags().StringVar(&description, "description", "", "Description")
	cmd.Flags().BoolVar(&force, "force", false, "Bypass duplicate and overlap validation")
	cmd.Flags().BoolVar(&dry, "dry", false, "Preview the before and after records without writing")
	metadataFlags.register(cmd, true)
	a.setWorklogMetadataFlagErrors(cmd)
	return cmd
}

func (a *app) newWorklogsDeleteCommand() *cobra.Command {
	var issue string
	var issuePrefix string
	var today bool
	var yesterday bool
	var tomorrow bool
	var monday bool
	var tuesday bool
	var wednesday bool
	var thursday bool
	var friday bool
	var saturday bool
	var sunday bool
	var currentWeek bool
	var lastWeek bool
	var currentMonth bool
	var lastMonth bool
	var from string
	var to string
	var createdWithin string
	var weekOffset int
	var dry bool
	var yes bool

	cmd := &cobra.Command{
		Annotations:       commandAnnotations("", recordActivity),
		ValidArgsFunction: a.completeWorklogIDs,
		Use:               "delete [id]",
		Short:             "Delete local worklogs",
		Args:              cobra.MaximumNArgs(1),
		Example:           "  workledger worklogs delete <id>\n  workledger worklogs delete --from 2026-05-14 --to 2026-05-16 --preview\n  workledger worklogs delete --created-within 15m --preview\n  workledger worklogs delete --created-within 15m --yes",
		RunE: func(cmd *cobra.Command, args []string) error {
			mode := a.outputMode(cmd)
			effective, service, cleanup, err := a.loadService(mode, !dry, "worklogs delete")
			if err != nil {
				return err
			}
			defer cleanup()

			weekOffsetSet := cmd.Flags().Changed("week-offset")
			if len(args) == 1 {
				if yes || issue != "" || issuePrefix != "" || today || yesterday || monday || tuesday || wednesday || thursday || friday || saturday || sunday || currentWeek || lastWeek || currentMonth || lastMonth || from != "" || to != "" || createdWithin != "" || weekOffsetSet {
					return a.fail(mode, 2, "validation_error", "single delete cannot be combined with batch delete flags", nil)
				}
				current, err := service.Show(cmd.Context(), args[0])
				if err != nil {
					return a.handleWorklogError(mode, effective, err)
				}
				if dry {
					if mode == "json" {
						return a.writeJSON(map[string]any{"dry_run": true, "record": includeWorklogMetadata(worklogRecordJSON(current, effective.Location), current.Metadata), "revision": current.Revision})
					}
					if mode == "plain" {
						return writePlainRow(a.stdout, plainWorklogRow(current, effective.Location, nil))
					}
					return renderTable(a.stdout, []string{"ID", "ISSUE", "WINDOW", "DURATION", "DESCRIPTION"},
						activeRows([]worklogs.LocalWorklog{current}, effective.Location, []string{"id", "issue_key", "started_at", "duration_seconds", "description"}, 0))
				}
				record, err := service.Delete(cmd.Context(), args[0], current.Revision)
				if err != nil {
					return a.handleWorklogError(mode, effective, err)
				}
				if mode == "json" {
					return a.writeJSON(map[string]any{
						"id":         record.ID,
						"trash_id":   record.TrashID,
						"issue_key":  record.IssueKey,
						"deleted_at": record.DeletedAt.Format(time.RFC3339),
					})
				}
				return renderTable(a.stdout, []string{"ID", "TRASH ID", "ISSUE", "DELETED"}, deleteResultRows([]worklogs.DeleteResult{record}))
			}

			if dry && yes {
				return a.fail(mode, 2, "validation_error", "--preview and --yes are mutually exclusive", nil)
			}

			raw := worklogs.DeleteFilters{
				ListFilters: worklogs.ListFilters{
					Issue:         issue,
					IssuePrefix:   issuePrefix,
					Today:         today,
					Yesterday:     yesterday,
					Tomorrow:      tomorrow,
					Monday:        monday,
					Tuesday:       tuesday,
					Wednesday:     wednesday,
					Thursday:      thursday,
					Friday:        friday,
					Saturday:      saturday,
					Sunday:        sunday,
					CurrentWeek:   currentWeek,
					LastWeek:      lastWeek,
					CurrentMonth:  currentMonth,
					LastMonth:     lastMonth,
					From:          from,
					To:            to,
					WeekOffset:    weekOffset,
					WeekOffsetSet: weekOffsetSet,
				},
				CreatedWithin: createdWithin,
			}
			result, err := service.DeleteBatch(cmd.Context(), effective, raw, dry)
			if err != nil {
				return a.handleWorklogError(mode, effective, err)
			}

			if mode == "json" {
				return a.renderDeleteBatchJSON(raw, result, effective.Location)
			}

			if dry {
				return renderTable(a.stdout, []string{"ID", "ISSUE", "CREATED", "WINDOW", "DURATION", "DESCRIPTION"}, activeRows(result.Items, effective.Location, []string{"id", "issue_key", "created_at", "started_at", "duration_seconds", "description"}, 0))
			}
			rows := make([][]string, 0, len(result.Deleted))
			for _, item := range result.Deleted {
				rows = append(rows, []string{item.ID, item.TrashID})
			}
			return renderTable(a.stdout, []string{"ID", "TRASH ID"}, rows)
		},
	}

	cmd.Flags().StringVar(&issue, "issue", "", "Issue key (optional; empty clears assignment)")
	cmd.Flags().StringVar(&issuePrefix, "issue-prefix", "", "Issue prefix")
	cmd.Flags().StringVar(&createdWithin, "created-within", "", "Filter by local-ledger creation age (Go duration)")
	addDateWindowFlags(cmd, dateWindowFlagValues{
		Today:        &today,
		Yesterday:    &yesterday,
		Tomorrow:     &tomorrow,
		Monday:       &monday,
		Tuesday:      &tuesday,
		Wednesday:    &wednesday,
		Thursday:     &thursday,
		Friday:       &friday,
		Saturday:     &saturday,
		Sunday:       &sunday,
		CurrentWeek:  &currentWeek,
		LastWeek:     &lastWeek,
		CurrentMonth: &currentMonth,
		LastMonth:    &lastMonth,
		From:         &from,
		To:           &to,
		WeekOffset:   &weekOffset,
	}, filterDateWindowHelp)
	cmd.Flags().BoolVar(&dry, "dry", false, "Preview matching deletes")
	cmd.Flags().BoolVar(&yes, "yes", false, "Execute filtered batch delete")
	return cmd
}

func sortedJiraCloudInstanceNames(instances map[string]config.JiraCloudInstance) []string {
	names := make([]string, 0, len(instances))
	for name := range instances {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func sortedJiraDataInstanceNames(instances map[string]config.JiraDataCenterInstance) []string {
	names := make([]string, 0, len(instances))
	for name := range instances {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func firstNonZeroExitCode(current, next int) int {
	if current != 0 {
		return current
	}
	return next
}

func connectivityExitCodeForClockify(err error) int {
	var requestErr *clockifyadapter.RequestError
	if errors.As(err, &requestErr) {
		if requestErr.StatusCode == http.StatusUnauthorized || requestErr.StatusCode == http.StatusForbidden {
			return 3
		}
		return 1
	}
	return 2
}

func connectivityExitCodeForJiraData(err error) int {
	var requestErr *jiradcadapter.RequestError
	if errors.As(err, &requestErr) {
		switch requestErr.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return 3
		case http.StatusNotFound:
			return 4
		default:
			return 1
		}
	}
	return 1
}

func connectivityExitCodeForJiraCloud(err error) int {
	var requestErr *jiracloudadapter.RequestError
	if errors.As(err, &requestErr) {
		switch requestErr.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return 3
		case http.StatusNotFound:
			return 4
		default:
			return 1
		}
	}
	return 1
}

func totalsStatusForClockifyError(err error) string {
	var requestErr *clockifyadapter.RequestError
	if errors.As(err, &requestErr) {
		if requestErr.StatusCode == http.StatusUnauthorized || requestErr.StatusCode == http.StatusForbidden {
			return "auth_error"
		}
		return "external_error"
	}
	return "unexpected_error"
}

func totalsExitCodeForJiraData(err error) int {
	var requestErr *jiradcadapter.RequestError
	if errors.As(err, &requestErr) {
		switch requestErr.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return 3
		case http.StatusNotFound:
			return 4
		default:
			return 1
		}
	}
	return 1
}

func totalsStatusForJiraDataError(err error) string {
	var requestErr *jiradcadapter.RequestError
	if errors.As(err, &requestErr) {
		switch requestErr.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return "auth_error"
		case http.StatusNotFound:
			return "not_found"
		default:
			return "remote_error"
		}
	}
	return "unexpected_error"
}

func totalsExitCodeForJiraCloud(err error) int {
	var requestErr *jiracloudadapter.RequestError
	if errors.As(err, &requestErr) {
		switch requestErr.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return 3
		case http.StatusNotFound:
			return 4
		default:
			return 1
		}
	}
	return 1
}

func totalsStatusForJiraCloudError(err error) string {
	var requestErr *jiracloudadapter.RequestError
	if errors.As(err, &requestErr) {
		switch requestErr.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return "auth_error"
		case http.StatusNotFound:
			return "not_found"
		default:
			return "remote_error"
		}
	}
	return "unexpected_error"
}

func (a *app) newIssuesCommand() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: commandAnnotations("usage.md#issues-epics-and-effort-budgets", 0),
		Use:         "issues",
		Short:       "Manage local issues and epic groups",
		RunE:        func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(a.newIssuesListCommand())
	cmd.AddCommand(a.newIssuesSetCommand())
	cmd.AddCommand(a.newIssuesApplyCommand())
	cmd.AddCommand(a.newIssuesPullCommand())
	cmd.AddCommand(a.newIssuesRefreshCommand())
	cmd.AddCommand(a.newIssuesEpicsCommand())
	return cmd
}

func (a *app) newIssuesListCommand() *cobra.Command {
	var epic string
	var issue string
	var issuePrefix string
	var search string
	var today bool
	var yesterday bool
	var tomorrow bool
	var monday bool
	var tuesday bool
	var wednesday bool
	var thursday bool
	var friday bool
	var saturday bool
	var sunday bool
	var currentWeek bool
	var lastWeek bool
	var currentMonth bool
	var lastMonth bool
	var from string
	var to string
	var weekOffset int

	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List local issues and lifetime estimate budgets",
		Example: "  workledger issues list --issue PROJ-123\n  workledger issues list --from 2026-05-14 --to 2026-05-16",
		RunE: func(cmd *cobra.Command, _ []string) error {
			mode := a.outputMode(cmd)
			search, epic = strings.TrimSpace(search), strings.TrimSpace(epic)
			effective, service, cleanup, err := a.loadService(mode, false, "")
			if err != nil {
				return err
			}
			defer cleanup()

			weekOffsetSet := cmd.Flags().Changed("week-offset")
			if issue != "" && issuePrefix != "" {
				return a.fail(mode, 2, "validation_error", "issue and issue-prefix are mutually exclusive", nil)
			}
			if issuePrefix != "" && !worklogs.IsValidIssuePrefix(issuePrefix) {
				return a.fail(mode, 2, "validation_error", "issue-prefix must be a project key", nil)
			}
			if weekOffsetSet && !(monday || tuesday || wednesday || thursday || friday || saturday || sunday) {
				return a.fail(mode, 2, "validation_error", "week-offset requires a weekday selector", nil)
			}

			raw := worklogs.ListFilters{
				Issue:         issue,
				IssuePrefix:   issuePrefix,
				Today:         today,
				Yesterday:     yesterday,
				Tomorrow:      tomorrow,
				Monday:        monday,
				Tuesday:       tuesday,
				Wednesday:     wednesday,
				Thursday:      thursday,
				Friday:        friday,
				Saturday:      saturday,
				Sunday:        sunday,
				CurrentWeek:   currentWeek,
				LastWeek:      lastWeek,
				CurrentMonth:  currentMonth,
				LastMonth:     lastMonth,
				From:          from,
				To:            to,
				WeekOffset:    weekOffset,
				WeekOffsetSet: weekOffsetSet,
			}

			var (
				items   []worklogs.IssueMetadata
				filters worklogs.EffectiveFilters
			)
			if issue != "" && !hasSelector(raw) && !worklogs.IsValidIssueKey(issue) {
				return a.fail(mode, 2, "validation_error", "issue must match <PROJECTKEY>-<NUMBER>", nil)
			}
			if worklogs.IsValidIssueKey(issue) && !hasSelector(raw) {
				filters.Timezone = effective.TimezoneName
				filters.IssueKey = &issue
				item, err := service.ShowIssueMetadata(cmd.Context(), issue)
				if err != nil {
					return a.handleIssuesError(mode, err)
				}
				items = []worklogs.IssueMetadata{item}
			} else if !hasSelector(raw) {
				filters.Timezone = effective.TimezoneName
				if issuePrefix != "" {
					filters.IssuePrefix = &issuePrefix
				}
				items, err = service.SearchIssues(cmd.Context(), issuePrefix, search, epic)
				if err != nil {
					return a.handleWorklogError(mode, effective, err)
				}
			} else {
				active, effectiveFilters, err := service.List(cmd.Context(), effective, raw)
				if err != nil {
					return a.handleWorklogError(mode, effective, err)
				}
				items, err = service.ListIssueMetadata(cmd.Context(), issueKeys(active))
				if err != nil {
					return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
				}
				filters = effectiveFilters
				sortIssueRows(items)
			}

			if search != "" || epic != "" {
				filtered := make([]worklogs.IssueMetadata, 0, len(items))
				for _, item := range items {
					if issueMatchesSearch(item, search) && (epic == "" || item.Epic == epic) {
						filtered = append(filtered, item)
					}
				}
				items = filtered
			}
			if mode == "json" {
				return a.renderIssuesListJSON(raw, filters, items, effective.Location, search, epic)
			}
			return a.renderIssuesTable(items)
		},
	}

	cmd.Flags().StringVar(&epic, "epic", "", "Filter by exact local epic name")
	cmd.Flags().StringVar(&issue, "issue", "", "Filter to one issue")
	cmd.Flags().StringVar(&search, "search", "", "Filter by case-insensitive issue key, title, or epic substring")
	cmd.Flags().StringVar(&issuePrefix, "issue-prefix", "", "Filter by issue prefix")
	addDateWindowFlags(cmd, dateWindowFlagValues{
		Today:        &today,
		Yesterday:    &yesterday,
		Tomorrow:     &tomorrow,
		Monday:       &monday,
		Tuesday:      &tuesday,
		Wednesday:    &wednesday,
		Thursday:     &thursday,
		Friday:       &friday,
		Saturday:     &saturday,
		Sunday:       &sunday,
		CurrentWeek:  &currentWeek,
		LastWeek:     &lastWeek,
		CurrentMonth: &currentMonth,
		LastMonth:    &lastMonth,
		From:         &from,
		To:           &to,
		WeekOffset:   &weekOffset,
	}, useDateWindowHelp)
	return cmd
}

func (a *app) newIssuesRefreshCommand() *cobra.Command {
	var adapter string
	var field string
	var instance string
	var issue string
	var issuePrefix string
	var today bool
	var yesterday bool
	var tomorrow bool
	var monday bool
	var tuesday bool
	var wednesday bool
	var thursday bool
	var friday bool
	var saturday bool
	var sunday bool
	var currentWeek bool
	var lastWeek bool
	var currentMonth bool
	var lastMonth bool
	var from string
	var to string
	var weekOffset int

	cmd := &cobra.Command{
		Annotations: commandAnnotations("", recordActivity|requireNetwork),
		Use:         "refresh",
		Short:       "Refresh local issue metadata from an adapter",
		Example:     "  workledger issues refresh --adapter jira-cloud --field max-estimate --today\n  workledger issues refresh --adapter jira-data-center --field max-estimate --from 2026-05-14 --to 2026-05-16",
		RunE: func(cmd *cobra.Command, _ []string) error {
			mode := a.outputMode(cmd)
			effective, service, cleanup, err := a.loadService(mode, true, "issues refresh")
			if err != nil {
				return err
			}
			defer cleanup()
			weekOffsetSet := cmd.Flags().Changed("week-offset")
			result, err := issues.NewService(service).Refresh(cmd.Context(), effective, issues.RefreshInput{
				Adapter:  adapter,
				Instance: instance,
				Field:    field,
				Filters: worklogs.ListFilters{
					Issue: issue, IssuePrefix: issuePrefix, Today: today, Yesterday: yesterday, Tomorrow: tomorrow,
					Monday: monday, Tuesday: tuesday, Wednesday: wednesday, Thursday: thursday, Friday: friday,
					Saturday: saturday, Sunday: sunday, CurrentWeek: currentWeek, LastWeek: lastWeek,
					CurrentMonth: currentMonth, LastMonth: lastMonth, From: from, To: to,
					WeekOffset: weekOffset, WeekOffsetSet: weekOffsetSet,
				},
			})
			if err != nil {
				switch {
				case errors.Is(err, context.Canceled):
					return exitError{code: 130}
				case errors.Is(err, issues.ErrValidation):
					return a.fail(mode, 2, "validation_error", err.Error(), nil)
				case errors.Is(err, worklogs.ErrValidation), errors.Is(err, worklogs.ErrConflict), errors.Is(err, worklogs.ErrNotFound):
					return a.handleWorklogError(mode, effective, err)
				}
				var remoteErr *issues.RemoteError
				if errors.As(err, &remoteErr) {
					return a.handleJiraError(mode, remoteErr.Err)
				}
				return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
			}
			refreshed := make([]map[string]any, 0, len(result.Items))
			for _, item := range result.Items {
				refreshed = append(refreshed, map[string]any{"issue_key": item.IssueKey, "max_estimate_seconds": int64PtrToAny(item.MaxEstimateSeconds)})
			}
			if mode == "json" {
				return a.writeJSON(map[string]any{"adapter": result.Adapter, "instance": result.Instance, "field": result.Field, "updated": len(refreshed), "issues": refreshed})
			}
			if len(refreshed) == 0 {
				_, _ = fmt.Fprintln(a.stdout, "updated=0")
				return nil
			}
			return renderTable(a.stdout, []string{"ISSUE", "MAX_ESTIMATE_SECONDS"}, issueMetadataRefreshRows(refreshed))
		},
	}
	cmd.Flags().StringVar(&adapter, "adapter", "", "Adapter family")
	cmd.Flags().StringVar(&field, "field", "", "Metadata field")
	cmd.Flags().StringVar(&instance, "instance", "", "Jira instance")
	cmd.Flags().StringVar(&issue, "issue", "", "Filter to one issue")
	cmd.Flags().StringVar(&issuePrefix, "issue-prefix", "", "Filter by issue prefix")
	addDateWindowFlags(cmd, dateWindowFlagValues{
		Today:        &today,
		Yesterday:    &yesterday,
		Tomorrow:     &tomorrow,
		Monday:       &monday,
		Tuesday:      &tuesday,
		Wednesday:    &wednesday,
		Thursday:     &thursday,
		Friday:       &friday,
		Saturday:     &saturday,
		Sunday:       &sunday,
		CurrentWeek:  &currentWeek,
		LastWeek:     &lastWeek,
		CurrentMonth: &currentMonth,
		LastMonth:    &lastMonth,
		From:         &from,
		To:           &to,
		WeekOffset:   &weekOffset,
	}, useDateWindowHelp)
	addTrackerCompletions(cmd, jiraCompletionCandidates(), false)
	mustRegisterFlagCompletion(cmd, "field", fixedCompletion(completionCandidate{value: "max-estimate", description: "Original estimate in seconds"}))
	return cmd
}

func (a *app) newTotalsCommand() *cobra.Command {
	var adapter string
	var today bool
	var yesterday bool
	var tomorrow bool
	var monday bool
	var tuesday bool
	var wednesday bool
	var thursday bool
	var friday bool
	var saturday bool
	var sunday bool
	var currentWeek bool
	var lastWeek bool
	var currentMonth bool
	var lastMonth bool
	var from string
	var to string
	var weekOffset int
	var instance string
	var routeProfile string
	var details bool
	var progressMode string

	cmd := &cobra.Command{
		Use:     "totals",
		Short:   "Summarize local totals or compare with remote adapter totals",
		Example: totalsExample,
		RunE: func(cmd *cobra.Command, _ []string) error {
			mode := a.outputMode(cmd)

			effective, store, cleanup, err := a.loadStore(mode, false, "")
			if err != nil {
				return err
			}
			defer cleanup()

			weekOffsetSet := cmd.Flags().Changed("week-offset")
			if !weekOffsetSet && !hasPlanWindowSelection(today, yesterday, tomorrow, monday, tuesday, wednesday, thursday, friday, saturday, sunday, currentWeek, lastWeek, currentMonth, lastMonth, from, to) {
				today = true
			}
			if offline, _ := cmd.Flags().GetBool("offline"); offline && (adapter != "" || instance != "" || routeProfile != "" || effective.File.Clockify != nil || effective.File.JiraCloud != nil || effective.File.JiraData != nil) {
				return a.fail(mode, 5, "offline", "totals for configured adapters require a tracker connection", nil)
			}
			windowFrom, windowTo, err := parsePlanWindow(effective, today, yesterday, tomorrow, monday, tuesday, wednesday, thursday, friday, saturday, sunday, currentWeek, lastWeek, currentMonth, lastMonth, from, to, weekOffset, weekOffsetSet)
			if err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}

			service := totals.NewService(store)
			var result totals.Result
			resolvedInstance := ""
			reporter, err := a.progressReporter(progressMode)
			if err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}
			selectedAdapter := adapter
			if routeProfile != "" {
				selectedAdapter, err = resolveTotalsRouteProfileAdapter(effective, adapter, instance)
				if err != nil {
					return a.fail(mode, 2, "validation_error", err.Error(), nil)
				}
			}

			opts := totals.Options{Reporter: reporter, Instance: instance, RouteProfile: routeProfile}
			switch selectedAdapter {
			case "":
				items, exitCode := service.CollectAll(cmd.Context(), effective, windowFrom, windowTo, opts)
				if instance != "" && len(items) == 0 {
					return a.fail(mode, 4, "not_found", fmt.Sprintf("adapter instance %q not found", instance), nil)
				}
				failed := make([]map[string]any, 0)
				for _, item := range items {
					if item.Code != 0 {
						failed = append(failed, map[string]any{"adapter": item.Adapter, "instance": item.Instance, "status": item.Status, "message": item.Message})
					}
				}
				if len(failed) != 0 && len(failed) == len(items) {
					return a.fail(mode, exitCode, "totals_failed", fmt.Sprint(failed[0]["message"]), failed)
				}
				if mode == "plain" && len(failed) != 0 {
					items = slices.DeleteFunc(items, func(item totalsCollectionItem) bool { return item.Code != 0 })
				}
				if mode == "json" {
					if err := a.renderAllTotalsJSON(effective, windowFrom, windowTo, items); err != nil {
						return err
					}
				} else {
					if err := a.renderAllTotalsTable(effective, windowFrom, windowTo, items); err != nil {
						return err
					}
				}
				if exitCode != 0 {
					message := "some adapter comparisons failed"
					if mode != "json" {
						for _, failure := range failed {
							message += fmt.Sprintf("\n  %s/%s: %s", failure["adapter"], failure["instance"], singleLineTableCell(fmt.Sprint(failure["message"])))
						}
					}
					return a.fail(mode, 6, "partial_success", message, failed)
				}
				return nil
			case "clockify":
				resolvedInstance, _, err = config.ResolveClockifyInstance(effective, instance)
				if err != nil {
					return a.fail(mode, 2, "validation_error", err.Error(), nil)
				}
				result, err = service.CompareClockifyRemote(cmd.Context(), effective, windowFrom, windowTo, opts)
				if err != nil {
					if totals.IsValidationError(err) {
						return a.fail(mode, 2, "validation_error", err.Error(), nil)
					}
					return a.handleClockifyError(mode, err)
				}
			case "jira-data-center":
				resolvedInstance, result, err = service.CompareJiraDataRemote(cmd.Context(), effective, instance, windowFrom, windowTo, opts)
				if err != nil {
					if totals.IsValidationError(err) {
						return a.fail(mode, 2, "validation_error", err.Error(), nil)
					}
					return a.handleJiraError(mode, err)
				}
			case "jira-cloud":
				resolvedInstance, result, err = service.CompareJiraCloudRemote(cmd.Context(), effective, instance, windowFrom, windowTo, opts)
				if err != nil {
					if totals.IsValidationError(err) {
						return a.fail(mode, 2, "validation_error", err.Error(), nil)
					}
					return a.handleJiraError(mode, err)
				}
			default:
				return a.fail(mode, 2, "validation_error", "supported adapters are clockify, jira-cloud, and jira-data-center", nil)
			}

			if mode == "json" {
				return a.renderTotalsJSON(selectedAdapter, resolvedInstance, routeProfile, today, yesterday, tomorrow, monday, tuesday, wednesday, thursday, friday, saturday, sunday, currentWeek, lastWeek, currentMonth, lastMonth, from, to, weekOffset, weekOffsetSet, effective, windowFrom, windowTo, result)
			}
			return a.renderTotalsTable(selectedAdapter, resolvedInstance, routeProfile, details, effective, windowFrom, windowTo, result)
		},
	}

	cmd.Flags().StringVar(&adapter, "adapter", "", "Adapter family")
	cmd.Flags().StringVar(&instance, "instance", "", "Adapter instance")
	cmd.Flags().StringVar(&routeProfile, "route-profile", "", "Jira route profile")
	addDateWindowFlags(cmd, dateWindowFlagValues{
		Today:        &today,
		Yesterday:    &yesterday,
		Tomorrow:     &tomorrow,
		Monday:       &monday,
		Tuesday:      &tuesday,
		Wednesday:    &wednesday,
		Thursday:     &thursday,
		Friday:       &friday,
		Saturday:     &saturday,
		Sunday:       &sunday,
		CurrentWeek:  &currentWeek,
		LastWeek:     &lastWeek,
		CurrentMonth: &currentMonth,
		LastMonth:    &lastMonth,
		From:         &from,
		To:           &to,
		WeekOffset:   &weekOffset,
	}, useDateWindowHelp)
	cmd.Flags().BoolVar(&details, "details", false, "Show per-day totals")
	cmd.Flags().StringVar(&progressMode, "progress", string(progress.ModeAuto), "Progress mode: auto, bar, plain, or off")
	addTrackerCompletions(cmd, adapterCompletionCandidates(), true)
	return cmd
}

type totalsCollectionItem = totals.CollectionItem

func (a *app) collectAllTotalsItems(ctx context.Context, effective config.EffectiveConfig, service *totals.Service, windowFrom, windowTo time.Time) ([]totalsCollectionItem, int) {
	items := make([]totalsCollectionItem, 0)
	exitCode := 0

	clockifyItem := a.collectClockifyTotalsItem(ctx, effective, service, windowFrom, windowTo)
	if clockifyItem != nil {
		items = append(items, *clockifyItem)
		exitCode = firstNonZeroExitCode(exitCode, clockifyItem.Code)
	}

	jiraCloudItems := a.collectJiraCloudTotalsItems(ctx, effective, service, windowFrom, windowTo)
	for _, item := range jiraCloudItems {
		items = append(items, item)
		exitCode = firstNonZeroExitCode(exitCode, item.Code)
	}

	jiraDataItems := a.collectJiraDataTotalsItems(ctx, effective, service, windowFrom, windowTo)
	for _, item := range jiraDataItems {
		items = append(items, item)
		exitCode = firstNonZeroExitCode(exitCode, item.Code)
	}

	return items, exitCode
}

func (a *app) collectClockifyTotalsItem(ctx context.Context, effective config.EffectiveConfig, service *totals.Service, windowFrom, windowTo time.Time) *totalsCollectionItem {
	if effective.File.Clockify == nil {
		return nil
	}

	item := totalsCollectionItem{Adapter: "clockify", Instance: config.ClockifyInstanceName}
	_, clockifyCfg, err := config.ResolveClockifyInstance(effective, "")
	if err != nil {
		if effective.File.Clockify != nil {
			item.Display = effective.File.Clockify.WorkspaceID
		}
		item.Code = 2
		item.Status = "validation_error"
		item.Message = err.Error()
		return &item
	}
	item.Display = clockifyCfg.WorkspaceID
	client := clockifyadapter.NewClient(clockifyCfg.Auth.APIKey)
	user, err := client.CurrentUser(ctx)
	if err != nil {
		item.Code = connectivityExitCodeForClockify(err)
		item.Status = totalsStatusForClockifyError(err)
		item.Message = err.Error()
		return &item
	}
	if user.ID != clockifyCfg.UserID {
		item.Code = 2
		item.Status = "validation_error"
		item.Message = "configured clockify.user_id does not match authenticated user"
		return &item
	}
	if clockifyCfg.WorkspaceID != user.ActiveWorkspace && clockifyCfg.WorkspaceID != user.DefaultWorkspace {
		item.Code = 2
		item.Status = "validation_error"
		item.Message = "configured clockify.workspace_id is not visible for the authenticated user"
		return &item
	}
	entries, err := client.ListUserTimeEntries(ctx, clockifyCfg.WorkspaceID, clockifyCfg.UserID, windowFrom, windowTo)
	if err != nil {
		item.Code = connectivityExitCodeForClockify(err)
		item.Status = totalsStatusForClockifyError(err)
		item.Message = err.Error()
		return &item
	}
	result, err := service.CompareClockify(ctx, effective, windowFrom, windowTo, entries)
	if err != nil {
		item.Code = 1
		item.Status = "unexpected_error"
		item.Message = err.Error()
		return &item
	}
	item.Result = &result
	return &item
}

func (a *app) collectJiraCloudTotalsItems(ctx context.Context, effective config.EffectiveConfig, service *totals.Service, windowFrom, windowTo time.Time) []totalsCollectionItem {
	if effective.File.JiraCloud == nil || len(effective.File.JiraCloud.Instances) == 0 {
		return nil
	}

	names := sortedJiraCloudInstanceNames(effective.File.JiraCloud.Instances)
	items := make([]totalsCollectionItem, 0, len(names))
	for _, name := range names {
		item := totalsCollectionItem{Adapter: "jira-cloud", Instance: name}
		issuePrefixes, err := config.JiraCloudIssuePrefixesForTotals(effective, name)
		if err != nil {
			item.Code = 2
			item.Status = "validation_error"
			item.Message = err.Error()
			items = append(items, item)
			continue
		}
		excludedIssues, err := config.JiraExcludedIssuesForInstance(effective, "jira-cloud", name)
		if err != nil {
			item.Code = 2
			item.Status = "validation_error"
			item.Message = err.Error()
			items = append(items, item)
			continue
		}
		rows, err := a.loadJiraCloudTotalsRows(ctx, effective, name, windowFrom, windowTo, issuePrefixes, excludedIssues)
		if err != nil {
			item.Code = totalsExitCodeForJiraCloud(err)
			item.Status = totalsStatusForJiraCloudError(err)
			item.Message = err.Error()
			items = append(items, item)
			continue
		}
		result, err := service.CompareJiraDataWithExclusions(ctx, effective, windowFrom, windowTo, rows, issuePrefixes, toExactSet(excludedIssues))
		if err != nil {
			item.Code = 1
			item.Status = "unexpected_error"
			item.Message = err.Error()
			items = append(items, item)
			continue
		}
		item.Result = &result
		items = append(items, item)
	}
	return items
}

func (a *app) collectJiraDataTotalsItems(ctx context.Context, effective config.EffectiveConfig, service *totals.Service, windowFrom, windowTo time.Time) []totalsCollectionItem {
	if effective.File.JiraData == nil || len(effective.File.JiraData.Instances) == 0 {
		return nil
	}

	names := sortedJiraDataInstanceNames(effective.File.JiraData.Instances)
	items := make([]totalsCollectionItem, 0, len(names))
	for _, name := range names {
		item := totalsCollectionItem{Adapter: "jira-data-center", Instance: name}
		issuePrefixes, err := config.JiraDataIssuePrefixesForTotals(effective, name)
		if err != nil {
			item.Code = 2
			item.Status = "validation_error"
			item.Message = err.Error()
			items = append(items, item)
			continue
		}
		excludedIssues, err := config.JiraExcludedIssuesForInstance(effective, "jira-data-center", name)
		if err != nil {
			item.Code = 2
			item.Status = "validation_error"
			item.Message = err.Error()
			items = append(items, item)
			continue
		}
		rows, err := a.loadJiraDataTotalsRows(ctx, effective, name, windowFrom, windowTo, issuePrefixes, excludedIssues)
		if err != nil {
			item.Code = totalsExitCodeForJiraData(err)
			item.Status = totalsStatusForJiraDataError(err)
			item.Message = err.Error()
			items = append(items, item)
			continue
		}
		result, err := service.CompareJiraDataWithExclusions(ctx, effective, windowFrom, windowTo, rows, issuePrefixes, toExactSet(excludedIssues))
		if err != nil {
			item.Code = 1
			item.Status = "unexpected_error"
			item.Message = err.Error()
			items = append(items, item)
			continue
		}
		item.Result = &result
		items = append(items, item)
	}
	return items
}

func (a *app) newPlanCommand() *cobra.Command {
	planCmd := &cobra.Command{
		Annotations: commandAnnotations("synchronization.md", 0),
		Use:         "plan",
		Short:       "Review and apply saved reconcile plans",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}

	planCmd.AddCommand(a.newPlanReconcileCommand("reconcile"), a.newPlanReconcileCommand("pull"), a.newPlanReconcileCommand("push"))
	planCmd.AddCommand(a.newPlanShowCommand())
	planCmd.AddCommand(a.newPlanListCommand())
	planCmd.AddCommand(a.newPlanApplyCommand())
	planCmd.AddCommand(a.newPlanRetryCommand())

	return planCmd
}

func (a *app) newPlanReconcileCommand(name string) *cobra.Command {
	var pull bool
	var push bool
	var adapters []string
	var instances []string
	var routeProfile string
	var today bool
	var yesterday bool
	var tomorrow bool
	var monday bool
	var tuesday bool
	var wednesday bool
	var thursday bool
	var friday bool
	var saturday bool
	var sunday bool
	var currentWeek bool
	var lastWeek bool
	var currentMonth bool
	var lastMonth bool
	var from string
	var to string
	var weekOffset int
	var progressMode string

	cmd := &cobra.Command{
		Annotations: commandAnnotations("", recordActivity|requireNetwork),
		Use:         name,
		Args:        cobra.NoArgs,
		Short:       "Create a saved reconcile plan",
		Example:     planReconcileExample,
		RunE: func(cmd *cobra.Command, _ []string) error {
			mode := a.outputMode(cmd)
			direction, err := resolveReconcileDirection(pull || name == "pull", push || name == "push")
			if err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}
			effective, store, cleanup, err := a.loadStore(mode, true, "plan reconcile")
			if err != nil {
				return err
			}
			defer cleanup()

			weekOffsetSet := cmd.Flags().Changed("week-offset")
			windowFrom, windowTo, err := parsePlanWindow(effective, today, yesterday, tomorrow, monday, tuesday, wednesday, thursday, friday, saturday, sunday, currentWeek, lastWeek, currentMonth, lastMonth, from, to, weekOffset, weekOffsetSet)
			if err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}

			reporter, err := a.progressReporter(progressMode)
			if err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}

			plans := reconcile.NewService(store)
			result, err := plans.Reconcile(cmd.Context(), effective, reconcile.ReconcileRequest{
				Direction:    direction,
				Adapters:     adapters,
				Instances:    instances,
				RouteProfile: routeProfile,
				WindowFrom:   windowFrom,
				WindowTo:     windowTo,
			}, reconcile.PlanOptions{Reporter: reporter})
			if err != nil {
				var selectionErr reconcile.SelectionError
				if errors.As(err, &selectionErr) {
					return a.fail(mode, 2, "validation_error", selectionErr.Error(), reconcileSkippedTargetsDetails(selectionErr.SkippedTargets))
				}
				var validationErr reconcile.ValidationError
				if errors.As(err, &validationErr) {
					return a.fail(mode, 2, "validation_error", err.Error(), nil)
				}
				return a.handleReconcileAdapterError(mode, strings.Join(reconcileSelectionAdapterFamilies(result.Targets), ","), err)
			}

			if result.NoPlan != nil {
				if mode == "json" {
					if err := a.writeJSON(reconcileNoPlanJSON(*result.NoPlan, result.SkippedTargets)); err != nil {
						return err
					}
				} else {
					if result.NoPlan.SkippedUnassignedCount > 0 {
						fmt.Fprintf(a.stderr, "Skipped %d unassigned worklogs (%s); local only.\n", result.NoPlan.SkippedUnassignedCount, tableDurationMinutes(result.NoPlan.SkippedUnassignedSeconds))
					}
					if err := renderReconcileNoPlanTable(a.stdout, *result.NoPlan, effective.Location); err != nil {
						return err
					}
					if err := renderReconcileSkippedTargetsTable(a.stderr, result.SkippedTargets); err != nil {
						return err
					}
				}
				if len(result.SkippedTargets) > 0 {
					return exitError{code: 6}
				}
				return nil
			}

			plan := *result.Plan
			if mode != "json" && plan.SkippedUnassignedCount > 0 {
				fmt.Fprintf(a.stderr, "Skipped %d unassigned worklogs (%s); local only.\n", plan.SkippedUnassignedCount, tableDurationMinutes(plan.SkippedUnassignedSeconds))
			}
			if mode == "json" {
				if err := a.writeJSON(planJSON(plan, result.SkippedTargets, result.ProfileSummaries)); err != nil {
					return err
				}
			} else {
				if err := renderTable(a.stdout, []string{"PLAN_ID", "PLANNING", "STATE", "ACTIONABLE", "INVALID_FINDINGS"}, [][]string{{plan.ID, plan.PlanningStatus, plan.ExecutionState, fmt.Sprint(countPlanItemsByStatus(plan.Items, "ready")), fmt.Sprint(len(plan.Findings))}}); err != nil {
					return err
				}
				if err := renderReconcileProfileBreakdownTable(a.stdout, result.ProfileSummaries); err != nil {
					return err
				}
				if err := renderReconcileSkippedTargetsTable(a.stderr, result.SkippedTargets); err != nil {
					return err
				}
				if !a.quiet {
					if err := renderReconcilePlanNextSteps(a.stderr, plan); err != nil {
						return err
					}
				}
			}
			if hasPlanItemsWithStatus(plan.Items, "check_failed") || len(result.SkippedTargets) > 0 {
				return exitError{code: 6}
			}
			return nil
		},
	}

	if name == "reconcile" {
		cmd.Flags().BoolVar(&pull, "pull", false, "Create a pull plan")
		cmd.Flags().BoolVar(&push, "push", false, "Create a push plan")
	} else {
		cmd.Example = "  workledger plan " + name + " --today\n  workledger plan " + name + " --current-week --json"
	}
	cmd.Flags().StringArrayVar(&adapters, "adapter", nil, "Adapter family")
	cmd.Flags().StringArrayVar(&instances, "instance", nil, "Adapter instance allowlist")
	cmd.Flags().StringVar(&routeProfile, "route-profile", "", "Push route profile")
	addDateWindowFlags(cmd, dateWindowFlagValues{
		Today:        &today,
		Yesterday:    &yesterday,
		Tomorrow:     &tomorrow,
		Monday:       &monday,
		Tuesday:      &tuesday,
		Wednesday:    &wednesday,
		Thursday:     &thursday,
		Friday:       &friday,
		Saturday:     &saturday,
		Sunday:       &sunday,
		CurrentWeek:  &currentWeek,
		LastWeek:     &lastWeek,
		CurrentMonth: &currentMonth,
		LastMonth:    &lastMonth,
		From:         &from,
		To:           &to,
		WeekOffset:   &weekOffset,
	}, useDateWindowHelp)
	cmd.Flags().StringVar(&progressMode, "progress", string(progress.ModeAuto), "Progress mode: auto, bar, plain, or off")
	addTrackerCompletions(cmd, adapterCompletionCandidates(), true)
	return cmd
}

func (a *app) newPlanShowCommand() *cobra.Command {
	var showAll bool

	cmd := &cobra.Command{
		Example:           commandExamples("workledger plan show", "workledger plan show PLAN_ID --all --json"),
		ValidArgsFunction: a.completePlanIDs,
		Use:               "show [plan-id]",
		Short:             "Show a saved plan",
		Args:              cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			mode := a.outputMode(cmd)
			effective, store, cleanup, err := a.loadStore(mode, false, "")
			if err != nil {
				return err
			}
			defer cleanup()

			planID := ""
			if len(args) == 1 {
				planID = args[0]
			}

			plan, err := reconcile.NewService(store).LoadPlan(planID)
			if err != nil {
				if errors.Is(err, reconcile.ErrPlanNotFound) {
					return a.fail(mode, 4, "not_found", "saved plan not found", nil)
				}
				return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
			}
			if !showAll {
				plan.Items = filterPlanItemsByStatus(plan.Items, "ready")
			}
			if mode == "json" {
				return a.writeJSON(planJSON(plan, nil, nil))
			}

			if err := renderPlanShowTable(a.stdout, effective.Location, plan.Items); err != nil {
				return err
			}
			if mode == "table" {
				return renderReviewedDeletions(a.stdout, effective.Location, plan.Items)
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&showAll, "all", false, "Show all plan items including non-ready")
	return cmd
}

func (a *app) newPlanListCommand() *cobra.Command {
	var today bool
	var yesterday bool
	var tomorrow bool
	var monday bool
	var tuesday bool
	var wednesday bool
	var thursday bool
	var friday bool
	var saturday bool
	var sunday bool
	var currentWeek bool
	var lastWeek bool
	var currentMonth bool
	var lastMonth bool
	var from string
	var to string
	var weekOffset int

	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List saved plans",
		Example: planListExample,
		RunE: func(cmd *cobra.Command, _ []string) error {
			mode := a.outputMode(cmd)
			effective, store, cleanup, err := a.loadStore(mode, false, "")
			if err != nil {
				return err
			}
			defer cleanup()

			items, err := reconcile.NewService(store).ListPlans()
			if err != nil {
				return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
			}
			weekOffsetSet := cmd.Flags().Changed("week-offset")
			if hasPlanWindowSelection(today, yesterday, tomorrow, monday, tuesday, wednesday, thursday, friday, saturday, sunday, currentWeek, lastWeek, currentMonth, lastMonth, from, to) {
				windowFrom, windowTo, err := parsePlanWindow(effective, today, yesterday, tomorrow, monday, tuesday, wednesday, thursday, friday, saturday, sunday, currentWeek, lastWeek, currentMonth, lastMonth, from, to, weekOffset, weekOffsetSet)
				if err != nil {
					return a.fail(mode, 2, "validation_error", err.Error(), nil)
				}
				items = filterPlanListEntriesByCreatedAt(items, windowFrom, windowTo)
			}
			if mode == "json" {
				return a.writeJSON(map[string]any{"plans": planListJSON(items)})
			}

			rows := make([][]string, 0, len(items))
			for _, item := range items {
				rows = append(rows, []string{
					item.ID,
					item.Direction,
					joinOrDash(item.AdapterFamilies),
					joinOrDash(item.TargetInstances),
					formatSavedPlanWindow(item.WindowFromUTC, item.WindowToUTC, effective.Location),
					item.CreatedAt.Format(time.RFC3339),
					item.PlanningStatus,
					item.ExecutionState,
					fmt.Sprint(item.TotalItems),
					fmt.Sprint(item.ActionableItems),
					fmt.Sprint(item.OpenItems),
					fmt.Sprint(item.SucceededItems),
				})
			}
			return renderTable(a.stdout, []string{"PLAN_ID", "DIRECTION", "ADAPTERS", "INSTANCES", "WINDOW", "CREATED_AT", "PLANNING", "STATE", "ITEMS", "ACTIONABLE", "OPEN", "SUCCEEDED"}, rows)
		},
	}

	addDateWindowFlags(cmd, dateWindowFlagValues{
		Today:        &today,
		Yesterday:    &yesterday,
		Tomorrow:     &tomorrow,
		Monday:       &monday,
		Tuesday:      &tuesday,
		Wednesday:    &wednesday,
		Thursday:     &thursday,
		Friday:       &friday,
		Saturday:     &saturday,
		Sunday:       &sunday,
		CurrentWeek:  &currentWeek,
		LastWeek:     &lastWeek,
		CurrentMonth: &currentMonth,
		LastMonth:    &lastMonth,
		From:         &from,
		To:           &to,
		WeekOffset:   &weekOffset,
	}, useDateWindowHelp)
	return cmd
}

func (a *app) newPlanApplyCommand() *cobra.Command {
	var progressMode, confirm string

	cmd := &cobra.Command{
		Annotations:       commandAnnotations("", recordActivity),
		Example:           commandExamples("workledger plan show PLAN_ID", "workledger plan apply PLAN_ID --confirm PLAN_ID --json"),
		ValidArgsFunction: a.completePlanIDs,
		Use:               "apply <plan-id>",
		Short:             "Apply a saved plan",
		Args:              cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			mode := a.outputMode(cmd)
			effective, store, cleanup, err := a.loadStore(mode, true, "plan apply")
			if err != nil {
				return err
			}
			defer cleanup()

			planID := args[0]
			service := reconcile.NewService(store)
			reporter, err := a.progressReporter(progressMode)
			if err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}
			result, err := service.ApplyPlan(cmd.Context(), effective, planID, a.applyOptions(cmd, mode, confirm, reporter))
			return a.completePlanExecution(mode, result, err)
		},
	}

	cmd.Flags().StringVar(&confirm, "confirm", "", "Confirm the exact saved plan ID for remote cleanup")
	cmd.Flags().StringVar(&progressMode, "progress", string(progress.ModeAuto), "Progress mode: auto, bar, plain, or off")
	return cmd
}

func (a *app) newPlanRetryCommand() *cobra.Command {
	var only string
	var progressMode, confirm string

	cmd := &cobra.Command{
		Annotations:       commandAnnotations("", recordActivity),
		Example:           commandExamples("workledger plan show PLAN_ID", "workledger plan retry PLAN_ID --only failed --confirm PLAN_ID --json"),
		ValidArgsFunction: a.completePlanIDs,
		Use:               "retry <plan-id>",
		Short:             "Retry saved ready plan items",
		Args:              cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			mode := a.outputMode(cmd)
			if only != "failed" && only != "uncertain" {
				return a.fail(mode, 2, "validation_error", "plan retry requires --only failed or --only uncertain", nil)
			}

			effective, store, cleanup, err := a.loadStore(mode, true, "plan retry")
			if err != nil {
				return err
			}
			defer cleanup()

			planID := args[0]
			service := reconcile.NewService(store)

			reporter, err := a.progressReporter(progressMode)
			if err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}
			result, err := service.RetryPlan(cmd.Context(), effective, planID, only, a.applyOptions(cmd, mode, confirm, reporter))
			return a.completePlanExecution(mode, result, err)
		},
	}

	cmd.Flags().StringVar(&only, "only", "", "Retry scope: failed or uncertain")
	cmd.Flags().StringVar(&confirm, "confirm", "", "Confirm the exact saved plan ID for remote cleanup")
	cmd.Flags().StringVar(&progressMode, "progress", string(progress.ModeAuto), "Progress mode: auto, bar, plain, or off")
	return cmd
}

func resolveJiraDataInstanceName(effective config.EffectiveConfig, name string) (string, error) {
	resolved, _, err := config.ResolveJiraDataInstance(effective, name)
	return resolved, err
}

func resolveJiraCloudInstanceName(effective config.EffectiveConfig, name string) (string, error) {
	resolved, _, err := config.ResolveJiraCloudInstance(effective, name)
	return resolved, err
}

func resolveTotalsRouteProfileAdapter(effective config.EffectiveConfig, adapter, instance string) (string, error) {
	switch adapter {
	case "jira-cloud", "jira-data-center":
		return adapter, nil
	case "":
	case "clockify":
		return "", errors.New("--route-profile is supported only for jira-cloud and jira-data-center totals")
	default:
		return "", errors.New("--route-profile is supported only for jira-cloud and jira-data-center totals")
	}

	if strings.TrimSpace(instance) == "" {
		return "", errors.New("--route-profile requires --adapter jira-cloud or jira-data-center, or --instance <name> for a configured Jira target")
	}

	hasJiraCloud := effective.File.JiraCloud != nil
	if hasJiraCloud {
		_, hasJiraCloud = effective.File.JiraCloud.Instances[instance]
	}
	hasJiraData := effective.File.JiraData != nil
	if hasJiraData {
		_, hasJiraData = effective.File.JiraData.Instances[instance]
	}

	switch {
	case hasJiraCloud && hasJiraData:
		return "", fmt.Errorf("instance %q exists in both jira_cloud and jira_data_center; use --adapter jira-cloud or --adapter jira-data-center", instance)
	case hasJiraCloud:
		return "jira-cloud", nil
	case hasJiraData:
		return "jira-data-center", nil
	case instance == config.ClockifyInstanceName:
		return "", errors.New("--route-profile is supported only for jira-cloud and jira-data-center totals")
	default:
		return "", fmt.Errorf("adapter instance %q is not configured", instance)
	}
}

func sortedSetKeys(values map[string]struct{}) []string {
	items := make([]string, 0, len(values))
	for value := range values {
		items = append(items, value)
	}
	sort.Strings(items)
	return items
}

func resolveReconcileDirection(pull, push bool) (string, error) {
	if pull && push {
		return "", errors.New("reconcile cannot combine --pull and --push")
	}
	if pull {
		return "pull", nil
	}
	return "push", nil
}

func reconcileSelectionAdapterFamilies(targets []reconcile.ReconcileTarget) []string {
	adapterSet := map[string]struct{}{}
	for _, target := range targets {
		adapterSet[target.AdapterFamily] = struct{}{}
	}
	return sortedSetKeys(adapterSet)
}

func (a *app) loadJiraDataTotalsRows(ctx context.Context, effective config.EffectiveConfig, instanceName string, windowFrom, windowTo time.Time, issuePrefixes []string, excludedIssues []string) ([]reconcilemodel.Row, error) {
	_, instance, err := config.ResolveJiraDataInstance(effective, instanceName)
	if err != nil {
		return nil, err
	}
	client := jiradcadapter.NewClient(instance.BaseURL, instance.Auth.Bearer.Token)
	user, err := client.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}

	jql := fmt.Sprintf("worklogAuthor = currentUser() AND worklogDate >= \"%s\" AND worklogDate <= \"%s\"", windowFrom.Format("2006-01-02"), windowTo.Format("2006-01-02"))
	issues, err := client.SearchIssues(ctx, jql, nil)
	if err != nil {
		return nil, err
	}

	excluded := toExactSet(excludedIssues)
	rows := make([]reconcilemodel.Row, 0)
	for _, issue := range issues {
		if _, skip := excluded[issue.Key]; skip {
			continue
		}
		worklogItems, err := client.ListIssueWorklogs(ctx, issue.Key)
		if err != nil {
			return nil, err
		}
		valid, _ := jiradcadapter.NormalizeIssueWorklogs(issue.Key, worklogItems, user, windowFrom, windowTo)
		for _, row := range valid {
			if matchesAnyIssuePrefix(row.IssueKey, issuePrefixes) {
				rows = append(rows, row)
			}
		}
	}
	return rows, nil
}

func (a *app) loadJiraCloudTotalsRows(ctx context.Context, effective config.EffectiveConfig, instanceName string, windowFrom, windowTo time.Time, issuePrefixes []string, excludedIssues []string) ([]reconcilemodel.Row, error) {
	_, instance, err := config.ResolveJiraCloudInstance(effective, instanceName)
	if err != nil {
		return nil, err
	}
	client := jiracloudadapter.NewClient(instance.BaseURL, instance.Auth.Email, instance.Auth.Token)
	user, err := client.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}

	jql := fmt.Sprintf("worklogAuthor = currentUser() AND worklogDate >= \"%s\" AND worklogDate <= \"%s\"", windowFrom.Format("2006-01-02"), windowTo.Format("2006-01-02"))
	issues, err := client.SearchIssues(ctx, jql, nil)
	if err != nil {
		return nil, err
	}

	excluded := toExactSet(excludedIssues)
	rows := make([]reconcilemodel.Row, 0)
	for _, issue := range issues {
		issueKey, issueRef, err := resolveJiraCloudTotalsIssueReference(ctx, client, issue)
		if err != nil {
			return nil, err
		}
		if _, skip := excluded[issueKey]; skip {
			continue
		}
		worklogItems, err := client.ListIssueWorklogs(ctx, issueRef)
		if err != nil {
			return nil, err
		}
		valid, _ := jiracloudadapter.NormalizeIssueWorklogs(issueKey, worklogItems, user, windowFrom, windowTo)
		for _, row := range valid {
			if matchesAnyIssuePrefix(row.IssueKey, issuePrefixes) {
				rows = append(rows, row)
			}
		}
	}
	return rows, nil
}

func toExactSet(values []string) map[string]struct{} {
	items := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		items[value] = struct{}{}
	}
	return items
}

func resolveJiraCloudTotalsIssueReference(ctx context.Context, client *jiracloudadapter.Client, issue jiracloudadapter.IssueBrief) (issueKey string, issueRef string, err error) {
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

func matchesAnyIssuePrefix(issueKey string, issuePrefixes []string) bool {
	for _, prefix := range issuePrefixes {
		if strings.HasPrefix(issueKey, prefix) {
			return true
		}
	}
	return false
}

func parsePlanWindow(cfg config.EffectiveConfig, today, yesterday, tomorrow, monday, tuesday, wednesday, thursday, friday, saturday, sunday, currentWeek, lastWeek, currentMonth, lastMonth bool, from, to string, weekOffset int, weekOffsetSet bool) (time.Time, time.Time, error) {
	return parsePlanWindowAt(cfg, today, yesterday, tomorrow, monday, tuesday, wednesday, thursday, friday, saturday, sunday, currentWeek, lastWeek, currentMonth, lastMonth, from, to, weekOffset, weekOffsetSet, time.Now)
}

func hasPlanWindowSelection(today, yesterday, tomorrow, monday, tuesday, wednesday, thursday, friday, saturday, sunday, currentWeek, lastWeek, currentMonth, lastMonth bool, from, to string) bool {
	return today || yesterday || tomorrow || monday || tuesday || wednesday || thursday || friday || saturday || sunday || currentWeek || lastWeek || currentMonth || lastMonth || from != "" || to != ""
}

func parsePlanWindowAt(cfg config.EffectiveConfig, today, yesterday, tomorrow, monday, tuesday, wednesday, thursday, friday, saturday, sunday, currentWeek, lastWeek, currentMonth, lastMonth bool, from, to string, weekOffset int, weekOffsetSet bool, now func() time.Time) (time.Time, time.Time, error) {
	windowStart, windowEnd, err := worklogs.ResolveDateWindowSelectionAt(cfg, worklogs.DateWindowSelection{
		Today:         today,
		Yesterday:     yesterday,
		Tomorrow:      tomorrow,
		Monday:        monday,
		Tuesday:       tuesday,
		Wednesday:     wednesday,
		Thursday:      thursday,
		Friday:        friday,
		Saturday:      saturday,
		Sunday:        sunday,
		CurrentWeek:   currentWeek,
		LastWeek:      lastWeek,
		CurrentMonth:  currentMonth,
		LastMonth:     lastMonth,
		From:          from,
		To:            to,
		WeekOffset:    weekOffset,
		WeekOffsetSet: weekOffsetSet,
	}, now)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	if windowStart == nil || windowEnd == nil {
		return time.Time{}, time.Time{}, errors.New("either --from and --to or exactly one of --today/--yesterday/--tomorrow/--mon/--tue/--wed/--thu/--fri/--sat/--sun/--current-week/--last-week/--current-month/--last-month is required")
	}
	return windowStart.UTC(), windowEnd.UTC(), nil
}

func filterPlanListEntriesByCreatedAt(items []reconcile.ListEntry, windowFrom, windowTo time.Time) []reconcile.ListEntry {
	filtered := make([]reconcile.ListEntry, 0, len(items))
	for _, item := range items {
		if item.CreatedAt.Before(windowFrom) || item.CreatedAt.After(windowTo) {
			continue
		}
		filtered = append(filtered, item)
	}
	return filtered
}

func filterPlanItemsByStatus(items []reconcile.PlanItem, status string) []reconcile.PlanItem {
	filtered := make([]reconcile.PlanItem, 0, len(items))
	for _, item := range items {
		if item.PlanStatus != status {
			continue
		}
		filtered = append(filtered, item)
	}
	return filtered
}

func renderPlanShowTable(w io.Writer, location *time.Location, items []reconcile.PlanItem) error {
	headers := []string{"TARGET", "PROFILE", "ISSUE", "WINDOW", "STATUS", "ACTION", "COMPARE", "LOCAL", "REMOTE", "MATCH", "CREATE", "DELETE", "EXECUTION"}
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		rows = append(rows, []string{
			planShowTargetValue(item),
			planShowProfileValue(item),
			item.TargetIssue,
			formatSavedPlanWindow(item.WindowFromUTC, item.WindowToUTC, location),
			item.PlanStatus,
			item.PlannedAction,
			item.ComparisonStatus,
			fmt.Sprint(item.LocalRowCount),
			fmt.Sprint(item.RemoteRowCount),
			planShowDiffMetricValue(item, item.InspectionSummary.MatchedRowCount),
			planShowDiffMetricValue(item, item.InspectionSummary.CreateRowCount),
			planShowDiffMetricValue(item, item.InspectionSummary.DeleteRowCount),
			item.ExecutionState,
		})
	}
	return renderTable(w, headers, rows)
}

func planShowTargetValue(item reconcile.PlanItem) string {
	if item.TargetAdapterInstance == "" {
		return item.TargetAdapterFamily
	}
	return item.TargetAdapterFamily + "/" + item.TargetAdapterInstance
}

func effectivePlanItemRouteProfile(item reconcile.PlanItem) string {
	profile := strings.TrimSpace(item.RouteProfile)
	if profile != "" {
		return profile
	}
	if item.PlanDirection == "push" && (item.TargetAdapterFamily == "jira-cloud" || item.TargetAdapterFamily == "jira-data-center") {
		return "default"
	}
	return ""
}

func planShowProfileValue(item reconcile.PlanItem) string {
	return displayOrDash(effectivePlanItemRouteProfile(item))
}

func planShowDiffMetricValue(item reconcile.PlanItem, value int) string {
	if !item.HasDiffMetrics() {
		return "-"
	}
	return fmt.Sprint(value)
}

func planJSON(plan reconcile.Plan, skippedTargets []reconcile.SkippedTarget, profileSummaries []reconcile.ReconcileProfileSummary) map[string]any {
	items := make([]map[string]any, 0, len(plan.Items))
	for _, item := range plan.Items {
		payload := make([]map[string]any, 0, len(item.Payload))
		for _, row := range item.Payload {
			payload = append(payload, map[string]any{
				"issue_key":        row.IssueKey,
				"started_at_utc":   row.StartedAtUTC.Format(time.RFC3339),
				"duration_seconds": row.DurationSeconds,
				"description":      row.Description,
				"source_row_id":    emptyToNil(row.SourceRowID),
			})
		}
		items = append(items, map[string]any{
			"id":                      item.ID,
			"issue_key":               item.IssueKey,
			"plan_direction":          item.PlanDirection,
			"target_adapter_family":   item.TargetAdapterFamily,
			"target_adapter_instance": emptyToNil(item.TargetAdapterInstance),
			"target_issue":            item.TargetIssue,
			"route_profile":           emptyToNil(effectivePlanItemRouteProfile(item)),
			"plan_status":             item.PlanStatus,
			"planned_action":          item.PlannedAction,
			"comparison_status":       item.ComparisonStatus,
			"reason_code":             item.ReasonCode,
			"reason_detail":           item.ReasonDetail,
			"local_row_count":         item.LocalRowCount,
			"local_total":             item.LocalTotal,
			"remote_row_count":        item.RemoteRowCount,
			"remote_total":            item.RemoteTotal,
			"inspection_summary":      item.InspectionSummary,
			"delivery_key":            item.DeliveryKey,
			"execution_state":         item.ExecutionState,
			"payload":                 payload,
		})
	}

	findings := make([]map[string]any, 0, len(plan.Findings))
	for _, finding := range plan.Findings {
		findings = append(findings, map[string]any{
			"id":            finding.ID,
			"source_row_id": finding.SourceRowID,
			"reason_code":   finding.ReasonCode,
			"reason_detail": finding.ReasonDetail,
			"payload":       finding.Payload,
		})
	}

	result := map[string]any{
		"plan_id":                    plan.ID,
		"plan_direction":             plan.Direction,
		"adapter_family":             plan.AdapterFamily,
		"adapter_families":           plan.AdapterFamilies,
		"target_instances":           plan.TargetInstances,
		"config_fingerprint":         plan.ConfigFingerprint,
		"window_from_utc":            plan.WindowFromUTC.Format(time.RFC3339),
		"window_to_utc":              plan.WindowToUTC.Format(time.RFC3339),
		"created_at":                 plan.CreatedAt.Format(time.RFC3339),
		"planning_status":            plan.PlanningStatus,
		"execution_state":            plan.ExecutionState,
		"applied_at":                 plan.AppliedAt,
		"skipped_unassigned_count":   plan.SkippedUnassignedCount,
		"skipped_unassigned_seconds": plan.SkippedUnassignedSeconds,
		"summary":                    map[string]any{"total_items": len(plan.Items), "actionable_items": countPlanItemsByStatus(plan.Items, "ready"), "open_items": countOpenPlanItems(plan.Items), "succeeded_items": countPlanItemsByExecutionState(plan.Items, "succeeded"), "skipped_items": countPlanItemsByStatus(plan.Items, "skipped"), "invalid_findings": len(plan.Findings)},
		"skipped_targets":            reconcileSkippedTargetsDetails(skippedTargets),
		"items":                      items,
		"findings":                   findings,
	}
	if len(profileSummaries) > 0 {
		result["profile_breakdown"] = reconcileProfileBreakdownJSON(profileSummaries)
	}
	return result
}

func planListJSON(items []reconcile.ListEntry) []map[string]any {
	rows := make([]map[string]any, 0, len(items))
	for _, item := range items {
		rows = append(rows, map[string]any{
			"plan_id":          item.ID,
			"plan_direction":   item.Direction,
			"adapter_family":   item.AdapterFamily,
			"adapter_families": item.AdapterFamilies,
			"target_instances": item.TargetInstances,
			"created_at":       item.CreatedAt.Format(time.RFC3339),
			"planning_status":  item.PlanningStatus,
			"execution_state":  item.ExecutionState,
			"total_items":      item.TotalItems,
			"actionable_items": item.ActionableItems,
			"open_items":       item.OpenItems,
			"succeeded_items":  item.SucceededItems,
		})
	}
	return rows
}

func reconcileSkippedTargetsDetails(skippedTargets []reconcile.SkippedTarget) []map[string]any {
	details := make([]map[string]any, 0, len(skippedTargets))
	for _, target := range skippedTargets {
		details = append(details, map[string]any{
			"target_adapter_family":   target.AdapterFamily,
			"target_adapter_instance": target.Instance,
			"reason":                  target.Reason,
		})
	}
	return details
}

func reconcileNoPlanJSON(result reconcile.ReconcileNoPlanResult, skippedTargets []reconcile.SkippedTarget) map[string]any {
	payload := map[string]any{
		"skipped_unassigned_count":   result.SkippedUnassignedCount,
		"skipped_unassigned_seconds": result.SkippedUnassignedSeconds,
		"plan_created":               false,
		"reason":                     result.Reason,
		"adapter_family":             result.AdapterFamily,
		"adapter_families":           result.AdapterFamilies,
		"route_profile":              emptyToNil(result.RouteProfile),
		"window_from_utc":            result.WindowFromUTC.Format(time.RFC3339),
		"window_to_utc":              result.WindowToUTC.Format(time.RFC3339),
		"resolved_target_instances":  result.ResolvedTargetInstances,
		"matched_scope_count":        result.MatchedScopeCount,
		"actionable_scope_count":     result.ActionableScopeCount,
		"skipped_targets":            reconcileSkippedTargetsDetails(skippedTargets),
	}
	if len(result.ProfileSummaries) > 0 {
		payload["profile_breakdown"] = reconcileProfileBreakdownJSON(result.ProfileSummaries)
	}
	return payload
}

func renderReconcileNoPlanTable(w io.Writer, result reconcile.ReconcileNoPlanResult, location *time.Location) error {
	if err := renderTable(w,
		[]string{"PLAN_CREATED", "REASON", "ADAPTERS", "ROUTE_PROFILE", "WINDOW", "RESOLVED_TARGET_INSTANCES", "MATCHED_SCOPES", "ACTIONABLE_SCOPES"},
		[][]string{{
			"false",
			result.Reason,
			joinOrDash(result.AdapterFamilies),
			displayOrDash(result.RouteProfile),
			formatSavedPlanWindow(result.WindowFromUTC, result.WindowToUTC, location),
			joinOrDash(result.ResolvedTargetInstances),
			fmt.Sprint(result.MatchedScopeCount),
			fmt.Sprint(result.ActionableScopeCount),
		}},
	); err != nil {
		return err
	}
	return renderReconcileProfileBreakdownTable(w, result.ProfileSummaries)
}

func renderReconcileSkippedTargetsTable(w io.Writer, skippedTargets []reconcile.SkippedTarget) error {
	if len(skippedTargets) == 0 {
		return nil
	}

	rows := make([][]string, 0, len(skippedTargets))
	for _, target := range skippedTargets {
		rows = append(rows, []string{target.AdapterFamily, target.Instance, target.Reason})
	}

	if _, err := fmt.Fprintln(w); err != nil {
		return err
	}
	return renderTable(w, []string{"SKIPPED_ADAPTER", "SKIPPED_INSTANCE", "REASON"}, rows)
}

func renderReconcileProfileBreakdownTable(w io.Writer, summaries []reconcile.ReconcileProfileSummary) error {
	if _, plain := w.(plainOutput); plain || len(summaries) == 0 {
		return nil
	}

	rows := make([][]string, 0, len(summaries))
	for _, summary := range summaries {
		rows = append(rows, []string{
			summary.AdapterFamily,
			displayOrDash(summary.RouteProfile),
			joinOrDash(summary.ResolvedTargetInstances),
			fmt.Sprint(summary.ScopeCount),
			fmt.Sprint(summary.ActionableScopeCount),
			strconv.FormatBool(summary.PlanCreated),
			displayOrDash(summary.Reason),
		})
	}

	if _, err := fmt.Fprintln(w); err != nil {
		return err
	}
	return renderTable(w, []string{"PROFILE_ADAPTER", "PROFILE", "TARGET_INSTANCES", "SCOPES", "ACTIONABLE", "PLAN_CREATED", "REASON"}, rows)
}

func renderReconcilePlanNextSteps(w io.Writer, plan reconcile.Plan) error {
	if countPlanItemsByStatus(plan.Items, "ready") == 0 {
		_, err := fmt.Fprintf(w, "\nNext:\n  workledger plan show %s --all\n", plan.ID)
		return err
	}
	_, err := fmt.Fprintf(w, "\nNext:\n  workledger plan show %s\n", plan.ID)
	if err != nil {
		return err
	}
	confirm := ""
	for _, item := range plan.Items {
		if item.PlanDirection == "push" && item.PlanStatus == "ready" && (item.PlannedAction == "replace" || item.PlannedAction == "delete") {
			confirm = " --confirm " + plan.ID
			break
		}
	}
	_, err = fmt.Fprintf(w, "  workledger plan apply %s%s\n", plan.ID, confirm)
	return err
}

func formatSavedPlanWindow(fromUTC, toUTC time.Time, location *time.Location) string {
	return fmt.Sprintf("%s - %s", fromUTC.In(location).Format("2006-01-02"), toUTC.In(location).Format("2006-01-02"))
}

func countPlanItemsByStatus(items []reconcile.PlanItem, status string) int {
	count := 0
	for _, item := range items {
		if item.PlanStatus == status {
			count++
		}
	}
	return count
}

func countPlanItemsByExecutionState(items []reconcile.PlanItem, state string) int {
	count := 0
	for _, item := range items {
		if item.PlanStatus == "ready" && item.ExecutionState == state {
			count++
		}
	}
	return count
}

func countOpenPlanItems(items []reconcile.PlanItem) int {
	return countPlanItemsByStatus(items, "ready") - countPlanItemsByExecutionState(items, "succeeded")
}

func hasPlanItemsWithStatus(items []reconcile.PlanItem, status string) bool {
	for _, item := range items {
		if item.PlanStatus == status {
			return true
		}
	}
	return false
}

func joinOrDash(items []string) string {
	if len(items) == 0 {
		return "-"
	}
	return strings.Join(items, ",")
}

func displayOrDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}

func reconcileProfileBreakdownJSON(summaries []reconcile.ReconcileProfileSummary) []map[string]any {
	rows := make([]map[string]any, 0, len(summaries))
	for _, summary := range summaries {
		rows = append(rows, map[string]any{
			"adapter_family":            summary.AdapterFamily,
			"route_profile":             summary.RouteProfile,
			"resolved_target_instances": summary.ResolvedTargetInstances,
			"scope_count":               summary.ScopeCount,
			"actionable_scope_count":    summary.ActionableScopeCount,
			"plan_created":              summary.PlanCreated,
			"reason":                    emptyToNil(summary.Reason),
		})
	}
	return rows
}

func (a *app) loadStore(mode string, requireWrite bool, operation string, checkNew ...func(config.EffectiveConfig, *sqlitestore.Store) error) (config.EffectiveConfig, *sqlitestore.Store, func(), error) {
	effective, err := config.LoadEffective()
	if err != nil {

		var validationErr config.ValidationErrors
		if errors.As(err, &validationErr) {
			return config.EffectiveConfig{}, nil, nil, a.fail(mode, 2, "validation_error", "config validation failed", validationErr.Issues)
		}
		return config.EffectiveConfig{}, nil, nil, a.fail(mode, 1, "unexpected_error", err.Error(), nil)
	}

	if requireWrite {
		if err := sqlitestore.CheckWritable(effective.SQLitePath, operation); err != nil {
			var storageErr *sqlitestore.WritableError
			if errors.As(err, &storageErr) {
				return config.EffectiveConfig{}, nil, nil, a.failLocalStorageNotWritable(mode, storageErr)
			}
			return config.EffectiveConfig{}, nil, nil, a.fail(mode, 1, "unexpected_error", err.Error(), nil)
		}
	}

	openStore := sqlitestore.OpenExistingReadOnly
	if requireWrite {
		openStore = sqlitestore.OpenExisting
	}
	store, err := openStore(effective.SQLitePath)
	if errors.Is(err, os.ErrNotExist) && effective.UsesDefaultLedger {
		if requireWrite {
			for _, check := range checkNew {
				empty, err := sqlitestore.OpenEmpty()
				if err != nil {
					return config.EffectiveConfig{}, nil, nil, a.fail(mode, 1, "unexpected_error", err.Error(), nil)
				}
				err = check(effective, empty)
				_ = empty.Close()
				if err != nil {
					return config.EffectiveConfig{}, nil, nil, err
				}
			}
			store, err = sqlitestore.Provision(effective.SQLitePath)
		} else {
			store, err = sqlitestore.OpenEmpty()
		}
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return config.EffectiveConfig{}, nil, nil, a.failSQLiteStoreNotReady(mode)
		}
		var storeErr *sqlitestore.OpenExistingError
		if errors.As(err, &storeErr) {
			switch storeErr.Kind {
			case sqlitestore.OpenExistingErrorSchemaMismatch:
				return config.EffectiveConfig{}, nil, nil, a.failSQLiteStoreSchemaMismatch(mode)
			case sqlitestore.OpenExistingErrorCorrupt, sqlitestore.OpenExistingErrorIncompatible:
				return config.EffectiveConfig{}, nil, nil, a.failUnrecoverableSQLite(mode, storeErr.Path)
			}
		}
		return config.EffectiveConfig{}, nil, nil, a.fail(mode, 1, "unexpected_error", err.Error(), nil)
	}

	return effective, store, func() { _ = store.Close() }, nil
}

func (a *app) loadService(mode string, requireWrite bool, operation string) (config.EffectiveConfig, *worklogs.Service, func(), error) {
	effective, store, cleanup, err := a.loadStore(mode, requireWrite, operation)
	if err != nil {
		return config.EffectiveConfig{}, nil, nil, err
	}
	return effective, worklogs.NewService(store), cleanup, nil
}

func (a *app) handleWorklogError(mode string, cfg config.EffectiveConfig, err error) error {
	switch {
	case errors.Is(err, worklogs.ErrNotFound):
		return a.fail(mode, 4, "not_found", "worklog not found", nil)
	case errors.Is(err, worklogs.ErrValidation), errors.Is(err, worklogs.ErrConflict):
		var validationErr worklogs.ValidationError
		if errors.As(err, &validationErr) {
			for _, issue := range validationErr.Issues {
				if issue.Field == "metadata" || strings.HasSuffix(issue.Field, ".metadata") {
					return a.worklogMetadataInputError(mode, fmt.Errorf("%s %s", issue.Field, issue.Message))
				}
			}
			details := any(validationErr.Issues)
			if validationErr.Conflict != nil {
				return a.fail(mode, 5, "conflict", err.Error(), validationErr.Conflict)
			}
			return a.fail(mode, 2, "validation_error", err.Error(), details)
		}
		if errors.Is(err, worklogs.ErrConflict) || errors.Is(err, worklogs.ErrPlacementChanged) {
			return a.fail(mode, 5, "conflict", err.Error(), nil)
		}
		return a.fail(mode, 2, "validation_error", err.Error(), nil)
	default:
		return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
	}
}

func (a *app) handleIssuesError(mode string, err error) error {
	switch {
	case errors.Is(err, worklogs.ErrIssueMetadataNotFound):
		return a.fail(mode, 4, "not_found", "issue not found", nil)
	case errors.Is(err, worklogs.ErrValidation):
		var validationErr worklogs.ValidationError
		if errors.As(err, &validationErr) {
			return a.fail(mode, 2, "validation_error", err.Error(), validationErr.Issues)
		}
		return a.fail(mode, 2, "validation_error", err.Error(), nil)
	default:
		return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
	}
}

func (a *app) handleClockifyError(mode string, err error) error {
	var requestErr *clockifyadapter.RequestError
	if errors.As(err, &requestErr) {
		if requestErr.StatusCode == 401 || requestErr.StatusCode == 403 {
			return a.fail(mode, 3, "auth_error", err.Error(), nil)
		}
		return a.fail(mode, 1, "external_error", err.Error(), nil)
	}
	return a.fail(mode, 1, "external_error", err.Error(), nil)
}

func classifyJiraRequestError(err error) (exitCode int, reason, message string) {
	var cloud *jiracloudadapter.RequestError
	var dataCenter *jiradcadapter.RequestError
	var status int
	var adapter, notFound, remoteMessage string
	switch {
	case errors.As(err, &cloud):
		status, adapter, notFound, remoteMessage = cloud.StatusCode, "jira cloud", "jira cloud resource not found", cloud.Error()
	case errors.As(err, &dataCenter):
		status, adapter, notFound, remoteMessage = dataCenter.StatusCode, "jira data center", err.Error(), dataCenter.Error()
	default:
		return 0, "", ""
	}
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return 3, "auth_error", adapter + " authentication failed"
	case http.StatusNotFound:
		return 4, "not_found", notFound
	default:
		return 1, "remote_error", remoteMessage
	}
}

func (a *app) handleJiraError(mode string, err error) error {
	if code, reason, message := classifyJiraRequestError(err); code != 0 {
		return a.fail(mode, code, reason, message, nil)
	}
	return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
}

func (a *app) handleReconcileAdapterError(mode, adapter string, err error) error {
	var clockifyErr *clockifyadapter.RequestError
	if errors.As(err, &clockifyErr) {
		return a.handleClockifyError(mode, err)
	}
	if code, reason, message := classifyJiraRequestError(err); code != 0 {
		return a.fail(mode, code, reason, message, nil)
	}
	_ = adapter
	return a.fail(mode, 2, "validation_error", err.Error(), nil)
}

func (a *app) renderTotalsJSON(adapter, instance, routeProfile string, today, yesterday, tomorrow, monday, tuesday, wednesday, thursday, friday, saturday, sunday, currentWeek, lastWeek, currentMonth, lastMonth bool, from, to string, weekOffset int, weekOffsetSet bool, cfg config.EffectiveConfig, windowFromUTC, windowToUTC time.Time, result totals.Result) error {
	rawFilters := map[string]any{
		"adapter":       emptyToNil(adapter),
		"today":         today,
		"yesterday":     yesterday,
		"tomorrow":      tomorrow,
		"mon":           monday,
		"tue":           tuesday,
		"wed":           wednesday,
		"thu":           thursday,
		"fri":           friday,
		"sat":           saturday,
		"sun":           sunday,
		"current_week":  currentWeek,
		"last_week":     lastWeek,
		"current_month": currentMonth,
		"last_month":    lastMonth,
		"from":          emptyToNil(from),
		"to":            emptyToNil(to),
	}
	if weekOffsetSet {
		rawFilters["week_offset"] = weekOffset
	} else {
		rawFilters["week_offset"] = nil
	}
	effectiveFilters := map[string]any{
		"adapter":  emptyToNil(adapter),
		"from":     windowFromUTC.In(cfg.Location).Format(time.RFC3339),
		"to":       windowToUTC.In(cfg.Location).Format(time.RFC3339),
		"timezone": cfg.TimezoneName,
	}
	if adapter == "jira-data-center" || adapter == "jira-cloud" || adapter == "clockify" {
		rawFilters["instance"] = emptyToNil(instance)
		effectiveFilters["instance"] = instance
	}
	if routeProfile != "" {
		rawFilters["route_profile"] = routeProfile
		effectiveFilters["route_profile"] = routeProfile
	}

	days := make([]map[string]any, 0, len(result.Days))
	for _, day := range result.Days {
		days = append(days, map[string]any{
			"date":                 day.Date,
			"state":                day.State,
			"local_total_seconds":  day.LocalTotalSeconds,
			"remote_total_seconds": day.RemoteTotalSeconds,
			"delta_seconds":        day.DeltaSeconds,
		})
	}

	return a.writeJSON(map[string]any{
		"filters": map[string]any{
			"raw":       rawFilters,
			"effective": effectiveFilters,
		},
		"summary": totalsSummaryJSON(result),
		"days":    days,
	})
}

func (a *app) renderAllTotalsJSON(cfg config.EffectiveConfig, windowFromUTC, windowToUTC time.Time, items []totalsCollectionItem) error {
	rows := make([]map[string]any, 0, len(items))
	for _, item := range items {
		entry := map[string]any{
			"adapter":  item.Adapter,
			"instance": emptyToNil(item.Instance),
			"from":     windowFromUTC.In(cfg.Location).Format(time.RFC3339),
			"to":       windowToUTC.In(cfg.Location).Format(time.RFC3339),
			"timezone": cfg.TimezoneName,
		}
		if item.Result != nil {
			entry["summary"] = totalsSummaryJSON(*item.Result)
			entry["days"] = totalsDaysJSON(item.Result.Days)
		} else {
			entry["status"] = item.Status
			entry["message"] = item.Message
		}
		rows = append(rows, entry)
	}
	return a.writeJSON(map[string]any{"items": rows})
}

func (a *app) renderTotalsTable(adapter, instance, routeProfile string, details bool, cfg config.EffectiveConfig, windowFromUTC, windowToUTC time.Time, result totals.Result) error {
	rows := make([][]string, 0, len(result.Days)+1)
	if details {
		for _, day := range result.Days {
			rows = append(rows, []string{
				day.Date,
				humanDuration(day.LocalTotalSeconds),
				humanDuration(day.RemoteTotalSeconds),
				signedHumanDuration(day.DeltaSeconds),
				day.State,
			})
		}
	}
	rows = append(rows, []string{
		"TOTAL",
		humanDuration(result.LocalTotalSeconds),
		humanDuration(result.RemoteTotalSeconds),
		signedHumanDuration(result.DeltaSeconds),
		result.State,
	})
	if err := renderTable(a.stdout, []string{"DATE", "LOCAL", "REMOTE", "DELTA", "STATE"}, rows); err != nil {
		return err
	}
	if _, plain := a.stdout.(plainOutput); plain {
		return nil
	}
	footer := fmt.Sprintf(
		"\nfrom=%s to=%s timezone=%s",
		windowFromUTC.In(cfg.Location).Format(time.RFC3339),
		windowToUTC.In(cfg.Location).Format(time.RFC3339),
		cfg.TimezoneName,
	)
	if adapter != "" {
		footer = fmt.Sprintf(
			"\nadapter=%s from=%s to=%s timezone=%s",
			adapter,
			windowFromUTC.In(cfg.Location).Format(time.RFC3339),
			windowToUTC.In(cfg.Location).Format(time.RFC3339),
			cfg.TimezoneName,
		)
		if adapter == "jira-data-center" || adapter == "jira-cloud" || adapter == "clockify" {
			footer += fmt.Sprintf(" instance=%s", instance)
		}
		if routeProfile != "" {
			footer += fmt.Sprintf(" route_profile=%s", routeProfile)
		}
	}
	footer += fmt.Sprintf(" state=%s\n", result.State)
	_, err := fmt.Fprint(a.stdout, footer)
	return err
}

func (a *app) renderAllTotalsTable(cfg config.EffectiveConfig, windowFromUTC, windowToUTC time.Time, items []totalsCollectionItem) error {
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		instance := firstNonEmpty(item.Display, item.Instance)
		if item.Adapter == "clockify" {
			instance = item.Instance
		}
		localTotal := ""
		remoteTotal := ""
		delta := ""
		state := ""
		if item.Result != nil {
			localTotal = humanDuration(item.Result.LocalTotalSeconds)
			remoteTotal = humanDuration(item.Result.RemoteTotalSeconds)
			delta = signedHumanDuration(item.Result.DeltaSeconds)
			state = item.Result.State
		} else if item.LocalResult != nil {
			localTotal = humanDuration(item.LocalResult.LocalTotalSeconds)
			state = item.Status
		} else {
			state = item.Status
		}
		rows = append(rows, []string{
			item.Adapter,
			displayOrDash(instance),
			windowFromUTC.In(cfg.Location).Format(time.RFC3339),
			windowToUTC.In(cfg.Location).Format(time.RFC3339),
			cfg.TimezoneName,
			localTotal,
			remoteTotal,
			delta,
			state,
		})
	}
	return renderTable(a.stdout, []string{"ADAPTER", "INSTANCE", "FROM", "TO", "TIMEZONE", "LOCAL", "REMOTE", "DELTA", "STATE"}, rows)
}

func singleLineTableCell(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

func totalsSummaryJSON(result totals.Result) map[string]any {
	return map[string]any{
		"state":                         result.State,
		"local_total_seconds":           result.LocalTotalSeconds,
		"remote_total_seconds":          result.RemoteTotalSeconds,
		"delta_seconds":                 result.DeltaSeconds,
		"running_remote_entry_detected": result.RunningRemoteEntryDetected,
	}
}

func totalsDaysJSON(days []totals.DayResult) []map[string]any {
	items := make([]map[string]any, 0, len(days))
	for _, day := range days {
		items = append(items, map[string]any{
			"date":                 day.Date,
			"state":                day.State,
			"local_total_seconds":  day.LocalTotalSeconds,
			"remote_total_seconds": day.RemoteTotalSeconds,
			"delta_seconds":        day.DeltaSeconds,
		})
	}
	return items
}

func (a *app) renderIssuesListJSON(raw worklogs.ListFilters, effective worklogs.EffectiveFilters, items []worklogs.IssueMetadata, location *time.Location, search, epic string) error {
	payload := map[string]any{
		"filters": selectorFiltersJSON(raw, effective, location),
	}

	records := make([]map[string]any, 0, len(items))
	for _, item := range items {
		records = append(records, issueRecordJSON(item))
	}
	payload["filters"].(map[string]any)["search"] = emptyToNil(search)
	payload["filters"].(map[string]any)["epic"] = emptyToNil(epic)
	payload["summary"] = issueSummaryJSON(worklogs.SummarizeIssues(items))
	payload["items"] = records
	payload["total"] = len(records)
	return a.writeJSON(payload)
}

func (a *app) renderListJSON(cfg config.EffectiveConfig, raw worklogs.ListFilters, effective worklogs.EffectiveFilters, active []worklogs.LocalWorklog) error {
	payload := map[string]any{
		"filters": map[string]any{
			"raw": map[string]any{
				"unassigned":    raw.Unassigned,
				"issue":         emptyToNil(raw.Issue),
				"issue_prefix":  emptyToNil(raw.IssuePrefix),
				"epic":          raw.Epic,
				"today":         raw.Today,
				"yesterday":     raw.Yesterday,
				"tomorrow":      raw.Tomorrow,
				"mon":           raw.Monday,
				"tue":           raw.Tuesday,
				"wed":           raw.Wednesday,
				"thu":           raw.Thursday,
				"fri":           raw.Friday,
				"sat":           raw.Saturday,
				"sun":           raw.Sunday,
				"current_week":  raw.CurrentWeek,
				"last_week":     raw.LastWeek,
				"current_month": raw.CurrentMonth,
				"last_month":    raw.LastMonth,
				"from":          emptyToNil(raw.From),
				"to":            emptyToNil(raw.To),
				"week_offset":   rawWeekOffsetJSON(raw.WeekOffset, raw.WeekOffsetSet),
				"fields":        raw.Fields,
			},
			"effective": map[string]any{
				"unassigned": effective.Unassigned,
				"fields":     nilIfEmpty(effective.Fields),
				"timezone":   effective.Timezone,
			},
		},
	}
	if effective.IssueKey != nil {
		payload["filters"].(map[string]any)["effective"].(map[string]any)["issue_key"] = *effective.IssueKey
	}
	if effective.IssuePrefix != nil {
		payload["filters"].(map[string]any)["effective"].(map[string]any)["issue_prefix"] = *effective.IssuePrefix
	}
	if effective.Epic != nil {
		payload["filters"].(map[string]any)["effective"].(map[string]any)["epic"] = *effective.Epic
	}
	if effective.From != nil {
		payload["filters"].(map[string]any)["effective"].(map[string]any)["from"] = effective.From.In(cfg.Location).Format(time.RFC3339)
	}
	if effective.To != nil {
		payload["filters"].(map[string]any)["effective"].(map[string]any)["to"] = effective.To.In(cfg.Location).Format(time.RFC3339)
	}

	items := make([]map[string]any, 0, len(active))
	for _, item := range active {
		record := worklogRecordJSON(item, cfg.Location)
		if len(effective.Fields) > 0 {
			record = filterRecord(record, effective.Fields)
			if slices.Contains(effective.Fields, "metadata") {
				delete(record, "metadata")
				includeWorklogMetadata(record, item.Metadata)
			}
		}
		items = append(items, record)
	}
	payload["items"] = items
	payload["total"] = len(items)
	return a.writeJSON(payload)
}

func (a *app) renderSearchJSON(cfg config.EffectiveConfig, rawQuery string, raw worklogs.ListFilters, effective worklogs.EffectiveFilters, normalizedQuery string, active []worklogs.LocalWorklog) error {
	payload := map[string]any{
		"filters": map[string]any{
			"raw": map[string]any{
				"query":         rawQuery,
				"issue":         emptyToNil(raw.Issue),
				"issue_prefix":  emptyToNil(raw.IssuePrefix),
				"today":         raw.Today,
				"yesterday":     raw.Yesterday,
				"tomorrow":      raw.Tomorrow,
				"mon":           raw.Monday,
				"tue":           raw.Tuesday,
				"wed":           raw.Wednesday,
				"thu":           raw.Thursday,
				"fri":           raw.Friday,
				"sat":           raw.Saturday,
				"sun":           raw.Sunday,
				"current_week":  raw.CurrentWeek,
				"last_week":     raw.LastWeek,
				"current_month": raw.CurrentMonth,
				"last_month":    raw.LastMonth,
				"from":          emptyToNil(raw.From),
				"to":            emptyToNil(raw.To),
				"week_offset":   rawWeekOffsetJSON(raw.WeekOffset, raw.WeekOffsetSet),
				"fields":        raw.Fields,
			},
			"effective": map[string]any{
				"query":    normalizedQuery,
				"fields":   nilIfEmpty(effective.Fields),
				"timezone": effective.Timezone,
			},
		},
	}
	if effective.IssueKey != nil {
		payload["filters"].(map[string]any)["effective"].(map[string]any)["issue_key"] = *effective.IssueKey
	}
	if effective.IssuePrefix != nil {
		payload["filters"].(map[string]any)["effective"].(map[string]any)["issue_prefix"] = *effective.IssuePrefix
	}
	if effective.From != nil {
		payload["filters"].(map[string]any)["effective"].(map[string]any)["from"] = effective.From.In(cfg.Location).Format(time.RFC3339)
	}
	if effective.To != nil {
		payload["filters"].(map[string]any)["effective"].(map[string]any)["to"] = effective.To.In(cfg.Location).Format(time.RFC3339)
	}

	items := make([]map[string]any, 0, len(active))
	for _, item := range active {
		record := worklogRecordJSON(item, cfg.Location)
		if len(effective.Fields) > 0 {
			record = filterRecord(record, effective.Fields)
			if slices.Contains(effective.Fields, "metadata") {
				delete(record, "metadata")
				includeWorklogMetadata(record, item.Metadata)
			}
		}
		items = append(items, record)
	}
	payload["items"] = items
	payload["total"] = len(items)
	return a.writeJSON(payload)
}

func (a *app) renderContextJSON(raw worklogs.ContextInput, result worklogs.ContextResult, location *time.Location) error {
	filters := map[string]any{
		"raw": map[string]any{
			"issue":         nilIfEmpty(raw.Issues),
			"today":         raw.Today,
			"yesterday":     raw.Yesterday,
			"tomorrow":      raw.Tomorrow,
			"mon":           raw.Monday,
			"tue":           raw.Tuesday,
			"wed":           raw.Wednesday,
			"thu":           raw.Thursday,
			"fri":           raw.Friday,
			"sat":           raw.Saturday,
			"sun":           raw.Sunday,
			"current_week":  raw.CurrentWeek,
			"last_week":     raw.LastWeek,
			"current_month": raw.CurrentMonth,
			"last_month":    raw.LastMonth,
			"from":          emptyToNil(raw.From),
			"to":            emptyToNil(raw.To),
			"week_offset":   rawWeekOffsetJSON(raw.WeekOffset, raw.WeekOffsetSet),
			"day_start":     emptyToNil(raw.DayStart),
			"day_end":       emptyToNil(raw.DayEnd),
			"lunch":         emptyToNil(raw.Lunch),
			"no_lunch":      raw.NoLunch,
		},
		"effective": map[string]any{
			"timezone": result.Filters.Timezone,
		},
	}
	if result.Filters.From != nil {
		filters["effective"].(map[string]any)["from"] = result.Filters.From.In(location).Format(time.RFC3339)
	}
	if result.Filters.To != nil {
		filters["effective"].(map[string]any)["to"] = result.Filters.To.In(location).Format(time.RFC3339)
	}

	planningIssues := make([]map[string]any, 0, len(result.Planning.Issues))
	for _, item := range result.Planning.Issues {
		planningIssues = append(planningIssues, map[string]any{
			"issue_key":            item.IssueKey,
			"title":                emptyToNil(item.Title),
			"max_estimate_seconds": int64PtrToAny(item.MaxEstimateSeconds),
		})
	}

	days := make([]map[string]any, 0, len(result.Days))
	for _, day := range result.Days {
		dayWorklogs := make([]map[string]any, 0, len(day.Worklogs))
		for _, worklog := range day.Worklogs {
			dayWorklogs = append(dayWorklogs, worklogRecordJSON(worklog, location))
		}
		freeSlots := make([]map[string]any, 0, len(day.FreeSlots))
		for _, slot := range day.FreeSlots {
			freeSlots = append(freeSlots, map[string]any{
				"start":            slot.Start.Format(time.RFC3339),
				"end":              slot.End.Format(time.RFC3339),
				"duration_seconds": slot.DurationSeconds,
			})
		}
		collisions := make([]map[string]any, 0, len(day.Collisions))
		for _, collision := range day.Collisions {
			collisions = append(collisions, map[string]any{
				"start":       collision.Start.Format(time.RFC3339),
				"end":         collision.End.Format(time.RFC3339),
				"worklog_ids": collision.WorklogIDs,
			})
		}
		days = append(days, map[string]any{
			"date":                day.Date,
			"worklogs":            dayWorklogs,
			"booked_seconds":      day.BookedSeconds,
			"until_quota_seconds": day.UntilQuotaSeconds,
			"free_slots":          freeSlots,
			"collisions":          collisions,
		})
	}

	settings := map[string]any{
		"timezone":                    result.Settings.Timezone,
		"day_start":                   result.Settings.DayStart,
		"day_end":                     result.Settings.DayEnd,
		"daily_minimum_quota_seconds": result.Settings.DailyMinimumQuotaSeconds,
		"lunch":                       nil,
	}
	if result.Settings.Lunch != nil {
		settings["lunch"] = map[string]any{
			"start": result.Settings.Lunch.Start,
			"end":   result.Settings.Lunch.End,
		}
	}

	return a.writeJSON(map[string]any{
		"filters":  filters,
		"settings": settings,
		"planning": map[string]any{
			"issue_order":              result.Planning.IssueOrder,
			"issues":                   planningIssues,
			"minimum_duration_seconds": result.Planning.MinimumDurationSeconds,
			"payload_contract":         result.Planning.PayloadContract,
			"payload_features":         result.Planning.PayloadFeatures,
			"slot_order":               result.Planning.SlotOrder,
		},
		"summary": map[string]any{
			"day_count":           result.Summary.DayCount,
			"worklog_count":       result.Summary.WorklogCount,
			"booked_seconds":      result.Summary.BookedSeconds,
			"until_quota_seconds": result.Summary.UntilQuotaSeconds,
			"collision_count":     result.Summary.CollisionCount,
		},
		"days": days,
	})
}

func (a *app) renderDeleteBatchJSON(raw worklogs.DeleteFilters, result worklogs.DeleteBatchResult, location *time.Location) error {
	filters := deleteSelectorFiltersJSON(raw, result.Filters, location)
	if result.DryRun {
		items := make([]map[string]any, 0, len(result.Items))
		for _, item := range result.Items {
			record := worklogRecordJSON(item, location)
			record["created_at"] = item.CreatedAt.UTC().Format(time.RFC3339)
			record["delete_preview"] = true
			items = append(items, record)
		}
		return a.writeJSON(map[string]any{
			"filters": filters,
			"dry_run": true,
			"matched": len(items),
			"items":   items,
		})
	}

	items := make([]map[string]any, 0, len(result.Deleted))
	for _, item := range result.Deleted {
		items = append(items, map[string]any{"id": item.ID, "trash_id": item.TrashID})
	}
	return a.writeJSON(map[string]any{
		"filters":       filters,
		"dry_run":       false,
		"deleted_count": len(result.Deleted),
		"items":         items,
	})
}

func deleteSelectorFiltersJSON(raw worklogs.DeleteFilters, effective worklogs.EffectiveDeleteFilters, location *time.Location) map[string]any {
	filters := selectorFiltersJSON(raw.ListFilters, effective.EffectiveFilters, location)
	filters["raw"].(map[string]any)["created_within"] = emptyToNil(raw.CreatedWithin)
	if effective.CreatedFrom != nil {
		filters["effective"].(map[string]any)["created_from"] = effective.CreatedFrom.UTC().Format(time.RFC3339)
	}
	if effective.CreatedTo != nil {
		filters["effective"].(map[string]any)["created_to"] = effective.CreatedTo.UTC().Format(time.RFC3339)
	}
	return filters
}

func selectorFiltersJSON(raw worklogs.ListFilters, effective worklogs.EffectiveFilters, location *time.Location) map[string]any {
	filters := map[string]any{
		"raw": map[string]any{
			"issue":         emptyToNil(raw.Issue),
			"issue_prefix":  emptyToNil(raw.IssuePrefix),
			"today":         raw.Today,
			"yesterday":     raw.Yesterday,
			"tomorrow":      raw.Tomorrow,
			"mon":           raw.Monday,
			"tue":           raw.Tuesday,
			"wed":           raw.Wednesday,
			"thu":           raw.Thursday,
			"fri":           raw.Friday,
			"sat":           raw.Saturday,
			"sun":           raw.Sunday,
			"current_week":  raw.CurrentWeek,
			"last_week":     raw.LastWeek,
			"current_month": raw.CurrentMonth,
			"last_month":    raw.LastMonth,
			"from":          emptyToNil(raw.From),
			"to":            emptyToNil(raw.To),
			"week_offset":   rawWeekOffsetJSON(raw.WeekOffset, raw.WeekOffsetSet),
		},
		"effective": map[string]any{},
	}
	if effective.IssueKey != nil {
		filters["effective"].(map[string]any)["issue_key"] = *effective.IssueKey
	}
	if effective.IssuePrefix != nil {
		filters["effective"].(map[string]any)["issue_prefix"] = *effective.IssuePrefix
	}
	if effective.From != nil {
		filters["effective"].(map[string]any)["from"] = effective.From.In(location).Format(time.RFC3339)
	}
	if effective.To != nil {
		filters["effective"].(map[string]any)["to"] = effective.To.In(location).Format(time.RFC3339)
	}
	filters["effective"].(map[string]any)["timezone"] = effective.Timezone
	return filters
}

func (a *app) renderShiftJSON(raw worklogs.ListFilters, result worklogs.ShiftResult, location *time.Location) error {
	filters := map[string]any{
		"raw": map[string]any{
			"issue":         emptyToNil(raw.Issue),
			"today":         raw.Today,
			"yesterday":     raw.Yesterday,
			"tomorrow":      raw.Tomorrow,
			"mon":           raw.Monday,
			"tue":           raw.Tuesday,
			"wed":           raw.Wednesday,
			"thu":           raw.Thursday,
			"fri":           raw.Friday,
			"sat":           raw.Saturday,
			"sun":           raw.Sunday,
			"current_week":  raw.CurrentWeek,
			"last_week":     raw.LastWeek,
			"current_month": raw.CurrentMonth,
			"last_month":    raw.LastMonth,
			"from":          emptyToNil(raw.From),
			"to":            emptyToNil(raw.To),
			"week_offset":   rawWeekOffsetJSON(raw.WeekOffset, raw.WeekOffsetSet),
		},
		"effective": map[string]any{
			"timezone": result.Filters.Timezone,
		},
	}
	if result.Filters.IssueKey != nil {
		filters["effective"].(map[string]any)["issue_key"] = *result.Filters.IssueKey
	}
	if result.Filters.From != nil {
		filters["effective"].(map[string]any)["from"] = result.Filters.From.In(location).Format(time.RFC3339)
	}
	if result.Filters.To != nil {
		filters["effective"].(map[string]any)["to"] = result.Filters.To.In(location).Format(time.RFC3339)
	}

	payload := map[string]any{
		"filters":       filters,
		"review_token":  result.ReviewToken,
		"dry_run":       result.DryRun,
		"delta_seconds": result.DeltaSeconds,
		"matched":       result.Matched,
	}
	if result.DryRun {
		items := make([]map[string]any, 0, len(result.PreviewItems))
		for _, item := range result.PreviewItems {
			items = append(items, map[string]any{
				"id":                    item.ID,
				"issue_key":             item.IssueKey,
				"started_at_before":     item.StartedAtBefore.Format(time.RFC3339),
				"started_at_after":      item.StartedAtAfter.Format(time.RFC3339),
				"started_at_utc_before": item.StartedAtUTCBefore.Format(time.RFC3339),
				"started_at_utc_after":  item.StartedAtUTCAfter.Format(time.RFC3339),
				"duration_seconds":      item.DurationSeconds,
				"description":           item.Description,
			})
		}
		payload["items"] = items
		return a.writeJSON(payload)
	}

	items := make([]map[string]any, 0, len(result.Items))
	for _, item := range result.Items {
		items = append(items, worklogRecordJSON(item, location))
	}
	payload["items"] = items
	return a.writeJSON(payload)
}

func (a *app) renderApplyJSON(result worklogs.ApplyResult, location *time.Location) error {
	items := make([]map[string]any, 0, len(result.Items))
	for _, item := range result.Items {
		entry := map[string]any{
			"op":     item.Op,
			"index":  item.Index,
			"id":     nil,
			"record": includeWorklogMetadata(worklogRecordJSON(item.Record, location), item.Record.Metadata),
		}
		if item.ID != nil {
			entry["id"] = *item.ID
		}
		items = append(items, entry)
	}

	return a.writeJSON(map[string]any{
		"dry_run": result.DryRun,
		"summary": map[string]any{
			"add_count": result.Adds,
		},
		"items": items,
	})
}

func (a *app) renderPlanExecutionResult(mode string, result reconcile.ApplyResult) error {
	if result.FailedCount > 0 && result.AppliedCount == 0 && !result.MixedResult {
		code, reason := 1, "plan_execution_failed"
		allPreconditions := len(result.ScopeResults) > 0
		for _, scope := range result.ScopeResults {
			allPreconditions = allPreconditions && scope.PreconditionFailed
		}
		if allPreconditions {
			code, reason = 5, "plan_precondition_failed"
		}
		return a.reportDiagnostic(mode, commandDiagnostic{Code: reason, ExitCode: code,
			Message: "no plan scope was applied", Details: planExecutionJSON(result),
			Run: "workledger plan show " + result.PlanID})
	}
	if mode == "json" {
		if err := a.writeJSON(planExecutionJSON(result)); err != nil {
			return err
		}
	} else if mode == "table" {
		if result.RetryScope != "" {
			_, _ = fmt.Fprintf(a.stdout, "plan_id=%s retry_scope=%s applied=%d failed=%d skipped=%d mixed_result=%t noop=%t trashed=%d\n", result.PlanID, result.RetryScope, result.AppliedCount, result.FailedCount, result.SkippedCount, result.MixedResult, result.NoOp, result.TrashArchivedCount)
		} else {
			_, _ = fmt.Fprintf(a.stdout, "plan_id=%s applied=%d failed=%d skipped=%d mixed_result=%t noop=%t trashed=%d\n", result.PlanID, result.AppliedCount, result.FailedCount, result.SkippedCount, result.MixedResult, result.NoOp, result.TrashArchivedCount)
		}
		for _, item := range result.ScopeResults {
			if item.ExecutionState == "failed" || item.ExecutionState == "uncertain" {
				_, _ = fmt.Fprintf(a.stderr, "scope=%s/%s state=%s error=%s\n", item.AdapterInstance, item.ScopeLabel, item.ExecutionState, item.Message)
			}
			for _, warning := range item.Warnings {
				_, _ = fmt.Fprintf(a.stderr, "scope=%s warning=%s\n", item.ScopeLabel, warning)
			}
		}
	}

	switch {
	case result.MixedResult:
		return a.reportDiagnostic(mode, commandDiagnostic{Code: "partial_success", ExitCode: 6,
			Message: "some plan scopes failed", Details: planExecutionJSON(result), Run: "workledger plan show " + result.PlanID})
	case result.FailedCount > 0:
		return exitError{code: 1}
	default:
		return nil
	}
}

func planExecutionJSON(result reconcile.ApplyResult) map[string]any {
	payload := map[string]any{
		"plan_id":              result.PlanID,
		"applied_count":        result.AppliedCount,
		"skipped_count":        result.SkippedCount,
		"failed_count":         result.FailedCount,
		"unattempted_count":    result.UnattemptedCount,
		"mixed_result":         result.MixedResult,
		"noop":                 result.NoOp,
		"trash_archived_count": result.TrashArchivedCount,
	}
	if result.RetryScope != "" {
		payload["retry_scope"] = result.RetryScope
	}
	if len(result.ScopeResults) > 0 {
		scopeResults := make([]map[string]any, 0, len(result.ScopeResults))
		for _, item := range result.ScopeResults {
			scopeResults = append(scopeResults, map[string]any{
				"plan_item_id":         item.PlanItemID,
				"scope_label":          item.ScopeLabel,
				"adapter_family":       item.AdapterFamily,
				"adapter_instance":     item.AdapterInstance,
				"execution_state":      item.ExecutionState,
				"message":              item.Message,
				"plan_direction":       item.PlanDirection,
				"planned_action":       item.PlannedAction,
				"trash_archived_count": item.TrashArchivedCount,
				"warnings":             item.Warnings,
			})
		}
		payload["scope_results"] = scopeResults
	}
	return payload
}
func (a *app) fail(mode string, code int, errorCode, message string, details any) error {
	switch message {
	case context.Canceled.Error():
		return a.reportDiagnostic(mode, commandDiagnostic{Code: "interrupted", ExitCode: 130, Message: "operation was interrupted"})
	case context.DeadlineExceeded.Error():
		return a.reportDiagnostic(mode, commandDiagnostic{Code: "timeout", ExitCode: 1, Message: "command timed out"})
	}
	return a.reportDiagnostic(mode, commandDiagnostic{Code: errorCode, ExitCode: code, Message: message, Details: details})
}

func (a *app) failSQLiteStoreNotReady(mode string) error {
	return a.reportDiagnostic(mode, commandDiagnostic{Code: "sqlite_store_not_ready", ExitCode: 5, Message: "SQLite store is not ready", Run: "workledger init"})
}

func (a *app) failSQLiteStoreSchemaMismatch(mode string) error {
	return a.reportDiagnostic(mode, commandDiagnostic{Code: "sqlite_store_schema_mismatch", ExitCode: 5, Message: "SQLite store schema is outdated or mismatched", Run: "workledger init"})
}

func (a *app) failUnrecoverableSQLite(mode, sqlitePath string) error {
	return a.reportDiagnostic(mode, commandDiagnostic{
		Code: "sqlite_unrecoverable", ExitCode: 1,
		Message: fmt.Sprintf("Local SQLite store is corrupt or incompatible and cannot be repaired safely. Inspect, replace, or restore the SQLite file at %s before retrying.", sqlitePath),
		Details: map[string]string{"sqlite_path": sqlitePath}, Run: "workledger init",
	})
}

func (a *app) failLocalStorageNotWritable(mode string, err *sqlitestore.WritableError) error {
	return a.reportDiagnostic(mode, commandDiagnostic{
		Code: "local_storage_not_writable", ExitCode: 3, Message: err.Error(),
		Details: map[string]string{"sqlite_path": err.SQLitePath, "parent_dir": err.ParentDir, "operation": err.Operation},
		Run:     "workledger config",
	})
}

func (a *app) writeJSON(value any) error {
	encoder := json.NewEncoder(a.stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func (a *app) progressReporter(raw string) (progress.Reporter, error) {
	switch progress.Mode(raw) {
	case progress.ModeAuto, progress.ModeBar, progress.ModePlain, progress.ModeOff:
	default:
		return nil, fmt.Errorf("progress must be one of auto, bar, plain, or off")
	}
	if a.quiet || (a.command != nil && a.outputMode(a.command) == "json") {
		return progress.NewNoopReporter(), nil
	}
	interactive := a.progressMode()
	if !interactive && (raw == string(progress.ModeBar) || raw == string(progress.ModePlain)) {
		return progress.NewPhaseReporter(a.stderr), nil
	}
	return progressReporterForMode(progress.Mode(raw), interactive, a.stderr)
}

func progressReporterForMode(mode progress.Mode, isTTY bool, w io.Writer) (progress.Reporter, error) {
	switch mode {
	case progress.ModeAuto:
		if isTTY {
			return progress.NewTTYReporter(w), nil
		}
		return progress.NewNoopReporter(), nil
	case progress.ModeBar:
		if isTTY {
			return progress.NewTTYReporter(w), nil
		}
		return progress.NewPlainReporter(w), nil
	case progress.ModePlain:
		return progress.NewPlainReporter(w), nil
	case progress.ModeOff:
		return progress.NewNoopReporter(), nil
	default:
		return nil, fmt.Errorf("progress must be one of auto, bar, plain, or off")
	}
}

type fdWriter interface {
	Fd() uintptr
}

var isTTYWriter = func(w io.Writer) bool {
	fd, ok := w.(fdWriter)
	if !ok {
		return false
	}
	return isatty.IsTerminal(fd.Fd()) || isatty.IsCygwinTerminal(fd.Fd())
}

func splitFields(value string) []string {
	if value == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	fields := make([]string, 0, len(parts))
	for _, part := range parts {
		fields = append(fields, strings.TrimSpace(part))
	}
	return fields
}

func hasSelector(raw worklogs.ListFilters) bool {
	return raw.Today || raw.Yesterday || raw.Tomorrow || raw.Monday || raw.Tuesday || raw.Wednesday || raw.Thursday || raw.Friday || raw.Saturday || raw.Sunday || raw.CurrentWeek || raw.LastWeek || raw.CurrentMonth || raw.LastMonth || raw.From != "" || raw.To != ""
}

func worklogRecordJSON(item worklogs.LocalWorklog, location *time.Location) map[string]any {
	return map[string]any{
		"id":               item.ID,
		"issue_key":        item.IssueKey,
		"started_at":       item.StartedAtUTC.In(location).Format(time.RFC3339),
		"started_at_utc":   item.StartedAtUTC.UTC().Format(time.RFC3339),
		"duration_seconds": item.DurationSeconds,
		"description":      item.Description,
	}
}

func worklogTableRecord(item worklogs.LocalWorklog, location *time.Location) map[string]any {
	return map[string]any{
		"id":               item.ID,
		"issue_key":        worklogs.DisplayIssueKey(item.IssueKey),
		"created_at":       item.CreatedAt.UTC().Format(time.RFC3339),
		"started_at":       localizedWorklogWindow(item.StartedAtUTC, item.DurationSeconds, location),
		"started_at_utc":   item.StartedAtUTC.UTC().Format(time.RFC3339),
		"duration_seconds": tableDurationMinutes(item.DurationSeconds),
		"description":      item.Description,
	}
}

func localizedWorklogWindow(startedAtUTC time.Time, durationSeconds int, location *time.Location) string {
	start := startedAtUTC.In(location)
	end := start.Add(time.Duration(durationSeconds) * time.Second)
	return fmt.Sprintf("%s - %s - %s", start.Format("2006-01-02"), start.Format("15:04"), end.Format("15:04"))
}

func tableDurationMinutes(durationSeconds int) string {
	sign := ""
	if durationSeconds < 0 {
		sign = "-"
		durationSeconds = -durationSeconds
	}

	minutes := durationSeconds / 60
	if durationSeconds%60 != 0 {
		minutes++
	}
	return fmt.Sprintf("%s%dm", sign, minutes)
}

func worklogPreviewJSON(item worklogs.LocalWorklog, location *time.Location) map[string]any {
	return map[string]any{
		"issue_key":        item.IssueKey,
		"started_at":       item.StartedAtUTC.In(location).Format(time.RFC3339),
		"started_at_utc":   item.StartedAtUTC.UTC().Format(time.RFC3339),
		"duration_seconds": item.DurationSeconds,
		"description":      item.Description,
	}
}

func worklogRecordsJSON(items []worklogs.LocalWorklog, location *time.Location, preview bool) []map[string]any {
	records := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if preview {
			records = append(records, worklogPreviewJSON(item, location))
			continue
		}
		records = append(records, worklogRecordJSON(item, location))
	}
	return records
}

func filterRecord(record map[string]any, fields []string) map[string]any {
	filtered := make(map[string]any, len(fields))
	for _, field := range fields {
		filtered[field] = record[field]
	}
	return filtered
}

func issueRecordJSON(item worklogs.IssueMetadata) map[string]any {
	var refreshed, updated any
	if !item.RefreshedAt.IsZero() {
		refreshed = item.RefreshedAt.UTC().Format(time.RFC3339)
	}
	if !item.UpdatedAt.IsZero() {
		updated = item.UpdatedAt.UTC().Format(time.RFC3339)
	}
	return map[string]any{
		"issue_key":                   item.IssueKey,
		"title":                       emptyToNil(item.Title),
		"manual_title":                emptyToNil(item.ManualTitle),
		"cached_title":                emptyToNil(item.CachedTitle),
		"epic":                        emptyToNil(item.Epic),
		"logged_seconds":              item.LoggedSeconds,
		"remaining_seconds":           int64PtrToAny(item.RemainingSeconds),
		"overrun_seconds":             item.OverrunSeconds,
		"max_estimate_seconds":        int64PtrToAny(item.MaxEstimateSeconds),
		"manual_max_estimate_seconds": int64PtrToAny(item.ManualMaxEstimateSeconds),
		"cached_max_estimate_seconds": int64PtrToAny(item.CachedMaxEstimateSeconds),
		"estimate_source":             item.EstimateSource,
		"source_adapter_family":       emptyToNil(item.SourceAdapterFamily),
		"source_adapter_instance":     emptyToNil(item.SourceAdapterInst),
		"refreshed_at":                refreshed,
		"updated_at":                  updated,
	}
}

func activeRows(items []worklogs.LocalWorklog, location *time.Location, fields []string, descriptionMaxWidth int) [][]string {
	rows := make([][]string, 0, len(items))
	includeMetadata := slices.Contains(fields, "metadata")
	for _, item := range items {
		record := worklogTableRecord(item, location)
		if includeMetadata {
			record["metadata"] = metadataText(item.Metadata)
		}
		row := make([]string, 0, len(fields))
		for _, field := range fields {
			row = append(row, formatActiveRowValue(field, record[field], descriptionMaxWidth))
		}
		rows = append(rows, row)
	}
	return rows
}

func formatActiveRowValue(field string, value any, descriptionMaxWidth int) string {
	if value == nil {
		return ""
	}

	formatted := fmt.Sprint(value)
	if field == "description" && descriptionMaxWidth > 0 && len(formatted) > descriptionMaxWidth {
		return formatted[:descriptionMaxWidth-3] + "..."
	}

	return formatted
}

func shiftPreviewRows(items []worklogs.ShiftPreviewItem, location *time.Location) [][]string {
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		rows = append(rows, []string{
			item.ID,
			worklogs.DisplayIssueKey(item.IssueKey),
			localizedWorklogWindow(item.StartedAtUTCBefore, item.DurationSeconds, location),
			localizedWorklogWindow(item.StartedAtUTCAfter, item.DurationSeconds, location),
			tableDurationMinutes(item.DurationSeconds),
			item.Description,
		})
	}
	return rows
}

func deleteResultRows(items []worklogs.DeleteResult) [][]string {
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		rows = append(rows, []string{
			item.ID,
			item.TrashID,
			worklogs.DisplayIssueKey(item.IssueKey),
			item.DeletedAt.UTC().Format(time.RFC3339),
		})
	}
	return rows
}

func tableHeaders(fields []string) []string {
	headers := make([]string, 0, len(fields))
	for _, field := range fields {
		switch field {
		case "id":
			headers = append(headers, "ID")
		case "issue_key":
			headers = append(headers, "ISSUE")
		case "started_at":
			headers = append(headers, "WINDOW")
		case "started_at_utc":
			headers = append(headers, "STARTED_AT_UTC")
		case "duration_seconds":
			headers = append(headers, "DURATION")
		case "description":
			headers = append(headers, "DESCRIPTION")
		case "metadata":
			headers = append(headers, "METADATA")
		case "deleted_at":
			headers = append(headers, "DELETED")
		}
	}
	return headers
}

func renderTable(w io.Writer, headers []string, rows [][]string) error {
	if _, plain := w.(plainOutput); plain {
		for _, row := range rows {
			if err := writePlainRow(w, row); err != nil {
				return err
			}
		}
		return nil
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, strings.Join(headers, "\t"))
	for _, row := range rows {
		_, _ = fmt.Fprintln(tw, strings.Join(row, "\t"))
	}
	return tw.Flush()
}

func renderListTotalsFooter(w io.Writer, count int, durationSeconds int, label string) error {
	if _, plain := w.(plainOutput); plain {
		return nil
	}
	_, err := fmt.Fprintf(w, "\nTotals: %d %s, %s\n", count, label, humanDuration(durationSeconds))
	return err
}

func sumActiveDurationSeconds(items []worklogs.LocalWorklog) int {
	total := 0
	for _, item := range items {
		total += item.DurationSeconds
	}
	return total
}

func humanDuration(durationSeconds int) string {
	if durationSeconds == 0 {
		return "0m"
	}

	remaining := durationSeconds
	parts := make([]string, 0, 3)

	hours := remaining / 3600
	if hours > 0 {
		parts = append(parts, fmt.Sprintf("%dh", hours))
		remaining %= 3600
	}

	minutes := remaining / 60
	if minutes > 0 {
		parts = append(parts, fmt.Sprintf("%dm", minutes))
		remaining %= 60
	}

	if remaining > 0 {
		parts = append(parts, fmt.Sprintf("%ds", remaining))
	}

	return strings.Join(parts, " ")
}

func signedHumanDuration(durationSeconds int) string {
	if durationSeconds < 0 {
		return "-" + humanDuration(-durationSeconds)
	}
	return humanDuration(durationSeconds)
}

func emptyToNil(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func rawWeekOffsetJSON(value int, set bool) any {
	if !set {
		return nil
	}
	return value
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func nilIfEmpty(items []string) any {
	if len(items) == 0 {
		return nil
	}
	return items
}

func detailsOrEmpty(value any) any {
	if value == nil {
		return []any{}
	}
	return value
}

func issueKeys(items []worklogs.LocalWorklog) []string {
	keys := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		if item.IssueKey == "" {
			continue
		}
		if _, ok := seen[item.IssueKey]; ok {
			continue
		}
		seen[item.IssueKey] = struct{}{}
		keys = append(keys, item.IssueKey)
	}
	return keys
}

func issueMetadataRefreshRows(items []map[string]any) [][]string {
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		value := ""
		if item["max_estimate_seconds"] != nil {
			value = fmt.Sprint(item["max_estimate_seconds"])
		}
		rows = append(rows, []string{fmt.Sprint(item["issue_key"]), value})
	}
	return rows
}

func issueRows(items []worklogs.IssueMetadata) [][]string {
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		rows = append(rows, []string{
			item.IssueKey, item.Title, displayOrDash(item.Epic),
			optionalIssueDuration(item.MaxEstimateSeconds), humanDuration(int(item.LoggedSeconds)),
			optionalIssueDuration(item.RemainingSeconds), humanDuration(int(item.OverrunSeconds)), item.EstimateSource,
		})
	}
	return rows
}

func int64PtrToAny(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

func contextRows(result worklogs.ContextResult) [][]string {
	rows := make([][]string, 0, len(result.Days))
	for _, day := range result.Days {
		rows = append(rows, []string{
			day.Date,
			fmt.Sprint(len(day.Worklogs)),
			fmt.Sprint(day.BookedSeconds),
			fmt.Sprint(day.UntilQuotaSeconds),
			fmt.Sprint(len(day.Collisions)),
		})
	}
	return rows
}
