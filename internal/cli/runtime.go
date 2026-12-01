package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/solitus0/workledger/internal/config"
	"github.com/solitus0/workledger/internal/worklogs"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type plainOutput struct{ io.Writer }

func (a *app) outputMode(cmd *cobra.Command) string {
	for _, name := range []string{"json", "plain"} {
		if selected, _ := cmd.Flags().GetBool(name); selected {
			return name
		}
	}
	requested, _ := cmd.Flags().GetString("output")
	return a.defaultOutputMode(requested)
}

func (a *app) defaultOutputMode(requested string) string {
	for _, mode := range []string{requested, os.Getenv("WORKLEDGER_OUTPUT"), config.ConfiguredOutput()} {
		switch mode {
		case "json", "plain", "table":
			return mode
		}
	}
	if a.terminalOutput {
		return "table"
	}
	return "plain"
}

func (a *app) rerunHelp() string {
	if a.command == nil {
		return "workledger --help"
	}
	return a.command.CommandPath() + " --help"
}

func (a *app) prepareCommand(cmd *cobra.Command, _ []string) error {
	a.command = cmd
	if err := cmd.Context().Err(); err != nil {
		return err
	}
	mode := a.outputMode(cmd)
	a.quiet, _ = cmd.Flags().GetBool("quiet")
	a.verbose, _ = cmd.Flags().GetBool("verbose")
	a.quiet = a.quiet && !a.verbose

	if err := a.validateOutput(cmd, mode); err != nil {
		return err
	}
	a.forceInteractive, _ = cmd.Flags().GetBool("interactive")
	a.noInput, _ = cmd.Flags().GetBool("no-input")
	if a.forceInteractive && a.noInput {
		return a.fail(mode, 2, "validation_error", "choose one of --interactive or --no-input", nil)
	}
	if offline, _ := cmd.Flags().GetBool("offline"); offline && cmd.Annotations["network"] == "required" {
		return a.fail(mode, 5, "offline", "this command requires a tracker connection", nil)
	}
	if mode == "plain" {
		a.stdout = plainOutput{a.stdout}
	}
	timeout, _ := cmd.Flags().GetDuration("timeout")
	if cmd.Flags().Changed("timeout") {
		if timeout <= 0 {
			return a.fail(mode, 2, "validation_error", "--timeout must be positive", nil)
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), timeout)
		a.cancel = cancel
		cmd.SetContext(ctx)
	}
	a.started = true
	if f := cmd.LocalNonPersistentFlags().Lookup("preview"); f == nil || f.Value.String() != "true" {
		a.activityRun = a.startCLIActivity(cmd.Context(), cmd.Root(), a.args)
	}
	return nil
}

func (a *app) validateOutput(cmd *cobra.Command, mode string) error {
	requested, _ := cmd.Flags().GetString("output")
	jsonSelected, _ := cmd.Flags().GetBool("json")
	plainSelected, _ := cmd.Flags().GetBool("plain")
	if (jsonSelected && plainSelected) || ((jsonSelected || plainSelected) && cmd.Flags().Changed("output")) {
		return a.fail(mode, 2, "validation_error", "choose one of --json, --plain, or --output", nil)
	}
	switch requested {
	case "", "table", "json", "plain":
	default:
		return a.fail(mode, 2, "validation_error", "--output must be table, json, or plain", nil)
	}
	return nil
}

func (a *app) canPrompt(mode string) bool {
	return !a.noInput && isTTYReader(a.stdin) && isTTYWriter(a.stderr) &&
		(a.forceInteractive || (mode != "json" && !isCI()))
}

func isCI() bool {
	value, _ := strconv.ParseBool(os.Getenv("CI"))
	return value
}

