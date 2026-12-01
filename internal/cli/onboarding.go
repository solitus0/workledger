package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/mattn/go-isatty"
	"github.com/muesli/cancelreader"
	clockifyadapter "github.com/solitus0/workledger/internal/adapter/clockify"
	"github.com/solitus0/workledger/internal/config"
	statusservice "github.com/solitus0/workledger/internal/status"
	"github.com/solitus0/workledger/internal/worklogs"
	"github.com/spf13/cobra"
)

var isTTYReader = func(r io.Reader) bool {
	fd, ok := r.(interface{ Fd() uintptr })
	if !ok {
		return false
	}
	return isatty.IsTerminal(fd.Fd()) || isatty.IsCygwinTerminal(fd.Fd())
}

type promptInput struct {
	ctx     context.Context
	reader  io.Reader
	writer  io.Writer
	lines   *bufio.Reader
	cleanup func()
	enabled bool
}

func (a *app) newPrompt(ctx context.Context, mode string) *promptInput {
	return &promptInput{ctx: ctx, reader: a.stdin, writer: a.stderr, enabled: a.canPrompt(mode)}
}

func (p *promptInput) ask(label string) (string, error) {
	if _, err := fmt.Fprintf(p.writer, "%s: ", label); err != nil {
		return "", err
	}
	if p.lines == nil {
		reader, cleanup, err := cancellableInput(p.ctx, p.reader)
		if err != nil {
			return "", err
		}
		p.lines, p.cleanup = bufio.NewReader(reader), cleanup
	}
	line, err := p.lines.ReadString('\n')
	if ctxErr := p.ctx.Err(); ctxErr != nil {
		return "", ctxErr
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func (p *promptInput) close() {
	if p.cleanup != nil {
		p.cleanup()
	}
}

func cancellableInput(ctx context.Context, input io.Reader) (io.Reader, func(), error) {
	reader, err := cancelreader.NewReader(input)
	if err != nil {
		return nil, nil, err
	}
	cancelled := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(cancelled)
		reader.Cancel()
	})
	return reader, func() {
		if !stop() {
			<-cancelled
		}
		_ = reader.Close()
	}, nil
}

func (p *promptInput) require(value, label string) (string, error) {
	if strings.TrimSpace(value) != "" {
		return strings.TrimSpace(value), nil
	}
	if p.enabled {
		value, err := p.ask(label)
		if err != nil || value != "" {
			return value, err
		}
	}
	return "", fmt.Errorf("--%s is required", label)
}

func (p *promptInput) requireList(values []string, label string) ([]string, error) {
	items := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			items = append(items, value)
		}
	}
	if len(items) > 0 {
		return items, nil
	}
	value, err := p.require("", label)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(value, ",")
	items = items[:0]
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			items = append(items, part)
		}
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("%s is required", label)
	}
	return items, nil
}

func (a *app) newSetupCommand() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: commandAnnotations("configuration.md", 0),
		Example:     commandExamples("workledger setup jira-cloud", "workledger setup clockify"),
		Use:         "setup",
		Short:       "Add adapter config blocks",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}

	cmd.AddCommand(a.newSetupJiraCloudCommand("jira-cloud"))
	cmd.AddCommand(a.newSetupJiraDataCommand("jira-data-center"))
	cmd.AddCommand(a.newSetupClockifyCommand("clockify"))
	return cmd
}

