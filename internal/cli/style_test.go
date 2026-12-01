package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/solitus0/workledger/internal/config"
	"github.com/solitus0/workledger/internal/reconcile"
)

func TestFreshLedgerAndStreams(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(t.TempDir(), "state"))
	cfg, err := config.LoadEffective()
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"status", "--json"}, {"worklogs", "list"}} {
		result := runCLI(t, args...)
		if result.code != 0 || result.stderr != "" {
			t.Fatalf("%v: %+v", args, result)
		}
		if args[0] == "worklogs" && result.stdout != "" {
			t.Fatalf("empty plain collection sent data: %q", result.stdout)
		}
	}
	preview := runCLI(t, "worklogs", "fit", "--duration", "20m", "--description", "Fixture", "--preview", "--json")
	if preview.code != 0 {
		t.Fatalf("preview: %+v", preview)
	}
	token := decodeJSONMap(t, []byte(preview.stdout))["review_token"].(string)
	for _, path := range []string{cfg.ConfigPath, cfg.SQLitePath} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("read or preview created %s: %v", path, err)
		}
	}
	args := []string{"worklogs", "fit", "--duration", "20m", "--description", "Fixture", "--if-match", token, "--json"}
	if result := runCLI(t, args...); result.code != 0 {
		t.Fatalf("first write: %+v", result)
	}
	if result := runCLI(t, args...); result.code != 5 || result.stdout != "" || !strings.Contains(result.stderr, "placement changed") {
		t.Fatalf("unsafe replay: %+v", result)
	}
	list := runCLI(t, "worklogs", "list")
	if list.code != 0 || strings.Count(list.stdout, "\n") != 1 || !strings.Contains(list.stdout, "\tFixture") {
		t.Fatalf("plain list: %+v", list)
	}
}

func TestCLIStyleUsageAndPromptContracts(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CI", "true")
	originalReader, originalWriter := isTTYReader, isTTYWriter
	isTTYReader = func(io.Reader) bool { return true }
	isTTYWriter = func(io.Writer) bool { return true }
	t.Cleanup(func() { isTTYReader, isTTYWriter = originalReader, originalWriter })

	setup := runCLIWithInput(t, "", "setup", "jira-cloud", "--json")
	if setup.code != 2 || setup.stdout != "" || !strings.Contains(setup.stderr, "--instance") {
		t.Fatalf("setup in CI: %+v", setup)
	}
	typo := runCLI(t, "worklogs", "list", "--todai", "--json")
	if typo.code != 2 || typo.stdout != "" || !strings.Contains(typo.stderr, "did you mean --today") {
		t.Fatalf("flag typo: %+v", typo)
	}
	help := runCLI(t, "help", "worklogs", "add", "--json")
	if help.code != 0 || decodeJSONMap(t, []byte(help.stdout))["command"] != "workledger worklogs add" {
		t.Fatalf("machine help: %+v", help)
	}
}

func TestCLIStyleProtectsPermanentTrashClear(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if result := runCLI(t, "trash", "clear", "--yes", "--json"); result.code != 2 || result.stdout != "" {
		t.Fatalf("blanket flag accepted: %+v", result)
	}
	if result := runCLI(t, "trash", "clear", "--preview", "--json"); result.code != 0 {
		t.Fatalf("preview: %+v", result)
	}
}

func TestConfigOriginsRespectLayerPrecedence(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, layer := range []struct{ env, body string }{
		{"WORKLEDGER_SYSTEM_CONFIG", "local_timezone: UTC\nworklogs:\n  day_start: '07:00'\n"},
		{"WORKLEDGER_CONFIG", "worklogs:\n  day_start: '08:00'\n  daily_minimum_quota_seconds: 14400\n"},
		{"WORKLEDGER_PROJECT_CONFIG", "local_timezone: Europe/Vilnius\nworklogs:\n  day_start: '09:00'\n"},
	} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte(layer.body), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv(layer.env, path)
	}
	t.Setenv("WORKLEDGER_TIMEZONE", "America/New_York")
	result := runCLI(t, "config", "--origin", "--json")
	if result.code != 0 {
		t.Fatalf("config origins: %+v", result)
	}
	items := decodeJSONMap(t, []byte(result.stdout))["items"].([]any)
	found := map[string]map[string]any{}
	for _, raw := range items {
		item := raw.(map[string]any)
		found[item["field"].(string)] = item
	}
	if found["worklogs.day_start"]["value"] != "09:00" || found["worklogs.daily_minimum_quota_seconds"]["value"] != float64(14400) ||
		found["local_timezone"]["value"] != "America/New_York" || found["local_timezone"]["origin"] != "WORKLEDGER_TIMEZONE" {
		t.Fatalf("wrong effective configuration: %s", result.stdout)
	}
}

