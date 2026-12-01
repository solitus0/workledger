package cli

import (
	"bytes"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/solitus0/workledger/internal/config"
	"github.com/solitus0/workledger/internal/presets"
	"github.com/solitus0/workledger/internal/reconcile"
	sqlitestore "github.com/solitus0/workledger/internal/store/sqlite"
	"github.com/solitus0/workledger/internal/worklogs"
)

const completionCandidateLimit = 100

type completionCandidate struct {
	value       string
	description string
}

func (a *app) newCompletionCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "completion",
		Short: "Generate a shell completion script",
		Long:  "Generate a Workledger completion script for Bash, Zsh, Fish, or PowerShell.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
		ValidArgsFunction: cobra.NoFileCompletions,
	}

	cmd.AddCommand(a.newShellCompletionCommand("bash"))
	cmd.AddCommand(a.newShellCompletionCommand("zsh"))
	cmd.AddCommand(a.newShellCompletionCommand("fish"))
	cmd.AddCommand(a.newShellCompletionCommand("powershell"))
	return cmd
}

func (a *app) newShellCompletionCommand(shell string) *cobra.Command {
	return &cobra.Command{
		Use:   shell,
		Short: "Generate the completion script for " + shell,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			jsonSelected, _ := cmd.Flags().GetBool("json")
			requested, _ := cmd.Flags().GetString("output")
			if !jsonSelected && requested != "json" {
				return writeCompletion(cmd.Root(), shell, cmd.OutOrStdout())
			}
			var script bytes.Buffer
			if err := writeCompletion(cmd.Root(), shell, &script); err != nil {
				return err
			}
			return a.writeJSON(map[string]string{"shell": shell, "script": script.String()})
		},
		ValidArgsFunction: cobra.NoFileCompletions,
	}
}

func writeCompletion(root *cobra.Command, shell string, out io.Writer) error {
	switch shell {
	case "bash":
		return root.GenBashCompletionV2(out, true)
	case "zsh":
		return root.GenZshCompletion(out)
	case "powershell":
		return root.GenPowerShellCompletionWithDesc(out)
	case "fish":
		return root.GenFishCompletion(out, true)
	default:
		return fmt.Errorf("unsupported completion shell %q", shell)
	}
}