func (a *app) newSetupJiraCloudCommand(name string) *cobra.Command {
	var params config.SetupJiraCloudParams
	path := "workledger jira-cloud add product"
	if name == "jira-cloud" {
		path = "workledger setup jira-cloud --instance product"
	}
	example := path + " --base-url https://example.atlassian.net --email user@example.com --token-env JIRA_TOKEN --issue-prefix PROJ"
	cmd := &cobra.Command{
		Annotations: commandAnnotations("", recordActivity),
		Example:     commandExamples(example, example+" --issue-prefix APP --json"),
		Use:         name,
		Args:        cobra.MaximumNArgs(1),
		Short:       "Add a Jira Cloud instance",
		RunE: func(cmd *cobra.Command, args []string) error {
			mode := a.outputMode(cmd)
			if len(args) == 1 {
				if cmd.Flags().Changed("instance") {
					return a.fail(mode, 2, "validation_error", "supply the instance name once", nil)
				}
				params.Instance = args[0]
			}
			if _, issues, err := config.ValidateExisting(); err != nil {
				return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
			} else if len(issues) > 0 {
				return a.fail(mode, 2, "validation_error", "config validation failed", issues)
			}

			prompts := a.newPrompt(cmd.Context(), mode)
			defer prompts.close()
			var err error
			if params.Instance, err = prompts.require(params.Instance, "instance"); err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}
			if params.BaseURL, err = prompts.require(params.BaseURL, "base-url"); err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}
			if params.Email, err = prompts.require(params.Email, "email"); err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}
			if params.TokenEnv, err = prompts.require(params.TokenEnv, "token-env"); err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}
			if params.IssuePrefixes, err = prompts.requireList(params.IssuePrefixes, "issue-prefix"); err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}
			path, err := config.ConfigPath()
			if err == nil {
				_, err = config.WriteInitial(path)
			}
			if err != nil {
				return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
			}
			if err := config.AddJiraCloudInstance(params); err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}
			if prompts.lines != nil {
				command := []string{"workledger", "jira-cloud", "add", params.Instance, "--base-url", params.BaseURL, "--email", params.Email, "--token-env", params.TokenEnv}
				a.printSetupInvocation(command, params.IssuePrefixes)
			}
			return a.renderSetupResult(mode, map[string]any{
				"created":        true,
				"adapter":        "jira-cloud",
				"instance":       params.Instance,
				"token_env":      params.TokenEnv,
				"issue_prefixes": params.IssuePrefixes,
			})
		},
	}
	cmd.Flags().StringVar(&params.Instance, "instance", "", "Instance name")
	cmd.Flags().StringVar(&params.BaseURL, "base-url", "", "Base URL")
	cmd.Flags().StringVar(&params.Email, "email", "", "Account email")
	cmd.Flags().StringVar(&params.TokenEnv, "token-env", "", "Token env var name")
	cmd.Flags().StringArrayVar(&params.IssuePrefixes, "issue-prefix", nil, "Jira project key used to route issues to this instance (for example, PROJ for PROJ-123)")
	return cmd
}

func (a *app) newSetupJiraDataCommand(name string) *cobra.Command {
	var params config.SetupJiraDataParams
	path := "workledger jira-data-center add internal"
	if name == "jira-data-center" {
		path = "workledger setup jira-data-center --instance internal"
	}
	example := path + " --base-url https://jira.example.test --token-env JIRA_DC_TOKEN --issue-prefix OPS"
	cmd := &cobra.Command{
		Annotations: commandAnnotations("", recordActivity),
		Example:     commandExamples(example, example+" --issue-prefix APP --json"),
		Use:         name,
		Args:        cobra.MaximumNArgs(1),
		Short:       "Add a Jira Data Center instance",
		RunE: func(cmd *cobra.Command, args []string) error {
			mode := a.outputMode(cmd)
			if len(args) == 1 {
				if cmd.Flags().Changed("instance") {
					return a.fail(mode, 2, "validation_error", "supply the instance name once", nil)
				}
				params.Instance = args[0]
			}
			if _, issues, err := config.ValidateExisting(); err != nil {
				return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
			} else if len(issues) > 0 {
				return a.fail(mode, 2, "validation_error", "config validation failed", issues)
			}

			prompts := a.newPrompt(cmd.Context(), mode)
			defer prompts.close()
			var err error
			if params.Instance, err = prompts.require(params.Instance, "instance"); err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}
			if params.BaseURL, err = prompts.require(params.BaseURL, "base-url"); err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}
			if params.TokenEnv, err = prompts.require(params.TokenEnv, "token-env"); err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}
			if params.IssuePrefixes, err = prompts.requireList(params.IssuePrefixes, "issue-prefix"); err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}
			path, err := config.ConfigPath()
			if err == nil {
				_, err = config.WriteInitial(path)
			}
			if err != nil {
				return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
			}
			if err := config.AddJiraDataInstance(params); err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}
			if prompts.lines != nil {
				command := []string{"workledger", "jira-data-center", "add", params.Instance, "--base-url", params.BaseURL, "--token-env", params.TokenEnv}
				a.printSetupInvocation(command, params.IssuePrefixes)
			}
			return a.renderSetupResult(mode, map[string]any{
				"created":        true,
				"adapter":        "jira-data-center",
				"instance":       params.Instance,
				"token_env":      params.TokenEnv,
				"issue_prefixes": params.IssuePrefixes,
			})
		},
	}
	cmd.Flags().StringVar(&params.Instance, "instance", "", "Instance name")
	cmd.Flags().StringVar(&params.BaseURL, "base-url", "", "Base URL")
	cmd.Flags().StringVar(&params.TokenEnv, "token-env", "", "Token env var name")
	cmd.Flags().StringArrayVar(&params.IssuePrefixes, "issue-prefix", nil, "Jira project key used to route issues to this instance (for example, OPS for OPS-42)")
	return cmd
}