func (a *app) addCommandContracts(root *cobra.Command) {
	root.InitDefaultHelpCmd()
	root.SetFlagErrorFunc(a.flagError)
	root.InitDefaultHelpFlag()
	visitCommands(root, func(cmd *cobra.Command) {
		if cmd.Args == nil && cmd.HasParent() && cmd.Name() != "help" {
			cmd.Args = cobra.NoArgs
		}
		if f := cmd.LocalNonPersistentFlags().Lookup("force"); f != nil {
			cmd.Flags().Var(f.Value, "allow-conflicts", "Allow duplicate and overlapping worklogs")
			cmd.Flags().Lookup("allow-conflicts").NoOptDefVal = "true"
			_ = cmd.Flags().MarkHidden("force")
		}
		if f := cmd.LocalNonPersistentFlags().Lookup("dry"); f != nil {
			cmd.Flags().VarP(f.Value, "preview", "n", "Show the proposed changes without writing")
			cmd.Flags().Lookup("preview").NoOptDefVal = "true"
			_ = cmd.Flags().MarkHidden("dry")
		}
		switch cmd.CommandPath() {
		case "workledger status check", "workledger doctor", "workledger issues pull", "workledger issues refresh",
			"workledger clockify mappings validate", "workledger plan reconcile", "workledger plan pull",
			"workledger plan push":
			cmd.Annotations = map[string]string{"network": "required"}
		}
		if cmd.Example == "" && !cmd.Hidden {
			cmd.Example = examplesFor(cmd)
		}
		cmd.Example = strings.ReplaceAll(cmd.Example, "--dry", "--preview")
	})
	help, _, _ := root.Find([]string{"help"})
	var manual bool
	help.Flags().BoolVar(&manual, "man", false, "Generate a manual page")
	help.Example = "  workledger help worklogs add --json\n  workledger help worklogs add --man | man -l -"
	help.RunE = func(cmd *cobra.Command, args []string) error {
		target, rest, err := root.Find(args)
		if err != nil || len(rest) != 0 {
			return a.fail(a.outputMode(cmd), 2, "validation_error", "unknown help topic: "+strings.Join(args, " "), nil)
		}
		if manual {
			jsonOutput, _ := cmd.Flags().GetBool("json")
			plainOutput, _ := cmd.Flags().GetBool("plain")
			if jsonOutput || plainOutput || cmd.Flags().Changed("output") {
				return a.fail(a.outputMode(cmd), 2, "validation_error", "--man selects the manual-page format", nil)
			}
			return writeManual(a.stdout, target, a.docsURL(target))
		}
		return a.showHelp(target, a.outputMode(cmd) == "json")
	}
	help.Run = nil
	root.SetHelpFunc(func(cmd *cobra.Command, _ []string) {
		a.command = cmd
		mode := a.outputMode(cmd)
		if a.helpErr = a.validateOutput(cmd, mode); a.helpErr == nil {
			a.helpErr = a.showHelp(cmd, mode == "json")
		}
	})
}

func (a *app) showHelp(cmd *cobra.Command, jsonMode bool) error {
	cmd.InitDefaultHelpFlag()
	if !cmd.HasParent() && len(a.args) == 0 {
		return showRootSummary(cmd)
	}
	if jsonMode {
		var commands []string
		for _, child := range cmd.Commands() {
			if child.IsAvailableCommand() {
				commands = append(commands, child.Name())
			}
		}
		return a.writeJSON(helpDescription(cmd, commands))
	}
	for _, arg := range a.args {
		if arg == "--" {
			break
		}
		if arg == "-h" {
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s\n\nUsage: %s\n", cmd.Short, cmd.UseLine())
			return err
		}
	}
	description := cmd.Long
	if description == "" {
		description = cmd.Short
	}
	usage := cmd.UsageString()
	if !strings.HasPrefix(usage, description) && description != "" {
		usage = description + "\n\n" + usage
	}
	_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s\nDocumentation: %s\n", usage, a.docsURL(cmd))
	return err
}

func showRootSummary(cmd *cobra.Command) error {
	var text strings.Builder
	fmt.Fprintf(&text, "%s\n\nUsage: %s <command> [flags]\n\n", cmd.Short, cmd.Name())
	for _, child := range cmd.Commands() {
		if child.IsAvailableCommand() {
			fmt.Fprintf(&text, "  %-17s %s\n", child.Name(), child.Short)
		}
	}
	fmt.Fprintln(&text, "\nRun workledger --help for flags and examples.")
	_, err := io.WriteString(cmd.OutOrStdout(), text.String())
	return err
}