func TestPayloadTimeoutBeforeLedgerProvision(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", filepath.Join(t.TempDir(), "state"))
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	original := os.Stdin
	os.Stdin = reader
	t.Cleanup(func() { os.Stdin = original })

	result := runCLI(t, "worklogs", "apply", "--file", "-", "--timeout", "20ms", "--json")
	if result.code != 1 || result.stdout != "" || decodeErrorPayload(t, result.stderr)["code"] != "timeout" {
		t.Fatalf("blocked explicit payload read: %+v", result)
	}
	cfg, err := config.LoadEffective()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cfg.SQLitePath); !os.IsNotExist(err) {
		t.Fatalf("payload error provisioned a ledger: %v", err)
	}
}

func TestTerminatedDiagnosticMatchesProcessCode(t *testing.T) {
	ctx, stop := context.WithCancelCause(context.Background())
	stop(ErrTerminated)
	var stdout, stderr bytes.Buffer
	code := Run(ctx, []string{"status", "--json"}, &stdout, &stderr)
	diagnostic := decodeErrorPayload(t, stderr.String())
	if code != 143 || stdout.Len() != 0 || diagnostic["exit_code"] != float64(143) || diagnostic["code"] != "terminated" {
		t.Fatalf("exit=%d stdout=%s stderr=%s", code, &stdout, &stderr)
	}
}

func TestManualAndCompletionUseExplicitFormats(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	help := runCLI(t, "help", "worklogs", "list", "--man")
	if help.code != 0 || !strings.HasPrefix(help.stdout, ".TH WORKLEDGER-WORKLOGS-LIST 1") || !strings.Contains(help.stdout, ".SH EXAMPLES") {
		t.Fatalf("manual: %+v", help)
	}
	conflict := runCLI(t, "worklogs", "list", "--help", "--json", "--plain")
	if conflict.code != 2 || conflict.stdout != "" || decodeErrorPayload(t, conflict.stderr)["code"] != "validation_error" {
		t.Fatalf("invalid help format combination: %+v", conflict)
	}
	script := runCLI(t, "completion", "powershell", "--json")
	if script.code != 0 || !strings.Contains(decodeJSONMap(t, []byte(script.stdout))["script"].(string), "Register-ArgumentCompleter") {
		t.Fatalf("completion JSON: %+v", script)
	}
}

func TestInterruptedPlanKeepsCommittedScope(t *testing.T) {
	var stdout, stderr bytes.Buffer
	a := app{stdout: &stdout, stderr: &stderr, context: context.Background()}
	result := reconcile.ApplyResult{PlanID: "review", AppliedCount: 1, UnattemptedCount: 2,
		ScopeResults: []reconcile.ApplyScopeResult{{PlanItemID: "local", ExecutionState: "succeeded"}}}
	err := a.completePlanExecution("json", result, context.Canceled)
	if err.(exitError).code != 130 || decodeJSONMap(t, stdout.Bytes())["applied_count"] != float64(1) ||
		decodeErrorPayload(t, stderr.String())["details"].(map[string]any)["unattempted_count"] != float64(2) {
		t.Fatalf("result lost on cancellation: stdout=%s stderr=%s", &stdout, &stderr)
	}
}

func TestInvalidBatchDoesNotProvisionLedger(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", filepath.Join(t.TempDir(), "state"))
	result := runCLIWithInput(t, `{"adds":[{"started_at":"todayT09:00","duration_seconds":0,"description":"Invalid"}]}`,
		"worklogs", "apply", "--json", "--file", "-")
	if result.code != 2 || result.stdout != "" {
		t.Fatalf("invalid batch: %+v", result)
	}
	cfg, err := config.LoadEffective()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cfg.SQLitePath); !os.IsNotExist(err) {
		t.Fatalf("invalid batch provisioned a ledger: %v", err)
	}
}