func (a *app) newSetupClockifyCommand(name string) *cobra.Command {
	var projectMaps []string
	params := config.SetupClockifyParams{APIKeyEnv: "CLOCKIFY_API_KEY"}
	cmd := &cobra.Command{
		Annotations: commandAnnotations("", recordActivity),
		Use:         name,
		Short:       "Add Clockify config",
		RunE: func(cmd *cobra.Command, _ []string) error {
			mode := a.outputMode(cmd)
			if _, issues, err := config.ValidateExisting(); err != nil {
				return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
			} else if len(issues) > 0 {
				return a.fail(mode, 2, "validation_error", "config validation failed", issues)
			}

			prompts := a.newPrompt(cmd.Context(), mode)
			defer prompts.close()
			var err error
			params.APIKeyEnv = strings.TrimSpace(params.APIKeyEnv)
			if params.APIKeyEnv == "" {
				params.APIKeyEnv = "CLOCKIFY_API_KEY"
			}
			if params.WorkspaceID, err = prompts.require(params.WorkspaceID, "workspace-id"); err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}
			if params.UserID, err = prompts.require(params.UserID, "user-id"); err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}

			params.ProjectMap, err = parseProjectMappings(projectMaps)
			if err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}
			path, err := config.ConfigPath()
			if err == nil {
				_, err = config.WriteInitial(path)
			}
			if err != nil {
				return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
			}
			if err := config.UpsertClockifyConfig(params); err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}
			if prompts.lines != nil && !a.quiet {
				command := []string{"workledger", "clockify", "setup", "--workspace-id", params.WorkspaceID, "--user-id", params.UserID, "--api-key-env", params.APIKeyEnv}
				for _, projectMap := range projectMaps {
					command = append(command, "--project-map", projectMap)
				}
				fmt.Fprintln(a.stderr, "Run:", shellCommand(command))
			}
			return a.renderSetupResult(mode, map[string]any{
				"created":      true,
				"adapter":      "clockify",
				"api_key_env":  params.APIKeyEnv,
				"workspace_id": params.WorkspaceID,
				"user_id":      params.UserID,
			})
		},
	}
	cmd.Flags().StringVar(&params.WorkspaceID, "workspace-id", "", "Workspace ID")
	cmd.Flags().StringVar(&params.UserID, "user-id", "", "User ID")
	cmd.Flags().StringVar(&params.APIKeyEnv, "api-key-env", "", "API key env var name")
	cmd.Flags().StringArrayVar(&projectMaps, "project-map", nil, "Clockify project mapping PREFIX=PROJECT")
	path := "workledger setup clockify"
	if name == "setup" {
		path = "workledger clockify setup"
	}
	example := path + " --workspace-id WORKSPACE_ID --user-id USER_ID"
	cmd.Example = commandExamples(example, example+" --project-map PROJ=Engineering --json")
	return cmd
}