func (a *app) docsURL(cmd *cobra.Command) string {
	ref := "main"
	if Version != "dev" {
		ref = "v" + strings.TrimPrefix(Version, "v")
	}
	guide := "cli.md"
	switch {
	case strings.HasPrefix(cmd.CommandPath(), "workledger plan"):
		guide = "synchronization.md"
	case strings.HasPrefix(cmd.CommandPath(), "workledger setup"),
		strings.HasPrefix(cmd.CommandPath(), "workledger routing"),
		strings.HasPrefix(cmd.CommandPath(), "workledger jira-"),
		strings.HasPrefix(cmd.CommandPath(), "workledger clockify"):
		guide = "configuration.md"
	case strings.HasPrefix(cmd.CommandPath(), "workledger completion"):
		guide = "installation.md#shell-completion"
	case strings.HasPrefix(cmd.CommandPath(), "workledger presets"):
		guide = "usage.md#reuse-recurring-activities"
	case strings.HasPrefix(cmd.CommandPath(), "workledger trash"):
		guide = "usage.md#recover-deleted-work"
	case strings.HasPrefix(cmd.CommandPath(), "workledger issues"):
		guide = "usage.md#issues-epics-and-effort-budgets"
	case cmd.Name() == "tui":
		guide = "keybindings.md"
	case cmd.Name() == "config" || cmd.Name() == "init" || cmd.Name() == "status":
		guide = "configuration.md#configuration-and-storage"
	}
	return "https://github.com/solitus0/workledger/blob/" + ref + "/docs/" + guide
}

func (a *app) ensureConfirmation(cmd *cobra.Command, supplied bool, message string) error {
	mode := a.outputMode(cmd)
	if supplied {
		return nil
	}
	if !a.canPrompt(mode) {
		return a.fail(mode, 2, "validation_error", "confirmation requires --yes", nil)
	}
	prompt := a.newPrompt(cmd.Context(), mode)
	defer prompt.close()
	answer, err := prompt.ask(message + " [y/N]")
	if err != nil {
		return err
	}
	if strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes") {
		return nil
	}
	return a.fail(mode, 130, "interrupted", "deletion canceled", nil)
}

func (a *app) progressMode() bool {
	return !a.noInput && !isCI() && isTTYReader(a.stdin) && isTTYWriter(a.stderr) &&
		a.command != nil && a.outputMode(a.command) != "json"
}

func helpDescription(cmd *cobra.Command, commands []string) map[string]any {
	type flagInfo struct {
		Name    string `json:"name"`
		Short   string `json:"short,omitempty"`
		Type    string `json:"type"`
		Usage   string `json:"usage"`
		Default string `json:"default"`
	}
	cmd.InheritedFlags()
	flags := make([]flagInfo, 0)
	cmd.Flags().VisitAll(func(flag *pflag.Flag) {
		if !flag.Hidden {
			flags = append(flags, flagInfo{flag.Name, flag.Shorthand, flag.Value.Type(), flag.Usage, flag.DefValue})
		}
	})
	return map[string]any{"command": cmd.CommandPath(), "usage": cmd.UseLine(), "description": cmd.Short,
		"examples": strings.Split(strings.TrimSpace(cmd.Example), "\n"), "commands": commands, "flags": flags}
}