func (a *app) configureCompletions(root *cobra.Command) {
	outputModes := []completionCandidate{
		{value: "table", description: "Human-readable table output"},
		{value: "json", description: "Machine-readable JSON output"},
		{value: "plain", description: "Headerless records"},
	}
	mustRegisterFlagCompletion(root, "output", fixedCompletion(outputModes...))

	visitCommands(root, func(cmd *cobra.Command) {
		if cmd.LocalNonPersistentFlags().Lookup("epic") != nil {
			mustRegisterFlagCompletion(cmd, "epic", a.completeEpicNames)
		}
		if cmd.LocalNonPersistentFlags().Lookup("issue") != nil {
			mustRegisterFlagCompletion(cmd, "issue", a.completeIssueKeys)
		}
		if cmd.LocalNonPersistentFlags().Lookup("progress") != nil {
			mustRegisterFlagCompletion(cmd, "progress", fixedCompletion(
				completionCandidate{value: "auto", description: "Select progress mode automatically"},
				completionCandidate{value: "bar", description: "Interactive progress bar"},
				completionCandidate{value: "plain", description: "Plain progress events"},
				completionCandidate{value: "off", description: "Disable progress output"},
			))
		}
		if cmd.LocalNonPersistentFlags().Lookup("only") != nil {
			mustRegisterFlagCompletion(cmd, "only", fixedCompletion(
				completionCandidate{value: "failed", description: "Retry failed items"},
				completionCandidate{value: "uncertain", description: "Retry uncertain items"},
			))
		}
		if cmd.LocalNonPersistentFlags().Lookup("scope") != nil {
			mustRegisterFlagCompletion(cmd, "scope", fixedCompletion(completionCandidate{value: "local", description: "Local trash"}, completionCandidate{value: "remote", description: "Remote audit trash"}))
		}
		if cmd.CommandPath() == "workledger activity list" {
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
		}

		switch cmd.CommandPath() {
		case "workledger worklogs update", "workledger worklogs delete", "workledger worklogs assign":
			cmd.ValidArgsFunction = a.completeWorklogIDs
		case "workledger trash restore":
			cmd.ValidArgsFunction = a.completeTrashIDs
		case "workledger trash delete":
			cmd.ValidArgsFunction = a.completeAllTrashIDs
		case "workledger plan show", "workledger plan apply", "workledger plan retry":
			cmd.ValidArgsFunction = a.completePlanIDs
		case "workledger presets show", "workledger presets update", "workledger presets delete", "workledger presets apply":
			cmd.ValidArgsFunction = a.completePresetNames
		case "workledger route explain":
			cmd.ValidArgsFunction = a.completeIssueKeyArgs
		case "workledger issues refresh", "workledger issues pull":
			mustRegisterFlagCompletion(cmd, "adapter", fixedCompletion(
				completionCandidate{value: "jira-cloud", description: "Jira Cloud"},
				completionCandidate{value: "jira-data-center", description: "Jira Data Center"},
			))
			if cmd.LocalNonPersistentFlags().Lookup("field") != nil {
				mustRegisterFlagCompletion(cmd, "field", fixedCompletion(
					completionCandidate{value: "max-estimate", description: "Original estimate in seconds"},
				))
			}
			if cmd.LocalNonPersistentFlags().Lookup("output") != nil {
				mustRegisterFlagCompletion(cmd, "output", fixedCompletion(append(outputModes, completionCandidate{value: "plain", description: "One changed issue key per line"})...))
			}
			mustRegisterFlagCompletion(cmd, "instance", a.completeConfiguredInstances)
		case "workledger totals":
			mustRegisterFlagCompletion(cmd, "adapter", fixedCompletion(adapterCompletionCandidates()...))
			mustRegisterFlagCompletion(cmd, "instance", a.completeConfiguredInstances)
			mustRegisterFlagCompletion(cmd, "route-profile", a.completeRouteProfiles)
		case "workledger plan reconcile":
			mustRegisterFlagCompletion(cmd, "adapter", fixedCompletion(adapterCompletionCandidates()...))
			mustRegisterFlagCompletion(cmd, "instance", a.completeConfiguredInstances)
			mustRegisterFlagCompletion(cmd, "route-profile", a.completeRouteProfiles)
		}
	})
}

