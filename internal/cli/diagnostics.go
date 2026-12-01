package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
)

// ErrTerminated is the cancellation cause installed by the executable for SIGTERM.
var ErrTerminated = errors.New("operation terminated by SIGTERM")

type commandDiagnostic struct {
	Code      string `json:"code"`
	ExitCode  int    `json:"exit_code"`
	Message   string `json:"message"`
	Run       string `json:"run"`
	Retryable bool   `json:"retryable"`
	Details   any    `json:"details,omitempty"`
}

func (a *app) reportDiagnostic(mode string, diagnostic commandDiagnostic) error {
	a.diagnosticWritten = true
	if diagnostic.ExitCode == 130 && a.context != nil && errors.Is(context.Cause(a.context), ErrTerminated) {
		diagnostic.Code, diagnostic.ExitCode, diagnostic.Message = "terminated", 143, ErrTerminated.Error()
	}
	if diagnostic.Run == "" {
		diagnostic.Run = a.rerunHelp()
	}
	diagnostic.Retryable = diagnostic.Retryable || diagnostic.ExitCode == 130 || diagnostic.ExitCode == 143 || diagnostic.Code == "timeout"
	if diagnostic.Code == "validation_error" && diagnostic.ExitCode == 2 && diagnostic.Message == "" {
		diagnostic.Message = "invalid command input"
	}
	a.activityErrorCode = diagnostic.Code
	a.activityErrorMessage = safeActivityErrorMessage(diagnostic.Code)
	if mode == "json" {
		_ = json.NewEncoder(a.stderr).Encode(map[string]commandDiagnostic{"error": diagnostic})
	} else {
		_, _ = fmt.Fprintln(a.stderr, "Error:", diagnostic.Message)
		if a.verbose && diagnostic.Details != nil {
			if details, err := json.MarshalIndent(diagnostic.Details, "  ", "  "); err == nil {
				fmt.Fprintln(a.stderr, string(details))
			}
		}
		_, _ = fmt.Fprintln(a.stderr, "Run:", diagnostic.Run)
	}
	return exitError{code: diagnostic.ExitCode}
}

// Recover the output flag without parsing the flags that caused the error.
func diagnosticOutputFlag(args []string) string {
	var requested string
	var jsonOutput bool
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			if jsonOutput {
				return "json"
			}
			return requested
		case arg == "--json" || arg == "--json=true":
			jsonOutput = true
		case arg == "--json=false":
			jsonOutput = false
		case strings.HasPrefix(arg, "--output="):
			requested = strings.TrimPrefix(arg, "--output=")
		case arg == "--output" || arg == "-o":
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				requested = args[i]
			}
		case strings.HasPrefix(arg, "-o") && len(arg) > 2:
			requested = strings.TrimPrefix(arg[2:], "=")
		}
	}
	if jsonOutput {
		return "json"
	}
	return requested
}

func (a *app) contextDiagnostic(err error) (commandDiagnostic, bool) {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return commandDiagnostic{Code: "timeout", ExitCode: 1, Message: "command timed out"}, true
	case errors.Is(err, context.Canceled):
		return commandDiagnostic{Code: "interrupted", ExitCode: 130, Message: "operation was interrupted"}, true
	default:
		return commandDiagnostic{}, false
	}
}

func (a *app) reportCrash() int {
	command := "workledger"
	if a.command != nil {
		command = a.command.CommandPath()
	}
	const reportURL = "https://github.com/solitus0/workledger/issues/new"
	platform := runtime.GOOS + "/" + runtime.GOARCH
	return a.reportDiagnostic(a.defaultOutputMode(diagnosticOutputFlag(a.args)), commandDiagnostic{
		Code: "internal_crash", ExitCode: 1,
		Message: fmt.Sprintf("Workledger crashed in %s (version %s, %s). Report it at %s", command, Version, platform, reportURL),
		Run:     "workledger version --json",
		Details: map[string]string{"version": Version, "platform": platform, "command": command, "issue_url": reportURL},
	}).(exitError).code
}