func examplesFor(cmd *cobra.Command) string {
	path := cmd.CommandPath()
	switch path {
	case "workledger":
		return "  workledger status\n  workledger worklogs list --json\n  workledger help worklogs add --json"
	case "workledger version":
		return "  workledger version\n  workledger version --json"
	case "workledger init":
		return "  workledger init\n  workledger init --json"
	case "workledger config":
		return "  workledger config\n  workledger config --origin --json"
	case "workledger plan apply":
		return "  workledger plan show PLAN_ID\n  workledger plan apply PLAN_ID --confirm PLAN_ID --json"
	case "workledger plan retry":
		return "  workledger plan show PLAN_ID\n  workledger plan retry PLAN_ID --only failed --confirm PLAN_ID --json"
	case "workledger status", "workledger status check":
		return "  " + path + "\n  " + path + " --json"
	case "workledger activity list":
		return "  workledger activity list\n  workledger activity list --source cli --limit 20 --json"
	case "workledger clockify", "workledger clockify mappings", "workledger clockify mappings validate":
		return "  workledger clockify mappings validate\n  workledger clockify mappings validate --json"
	case "workledger completion":
		return "  workledger completion bash\n  workledger completion powershell"
	case "workledger completion bash":
		return "  workledger completion bash > workledger.bash\n  source <(workledger completion bash)"
	case "workledger completion fish":
		return "  workledger completion fish > workledger.fish\n  workledger completion fish | source"
	case "workledger completion powershell":
		return "  workledger completion powershell > workledger.ps1\n  workledger completion powershell | Out-String | Invoke-Expression"
	case "workledger completion zsh":
		return "  workledger completion zsh > _workledger\n  workledger completion zsh | head"
	case "workledger clockify setup", "workledger setup clockify":
		args := " --workspace-id WORKSPACE_ID --user-id USER_ID"
		return "  " + path + args + "\n  " + path + args + " --project-map PROJ=Engineering --json"
	case "workledger jira-cloud", "workledger jira-cloud add", "workledger setup jira-cloud", "workledger setup":
		command := "workledger jira-cloud add product"
		if path == "workledger setup jira-cloud" {
			command = path + " --instance product"
		}
		command += " --base-url https://example.atlassian.net --email user@example.com --token-env JIRA_TOKEN --issue-prefix PROJ"
		return "  " + command + "\n  " + command + " --issue-prefix APP --json"
	case "workledger jira-data-center", "workledger jira-data-center add", "workledger setup jira-data-center":
		command := "workledger jira-data-center add internal"
		if path == "workledger setup jira-data-center" {
			command = path + " --instance internal"
		}
		command += " --base-url https://jira.example.test --token-env JIRA_DC_TOKEN --issue-prefix OPS"
		return "  " + command + "\n  " + command + " --issue-prefix APP --json"
	case "workledger route", "workledger route explain", "workledger routing explain":
		return "  workledger routing explain PROJ-123\n  workledger routing explain PROJ-123 --json"
	case "workledger routing list":
		return "  workledger routing list\n  workledger routing list --json"
	case "workledger tui":
		return "  workledger tui\n  workledger tui --no-color"
	case "workledger plan show":
		return "  workledger plan show\n  workledger plan show PLAN_ID --all --json"
	case "workledger presets delete":
		return "  workledger presets delete daily-sync\n  workledger presets delete daily-sync --yes --json"
	case "workledger presets list":
		return "  workledger presets list\n  workledger presets list --json"
	case "workledger presets show":
		return "  workledger presets show daily-sync\n  workledger presets show daily-sync --json"
	case "workledger presets update":
		return "  workledger presets update daily-sync --start 10:30\n  workledger presets update daily-sync --duration 20m --json"
	case "workledger worklogs show":
		return "  workledger worklogs show WORKLOG_ID\n  workledger worklogs show WORKLOG_ID --json"
	}
	if cmd.HasSubCommands() {
		for _, child := range cmd.Commands() {
			if child.Name() == "list" {
				return "  " + path + " list\n  " + path + " list --json"
			}
		}
	}
	return "  " + path + " --help\n  workledger help " + strings.TrimPrefix(path, "workledger ") + " --json"
}

func (a *app) flagError(cmd *cobra.Command, err error) error {
	a.command = cmd
	message := err.Error()
	if spelling, ok := strings.CutPrefix(message, "unknown flag: --"); ok {
		cmd.InheritedFlags()
		best, distance := "", 3
		cmd.Flags().VisitAll(func(flag *pflag.Flag) {
			if !flag.Hidden {
				if d := editDistance(spelling, flag.Name); d < distance {
					best, distance = flag.Name, d
				}
			}
		})
		if best != "" {
			message += "; did you mean --" + best + "?"
		}
	}
	return a.fail(a.defaultOutputMode(diagnosticOutputFlag(a.args)), 2, "validation_error", message, nil)
}