func (a *app) completePresetNames(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	_, service, cleanup, ok := completionPresetService()
	if !ok {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	defer cleanup()
	items, err := service.List(cmd.Context(), toComplete, completionCandidateLimit)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	candidates := make([]completionCandidate, 0, len(items))
	for _, item := range items {
		candidates = append(candidates, completionCandidate{value: item.Name, description: formatPresetSummary(item)})
	}
	return renderCompletionCandidates(candidates, toComplete, nil), cobra.ShellCompDirectiveNoFileComp
}

func (a *app) completeTrashIDs(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	effective, service, cleanup, ok := completionWorklogService()
	if !ok {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	defer cleanup()
	items, err := service.ListRestorableTrashByIDPrefix(toComplete, completionCandidateLimit)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	candidates := make([]completionCandidate, 0, len(items))
	for _, item := range items {
		candidates = append(candidates, completionCandidate{value: item.ID, description: fmt.Sprintf("%s · %s · %s", item.IssueKey, item.StartedAtUTC.In(effective.Location).Format("2006-01-02 15:04"), item.Description)})
	}
	return renderCompletionCandidates(candidates, toComplete, nil), cobra.ShellCompDirectiveNoFileComp
}

func (a *app) completeAllTrashIDs(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	effective, service, cleanup, ok := completionWorklogService()
	if !ok {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	defer cleanup()
	items, err := service.ListTrashByIDPrefix(toComplete, completionCandidateLimit)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	candidates := make([]completionCandidate, 0, len(items))
	for _, item := range items {
		candidates = append(candidates, completionCandidate{value: item.ID, description: fmt.Sprintf("%s · %s · %s", item.IssueKey, item.StartedAtUTC.In(effective.Location).Format("2006-01-02 15:04"), item.Description)})
	}
	return renderCompletionCandidates(candidates, toComplete, nil), cobra.ShellCompDirectiveNoFileComp
}

func visitCommands(command *cobra.Command, visit func(*cobra.Command)) {
	visit(command)
	for _, child := range command.Commands() {
		visitCommands(child, visit)
	}
}

func mustRegisterFlagCompletion(cmd *cobra.Command, name string, completion cobra.CompletionFunc) {
	if err := cmd.RegisterFlagCompletionFunc(name, completion); err != nil {
		panic(fmt.Sprintf("register completion for %s --%s: %v", cmd.CommandPath(), name, err))
	}
}

func fixedCompletion(candidates ...completionCandidate) cobra.CompletionFunc {
	return func(cmd *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return renderCompletionCandidates(candidates, toComplete, selectedFlagValues(cmd)), cobra.ShellCompDirectiveNoFileComp
	}
}

func adapterCompletionCandidates() []completionCandidate {
	return []completionCandidate{
		{value: "clockify", description: "Clockify"},
		{value: "jira-cloud", description: "Jira Cloud"},
		{value: "jira-data-center", description: "Jira Data Center"},
	}
}

func selectedFlagValues(cmd *cobra.Command) map[string]struct{} {
	selected := map[string]struct{}{}
	flag := cmd.Flag("adapter")
	if flag == nil || !flag.Changed {
		return selected
	}
	if flag.Value.Type() == "stringArray" {
		values, _ := cmd.Flags().GetStringArray("adapter")
		for _, value := range values {
			selected[value] = struct{}{}
		}
	}
	return selected
}

func renderCompletionCandidates(candidates []completionCandidate, prefix string, excluded map[string]struct{}) []string {
	prefix = strings.ToLower(strings.TrimSpace(prefix))
	items := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		if _, skip := excluded[candidate.value]; skip {
			continue
		}
		if prefix != "" && !strings.HasPrefix(strings.ToLower(candidate.value), prefix) {
			continue
		}
		value := sanitizeCompletionText(candidate.value)
		description := sanitizeCompletionText(candidate.description)
		if value == "" {
			continue
		}
		if description == "" {
			items = append(items, value)
		} else {
			items = append(items, value+"\t"+description)
		}
	}
	return items
}

func sanitizeCompletionText(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

func (a *app) completeWorklogIDs(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 && cmd.Name() != "assign" {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	effective, service, cleanup, ok := completionWorklogService()
	if !ok {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	defer cleanup()

	items, err := service.ListActiveByIDPrefix(toComplete, completionCandidateLimit)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	candidates := make([]completionCandidate, 0, len(items))
	selected := map[string]struct{}{}
	for _, id := range args {
		selected[id] = struct{}{}
	}
	for _, item := range items {
		if cmd.Name() == "assign" && item.IssueKey != "" {
			continue
		}
		description := fmt.Sprintf("%s · %s · %s", worklogs.DisplayIssueKey(item.IssueKey), item.StartedAtUTC.In(effective.Location).Format("2006-01-02 15:04"), item.Description)
		candidates = append(candidates, completionCandidate{value: item.ID, description: description})
	}
	return renderCompletionCandidates(candidates, toComplete, selected), cobra.ShellCompDirectiveNoFileComp
}

func (a *app) completePlanIDs(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	effective, service, cleanup, ok := completionPlanService()
	if !ok {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	defer cleanup()

	items, err := service.ListPlansByIDPrefix(toComplete, completionCandidateLimit)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	candidates := make([]completionCandidate, 0, len(items))
	for _, item := range items {
		description := fmt.Sprintf("%s · %s · %s", item.Direction, item.ExecutionState, item.CreatedAt.In(effective.Location).Format("2006-01-02 15:04"))
		candidates = append(candidates, completionCandidate{value: item.ID, description: description})
	}
	return renderCompletionCandidates(candidates, toComplete, nil), cobra.ShellCompDirectiveNoFileComp
}

func (a *app) completeIssueKeys(cmd *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	_, service, cleanup, ok := completionWorklogService()
	if !ok {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	defer cleanup()

	items, err := service.ListKnownIssueKeys(cmd.Context(), toComplete, completionCandidateLimit)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	candidates := make([]completionCandidate, 0, len(items))
	for _, item := range items {
		candidates = append(candidates, completionCandidate{value: item, description: "Known local issue"})
	}
	return renderCompletionCandidates(candidates, toComplete, nil), cobra.ShellCompDirectiveNoFileComp
}

func (a *app) completeIssueKeyArgs(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return a.completeIssueKeys(cmd, args, toComplete)
}

func (a *app) completeConfiguredInstances(cmd *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	effective, err := config.LoadEffective()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	allowed := supportedAdapterFamilies(cmd)
	selected := selectedStringArrayFlagValues(cmd, "instance")
	byName := map[string][]string{}
	if _, ok := allowed["clockify"]; ok && effective.File.Clockify != nil {
		byName[config.ClockifyInstanceName] = append(byName[config.ClockifyInstanceName], "clockify")
	}
	if _, ok := allowed["jira-cloud"]; ok && effective.File.JiraCloud != nil {
		for name := range effective.File.JiraCloud.Instances {
			byName[name] = append(byName[name], "jira-cloud")
		}
	}
	if _, ok := allowed["jira-data-center"]; ok && effective.File.JiraData != nil {
		for name := range effective.File.JiraData.Instances {
			byName[name] = append(byName[name], "jira-data-center")
		}
	}
	return renderNamedScopes(byName, toComplete, selected), cobra.ShellCompDirectiveNoFileComp
}

func (a *app) completeRouteProfiles(cmd *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	effective, err := config.LoadEffective()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	allowed := supportedAdapterFamilies(cmd)
	selectedInstances := selectedFlagValueSet(cmd, "instance")
	byName := map[string][]string{}
	if _, ok := allowed["jira-cloud"]; ok && effective.File.JiraCloud != nil {
		collectRouteProfiles(byName, "jira-cloud", effective.File.JiraCloud.Instances, selectedInstances)
	}
	if _, ok := allowed["jira-data-center"]; ok && effective.File.JiraData != nil {
		collectRouteProfiles(byName, "jira-data-center", effective.File.JiraData.Instances, selectedInstances)
	}
	return renderNamedScopes(byName, toComplete, nil), cobra.ShellCompDirectiveNoFileComp
}

func supportedAdapterFamilies(cmd *cobra.Command) map[string]struct{} {
	allowed := map[string]struct{}{}
	values := selectedFlagValueSet(cmd, "adapter")
	if len(values) > 0 {
		return values
	}
	switch cmd.CommandPath() {
	case "workledger issues refresh", "workledger issues pull":
		allowed["jira-cloud"] = struct{}{}
		allowed["jira-data-center"] = struct{}{}
	default:
		allowed["clockify"] = struct{}{}
		allowed["jira-cloud"] = struct{}{}
		allowed["jira-data-center"] = struct{}{}
	}
	return allowed
}

func selectedFlagValueSet(cmd *cobra.Command, name string) map[string]struct{} {
	values := map[string]struct{}{}
	flag := cmd.Flag(name)
	if flag == nil || !flag.Changed {
		return values
	}
	if flag.Value.Type() == "stringArray" {
		items, _ := cmd.Flags().GetStringArray(name)
		for _, item := range items {
			values[item] = struct{}{}
		}
		return values
	}
	value, _ := cmd.Flags().GetString(name)
	if value != "" {
		values[value] = struct{}{}
	}
	return values
}

func selectedStringArrayFlagValues(cmd *cobra.Command, name string) map[string]struct{} {
	flag := cmd.Flag(name)
	if flag == nil || !flag.Changed || flag.Value.Type() != "stringArray" {
		return nil
	}
	return selectedFlagValueSet(cmd, name)
}

func renderNamedScopes(byName map[string][]string, prefix string, excluded map[string]struct{}) []string {
	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	sort.Strings(names)
	candidates := make([]completionCandidate, 0, len(names))
	for _, name := range names {
		scopes := byName[name]
		sort.Strings(scopes)
		scopes = compactStrings(scopes)
		candidates = append(candidates, completionCandidate{value: name, description: strings.Join(scopes, ", ")})
	}
	return renderCompletionCandidates(candidates, prefix, excluded)
}

func compactStrings(items []string) []string {
	if len(items) < 2 {
		return items
	}
	result := items[:1]
	for _, item := range items[1:] {
		if item != result[len(result)-1] {
			result = append(result, item)
		}
	}
	return result
}

func collectRouteProfiles[T config.JiraCloudInstance | config.JiraDataCenterInstance](byName map[string][]string, family string, instances map[string]T, selected map[string]struct{}) {
	for name, raw := range instances {
		if len(selected) > 0 {
			if _, ok := selected[name]; !ok {
				continue
			}
		}
		var routes *config.JiraInstanceRoutes
		switch instance := any(raw).(type) {
		case config.JiraCloudInstance:
			routes = instance.Routing
		case config.JiraDataCenterInstance:
			routes = instance.Routing
		}
		if routes == nil {
			continue
		}
		for profile := range routes.Profiles {
			byName[profile] = append(byName[profile], family+"/"+name)
		}
	}
}

func completionWorklogService() (config.EffectiveConfig, *worklogs.Service, func(), bool) {
	effective, store, cleanup, ok := completionStore()
	if !ok {
		return config.EffectiveConfig{}, nil, nil, false
	}
	return effective, worklogs.NewService(store), cleanup, true
}

func completionPresetService() (config.EffectiveConfig, *presets.Service, func(), bool) {
	effective, store, cleanup, ok := completionStore()
	if !ok {
		return config.EffectiveConfig{}, nil, nil, false
	}
	return effective, presets.NewService(store), cleanup, true
}

func completionPlanService() (config.EffectiveConfig, *reconcile.Service, func(), bool) {
	effective, store, cleanup, ok := completionStore()
	if !ok {
		return config.EffectiveConfig{}, nil, nil, false
	}
	return effective, reconcile.NewService(store), cleanup, true
}

func completionStore() (config.EffectiveConfig, *sqlitestore.Store, func(), bool) {
	effective, err := config.LoadEffective()
	if err != nil {
		return config.EffectiveConfig{}, nil, nil, false
	}
	store, err := sqlitestore.OpenExistingReadOnly(effective.SQLitePath)
	if err != nil {
		return config.EffectiveConfig{}, nil, nil, false
	}
	return effective, store, func() { _ = store.Close() }, true
}

func (a *app) completeEpicNames(cmd *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	_, service, cleanup, ok := completionWorklogService()
	if !ok {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	defer cleanup()
	items, err := service.SearchIssues(cmd.Context(), "", "", "")
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	candidates := make([]completionCandidate, 0)
	for _, group := range worklogs.GroupIssueEpics(items) {
		if group.Epic != "" {
			candidates = append(candidates, completionCandidate{value: group.Epic, description: fmt.Sprintf("%d local issues", group.IssueCount)})
		}
	}
	values := renderCompletionCandidates(candidates, toComplete, nil)
	return values[:min(len(values), completionCandidateLimit)], cobra.ShellCompDirectiveNoFileComp
}