func (a *app) printSetupInvocation(command, prefixes []string) {
	if a.quiet {
		return
	}
	for _, prefix := range prefixes {
		command = append(command, "--issue-prefix", prefix)
	}
	fmt.Fprintln(a.stderr, "Run:", shellCommand(command))
}

func (a *app) renderSetupResult(mode string, payload map[string]any) error {
	if mode == "json" {
		return a.writeJSON(payload)
	}
	adapter, _ := payload["adapter"].(string)
	if !a.quiet {
		switch adapter {
		case "jira-cloud", "jira-data-center":
			tokenEnv, _ := payload["token_env"].(string)
			_, _ = fmt.Fprintf(
				a.stderr,
				"Add this environment variable before running adapter commands:\n\nexport %s=...\n\nThen verify:\n  workledger status check\n",
				tokenEnv,
			)
		case "clockify":
			apiKeyEnv, _ := payload["api_key_env"].(string)
			_, _ = fmt.Fprintf(
				a.stderr,
				"Add this environment variable before running Clockify commands:\n\nexport %s=...\n\nThen verify:\n  workledger status check\n",
				apiKeyEnv,
			)
		}
	}
	_, err := fmt.Fprintln(a.stdout, "configured", adapter)
	return err
}

func (a *app) newStatusCommand() *cobra.Command {
	cmd := a.statusCommand("status", false)
	cmd.AddCommand(a.statusCommand("check", true))
	return cmd
}

func (a *app) statusCommand(name string, live bool) *cobra.Command {
	path := "workledger status"
	annotations := commandAnnotations("configuration.md#configuration-and-storage", 0)
	if live {
		path = "workledger status check"
		annotations = commandAnnotations("cli.md", recordActivity|requireNetwork)
	}
	return &cobra.Command{
		Annotations: annotations,
		Example:     commandExamples(path, path+" --json"),
		Use:         name,
		Args:        cobra.NoArgs,
		Short:       "Run local status diagnostics",
		RunE: func(cmd *cobra.Command, _ []string) error {
			mode := a.outputMode(cmd)
			service := statusservice.NewService()
			check := service.Local
			if live {
				check = service.Check
			}
			report, err := check(cmd.Context())
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return exitError{code: 130}
				}
				return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
			}
			items := report.Items
			exitCode := statusExitCode(items)
			if exitCode != 0 {
				return a.reportDiagnostic(mode, commandDiagnostic{Code: "status_failed", ExitCode: exitCode,
					Message: "one or more checks failed", Details: map[string]any{"items": statusDiagnosticRows(items)}, Run: "workledger config --origin"})
			}
			for _, item := range items {
				if item.Status == "warning" {
					fmt.Fprintf(a.stderr, "Warning: %s: %s\n", item.Target, item.Message)
				}
			}

			if mode == "json" {
				rows := make([]map[string]any, 0, len(items))
				for _, item := range items {
					rows = append(rows, map[string]any{
						"category": item.Category,
						"target":   item.Target,
						"status":   item.Status,
						"message":  item.Message,
					})
				}
				if err := a.writeJSON(map[string]any{"items": rows}); err != nil {
					return err
				}
			} else if err := renderTable(a.stdout, []string{"CATEGORY", "TARGET", "STATUS", "MESSAGE"}, statusRows(items)); err != nil {
				return err
			}

			return nil
		},
	}
}

func (a *app) newRoutingCommand() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: commandAnnotations("configuration.md", 0),
		Use:         "routing",
		Short:       "Routing diagnostics",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	cmd.AddCommand(a.newRoutingListCommand())
	explain := a.newRouteExplainCommand()
	cmd.AddCommand(explain)
	return cmd
}

