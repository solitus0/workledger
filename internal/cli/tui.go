package cli

import (
	"context"
	"errors"

	workledgertui "github.com/solitus0/workledger/internal/tui"
	"github.com/spf13/cobra"
)

var runTUI = workledgertui.Run

func (a *app) newTUICommand() *cobra.Command {
	return &cobra.Command{
		Annotations: commandAnnotations("keybindings.md", recordActivity),
		Example:     commandExamples("workledger tui", "workledger tui --no-color"),
		Use:         "tui",
		Short:       "Open the optional interactive status and worklog workspace",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) != 0 {
				return a.fail(a.outputMode(cmd), 2, "validation_error", "tui accepts no arguments", nil)
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("output") || cmd.Flags().Changed("json") || cmd.Flags().Changed("plain") {
				return a.fail(a.outputMode(cmd), 2, "validation_error", "tui does not support --output", nil)
			}
			if !isTTYReader(a.stdin) || !a.terminalOutput || a.noInput || isCI() {
				return a.fail(a.outputMode(cmd), 2, "validation_error", "tui requires interactive stdin and stdout terminals", nil)
			}
			if offline, _ := cmd.Flags().GetBool("offline"); offline {
				return a.fail(a.outputMode(cmd), 2, "validation_error", "use local CLI commands with --offline; the TUI supports live tracker operations", nil)
			}
			theme := workledgertui.DefaultTheme()
			theme.NoColor, _ = cmd.Flags().GetBool("no-color")
			if err := runTUI(cmd.Context(), a.stdin, cmd.OutOrStdout(), theme); err != nil {
				if errors.Is(err, context.Canceled) {
					return exitError{code: 130}
				}
				return a.fail(a.outputMode(cmd), 1, "unexpected_error", err.Error(), nil)
			}
			return nil
		},
	}
}