func editDistance(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range len(a) {
		prior := row[0]
		row[0] = i + 1
		for j := range len(b) {
			cost := 1
			if a[i] == b[j] {
				cost = 0
			}
			row[j+1], prior = min(row[j]+1, row[j+1]+1, prior+cost), row[j+1]
		}
	}
	return row[len(b)]
}

func reusableWorklogCommand(cmd *cobra.Command, args []string, duration, description string) string {
	for _, flag := range []string{"metadata", "metadata-file"} {
		if cmd.Flags().Changed(flag) {
			return ""
		}
	}
	// Keep the exact date, issue, placement, and preview flags requested.
	before, after := args, []string(nil)
	for i, arg := range args {
		if arg == "--" {
			before, after = args[:i], args[i:]
			break
		}
	}
	command := append([]string{"workledger"}, before...)
	command = append(command, "--duration", duration, "--description", description)
	return shellCommand(append(command, after...))
}

func shellCommand(args []string) string {
	parts := make([]string, len(args))
	for i, arg := range args {
		if arg != "" && strings.IndexFunc(arg, func(r rune) bool {
			return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_./:=,+-", r)
		}) == -1 {
			parts[i] = arg
		} else {
			parts[i] = "'" + strings.ReplaceAll(arg, "'", "'\\''") + "'"
		}
	}
	return strings.Join(parts, " ")
}

func (a *app) renderConfigOrigins(cmd *cobra.Command, mode string, config config.EffectiveConfig) error {
	values := map[string]any{
		"default_output": a.outputMode(cmd), "storage.sqlite_path": config.SQLitePath,
		"local_timezone": config.Location.String(), "worklogs.day_start": config.DayStart,
		"worklogs.day_end": config.DayEnd, "worklogs.daily_lunch": config.DailyLunch,
		"worklogs.minimum_duration_seconds":    config.MinimumDurationSeconds,
		"worklogs.daily_minimum_quota_seconds": config.DailyMinimumQuotaSeconds,
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	items := make([]map[string]any, 0, len(keys))
	rows := make([][]string, 0, len(keys))
	for _, key := range keys {
		origin := config.Origins[key]
		if origin == "" {
			origin = "built-in defaults"
		}
		if key == "default_output" && (cmd.Flags().Changed("output") || cmd.Flags().Changed("json") || cmd.Flags().Changed("plain")) {
			origin = "command line"
		}
		items = append(items, map[string]any{"field": key, "value": values[key], "origin": origin})
		rows = append(rows, []string{key, fmt.Sprint(values[key]), origin})
	}
	if mode == "json" {
		return a.writeJSON(map[string]any{"items": items})
	}
	return renderTable(a.stdout, []string{"FIELD", "VALUE", "ORIGIN"}, rows)
}

func (a *app) newWorklogsShowCommand() *cobra.Command {
	return &cobra.Command{
		Use: "show <id>", Short: "Show one local worklog", Args: cobra.ExactArgs(1),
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

var plainEscapes = strings.NewReplacer("\\", "\\\\", "\t", "\\t", "\r", "\\r", "\n", "\\n")

func writePlainRow(w io.Writer, row []string) error {
	values := make([]string, len(row))
	for i, value := range row {
		values[i] = plainEscapes.Replace(value)
	}
	_, err := fmt.Fprintln(w, strings.Join(values, "\t"))
	return err
}

func plainWorklogRow(item worklogs.LocalWorklog, location *time.Location, fields []string) []string {
	if len(fields) == 0 {
		fields = []string{"id", "issue_key", "started_at", "duration_seconds", "description"}
	}
	record := includeWorklogMetadata(worklogRecordJSON(item, location), item.Metadata)
	row := make([]string, len(fields))
	for i, field := range fields {
		if value, ok := record[field]; ok {
			if raw, ok := value.(json.RawMessage); ok {
				row[i] = string(raw)
			} else {
				row[i] = fmt.Sprint(value)
			}
		}
	}
	return row
}