func (a *app) newRoutingListCommand() *cobra.Command {
	return &cobra.Command{
		Example: commandExamples("workledger routing list", "workledger routing list --json"),
		Use:     "list",
		Short:   "List routing rules",
		RunE: func(cmd *cobra.Command, _ []string) error {
			mode := a.outputMode(cmd)
			effective, issues, err := config.ValidateExisting()
			if err != nil {
				return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
			}
			if len(issues) > 0 {
				return a.fail(mode, 2, "validation_error", "config validation failed", issues)
			}
			rules := config.RouteRules(effective)
			if mode == "json" {
				items := make([]map[string]any, 0, len(rules))
				for _, rule := range rules {
					items = append(items, map[string]any{
						"adapter_family": rule.AdapterFamily,
						"instance":       rule.Instance,
						"profile":        rule.Profile,
						"mode":           rule.Mode,
						"source_prefix":  rule.SourcePrefix,
						"target_issue":   emptyToNil(rule.TargetIssue),
					})
				}
				return a.writeJSON(map[string]any{"items": items})
			}
			rows := make([][]string, 0, len(rules))
			for _, rule := range rules {
				rows = append(rows, []string{rule.AdapterFamily, rule.Instance, rule.Profile, rule.Mode, rule.SourcePrefix, rule.TargetIssue})
			}
			return renderTable(a.stdout, []string{"ADAPTER", "INSTANCE", "PROFILE", "MODE", "PREFIX", "TARGET_ISSUE"}, rows)
		},
	}
}

func (a *app) newRouteCommand() *cobra.Command {
	cmd := &cobra.Command{
		Example: commandExamples("workledger routing explain PROJ-123", "workledger routing explain PROJ-123 --json"),
		Use:     "route",
		Short:   "Inspect one issue route",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	cmd.AddCommand(a.newRouteExplainCommand())
	return cmd
}

func (a *app) newRouteExplainCommand() *cobra.Command {
	return &cobra.Command{
		Example:           commandExamples("workledger routing explain PROJ-123", "workledger routing explain PROJ-123 --json"),
		ValidArgsFunction: a.completeIssueKeyArgs,
		Use:               "explain <issue-key>",
		Short:             "Explain route ownership and reporting matches",
		Args:              cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			mode := a.outputMode(cmd)
			issueKey := strings.TrimSpace(args[0])
			if !worklogs.IsValidIssueKey(issueKey) {
				return a.fail(mode, 2, "validation_error", "issue must match <PROJECTKEY>-<NUMBER>", nil)
			}
			effective, issues, err := config.ValidateExisting()
			if err != nil {
				return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
			}
			if len(issues) > 0 {
				return a.fail(mode, 2, "validation_error", "config validation failed", issues)
			}
			explanation := config.ExplainRoute(effective, issueKey)
			if mode == "json" {
				return a.writeJSON(routeExplanationJSON(explanation))
			}
			if _, err := fmt.Fprintf(a.stdout, "result=%s issue=%s clockify_project=%s\n", explanation.Result, explanation.IssueKey, displayOrDash(clockifyProjectName(explanation.ClockifyProject))); err != nil {
				return err
			}
			return renderTable(a.stdout, []string{"TYPE", "ADAPTER", "INSTANCE", "PROFILE", "PREFIX", "TARGET_ISSUE"}, routeExplanationRows(explanation))
		},
	}
}

func (a *app) newClockifyCommand() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: commandAnnotations("configuration.md", 0),
		Example:     commandExamples("workledger clockify mappings validate", "workledger clockify mappings validate --json"),
		Use:         "clockify",
		Short:       "Clockify diagnostics",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	mappings := &cobra.Command{
		Use:     "mappings",
		Example: commandExamples("workledger clockify mappings validate", "workledger clockify mappings validate --json"),
		Short:   "Clockify project mapping diagnostics",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	mappings.AddCommand(a.newClockifyMappingsValidateCommand())
	cmd.AddCommand(mappings)
	cmd.AddCommand(a.newSetupClockifyCommand("setup"))
	return cmd
}

func (a *app) newClockifyMappingsValidateCommand() *cobra.Command {
	return &cobra.Command{
		Annotations: commandAnnotations("", requireNetwork),
		Example:     commandExamples("workledger clockify mappings validate", "workledger clockify mappings validate --json"),
		Use:         "validate",
		Short:       "Validate Clockify project mappings",
		RunE: func(cmd *cobra.Command, _ []string) error {
			mode := a.outputMode(cmd)
			effective, issues, err := config.ValidateExisting()
			if err != nil {
				return a.fail(mode, 1, "unexpected_error", err.Error(), nil)
			}
			if len(issues) > 0 {
				return a.fail(mode, 2, "validation_error", "config validation failed", issues)
			}
			clockifyCfg, err := config.ResolveClockifyConfig(effective)
			if err != nil {
				return a.fail(mode, 2, "validation_error", err.Error(), nil)
			}

			client := clockifyadapter.NewClient(clockifyCfg.Auth.APIKey)
			projects, err := client.ListProjects(cmd.Context(), clockifyCfg.WorkspaceID)
			if err != nil {
				return a.handleClockifyError(mode, err)
			}

			byName := map[string]int{}
			for _, project := range projects {
				byName[project.Name]++
			}

			audit := config.AuditClockifyMappings(effective)
			rows := make([]clockifyMappingRow, 0)
			exitCode := 0
			if effective.File.Clockify != nil && effective.File.Clockify.ProjectMapping != nil {
				prefixes := make([]string, 0, len(effective.File.Clockify.ProjectMapping.IssuePrefixes))
				for prefix := range effective.File.Clockify.ProjectMapping.IssuePrefixes {
					prefixes = append(prefixes, prefix)
				}
				sort.Strings(prefixes)
				for _, prefix := range prefixes {
					projectName := effective.File.Clockify.ProjectMapping.IssuePrefixes[prefix]
					status := "ok"
					message := "resolved"
					switch byName[projectName] {
					case 0:
						status = "error"
						message = "project not found"
						if exitCode == 0 {
							exitCode = 4
						}
					case 1:
					default:
						status = "error"
						message = "project name is ambiguous"
						if exitCode == 0 {
							exitCode = 5
						}
					}
					rows = append(rows, clockifyMappingRow{Prefix: prefix, Project: projectName, Status: status, Message: message})
				}
			}
			for _, prefix := range audit.MissingPrefixes {
				rows = append(rows, clockifyMappingRow{Prefix: prefix, Status: "warning", Message: "routed prefix has no mapping"})
			}
			for _, prefix := range audit.OrphanedPrefixes {
				project := ""
				if effective.File.Clockify != nil && effective.File.Clockify.ProjectMapping != nil {
					project = effective.File.Clockify.ProjectMapping.IssuePrefixes[prefix]
				}
				rows = append(rows, clockifyMappingRow{Prefix: prefix, Project: project, Status: "warning", Message: "mapping prefix is not referenced by Jira routing"})
			}

			resolved := false
			diagnostics := make([]map[string]any, 0)
			for _, row := range rows {
				resolved = resolved || row.Status == "ok"
				if row.Status != "ok" {
					diagnostics = append(diagnostics, map[string]any{"prefix": row.Prefix, "project": emptyToNil(row.Project), "status": row.Status, "message": row.Message})
				}
			}
			if exitCode != 0 && !resolved {
				return a.reportDiagnostic(mode, commandDiagnostic{Code: "clockify_mapping_failed", ExitCode: exitCode,
					Message: "no Clockify mappings resolved", Run: "workledger config --origin", Details: diagnostics})
			}
			if mode == "json" {
				items := make([]map[string]any, 0, len(rows))
				for _, row := range rows {
					items = append(items, map[string]any{
						"prefix":  row.Prefix,
						"project": emptyToNil(row.Project),
						"status":  row.Status,
						"message": row.Message,
					})
				}
				if err := a.writeJSON(map[string]any{"items": items}); err != nil {
					return err
				}
			} else if err := renderTable(a.stdout, []string{"PREFIX", "PROJECT", "STATUS", "MESSAGE"}, clockifyMappingRows(rows)); err != nil {
				return err
			}

			if exitCode != 0 {
				return a.reportDiagnostic(mode, commandDiagnostic{Code: "partial_success", ExitCode: 6,
					Message: "some Clockify mappings failed", Run: "workledger config --origin", Details: diagnostics})
			}
			return nil
		},
	}
}

type statusItem = statusservice.Item

type clockifyMappingRow struct {
	Prefix  string
	Project string
	Status  string
	Message string
}

func statusRows(items []statusItem) [][]string {
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		rows = append(rows, []string{item.Category, item.Target, item.Status, item.Message})
	}
	return rows
}

func statusExitCode(items []statusItem) int {
	for _, item := range items {
		switch item.FailureKind {
		case statusservice.FailureInternal:
			return 1
		case statusservice.FailureValidation:
			return 2
		case statusservice.FailureNotFound:
			return 4
		case statusservice.FailureAuth:
			return 3
		case statusservice.FailureRemote:
			return 1
		}
	}
	return 0
}

func statusDiagnosticRows(items []statusItem) []map[string]string {
	rows := make([]map[string]string, 0)
	for _, item := range items {
		rows = append(rows, map[string]string{"category": item.Category, "target": item.Target, "status": item.Status, "message": item.Message})
	}
	return rows
}

func routeExplanationJSON(explanation config.RouteExplanation) map[string]any {
	return map[string]any{
		"issue_key":         explanation.IssueKey,
		"result":            explanation.Result,
		"ownership_matches": routeRulesJSON(explanation.OwnershipMatches),
		"reporting_matches": routeRulesJSON(explanation.ReportingMatches),
		"clockify_project":  clockifyProjectJSON(explanation.ClockifyProject),
	}
}

func routeRulesJSON(rules []config.RouteRule) []map[string]any {
	items := make([]map[string]any, 0, len(rules))
	for _, rule := range rules {
		items = append(items, map[string]any{
			"adapter_family": rule.AdapterFamily,
			"instance":       rule.Instance,
			"profile":        rule.Profile,
			"mode":           rule.Mode,
			"source_prefix":  rule.SourcePrefix,
			"target_issue":   emptyToNil(rule.TargetIssue),
		})
	}
	return items
}

func clockifyProjectJSON(item *config.ClockifyProjectResolution) any {
	if item == nil {
		return nil
	}
	return map[string]any{
		"project_name":  item.ProjectName,
		"source_prefix": emptyToNil(item.SourcePrefix),
		"used_default":  item.UsedDefault,
	}
}

func routeExplanationRows(explanation config.RouteExplanation) [][]string {
	rows := make([][]string, 0, len(explanation.OwnershipMatches)+len(explanation.ReportingMatches))
	for _, rule := range explanation.OwnershipMatches {
		rows = append(rows, []string{"ownership", rule.AdapterFamily, rule.Instance, rule.Profile, rule.SourcePrefix, rule.TargetIssue})
	}
	for _, rule := range explanation.ReportingMatches {
		rows = append(rows, []string{"reporting", rule.AdapterFamily, rule.Instance, rule.Profile, rule.SourcePrefix, rule.TargetIssue})
	}
	return rows
}

func clockifyProjectName(item *config.ClockifyProjectResolution) string {
	if item == nil {
		return ""
	}
	return item.ProjectName
}

func clockifyMappingRows(items []clockifyMappingRow) [][]string {
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		rows = append(rows, []string{item.Prefix, item.Project, item.Status, item.Message})
	}
	return rows
}

func parseProjectMappings(values []string) (map[string]string, error) {
	items := make(map[string]string, len(values))
	for _, value := range values {
		prefix, project, ok := strings.Cut(value, "=")
		if !ok || strings.TrimSpace(prefix) == "" || strings.TrimSpace(project) == "" {
			return nil, fmt.Errorf("invalid project-map %q: expected PREFIX=PROJECT", value)
		}
		items[strings.TrimSpace(prefix)] = strings.TrimSpace(project)
	}
	return items, nil
}
