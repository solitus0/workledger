package cli

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	clockifyadapter "github.com/solitus0/workledger/internal/adapter/clockify"
	"github.com/solitus0/workledger/internal/config"
	"github.com/solitus0/workledger/internal/progress"
	workledgertui "github.com/solitus0/workledger/internal/tui"
	"github.com/solitus0/workledger/internal/worklogs"
	_ "modernc.org/sqlite"
)

func TestVersionJSONWithoutConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}

	code := Run(context.Background(), []string{"version", "--output", "json"}, stdout, stderr)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d, stderr=%s", code, stderr.String())
	}

	payload := decodeJSONMap(t, stdout.Bytes())
	if payload["version"] != Version {
		t.Fatalf("expected version %q, got %#v", Version, payload["version"])
	}
}

func TestVersionLongFlagWithoutConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	result := runCLI(t, "--version")
	if result.code != 0 {
		t.Fatalf("expected exit 0, got %d, stderr=%s", result.code, result.stderr)
	}
	if result.stdout != Version+"\n" {
		t.Fatalf("expected version output %q, got %q", Version+"\n", result.stdout)
	}
	if result.stderr != "" {
		t.Fatalf("expected empty stderr, got %q", result.stderr)
	}
}

func TestVersionShortFlagJSONWithoutConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}

	code := Run(context.Background(), []string{"-v", "--output", "json"}, stdout, stderr)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d, stderr=%s", code, stderr.String())
	}

	payload := decodeJSONMap(t, stdout.Bytes())
	if payload["version"] != Version {
		t.Fatalf("expected version %q, got %#v", Version, payload["version"])
	}
	if stderr.Len() != 0 {
		t.Fatalf("expected empty stderr, got %q", stderr.String())
	}
}

func TestHelpShowsAcceptedDateFormatsAndExamples(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		contains []string
	}{
		{
			name: "worklogs add",
			args: []string{"worklogs", "add", "--help"},
			contains: []string{
				"Local started timestamp: YYYY-MM-DDTHH:MM",
				"monTHH:MM, tueTHH:MM, wedTHH:MM",
				"UTC started timestamp in RFC3339",
				"workledger worklogs add --issue PROJ-123 --started todayT09:00",
				"Date filter modifiers:",
				"--week-offset int",
			},
		},
		{
			name: "worklogs context",
			args: []string{"worklogs", "context", "--help"},
			contains: []string{
				"From Date selector: YYYY-MM-DD",
				"mon, tue, wed, thu, fri, sat, sun",
				"Clock time in HH:MM, e.g. 09:00",
				"Lunch exclusion window in HH:MM-HH:MM",
				"Weekday filters:",
			},
		},
		{
			name: "worklogs apply",
			args: []string{"worklogs", "apply", "--help"},
			contains: []string{
				"Payload timestamps:",
				"started_at uses the same local timestamp grammar as --started",
				"started_at_utc uses RFC3339 UTC, e.g. 2026-05-14T09:00:00Z",
			},
		},
		{
			name: "totals",
			args: []string{"totals", "--help"},
			contains: []string{
				"From Date selector: YYYY-MM-DD",
				"workledger totals --from 2026-05-14 --to 2026-05-16 --adapter clockify",
				"Date filters:",
			},
		},
		{
			name: "plan reconcile",
			args: []string{"plan", "reconcile", "--help"},
			contains: []string{
				"To Date selector: YYYY-MM-DD",
				"workledger plan reconcile --today",
				"Date filter modifiers:",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := runCLI(t, tc.args...)
			if result.code != 0 {
				t.Fatalf("expected help exit 0, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
			}
			help := strings.Join(strings.Fields(result.stdout), " ")
			for _, want := range tc.contains {
				if !strings.Contains(help, want) {
					t.Fatalf("expected help to contain %q, got stdout=%s", want, result.stdout)
				}
			}
		})
	}
}

func TestWorklogsListHelpKeepsGroupedFlagIndentation(t *testing.T) {
	result := runCLI(t, "worklogs", "list", "--help")
	if result.code != 0 {
		t.Fatalf("expected help exit 0, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	for _, want := range []string{
		"workledger worklogs list --mon --week-offset -1",
		"workledger worklogs list --epic \"SBA-october-work\"",
		"Flags:\n      --epic string",
		"\n      --fields string",
		"Date filters:\n      --today",
		"Weekday filters:\n      --mon",
		"Date filter modifiers:\n      --week-offset int",
	} {
		if !strings.Contains(result.stdout, want) {
			t.Fatalf("expected help to contain %q, got stdout=%s", want, result.stdout)
		}
	}
}

func TestWorklogsAddRejectsFullISOLocalTimestampWithExplicitFormatHint(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	result := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started", "2026-05-03T09:00:00+03:00", "--duration", "1h", "--description", "Invalid started", "--output", "json")
	if result.code != 2 {
		t.Fatalf("expected validation error, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if !strings.Contains(result.stdout, "started must use YYYY-MM-DDTHH:MM") {
		t.Fatalf("expected explicit started format hint, got stdout=%s stderr=%s", result.stdout, result.stderr)
	}
	if !strings.Contains(result.stdout, "time must use HH:MM, e.g. 09:00") {
		t.Fatalf("expected explicit HH:MM hint, got stdout=%s stderr=%s", result.stdout, result.stderr)
	}
}

func TestWorklogsAddSupportsSemanticWeekdayStarted(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	result := runCLI(t, "worklogs", "add", "--issue", "APPS-993", "--started", "monT08:00", "--duration", "60m", "--description", "daily gcp metrics / logs monitor", "--output", "json")
	if result.code != 0 {
		t.Fatalf("semantic weekday add failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	payload := decodeJSONMap(t, []byte(result.stdout))
	startedAt, err := time.Parse(time.RFC3339, payload["started_at"].(string))
	if err != nil {
		t.Fatalf("parse started_at: %v", err)
	}
	if startedAt.Weekday() != time.Monday || startedAt.Format("15:04") != "08:00" {
		t.Fatalf("unexpected semantic weekday timestamp %s", startedAt.Format(time.RFC3339))
	}
}

func TestWorklogsAddSemanticWeekdayErrorListsAcceptedGrammar(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	result := runCLI(t, "worklogs", "add", "--issue", "APPS-993", "--started", "nondayT08:00", "--duration", "60m", "--description", "Invalid weekday", "--output", "json")
	if result.code != 2 {
		t.Fatalf("expected validation error, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	want := "date must use YYYY-MM-DD, today, yesterday, tomorrow, mon, tue, wed, thu, fri, sat, sun, +Nd, or -Nd"
	if !strings.Contains(result.stdout, want) {
		t.Fatalf("expected semantic date grammar %q, got stdout=%s stderr=%s", want, result.stdout, result.stderr)
	}
}

func TestWorklogsContextRejectsInvalidDayStartWithExample(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	result := runCLI(t, "worklogs", "context", "--today", "--day-start", "9am", "--output", "json")
	if result.code != 2 {
		t.Fatalf("expected validation error, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if !strings.Contains(result.stdout, "time must use HH:MM, e.g. 09:00") {
		t.Fatalf("expected explicit clock format hint, got stdout=%s stderr=%s", result.stdout, result.stderr)
	}
}

func TestStatusWithoutConfigReportsValidationFailure(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	result := runCLI(t, "status")
	if result.code != 2 {
		t.Fatalf("expected validation error, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if !strings.Contains(result.stdout, "config validation failed") {
		t.Fatalf("expected validation failure in stdout, got stdout=%s stderr=%s", result.stdout, result.stderr)
	}
}

func TestStatusCancellationReturnsExit130(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	code := Run(ctx, []string{"status"}, stdout, stderr)

	if code != 130 {
		t.Fatalf("expected cancellation exit 130, got %d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
}

func TestTUICommandHelpAndValidation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	help := runCLI(t, "tui", "--help")
	if help.code != 0 || !strings.Contains(help.stdout, "interactive status and worklog workspace") {
		t.Fatalf("unexpected tui help code=%d stdout=%s stderr=%s", help.code, help.stdout, help.stderr)
	}

	for _, args := range [][]string{{"tui"}, {"tui", "extra"}, {"tui", "--output", "json"}, {"tui", "--output", "table"}} {
		result := runCLI(t, args...)
		if result.code != 2 {
			t.Fatalf("%v: expected exit 2, got %d stdout=%s stderr=%s", args, result.code, result.stdout, result.stderr)
		}
	}
}

func TestTUICommandMapsUnexpectedFailureToExit1(t *testing.T) {
	originalReader := isTTYReader
	originalWriter := isTTYWriter
	originalRun := runTUI
	isTTYReader = func(io.Reader) bool { return true }
	isTTYWriter = func(io.Writer) bool { return true }
	runTUI = func(context.Context, io.Reader, io.Writer, workledgertui.Theme) error {
		return errors.New("render failed")
	}
	t.Cleanup(func() {
		isTTYReader = originalReader
		isTTYWriter = originalWriter
		runTUI = originalRun
	})

	result := runCLI(t, "tui")
	if result.code != 1 || !strings.Contains(result.stdout, "render failed") {
		t.Fatalf("expected exit 1, got %d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
}

func TestTUICommandMapsCancellationToExit130(t *testing.T) {
	originalReader := isTTYReader
	originalWriter := isTTYWriter
	originalRun := runTUI
	isTTYReader = func(io.Reader) bool { return true }
	isTTYWriter = func(io.Writer) bool { return true }
	runTUI = func(context.Context, io.Reader, io.Writer, workledgertui.Theme) error { return context.Canceled }
	t.Cleanup(func() {
		isTTYReader = originalReader
		isTTYWriter = originalWriter
		runTUI = originalRun
	})

	result := runCLI(t, "tui")
	if result.code != 130 {
		t.Fatalf("expected exit 130, got %d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
}

func TestWorklogsListRejectsMissingSQLiteStoreWithInitGuidance(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "worklogs", "list", "--today")
	if result.code != 2 {
		t.Fatalf("expected validation error, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if !strings.Contains(result.stdout, "SQLite store is not ready; run workledger init.") {
		t.Fatalf("expected sqlite init guidance, got stdout=%s stderr=%s", result.stdout, result.stderr)
	}
}

func TestTrashListRejectsOutdatedSQLiteStoreBeforeRuntimeSQL(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	sqlitePath := filepath.Join(t.TempDir(), "worklogs.db")
	writeConfigAtPath(t, sqlitePath)
	seedLegacySQLiteStoreMissingTrashTable(t, sqlitePath)

	result := runCLI(t, "trash", "list", "--today", "--output", "json")
	if result.code != 2 {
		t.Fatalf("expected validation error, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if strings.Contains(result.stdout, "no such table") {
		t.Fatalf("expected startup validation failure, got %s", result.stdout)
	}
	payload := decodeErrorPayload(t, result.stdout)
	if payload["code"] != "sqlite_store_schema_mismatch" {
		t.Fatalf("expected sqlite_store_schema_mismatch, got %s", result.stdout)
	}
	if payload["message"] != "SQLite store schema is outdated or mismatched; run workledger init to repair it." {
		t.Fatalf("unexpected message %s", result.stdout)
	}
}

func TestPlanApplyRejectsOutdatedSQLiteStoreBeforeRuntimeSQL(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	sqlitePath := filepath.Join(t.TempDir(), "worklogs.db")
	writeConfigAtPath(t, sqlitePath)
	seedLegacySQLiteStoreMissingSavedPlanItemDeliveryKey(t, sqlitePath)

	result := runCLI(t, "plan", "apply", "plan-legacy", "--output", "json")
	if result.code != 2 {
		t.Fatalf("expected validation error, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if strings.Contains(result.stdout, "no such column") {
		t.Fatalf("expected startup validation failure, got %s", result.stdout)
	}
	payload := decodeErrorPayload(t, result.stdout)
	if payload["code"] != "sqlite_store_schema_mismatch" {
		t.Fatalf("expected sqlite_store_schema_mismatch, got %s", result.stdout)
	}
	if payload["message"] != "SQLite store schema is outdated or mismatched; run workledger init to repair it." {
		t.Fatalf("unexpected message %s", result.stdout)
	}
}

func TestWorklogsListKeepsDedicatedUnrecoverableSQLiteFailure(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	sqlitePath := filepath.Join(t.TempDir(), "worklogs.db")
	if err := os.WriteFile(sqlitePath, []byte("not a sqlite database"), 0o600); err != nil {
		t.Fatalf("seed invalid sqlite: %v", err)
	}
	writeConfigAtPath(t, sqlitePath)

	result := runCLI(t, "worklogs", "list", "--today", "--output", "json")
	if result.code != 1 {
		t.Fatalf("expected exit 1, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	payload := decodeJSONMap(t, []byte(result.stdout))
	if payload["reason"] != "sqlite_unrecoverable" {
		t.Fatalf("expected sqlite_unrecoverable reason, got %#v", payload["reason"])
	}
	if payload["message"] != "Local SQLite store is corrupt or incompatible and cannot be repaired safely." {
		t.Fatalf("unexpected message %#v", payload["message"])
	}
	if payload["sqlite_path"] != sqlitePath {
		t.Fatalf("expected sqlite_path %s, got %#v", sqlitePath, payload["sqlite_path"])
	}
	if !strings.Contains(result.stderr, "sqlite_path: "+sqlitePath) {
		t.Fatalf("expected stderr diagnostic path, got %s", result.stderr)
	}
}

func TestInitValidateAndListEmptyForToday(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	configResult := runCLI(t, "config", "--output", "json")
	if configResult.code != 0 {
		t.Fatalf("config failed: code=%d stdout=%s stderr=%s", configResult.code, configResult.stdout, configResult.stderr)
	}
	configPayload := decodeJSONMap(t, []byte(configResult.stdout))
	if configPayload["local_timezone"] != "Europe/Vilnius" {
		t.Fatalf("expected effective local_timezone, got %#v", configPayload["local_timezone"])
	}
	if configPayload["daily_minimum_quota_seconds"] != float64(28800) {
		t.Fatalf("expected effective daily minimum quota, got %#v", configPayload["daily_minimum_quota_seconds"])
	}
	if configPayload["day_start"] != "08:00" || configPayload["day_end"] != "17:00" {
		t.Fatalf("expected effective workday defaults, got %#v", configPayload)
	}
	if configPayload["daily_lunch"] != "12:00-12:45" {
		t.Fatalf("expected effective daily lunch, got %#v", configPayload["daily_lunch"])
	}
	if _, ok := configPayload["effective"]; ok {
		t.Fatalf("expected summary payload without nested effective config, got %#v", configPayload["effective"])
	}

	list := runCLI(t, "worklogs", "list", "--today", "--output", "json")
	if list.code != 0 {
		t.Fatalf("list failed: code=%d stdout=%s stderr=%s", list.code, list.stdout, list.stderr)
	}

	payload := decodeJSONMap(t, []byte(list.stdout))
	if payload["total"].(float64) != 0 {
		t.Fatalf("expected empty list, got %#v", payload["total"])
	}
}

func TestInitTableOutputShowsBootstrapPathsAndNextSteps(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLOCKIFY_API_KEY", "")

	result := runCLI(t, "init")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	expected := fmt.Sprintf(
		"Local worklogs are ready.\n\nConfig:\n  Status: created new config\n  Path: %s\n\nClockify:\n  Status: not auto-configured from CLOCKIFY_API_KEY\n\nDatabase:\n  Path: %s\n\nNext:\n  workledger worklogs add\n\nOptional adapter setup:\n  workledger setup jira-cloud --instance <name>\n  workledger setup jira-data-center --instance <name>\n  workledger setup clockify\n\nInspect anytime:\n  workledger config\n",
		filepath.Join(os.Getenv("HOME"), ".config", "workledger", "config.yaml"),
		filepath.Join(os.Getenv("HOME"), ".local", "share", "workledger", "worklogs.db"),
	)
	if result.stdout != expected {
		t.Fatalf("unexpected init stdout\nexpected:\n%s\ngot:\n%s", expected, result.stdout)
	}
	if result.stderr != "" {
		t.Fatalf("expected empty stderr, got %s", result.stderr)
	}
}

func TestInitTableOutputExplicitlyReportsReusedExistingConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLOCKIFY_API_KEY", "")

	first := runCLI(t, "init")
	if first.code != 0 {
		t.Fatalf("first init failed: code=%d stdout=%s stderr=%s", first.code, first.stdout, first.stderr)
	}

	second := runCLI(t, "init")
	if second.code != 0 {
		t.Fatalf("second init failed: code=%d stdout=%s stderr=%s", second.code, second.stdout, second.stderr)
	}
	if !strings.Contains(second.stdout, "Status: reused existing valid config") {
		t.Fatalf("expected reused config status in stdout, got %s", second.stdout)
	}
	if !strings.Contains(second.stdout, "Clockify:\n  Status: kept existing config") {
		t.Fatalf("expected reused clockify status in stdout, got %s", second.stdout)
	}
}

func TestWorklogsListRequiresTimeSelector(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	list := runCLI(t, "worklogs", "list", "--output", "json")
	if list.code != 2 {
		t.Fatalf("expected validation error, got code=%d stdout=%s stderr=%s", list.code, list.stdout, list.stderr)
	}
	if !strings.Contains(list.stdout, "requires at least one time selector") && !strings.Contains(list.stderr, "requires at least one time selector") {
		t.Fatalf("expected time selector validation message, got stdout=%s stderr=%s", list.stdout, list.stderr)
	}
}

func TestInitWithoutClockifyAPIKeyWritesCommentedTemplate(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLOCKIFY_API_KEY", "")

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	configPath := filepath.Join(os.Getenv("HOME"), ".config", "workledger", "config.yaml")
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	content := string(data)
	if !bytes.Contains(data, []byte("local_timezone: Europe/Vilnius\n")) {
		t.Fatalf("expected default timezone block, got %s", content)
	}
	fragments := []string{
		"worklogs:\n  minimum_duration_seconds: 900\n  # daily_minimum_quota_seconds is for workledger worklogs context\n  daily_minimum_quota_seconds: 28800\n  # day_start and day_end are used for context analysis and automatic worklog placement\n  day_start: 08:00\n  day_end: 17:00\n  # daily_lunch is used for context analysis and automatic worklog placement\n  daily_lunch: 12:00-12:45\n",
		"# clockify:\n#   workspace_id: your-workspace-id\n#   user_id: your-user-id\n#   auth:\n#     api_key_env: CLOCKIFY_API_KEY\n#   project_mapping:\n#     issue_prefixes:\n#       WEB: App Project\n#     default_project: Default Project # fallback project when no issue prefix matches\n#     create_issue_tag_if_missing: true # automation default; create missing issue tags on push\n",
		"# jira_cloud:\n#   instances:\n#     product:\n#       base_url: https://example.atlassian.net\n#       auth:\n#         email: user@example.com\n#         token_env: WORKLEDGER_JIRA_CLOUD_PRODUCT_TOKEN\n#       pull:\n#         exclude_issues: # issue keys that pull must never import into local storage; reporting issues are excluded by default\n#           - REPORT-2\n#       routing:\n#         profiles:\n#           default:\n#             issue_prefixes:\n#               - WEB\n#           # Reconcile this reporting profile with:\n#           # workledger plan reconcile --push --adapter=jira-cloud --instance product --route-profile reporting --today\n#           reporting: # non-default profile for fixed reporting issue routing\n#             reporting_targets: # canonical prefix -> fixed reporting issue key; OPS matches jira_data_center.instances.internal.routing.profiles.default.issue_prefixes\n#               OPS: REPORT-1\n",
		"# jira_data_center:\n#   instances:\n#     internal:\n#       base_url: https://jira.example.com\n#       auth:\n#         bearer:\n#           token_env: WORKLEDGER_JIRA_DC_INTERNAL_TOKEN\n#       routing:\n#         profiles:\n#           default:\n#             issue_prefixes:\n#               - OPS\n",
	}
	for _, fragment := range fragments {
		if !strings.Contains(content, fragment) {
			t.Fatalf("expected scaffold fragment %q, got %s", fragment, content)
		}
	}

	configResult := runCLI(t, "config", "--output", "json")
	if configResult.code != 0 {
		t.Fatalf("config failed: code=%d stdout=%s stderr=%s", configResult.code, configResult.stdout, configResult.stderr)
	}
}

func TestInitRejectsCorruptSQLiteWithDedicatedMessage(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	sqlitePath := filepath.Join(t.TempDir(), "worklogs.db")
	if err := os.WriteFile(sqlitePath, []byte("not a sqlite database"), 0o600); err != nil {
		t.Fatalf("seed invalid sqlite: %v", err)
	}
	writeConfigAtPath(t, sqlitePath)

	result := runCLI(t, "init")
	if result.code != 1 {
		t.Fatalf("expected exit 1, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if result.stdout != "" {
		t.Fatalf("expected empty stdout, got %q", result.stdout)
	}
	if !strings.Contains(result.stderr, "Local SQLite store is corrupt or incompatible and cannot be repaired safely.") {
		t.Fatalf("expected unrecoverable sqlite message, got %s", result.stderr)
	}
	if !strings.Contains(result.stderr, "sqlite_path: "+sqlitePath) {
		t.Fatalf("expected sqlite path in stderr, got %s", result.stderr)
	}
	if !strings.Contains(result.stderr, "inspect, replace, or restore the SQLite file") {
		t.Fatalf("expected next-step guidance, got %s", result.stderr)
	}
}

func TestInitRejectsIncompatibleSQLiteWithDedicatedJSONPayload(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	sqlitePath := filepath.Join(t.TempDir(), "worklogs.db")
	db, err := sql.Open("sqlite", sqlitePath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if _, err := db.Exec(`CREATE TABLE worklogs (
		id TEXT PRIMARY KEY,
		issue_key TEXT NOT NULL,
		started_at_utc TEXT NOT NULL,
		duration_seconds TEXT NOT NULL,
		description TEXT NOT NULL,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`); err != nil {
		t.Fatalf("seed incompatible worklogs: %v", err)
	}
	_ = db.Close()
	writeConfigAtPath(t, sqlitePath)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 1 {
		t.Fatalf("expected exit 1, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	payload := decodeJSONMap(t, []byte(result.stdout))
	if len(payload) != 3 {
		t.Fatalf("expected exact json payload keys, got %#v", payload)
	}
	if payload["reason"] != "sqlite_unrecoverable" {
		t.Fatalf("expected sqlite_unrecoverable reason, got %#v", payload["reason"])
	}
	if payload["message"] != "Local SQLite store is corrupt or incompatible and cannot be repaired safely." {
		t.Fatalf("unexpected message %#v", payload["message"])
	}
	if payload["sqlite_path"] != sqlitePath {
		t.Fatalf("expected sqlite_path %s, got %#v", sqlitePath, payload["sqlite_path"])
	}
	if !strings.Contains(result.stderr, "sqlite_path: "+sqlitePath) {
		t.Fatalf("expected stderr diagnostic path, got %s", result.stderr)
	}
}

func TestInitWithClockifyAPIKeyPersistsActiveClockifyConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	server := newClockifyTestServer(t)
	defer server.Close()

	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()
	t.Setenv("CLOCKIFY_API_KEY", "clockify-key")

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	configPath := filepath.Join(os.Getenv("HOME"), ".config", "workledger", "config.yaml")
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	content := string(data)
	if !bytes.Contains(data, []byte("local_timezone: Europe/Vilnius\n")) {
		t.Fatalf("expected default timezone block, got %s", content)
	}
	if !strings.Contains(content, "worklogs:\n  minimum_duration_seconds: 900\n  # daily_minimum_quota_seconds is for workledger worklogs context\n  daily_minimum_quota_seconds: 28800\n  # day_start and day_end are used for context analysis and automatic worklog placement\n  day_start: 08:00\n  day_end: 17:00\n  # daily_lunch is used for context analysis and automatic worklog placement\n  daily_lunch: 12:00-12:45\n") {
		t.Fatalf("expected daily quota config block, got %s", content)
	}
	if !strings.Contains(content, "clockify:\n  workspace_id: ws-active\n  user_id: user-1\n  auth:\n    api_key_env: CLOCKIFY_API_KEY\n  # project_mapping:\n  #   issue_prefixes:\n  #     WEB: App Project\n  #   default_project: Default Project # fallback project when no issue prefix matches\n  #   create_issue_tag_if_missing: true # automation default; create missing issue tags on push\n") {
		t.Fatalf("expected active clockify config, got %s", content)
	}
	if !strings.Contains(content, "# jira_cloud:\n#   instances:\n#     product:\n#       base_url: https://example.atlassian.net\n") {
		t.Fatalf("expected commented jira cloud reference, got %s", content)
	}
	if !strings.Contains(content, "# jira_data_center:\n#   instances:\n#     internal:\n#       base_url: https://jira.example.com\n") {
		t.Fatalf("expected commented jira data center reference, got %s", content)
	}
	if bytes.Contains(data, []byte("clockify-key")) {
		t.Fatalf("expected active clockify config, got %s", content)
	}

	table := runCLI(t, "init")
	if table.code != 0 {
		t.Fatalf("table init failed: code=%d stdout=%s stderr=%s", table.code, table.stdout, table.stderr)
	}
	if !strings.Contains(table.stdout, "Clockify:\n  Status: kept existing config") {
		t.Fatalf("expected reused clockify status after bootstrap, got %s", table.stdout)
	}
}

func TestInitTableOutputReportsClockifyAutoConfiguredFromDiscoveredEnv(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	server := newClockifyTestServer(t)
	defer server.Close()

	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()
	t.Setenv("CLOCKIFY_API_KEY", "clockify-key")

	result := runCLI(t, "init")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if !strings.Contains(result.stdout, "Clockify:\n  Status: auto-configured from discovered CLOCKIFY_API_KEY") {
		t.Fatalf("expected auto-configured clockify status in stdout, got %s", result.stdout)
	}
}

func TestInitWithClockifyAPIKeySkipsClockifyConfigWhenLookupFails(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/user" {
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()
	t.Setenv("CLOCKIFY_API_KEY", "clockify-key")

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	configPath := filepath.Join(os.Getenv("HOME"), ".config", "workledger", "config.yaml")
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	content := string(data)
	if !bytes.Contains(data, []byte("local_timezone: Europe/Vilnius\n")) {
		t.Fatalf("expected default timezone block, got %s", content)
	}
	if bytes.Contains(data, []byte("\nclockify:\n")) {
		t.Fatalf("expected no active clockify block, got %s", content)
	}
	if !strings.Contains(content, "# clockify:\n#   workspace_id: your-workspace-id\n#   user_id: your-user-id\n#   auth:\n#     api_key_env: CLOCKIFY_API_KEY\n#   project_mapping:\n") {
		t.Fatalf("expected commented clockify scaffold fallback, got %s", content)
	}
	if !strings.Contains(content, "# jira_cloud:\n#   instances:\n#     product:\n#       base_url: https://example.atlassian.net\n") {
		t.Fatalf("expected commented jira cloud reference, got %s", content)
	}
}

func TestInitWithClockifyAPIKeySkipsClockifyConfigWhenLookupIsIncomplete(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/user" {
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"id":"","activeWorkspace":"","defaultWorkspace":""}`))
	}))
	defer server.Close()

	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()
	t.Setenv("CLOCKIFY_API_KEY", "clockify-key")

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	configPath := filepath.Join(os.Getenv("HOME"), ".config", "workledger", "config.yaml")
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	content := string(data)
	if !bytes.Contains(data, []byte("local_timezone: Europe/Vilnius\n")) {
		t.Fatalf("expected default timezone block, got %s", content)
	}
	if bytes.Contains(data, []byte("\nclockify:\n")) {
		t.Fatalf("expected no active clockify block, got %s", content)
	}
	if !strings.Contains(content, "# clockify:\n#   workspace_id: your-workspace-id\n#   user_id: your-user-id\n#   auth:\n#     api_key_env: CLOCKIFY_API_KEY\n#   project_mapping:\n") {
		t.Fatalf("expected commented clockify scaffold fallback, got %s", content)
	}
	if !strings.Contains(content, "# jira_data_center:\n#   instances:\n#     internal:\n#       base_url: https://jira.example.com\n") {
		t.Fatalf("expected commented jira data center reference, got %s", content)
	}
}

func TestSetupJiraCloudCreatesInstanceAndRejectsExisting(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t,
		"setup", "jira-cloud",
		"--instance", "product",
		"--base-url", "https://example.atlassian.net/",
		"--email", "user@example.com",
		"--token-env", "WORKLEDGER_JIRA_TOKEN",
		"--issue-prefix", "AAPP",
		"--output", "json",
	)
	if result.code != 0 {
		t.Fatalf("setup failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	configPath := filepath.Join(os.Getenv("HOME"), ".config", "workledger", "config.yaml")
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, "jira_cloud:") || !strings.Contains(content, "token_env: WORKLEDGER_JIRA_TOKEN") {
		t.Fatalf("expected jira cloud block, got %s", content)
	}
	if strings.Contains(content, "jira-token") {
		t.Fatalf("unexpected inline secret in config: %s", content)
	}

	duplicate := runCLI(t,
		"setup", "jira-cloud",
		"--instance", "product",
		"--base-url", "https://example.atlassian.net",
		"--email", "user@example.com",
		"--token-env", "WORKLEDGER_JIRA_TOKEN",
		"--issue-prefix", "AAPP",
		"--output", "json",
	)
	if duplicate.code != 2 {
		t.Fatalf("expected duplicate setup failure, got code=%d stdout=%s stderr=%s", duplicate.code, duplicate.stdout, duplicate.stderr)
	}
}

func TestSetupJiraCloudTableOutputShowsEnvVarAndVerifyHint(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t,
		"setup", "jira-cloud",
		"--instance", "product",
		"--base-url", "https://example.atlassian.net/",
		"--email", "user@example.com",
		"--token-env", "WORKLEDGER_JIRA_TOKEN",
		"--issue-prefix", "AAPP",
	)
	if result.code != 0 {
		t.Fatalf("setup failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	expected := "Add this environment variable before running adapter commands:\n\nexport WORKLEDGER_JIRA_TOKEN=...\n\nThen verify:\n  workledger status\n"
	if result.stdout != expected {
		t.Fatalf("unexpected setup stdout\nexpected:\n%s\ngot:\n%s", expected, result.stdout)
	}
}

func TestSetupJiraCloudPromptsOnTTY(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	originalTTY := isTTYReader
	isTTYReader = func(io.Reader) bool { return true }
	defer func() { isTTYReader = originalTTY }()

	result := runCLIWithInput(t,
		"product\nhttps://example.atlassian.net\nuser@example.com\nWORKLEDGER_JIRA_TOKEN\nAAPP\n",
		"setup", "jira-cloud",
		"--output", "json",
	)
	if result.code != 0 {
		t.Fatalf("prompted setup failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	payload := decodeJSONMap(t, []byte(result.stdout))
	if payload["adapter"] != "jira-cloud" || payload["instance"] != "product" {
		t.Fatalf("unexpected setup payload %s", result.stdout)
	}
}

func TestSetupJiraDataCenterPromptsOnTTY(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	originalTTY := isTTYReader
	isTTYReader = func(io.Reader) bool { return true }
	defer func() { isTTYReader = originalTTY }()

	result := runCLIWithInput(t,
		"ito\nhttps://jira.example.com\nWORKLEDGER_JIRA_DC_TOKEN\nAAPP\n",
		"setup", "jira-data-center",
		"--output", "json",
	)
	if result.code != 0 {
		t.Fatalf("prompted setup failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	payload := decodeJSONMap(t, []byte(result.stdout))
	if payload["adapter"] != "jira-data-center" || payload["instance"] != "ito" {
		t.Fatalf("unexpected setup payload %s", result.stdout)
	}
}

func TestSetupJiraDataCenterTableOutputShowsEnvVarAndVerifyHint(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t,
		"setup", "jira-data-center",
		"--instance", "ito",
		"--base-url", "https://jira.example.com",
		"--token-env", "WORKLEDGER_JIRA_DC_ITO_TOKEN",
		"--issue-prefix", "AAPP",
	)
	if result.code != 0 {
		t.Fatalf("setup failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	expected := "Add this environment variable before running adapter commands:\n\nexport WORKLEDGER_JIRA_DC_ITO_TOKEN=...\n\nThen verify:\n  workledger status\n"
	if result.stdout != expected {
		t.Fatalf("unexpected setup stdout\nexpected:\n%s\ngot:\n%s", expected, result.stdout)
	}
}

func TestSetupClockifyUsesDefaultEnvAndBootstrapLookup(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	server := newClockifyTestServer(t)
	defer server.Close()

	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()
	t.Setenv("CLOCKIFY_API_KEY", "clockify-key")

	result := runCLI(t, "setup", "clockify", "--output", "json")
	if result.code != 0 {
		t.Fatalf("setup clockify failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	payload := decodeJSONMap(t, []byte(result.stdout))
	if payload["workspace_id"] != "ws-active" || payload["user_id"] != "user-1" {
		t.Fatalf("unexpected setup payload %s", result.stdout)
	}

	configPath := filepath.Join(os.Getenv("HOME"), ".config", "workledger", "config.yaml")
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, "clockify:\n  workspace_id: ws-active\n  user_id: user-1\n  auth:\n    api_key_env: CLOCKIFY_API_KEY\n") {
		t.Fatalf("expected bootstrapped clockify block, got %s", content)
	}
	if strings.Contains(content, "clockify-key") {
		t.Fatalf("unexpected inline secret in config: %s", content)
	}
}

func TestSetupClockifyUsesDefaultWorkspaceFallback(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/user" {
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"id":"user-1","activeWorkspace":"","defaultWorkspace":"ws-default"}`))
	}))
	defer server.Close()

	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()
	t.Setenv("CLOCKIFY_API_KEY", "clockify-key")

	result := runCLI(t, "setup", "clockify", "--output", "json")
	if result.code != 0 {
		t.Fatalf("setup clockify failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	payload := decodeJSONMap(t, []byte(result.stdout))
	if payload["workspace_id"] != "ws-default" || payload["user_id"] != "user-1" {
		t.Fatalf("unexpected setup payload %s", result.stdout)
	}
}

func TestSetupClockifyPromptsForMissingIDAfterLookupOnTTY(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/user" {
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"id":"user-1","activeWorkspace":"","defaultWorkspace":""}`))
	}))
	defer server.Close()

	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()
	t.Setenv("CLOCKIFY_API_KEY", "clockify-key")

	originalTTY := isTTYReader
	isTTYReader = func(io.Reader) bool { return true }
	defer func() { isTTYReader = originalTTY }()

	result := runCLIWithInput(t,
		"manual-workspace\n",
		"setup", "clockify",
		"--output", "json",
	)
	if result.code != 0 {
		t.Fatalf("prompted setup clockify failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	payload := decodeJSONMap(t, []byte(result.stdout))
	if payload["workspace_id"] != "manual-workspace" || payload["user_id"] != "user-1" {
		t.Fatalf("unexpected setup payload %s", result.stdout)
	}
}

func TestSetupClockifyFailsWithoutTTYWhenLookupIncomplete(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/user" {
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"id":"user-1","activeWorkspace":"","defaultWorkspace":""}`))
	}))
	defer server.Close()

	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()
	t.Setenv("CLOCKIFY_API_KEY", "clockify-key")

	result := runCLI(t, "setup", "clockify", "--output", "json")
	if result.code != 2 {
		t.Fatalf("expected setup clockify validation failure, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if !strings.Contains(result.stdout, "workspace-id is required") {
		t.Fatalf("expected workspace-id validation error, got stdout=%s stderr=%s", result.stdout, result.stderr)
	}
}

func TestSetupClockifyUsesCustomAPIKeyEnv(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	server := newClockifyTestServer(t)
	defer server.Close()

	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()
	t.Setenv("CUSTOM_CLOCKIFY_KEY", "clockify-key")

	result := runCLI(t, "setup", "clockify", "--api-key-env", "CUSTOM_CLOCKIFY_KEY", "--output", "json")
	if result.code != 0 {
		t.Fatalf("setup clockify failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	configPath := filepath.Join(os.Getenv("HOME"), ".config", "workledger", "config.yaml")
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if !strings.Contains(string(data), "api_key_env: CUSTOM_CLOCKIFY_KEY") {
		t.Fatalf("expected custom env var name in config, got %s", string(data))
	}
}

func TestConfigSummaryJSONAndTable(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	setClockifyTestEnv(t)
	setJiraCloudTestEnv(t)
	setJiraDataTestEnv(t)
	sqlitePath := filepath.Join(os.Getenv("HOME"), ".local", "share", "workledger", "worklogs.db")
	writeConfigContent(t, "default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: "+sqlitePath+"\nworklogs:\n  minimum_duration_seconds: 900\nclockify:\n  workspace_id: ws-active\n  user_id: user-1\n  auth:\n    api_key_env: WORKLEDGER_TEST_CLOCKIFY_API_KEY\n  project_mapping:\n    issue_prefixes:\n      AAPP: App Project\n      ORPH: Old Project\njira_cloud:\n  instances:\n    product:\n      base_url: https://cloud.example\n      auth:\n        email: user@example.com\n        token_env: WORKLEDGER_TEST_JIRA_CLOUD_TOKEN\n      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n          reporting:\n            reporting_targets:\n              RAPP: AAPP-999\njira_data_center:\n  instances:\n    internal:\n      base_url: https://dc.example\n      auth:\n        bearer:\n          token_env: WORKLEDGER_TEST_JIRA_DATA_TOKEN\n      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - DAPP\n")

	summary := runCLI(t, "config", "--output", "json")
	if summary.code != 0 {
		t.Fatalf("config failed: code=%d stdout=%s stderr=%s", summary.code, summary.stdout, summary.stderr)
	}
	payload := decodeJSONMap(t, []byte(summary.stdout))
	if payload["jira_instance_count"] != float64(2) || payload["unique_routed_prefix_count"] != float64(3) || payload["clockify_mapping_count"] != float64(2) {
		t.Fatalf("unexpected summary payload %s", summary.stdout)
	}
	if payload["daily_minimum_quota_seconds"] != float64(28800) {
		t.Fatalf("expected default daily minimum quota in summary, got %s", summary.stdout)
	}
	if payload["day_start"] != "08:00" || payload["day_end"] != "17:00" {
		t.Fatalf("expected default workday in summary, got %s", summary.stdout)
	}
	if payload["daily_lunch"] != "12:00-12:45" {
		t.Fatalf("expected default daily lunch in summary, got %s", summary.stdout)
	}

	table := runCLI(t, "config")
	if table.code != 0 {
		t.Fatalf("config table failed: code=%d stdout=%s stderr=%s", table.code, table.stdout, table.stderr)
	}
	if !strings.Contains(table.stdout, "FIELD") || !strings.Contains(table.stdout, "VALUE") || !strings.Contains(table.stdout, "config_path") {
		t.Fatalf("expected config table, got %s", table.stdout)
	}
}

func TestRemovedDebugCommandsAndFlagsAreRejected(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	help := runCLI(t, "config", "--help")
	if help.code != 0 {
		t.Fatalf("config help failed: code=%d stdout=%s stderr=%s", help.code, help.stdout, help.stderr)
	}
	for _, removed := range []string{"validate", "env"} {
		if strings.Contains(help.stdout, removed) {
			t.Fatalf("config help should not list removed command %q: %s", removed, help.stdout)
		}
	}

	for _, args := range [][]string{
		{"config", "validate"},
		{"config", "env"},
		{"config", "summary"},
		{"doctor"},
		{"status", "--all"},
		{"status", "--local"},
		{"status", "--env"},
		{"status", "--routing"},
		{"status", "--connectivity"},
	} {
		result := runCLI(t, args...)
		if result.code == 0 {
			t.Fatalf("expected removed surface %v to fail, got stdout=%s stderr=%s", args, result.stdout, result.stderr)
		}
	}
}

func TestRoutingListAndRouteExplainJSON(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	setClockifyTestEnv(t)
	setJiraCloudTestEnv(t)
	setJiraDataTestEnv(t)
	sqlitePath := filepath.Join(os.Getenv("HOME"), ".local", "share", "workledger", "worklogs.db")
	writeConfigContent(t, "default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: "+sqlitePath+"\nworklogs:\n  minimum_duration_seconds: 900\nclockify:\n  workspace_id: ws-active\n  user_id: user-1\n  auth:\n    api_key_env: WORKLEDGER_TEST_CLOCKIFY_API_KEY\n  project_mapping:\n    issue_prefixes:\n      AAPP: App Project\n    default_project: Default Project\njira_cloud:\n  instances:\n    product:\n      base_url: https://cloud.example\n      auth:\n        email: user@example.com\n        token_env: WORKLEDGER_TEST_JIRA_CLOUD_TOKEN\n      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n          reporting:\n            reporting_targets:\n              RAPP: AAPP-999\njira_data_center:\n  instances:\n    internal:\n      base_url: https://dc.example\n      auth:\n        bearer:\n          token_env: WORKLEDGER_TEST_JIRA_DATA_TOKEN\n      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - RAPP\n")

	list := runCLI(t, "routing", "list", "--output", "json")
	if list.code != 0 {
		t.Fatalf("routing list failed: code=%d stdout=%s stderr=%s", list.code, list.stdout, list.stderr)
	}
	items := statusItems(t, list.stdout)
	if len(items) != 3 {
		t.Fatalf("expected 3 routing rules, got %s", list.stdout)
	}

	owned := runCLI(t, "route", "explain", "AAPP-123", "--output", "json")
	if owned.code != 0 {
		t.Fatalf("route explain failed: code=%d stdout=%s stderr=%s", owned.code, owned.stdout, owned.stderr)
	}
	ownedPayload := decodeJSONMap(t, []byte(owned.stdout))
	if ownedPayload["result"] != "owned" {
		t.Fatalf("expected owned result, got %s", owned.stdout)
	}

	ambiguous := runCLI(t, "route", "explain", "RAPP-123", "--output", "json")
	if ambiguous.code != 0 {
		t.Fatalf("route explain ambiguous failed: code=%d stdout=%s stderr=%s", ambiguous.code, ambiguous.stdout, ambiguous.stderr)
	}
	ambiguousPayload := decodeJSONMap(t, []byte(ambiguous.stdout))
	if ambiguousPayload["result"] != "ambiguous" {
		t.Fatalf("expected ambiguous result, got %s", ambiguous.stdout)
	}
}

func TestStatusDefaultRunsConnectivity(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	setClockifyTestEnv(t)
	server := newClockifyTestServer(t)
	defer server.Close()
	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	sqlitePath := filepath.Join(os.Getenv("HOME"), ".local", "share", "workledger", "worklogs.db")
	writeConfigContent(t, "default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: "+sqlitePath+"\nworklogs:\n  minimum_duration_seconds: 900\nclockify:\n  workspace_id: ws-active\n  user_id: user-1\n  auth:\n    api_key_env: WORKLEDGER_TEST_CLOCKIFY_API_KEY\n")

	result := runCLI(t, "status", "--output", "json")
	if result.code != 0 {
		t.Fatalf("status failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	items := statusItems(t, result.stdout)
	found := false
	for _, item := range items {
		if item["category"] == "connectivity" && item["target"] == "clockify:ws-active" {
			found = true
			if item["status"] != "ok" || item["message"] != "user-1" {
				t.Fatalf("expected connectivity ok, got %v", item)
			}
		}
	}
	if !found {
		t.Fatalf("expected connectivity item in bare status: %s", result.stdout)
	}
}

func TestStatusReportsWritableLocalStorage(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	result := runCLI(t, "status", "--output", "json")
	if result.code != 0 {
		t.Fatalf("status failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	items := statusItems(t, result.stdout)
	found := false
	for _, item := range items {
		if item["category"] == "local" && item["target"] == "storage" {
			found = true
			if item["status"] != "ok" {
				t.Fatalf("expected writable local storage, got %v", item)
			}
		}
	}
	if !found {
		t.Fatalf("expected local storage status item, got %s", result.stdout)
	}
}

func TestStatusReportsUnwritableLocalStorage(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	sqlitePath := filepath.Join(os.Getenv("HOME"), ".local", "share", "workledger", "worklogs.db")
	setReadOnly(t, filepath.Dir(sqlitePath), 0o500)

	result := runCLI(t, "status", "--output", "json")
	if result.code != 1 {
		t.Fatalf("expected storage failure, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	items := statusItems(t, result.stdout)
	for _, item := range items {
		if item["category"] == "local" && item["target"] == "storage" {
			if item["status"] != "error" || !strings.Contains(item["message"].(string), "cannot write local ledger") {
				t.Fatalf("unexpected storage item %v", item)
			}
			return
		}
	}
	t.Fatalf("expected local storage error item, got %s", result.stdout)
}

func TestWorklogsAddReturnsLocalStorageNotWritable(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	sqlitePath := filepath.Join(os.Getenv("HOME"), ".local", "share", "workledger", "worklogs.db")
	setReadOnly(t, sqlitePath, 0o400)

	result := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started-utc", "2026-05-03T06:00:00Z", "--duration", "1h", "--description", "Blocked write", "--output", "json")
	if result.code != 1 {
		t.Fatalf("expected local storage failure, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	payload := decodeJSONMap(t, []byte(result.stdout))
	if payload["reason"] != "local_storage_not_writable" {
		t.Fatalf("expected local_storage_not_writable, got %s", result.stdout)
	}
	if payload["sqlite_path"] != sqlitePath {
		t.Fatalf("expected sqlite path %s, got %s", sqlitePath, result.stdout)
	}
	if payload["parent_dir"] != filepath.Dir(sqlitePath) {
		t.Fatalf("expected parent dir %s, got %s", filepath.Dir(sqlitePath), result.stdout)
	}
	if payload["operation"] != "worklogs add" {
		t.Fatalf("expected operation worklogs add, got %s", result.stdout)
	}
}

func initWorklogCLIFixture(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
}

func TestWorklogsAddDryJSONPreviewsAndDoesNotPersist(t *testing.T) {
	initWorklogCLIFixture(t)

	result := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started", "2026-05-03T09:00", "--duration", "1h", "--description", "  Investigated \n bug  ", "--dry", "--output", "json")
	if result.code != 0 {
		t.Fatalf("dry add failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	payload := decodeJSONMap(t, []byte(result.stdout))
	if payload["dry_run"] != true {
		t.Fatalf("expected dry_run=true, got %s", result.stdout)
	}
	record, ok := payload["record"].(map[string]any)
	if !ok {
		t.Fatalf("expected record object, got %s", result.stdout)
	}
	if _, exists := record["id"]; exists {
		t.Fatalf("expected preview record without id, got %s", result.stdout)
	}
	if record["issue_key"] != "ABC-123" {
		t.Fatalf("unexpected issue key: %s", result.stdout)
	}
	if record["started_at"] != "2026-05-03T09:00:00Z" || record["started_at_utc"] != "2026-05-03T09:00:00Z" {
		t.Fatalf("unexpected started fields: %s", result.stdout)
	}
	if record["duration_seconds"] != float64(3600) {
		t.Fatalf("unexpected duration: %s", result.stdout)
	}
	if record["description"] != "Investigated bug" {
		t.Fatalf("unexpected description: %s", result.stdout)
	}
	if countActiveCLIWorklogs(t) != 0 {
		t.Fatalf("expected dry add to leave storage unchanged")
	}
}

func TestWorklogsAddDryTableOmitsID(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	result := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started", "2026-05-03T09:00", "--duration", "1h", "--description", "Preview row", "--dry")
	if result.code != 0 {
		t.Fatalf("dry add table failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	lines := strings.Split(strings.TrimSpace(result.stdout), "\n")
	if len(lines) < 2 {
		t.Fatalf("expected header and one row, got %q", result.stdout)
	}
	headers := strings.Fields(lines[0])
	expected := []string{"ISSUE", "WINDOW", "DURATION", "DESCRIPTION"}
	if !reflect.DeepEqual(headers, expected) {
		t.Fatalf("unexpected headers %v in %q", headers, result.stdout)
	}
	if strings.Contains(lines[0], "ID") {
		t.Fatalf("expected no ID column, got %q", result.stdout)
	}
	if !strings.Contains(result.stdout, "2026-05-03 - 09:00 - 10:00") {
		t.Fatalf("expected localized window in %q", result.stdout)
	}
	if !strings.Contains(result.stdout, "60m") {
		t.Fatalf("expected duration in minutes in %q", result.stdout)
	}
}

func TestWorklogsListTableUsesLocalizedWindowWhileJSONStaysPrecise(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	sqlitePath := filepath.Join(t.TempDir(), "worklogs.db")
	writeConfigContent(t, "default_output: table\nlocal_timezone: Europe/Vilnius\nstorage:\n  sqlite_path: "+sqlitePath+"\nworklogs:\n  minimum_duration_seconds: 900\n")

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started-utc", "2026-05-03T06:30:00Z", "--duration", "30m", "--description", "Localized row", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	table := runCLI(t, "worklogs", "list", "--from", "2026-05-03", "--to", "2026-05-03")
	if table.code != 0 {
		t.Fatalf("list table failed: code=%d stdout=%s stderr=%s", table.code, table.stdout, table.stderr)
	}
	if !strings.Contains(table.stdout, "WINDOW") || !strings.Contains(table.stdout, "DURATION") {
		t.Fatalf("expected WINDOW and DURATION headers, stdout=%q", table.stdout)
	}
	if !strings.Contains(table.stdout, "2026-05-03 - 09:30 - 10:00") {
		t.Fatalf("expected localized window, stdout=%q", table.stdout)
	}
	if !strings.Contains(table.stdout, "30m") {
		t.Fatalf("expected minute duration, stdout=%q", table.stdout)
	}
	if strings.Contains(table.stdout, "2026-05-03T09:30:00+03:00") {
		t.Fatalf("expected table output without RFC3339 timestamp, stdout=%q", table.stdout)
	}

	jsonResult := runCLI(t, "worklogs", "list", "--from", "2026-05-03", "--to", "2026-05-03", "--fields", "issue_key,started_at,started_at_utc,duration_seconds", "--output", "json")
	if jsonResult.code != 0 {
		t.Fatalf("list json failed: code=%d stdout=%s stderr=%s", jsonResult.code, jsonResult.stdout, jsonResult.stderr)
	}
	payload := decodeJSONMap(t, []byte(jsonResult.stdout))
	item := payload["items"].([]any)[0].(map[string]any)
	if item["started_at"] != "2026-05-03T09:30:00+03:00" {
		t.Fatalf("expected precise local started_at, got %#v", item)
	}
	if item["started_at_utc"] != "2026-05-03T06:30:00Z" {
		t.Fatalf("expected precise UTC started_at_utc, got %#v", item)
	}
	if item["duration_seconds"] != float64(1800) {
		t.Fatalf("expected precise duration_seconds, got %#v", item)
	}
}

func TestWorklogsShiftDryTableUsesWindowColumns(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	add := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started-utc", "2026-05-03T06:00:00Z", "--duration", "1h", "--description", "First", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	dry := runCLI(t, "worklogs", "shift", "--issue", "ABC-123", "--by", "15m", "--dry")
	if dry.code != 0 {
		t.Fatalf("shift dry table failed: code=%d stdout=%s stderr=%s", dry.code, dry.stdout, dry.stderr)
	}
	if !strings.Contains(dry.stdout, "WINDOW_BEFORE") || !strings.Contains(dry.stdout, "WINDOW_AFTER") {
		t.Fatalf("expected window headers, stdout=%q", dry.stdout)
	}
	if !strings.Contains(dry.stdout, "2026-05-03 - 06:00 - 07:00") || !strings.Contains(dry.stdout, "2026-05-03 - 06:15 - 07:15") {
		t.Fatalf("expected localized before/after windows, stdout=%q", dry.stdout)
	}
	if !strings.Contains(dry.stdout, "60m") {
		t.Fatalf("expected minute duration, stdout=%q", dry.stdout)
	}
}

func TestWorklogsAddDryConflictLeavesRowsUnchanged(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	first := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started-utc", "2026-05-03T06:00:00Z", "--duration", "1h", "--description", "First", "--output", "json")
	if first.code != 0 {
		t.Fatalf("seed add failed: code=%d stdout=%s stderr=%s", first.code, first.stdout, first.stderr)
	}

	conflict := runCLI(t, "worklogs", "add", "--issue", "ABC-124", "--started-utc", "2026-05-03T06:30:00Z", "--duration", "1h", "--description", "Overlap", "--dry", "--output", "json")
	if conflict.code != 2 {
		t.Fatalf("expected dry conflict exit 2, got code=%d stdout=%s stderr=%s", conflict.code, conflict.stdout, conflict.stderr)
	}
	if countActiveCLIWorklogs(t) != 1 {
		t.Fatalf("expected conflicting dry add to leave row count unchanged")
	}
}

func TestWorklogsAddDryForceSucceedsWithoutPersisting(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	first := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started-utc", "2026-05-03T06:00:00Z", "--duration", "1h", "--description", "First", "--output", "json")
	if first.code != 0 {
		t.Fatalf("seed add failed: code=%d stdout=%s stderr=%s", first.code, first.stdout, first.stderr)
	}

	result := runCLI(t, "worklogs", "add", "--issue", "ABC-124", "--started-utc", "2026-05-03T06:30:00Z", "--duration", "1h", "--description", "Overlap", "--dry", "--force", "--output", "json")
	if result.code != 0 {
		t.Fatalf("forced dry add failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if countActiveCLIWorklogs(t) != 1 {
		t.Fatalf("expected forced dry add to leave row count unchanged")
	}
}

func TestWorklogsAddDrySkipsLocalStorageWritabilityPrecheck(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	sqlitePath := filepath.Join(os.Getenv("HOME"), ".local", "share", "workledger", "worklogs.db")
	setReadOnly(t, sqlitePath, 0o400)

	result := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started-utc", "2026-05-03T06:00:00Z", "--duration", "1h", "--description", "Preview", "--dry", "--output", "json")
	if result.code != 0 {
		t.Fatalf("expected dry add to succeed on read-only db, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	payload := decodeJSONMap(t, []byte(result.stdout))
	if payload["dry_run"] != true {
		t.Fatalf("expected dry preview payload, got %s", result.stdout)
	}
	if countActiveCLIWorklogs(t) != 0 {
		t.Fatalf("expected dry add on read-only db to leave storage unchanged")
	}
}

func TestWorklogsAddRejectsInvalidPlacementCombinations(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	missingPlacement := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--duration", "1h", "--description", "No placement", "--output", "json")
	if missingPlacement.code != 2 {
		t.Fatalf("expected validation exit 2, got code=%d stdout=%s stderr=%s", missingPlacement.code, missingPlacement.stdout, missingPlacement.stderr)
	}

	automaticOnly := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started", "2026-05-03T09:00", "--today", "--duration", "1h", "--description", "Bad flags", "--output", "json")
	if automaticOnly.code != 2 {
		t.Fatalf("expected validation exit 2, got code=%d stdout=%s stderr=%s", automaticOnly.code, automaticOnly.stdout, automaticOnly.stderr)
	}

	manualOvertime := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started", "2026-05-03T09:00", "--overtime", "--duration", "1h", "--description", "Bad flags", "--output", "json")
	if manualOvertime.code != 2 || !strings.Contains(manualOvertime.stdout, "overtime requires fit or fill") {
		t.Fatalf("expected overtime validation failure, code=%d stdout=%s stderr=%s", manualOvertime.code, manualOvertime.stdout, manualOvertime.stderr)
	}

	weekOffsetAutomaticOnly := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started", "2026-05-03T09:00", "--mon", "--week-offset", "-1", "--duration", "1h", "--description", "Bad flags", "--output", "json")
	if weekOffsetAutomaticOnly.code != 2 {
		t.Fatalf("expected validation exit 2, got code=%d stdout=%s stderr=%s", weekOffsetAutomaticOnly.code, weekOffsetAutomaticOnly.stdout, weekOffsetAutomaticOnly.stderr)
	}
	if !strings.Contains(weekOffsetAutomaticOnly.stdout, "date-window and workday flags require fit or fill") {
		t.Fatalf("expected automatic-only validation failure, stdout=%s stderr=%s", weekOffsetAutomaticOnly.stdout, weekOffsetAutomaticOnly.stderr)
	}

	bothAutomatic := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--fit", "--fill", "--today", "--duration", "1h", "--description", "Bad flags", "--output", "json")
	if bothAutomatic.code != 2 {
		t.Fatalf("expected validation exit 2, got code=%d stdout=%s stderr=%s", bothAutomatic.code, bothAutomatic.stdout, bothAutomatic.stderr)
	}

	snap := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--snap", "--today", "--duration", "1h", "--description", "Removed", "--output", "json")
	if snap.code == 0 || !strings.Contains(snap.stderr+snap.stdout, "unknown flag: --snap") {
		t.Fatalf("expected --snap to be rejected, code=%d stdout=%s stderr=%s", snap.code, snap.stdout, snap.stderr)
	}
}

func TestWorklogsAddFitDryJSONReturnsRecords(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	sqlitePath := filepath.Join(t.TempDir(), "worklogs.db")
	writeConfigContent(t, "default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: "+sqlitePath+"\nworklogs:\n  minimum_duration_seconds: 900\n  day_start: 09:00\n  day_end: 17:00\n  daily_lunch: 12:00-12:45\n")

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	seed := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started-utc", "2026-05-03T09:00:00Z", "--duration", "2h", "--description", "Morning", "--output", "json")
	if seed.code != 0 {
		t.Fatalf("seed add failed: code=%d stdout=%s stderr=%s", seed.code, seed.stdout, seed.stderr)
	}

	result := runCLI(t, "worklogs", "add", "--issue", "ABC-124", "--fit", "--from", "2026-05-03", "--to", "2026-05-03", "--duration", "2h", "--description", "Fit", "--dry", "--output", "json")
	if result.code != 0 {
		t.Fatalf("fit dry add failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	payload := decodeJSONMap(t, []byte(result.stdout))
	if payload["dry_run"] != true {
		t.Fatalf("expected dry_run in %s", result.stdout)
	}
	records, ok := payload["records"].([]any)
	if !ok || len(records) != 1 {
		t.Fatalf("expected one preview record, got %s", result.stdout)
	}
	first := records[0].(map[string]any)
	if first["started_at_utc"] != "2026-05-03T12:45:00Z" || first["duration_seconds"] != float64(7200) {
		t.Fatalf("unexpected first record %v", first)
	}
}

func TestWorklogsAddFillDryJSONReturnsSplitRecords(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	sqlitePath := filepath.Join(t.TempDir(), "worklogs.db")
	writeConfigContent(t, "default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: "+sqlitePath+"\nworklogs:\n  minimum_duration_seconds: 900\n  day_start: 09:00\n  day_end: 17:00\n  daily_lunch: 12:00-12:45\n")

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	seed := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started-utc", "2026-05-03T09:00:00Z", "--duration", "2h", "--description", "Morning", "--output", "json")
	if seed.code != 0 {
		t.Fatalf("seed add failed: code=%d stdout=%s stderr=%s", seed.code, seed.stdout, seed.stderr)
	}

	result := runCLI(t, "worklogs", "add", "--issue", "ABC-124", "--fill", "--from", "2026-05-03", "--to", "2026-05-03", "--duration", "2h", "--description", "Fill", "--dry", "--output", "json")
	if result.code != 0 {
		t.Fatalf("fill dry add failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	payload := decodeJSONMap(t, []byte(result.stdout))
	records, ok := payload["records"].([]any)
	if !ok || len(records) != 2 {
		t.Fatalf("expected two preview records, got %s", result.stdout)
	}
	first := records[0].(map[string]any)
	second := records[1].(map[string]any)
	if first["started_at_utc"] != "2026-05-03T11:00:00Z" || first["duration_seconds"] != float64(3600) {
		t.Fatalf("unexpected first record %v", first)
	}
	if second["started_at_utc"] != "2026-05-03T12:45:00Z" || second["duration_seconds"] != float64(3600) {
		t.Fatalf("unexpected second record %v", second)
	}
}

func TestWorklogsAddFillSupportsTomorrowSelector(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	result := runCLI(t, "worklogs", "add", "--issue", "ABC-124", "--fill", "--tomorrow", "--duration", "1h", "--description", "Fill", "--dry", "--output", "json")
	if result.code != 0 {
		t.Fatalf("fill dry add failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	payload := decodeJSONMap(t, []byte(result.stdout))
	records, ok := payload["records"].([]any)
	if !ok || len(records) != 1 {
		t.Fatalf("expected one preview record, got %s", result.stdout)
	}
	first := records[0].(map[string]any)
	expectedPrefix := time.Now().UTC().AddDate(0, 0, 1).Format("2006-01-02T")
	if !strings.HasPrefix(first["started_at_utc"].(string), expectedPrefix) {
		t.Fatalf("expected tomorrow placement, got %s", result.stdout)
	}
	if first["duration_seconds"] != float64(3600) {
		t.Fatalf("unexpected duration %v", first)
	}
}

func TestWorklogsAddFillSupportsWeekOffset(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	result := runCLI(t, "worklogs", "add", "--issue", "ABC-124", "--fill", "--mon", "--week-offset", "-1", "--duration", "1h", "--description", "Fill", "--dry", "--output", "json")
	if result.code != 0 {
		t.Fatalf("fill dry add failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	payload := decodeJSONMap(t, []byte(result.stdout))
	records := payload["records"].([]any)
	first := records[0].(map[string]any)
	now := time.Now().UTC()
	daysSinceMonday := (int(now.Weekday()) + 6) % 7
	mondayThisWeek := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -daysSinceMonday)
	expectedPrefix := mondayThisWeek.AddDate(0, 0, -7).Format("2006-01-02T")
	if !strings.HasPrefix(first["started_at_utc"].(string), expectedPrefix) {
		t.Fatalf("expected previous-week monday placement, got %s", result.stdout)
	}
}

func TestWorklogsAddFitTableExtendsPastDayEndWithoutWarning(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	sqlitePath := filepath.Join(t.TempDir(), "worklogs.db")
	writeConfigContent(t, "default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: "+sqlitePath+"\nworklogs:\n  minimum_duration_seconds: 900\n  day_start: 09:00\n  day_end: 17:00\n  daily_lunch: 12:00-12:45\n")

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	seed := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started-utc", "2026-05-03T09:00:00Z", "--duration", "7h", "--description", "Busy", "--output", "json")
	if seed.code != 0 {
		t.Fatalf("seed add failed: code=%d stdout=%s stderr=%s", seed.code, seed.stdout, seed.stderr)
	}

	result := runCLI(t, "worklogs", "add", "--issue", "ABC-124", "--fit", "--from", "2026-05-03", "--to", "2026-05-03", "--duration", "2h", "--description", "Overflow")
	if result.code != 0 {
		t.Fatalf("fit add failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if result.stderr != "" {
		t.Fatalf("expected no warning on stderr, got %q", result.stderr)
	}
	if !strings.Contains(result.stdout, "2026-05-03 - 16:00 - 18:00") {
		t.Fatalf("expected overflow row in stdout, got %q", result.stdout)
	}
}

func TestWorklogsAddOvertimeRestoresPostEndPlacement(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	sqlitePath := filepath.Join(t.TempDir(), "worklogs.db")
	writeConfigContent(t, "default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: "+sqlitePath+"\nworklogs:\n  minimum_duration_seconds: 900\n  day_start: 09:00\n  day_end: 17:00\n  daily_lunch: 12:00-12:45\n")

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	seed := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started-utc", "2026-05-03T09:00:00Z", "--duration", "9h", "--description", "Busy", "--output", "json")
	if seed.code != 0 {
		t.Fatalf("seed add failed: code=%d stdout=%s stderr=%s", seed.code, seed.stdout, seed.stderr)
	}

	blocked := runCLI(t, "worklogs", "add", "--issue", "ABC-124", "--fit", "--from", "2026-05-03", "--to", "2026-05-03", "--duration", "2h", "--description", "Overflow", "--dry", "--output", "json")
	if blocked.code != 2 || !strings.Contains(blocked.stdout, "use --overtime to allow placement starting at or after day_end") {
		t.Fatalf("expected overtime suggestion, code=%d stdout=%s stderr=%s", blocked.code, blocked.stdout, blocked.stderr)
	}

	preview := runCLI(t, "worklogs", "add", "--issue", "ABC-124", "--fit", "--overtime", "--from", "2026-05-03", "--to", "2026-05-03", "--duration", "2h", "--description", "Overflow", "--dry", "--output", "json")
	if preview.code != 0 {
		t.Fatalf("overtime preview failed: code=%d stdout=%s stderr=%s", preview.code, preview.stdout, preview.stderr)
	}
	payload := decodeJSONMap(t, []byte(preview.stdout))
	if payload["dry_run"] != true {
		t.Fatalf("expected dry-run marker, got %s", preview.stdout)
	}
	records := payload["records"].([]any)
	record := records[0].(map[string]any)
	if record["started_at_utc"] != "2026-05-03T18:00:00Z" {
		t.Fatalf("unexpected overtime start, got %s", preview.stdout)
	}
	if _, exists := record["overtime"]; exists {
		t.Fatalf("overtime must not be persisted or exposed, got %s", preview.stdout)
	}

	created := runCLI(t, "worklogs", "add", "--issue", "ABC-124", "--fill", "--overtime", "--from", "2026-05-03", "--to", "2026-05-03", "--duration", "2h", "--description", "Overflow")
	if created.code != 0 || !strings.Contains(created.stdout, "2026-05-03 - 18:00 - 20:00") {
		t.Fatalf("overtime fill failed: code=%d stdout=%s stderr=%s", created.code, created.stdout, created.stderr)
	}
}

func TestClockifyMappingsValidateWarningsAndMissingProject(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	setClockifyTestEnv(t)
	setJiraCloudTestEnv(t)
	sqlitePath := filepath.Join(os.Getenv("HOME"), ".local", "share", "workledger", "worklogs.db")
	writeConfigContent(t, "default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: "+sqlitePath+"\nworklogs:\n  minimum_duration_seconds: 900\nclockify:\n  workspace_id: ws-active\n  user_id: user-1\n  auth:\n    api_key_env: WORKLEDGER_TEST_CLOCKIFY_API_KEY\n  project_mapping:\n    issue_prefixes:\n      AAPP: App Project\n      ORPH: Old Project\njira_cloud:\n  instances:\n    product:\n      base_url: https://cloud.example\n      auth:\n        email: user@example.com\n        token_env: WORKLEDGER_TEST_JIRA_CLOUD_TOKEN\n      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n              - BAPP\n")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/workspaces/ws-active/projects":
			w.Header().Set("Last-Page", "true")
			_, _ = w.Write([]byte(`[{"id":"1","name":"App Project"},{"id":"2","name":"Old Project"}]`))
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()
	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	result := runCLI(t, "clockify", "mappings", "validate", "--output", "json")
	if result.code != 0 {
		t.Fatalf("expected warning-only success, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	items := statusItems(t, result.stdout)
	if len(items) != 4 {
		t.Fatalf("expected 4 mapping rows, got %s", result.stdout)
	}

	missingProjectConfig := "default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: " + sqlitePath + "\nworklogs:\n  minimum_duration_seconds: 900\nclockify:\n  workspace_id: ws-active\n  user_id: user-1\n  auth:\n    api_key_env: WORKLEDGER_TEST_CLOCKIFY_API_KEY\n  project_mapping:\n    issue_prefixes:\n      AAPP: Missing Project\njira_cloud:\n  instances:\n    product:\n      base_url: https://cloud.example\n      auth:\n        email: user@example.com\n        token_env: WORKLEDGER_TEST_JIRA_CLOUD_TOKEN\n      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n"
	writeConfigContent(t, missingProjectConfig)
	missing := runCLI(t, "clockify", "mappings", "validate", "--output", "json")
	if missing.code != 3 {
		t.Fatalf("expected missing project exit 3, got code=%d stdout=%s stderr=%s", missing.code, missing.stdout, missing.stderr)
	}
}

func TestAuthCommandsFailWhenSecretEnvIsMissing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTCAndMissingClockifySecretEnv(t)

	init := runCLI(t, "init", "--output", "json")
	if init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	cases := [][]string{
		{"status", "--output", "json"},
		{"totals", "--today", "--output", "json"},
		{"plan", "reconcile", "--pull", "--adapter", "clockify", "--today", "--output", "json"},
	}

	for _, args := range cases {
		result := runCLI(t, args...)
		if result.code != 2 {
			t.Fatalf("expected validation error for %v, got code=%d stdout=%s stderr=%s", args, result.code, result.stdout, result.stderr)
		}
		if !strings.Contains(result.stdout, "clockify.auth.api_key_env") && !strings.Contains(result.stderr, "clockify.auth.api_key_env") {
			t.Fatalf("expected missing env field in output for %v, got stdout=%s stderr=%s", args, result.stdout, result.stderr)
		}
	}
}

func TestConfigValidateAllowsUnsetOptionalAdapterSecretEnv(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	home := os.Getenv("HOME")
	configDir := filepath.Join(home, ".config", "workledger")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}

	sqlitePath := filepath.Join(home, ".local", "share", "workledger", "worklogs.db")
	content := []byte("default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: " + sqlitePath + "\nworklogs:\n  minimum_duration_seconds: 900\nclockify:\n  workspace_id: ws-active\n  user_id: user-1\n  auth:\n    api_key_env: WORKLEDGER_TEST_CLOCKIFY_API_KEY_MISSING\n\njira_cloud:\n  instances:\n    product:\n      base_url: https://example.atlassian.net\n      auth:\n        email: user@example.com\n        token_env: WORKLEDGER_TEST_JIRA_CLOUD_TOKEN_MISSING\n\njira_data_center:\n  instances:\n    internal:\n      base_url: https://jira.example.com\n      auth:\n        bearer:\n          token_env: WORKLEDGER_TEST_JIRA_DATA_TOKEN_MISSING\n")
	if err := os.WriteFile(filepath.Join(configDir, "config.yaml"), content, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	configResult := runCLI(t, "config", "--output", "json")
	if configResult.code != 0 {
		t.Fatalf("config failed: code=%d stdout=%s stderr=%s", configResult.code, configResult.stdout, configResult.stderr)
	}

	init := runCLI(t, "init", "--output", "json")
	if init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	list := runCLI(t, "worklogs", "list", "--today", "--output", "json")
	if list.code != 0 {
		t.Fatalf("list failed: code=%d stdout=%s stderr=%s", list.code, list.stdout, list.stderr)
	}
}

func TestStatusConnectivityReturnsIdentityMessagesAcrossConfiguredFamilies(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	clockifyServer := newClockifyTestServer(t)
	defer clockifyServer.Close()
	jiraCloudServer := newJiraCloudTestServer(t, map[string][]string{})
	defer jiraCloudServer.Close()
	jiraDataServer := newJiraDataTotalsTestServer(t, map[string][]string{})
	defer jiraDataServer.Close()

	writeConfigWithUTCAndAllStatusFamilies(t, jiraCloudServer.URL, jiraDataServer.URL)

	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = clockifyServer.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	result := runCLI(t, "status", "--output", "json")
	if result.code != 0 {
		t.Fatalf("status failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	connectivity := connectivityItems(statusItems(t, result.stdout))
	if len(connectivity) != 3 {
		t.Fatalf("expected 3 connectivity items, got %s", result.stdout)
	}
	if connectivity[0]["target"] != "clockify:ws-active" || connectivity[0]["status"] != "ok" || connectivity[0]["message"] != "user-1" {
		t.Fatalf("unexpected clockify item %v", connectivity[0])
	}
	if connectivity[1]["target"] != "jira-cloud:product" || connectivity[1]["status"] != "ok" || connectivity[1]["message"] != "User One" {
		t.Fatalf("unexpected jira cloud item %v", connectivity[1])
	}
	if connectivity[2]["target"] != "jira-data-center:internal" || connectivity[2]["status"] != "ok" || connectivity[2]["message"] != "User One" {
		t.Fatalf("unexpected jira data item %v", connectivity[2])
	}
}

func TestStatusConnectivitySkipsUnconfiguredFamilies(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraCloudTestServer(t, map[string][]string{})
	defer server.Close()
	writeConfigWithUTCAndStatusAdapters(t, false, map[string]string{"product": server.URL}, nil)

	result := runCLI(t, "status", "--output", "json")
	if result.code != 0 {
		t.Fatalf("status failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	connectivity := connectivityItems(statusItems(t, result.stdout))
	if len(connectivity) != 1 || connectivity[0]["target"] != "jira-cloud:product" || connectivity[0]["message"] != "User One" {
		t.Fatalf("unexpected status connectivity %s", result.stdout)
	}
}

func TestStatusConnectivityContinuesRenderingWhenOneAdapterFails(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	clockifyServer := newClockifyTestServer(t)
	defer clockifyServer.Close()
	jiraCloudServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rest/api/3/myself" {
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer jiraCloudServer.Close()
	jiraDataServer := newJiraDataTotalsTestServer(t, map[string][]string{})
	defer jiraDataServer.Close()

	writeConfigWithUTCAndAllStatusFamilies(t, jiraCloudServer.URL, jiraDataServer.URL)

	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = clockifyServer.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	result := runCLI(t, "status", "--output", "json")
	if result.code != 4 {
		t.Fatalf("expected auth exit 4 with rendered output, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	connectivity := connectivityItems(statusItems(t, result.stdout))
	if len(connectivity) != 3 {
		t.Fatalf("expected 3 connectivity items, got %s", result.stdout)
	}
	if connectivity[0]["target"] != "clockify:ws-active" || connectivity[0]["status"] != "ok" || connectivity[0]["message"] != "user-1" {
		t.Fatalf("unexpected clockify item %v", connectivity[0])
	}
	if connectivity[1]["target"] != "jira-cloud:product" || connectivity[1]["status"] != "error" || connectivity[1]["message"] != "jira cloud request failed: 401 Unauthorized" {
		t.Fatalf("unexpected failed jira cloud item %v", connectivity[1])
	}
	if connectivity[2]["target"] != "jira-data-center:internal" || connectivity[2]["status"] != "ok" || connectivity[2]["message"] != "User One" {
		t.Fatalf("unexpected jira data item %v", connectivity[2])
	}
}

func TestStatusConnectivityReturnsNoItemsWhenNoAdaptersConfigured(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "status", "--output", "json")
	if result.code != 0 {
		t.Fatalf("status failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	connectivity := connectivityItems(statusItems(t, result.stdout))
	if len(connectivity) != 0 {
		t.Fatalf("expected no connectivity items, got %s", result.stdout)
	}
}

func TestDoctorCommandIsRejected(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	result := runCLI(t, "doctor")
	if result.code == 0 {
		t.Fatalf("expected removed doctor command to fail")
	}
	if !strings.Contains(result.stderr, "unknown command") && !strings.Contains(result.stdout, "unknown command") {
		t.Fatalf("expected unknown command output, got stdout=%s stderr=%s", result.stdout, result.stderr)
	}
}

func TestStatusConnectivityJiraRowsAreSortedByInstanceName(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	jiraCloudServer := newJiraCloudTestServer(t, map[string][]string{})
	defer jiraCloudServer.Close()
	jiraDataServer := newJiraDataTotalsTestServer(t, map[string][]string{})
	defer jiraDataServer.Close()

	writeConfigWithUTCAndStatusAdapters(t, false, map[string]string{"zeta": jiraCloudServer.URL, "alpha": jiraCloudServer.URL}, map[string]string{"ops": jiraDataServer.URL, "core": jiraDataServer.URL})

	result := runCLI(t, "status", "--output", "json")
	if result.code != 0 {
		t.Fatalf("status failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	connectivity := connectivityItems(statusItems(t, result.stdout))
	targets := []any{
		connectivity[0]["target"],
		connectivity[1]["target"],
		connectivity[2]["target"],
		connectivity[3]["target"],
	}
	expected := []any{
		"jira-cloud:alpha",
		"jira-cloud:zeta",
		"jira-data-center:core",
		"jira-data-center:ops",
	}
	if !reflect.DeepEqual(targets, expected) {
		t.Fatalf("expected sorted jira connectivity targets, got %v", targets)
	}
}

func TestStatusConnectivityClockifyFailsWhenTagsReadFails(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTCAndClockify(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/user":
			_, _ = w.Write([]byte(`{"id":"user-1","activeWorkspace":"ws-active","defaultWorkspace":"ws-default"}`))
		case "/v1/workspaces/ws-active/user/user-1/time-entries":
			w.Header().Set("Last-Page", "true")
			_, _ = w.Write([]byte(`[]`))
		case "/v1/workspaces/ws-active/tags":
			w.WriteHeader(http.StatusUnauthorized)
		default:
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	result := runCLI(t, "status", "--output", "json")
	if result.code != 4 {
		t.Fatalf("expected auth failure, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	connectivity := connectivityItems(statusItems(t, result.stdout))
	if len(connectivity) != 1 || connectivity[0]["status"] != "error" || !strings.Contains(connectivity[0]["message"].(string), "401 Unauthorized") {
		t.Fatalf("expected tags auth failure, got %s", result.stdout)
	}
}

func TestTotalsClockifyMatchAcrossMidnight(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTCAndClockify(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/user":
			_, _ = w.Write([]byte(`{"id":"user-1","activeWorkspace":"ws-active","defaultWorkspace":"ws-default"}`))
		case r.URL.Path == "/v1/workspaces/ws-active/user/user-1/time-entries":
			w.Header().Set("Last-Page", "true")
			_, _ = w.Write([]byte(`[
				{"id":"entry-1","description":"Night work","timeInterval":{"start":"2026-04-01T23:30:00Z","end":"2026-04-02T01:30:00Z"}}
			]`))
		default:
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", "2026-04-01T23:30:00Z", "--duration", "2h", "--description", "Night work", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	totals := runCLI(t, "totals", "--adapter", "clockify", "--from", "2026-04-01", "--to", "2026-04-02", "--output", "json")
	if totals.code != 0 {
		t.Fatalf("totals failed: code=%d stdout=%s stderr=%s", totals.code, totals.stdout, totals.stderr)
	}

	payload := decodeJSONMap(t, []byte(totals.stdout))
	summary := payload["summary"].(map[string]any)
	if summary["state"] != "match" || summary["delta_seconds"].(float64) != 0 {
		t.Fatalf("unexpected summary %s", totals.stdout)
	}
	days := payload["days"].([]any)
	if len(days) != 2 {
		t.Fatalf("expected 2 day rows, got %s", totals.stdout)
	}
	firstDay := days[0].(map[string]any)
	secondDay := days[1].(map[string]any)
	if firstDay["date"] != "2026-04-01" || firstDay["local_total_seconds"].(float64) != 1800 || firstDay["remote_total_seconds"].(float64) != 1800 {
		t.Fatalf("unexpected first day %s", totals.stdout)
	}
	if secondDay["date"] != "2026-04-02" || secondDay["local_total_seconds"].(float64) != 5400 || secondDay["remote_total_seconds"].(float64) != 5400 {
		t.Fatalf("unexpected second day %s", totals.stdout)
	}

	withInstance := runCLI(t, "totals", "--adapter", "clockify", "--instance", "clockify", "--from", "2026-04-01", "--to", "2026-04-02", "--output", "json")
	if withInstance.code != 0 {
		t.Fatalf("totals with clockify instance failed: code=%d stdout=%s stderr=%s", withInstance.code, withInstance.stdout, withInstance.stderr)
	}
	withInstancePayload := decodeJSONMap(t, []byte(withInstance.stdout))
	effectiveFilters := withInstancePayload["filters"].(map[string]any)["effective"].(map[string]any)
	if effectiveFilters["instance"] != "clockify" {
		t.Fatalf("expected resolved clockify instance in filters, got %s", withInstance.stdout)
	}
}

func TestTotalsBareReturnsConfiguredAdapterItems(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	jiraCloudZetaServer := newJiraCloudTestServer(t, map[string][]string{
		"ZAPP-100": {
			`{"id":"wl-zeta","started":"2026-04-02T10:00:00.000+0000","timeSpentSeconds":3600,"comment":"Zeta cloud","author":{"accountId":"user-1"}}`,
		},
	})
	defer jiraCloudZetaServer.Close()
	jiraCloudAlphaServer := newJiraCloudTestServer(t, map[string][]string{
		"AAPP-100": {
			`{"id":"wl-alpha","started":"2026-04-02T08:00:00.000+0000","timeSpentSeconds":3600,"comment":"Alpha cloud","author":{"accountId":"user-1"}}`,
		},
	})
	defer jiraCloudAlphaServer.Close()
	jiraDataOpsServer := newJiraDataTotalsTestServer(t, map[string][]string{
		"OPS-200": {
			`{"id":"wl-ops","started":"2026-04-02T12:00:00.000+0000","timeSpentSeconds":3600,"comment":"Ops data","author":{"name":"user-1","key":"user-1"}}`,
		},
	})
	defer jiraDataOpsServer.Close()
	jiraDataCoreServer := newJiraDataTotalsTestServer(t, map[string][]string{
		"COR-200": {
			`{"id":"wl-core","started":"2026-04-02T14:00:00.000+0000","timeSpentSeconds":3600,"comment":"Core data","author":{"name":"user-1","key":"user-1"}}`,
		},
	})
	defer jiraDataCoreServer.Close()
	writeConfigWithUTCAndBareTotalsAdapters(
		t,
		map[string]string{"zeta": jiraCloudZetaServer.URL, "alpha": jiraCloudAlphaServer.URL},
		map[string]string{"ops": jiraDataOpsServer.URL, "core": jiraDataCoreServer.URL},
		map[string]string{
			"zeta":  "ZAPP",
			"alpha": "AAPP",
		},
		map[string]string{
			"ops":  "OPS",
			"core": "COR",
		},
	)

	clockifyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/user":
			_, _ = w.Write([]byte(`{"id":"user-1","activeWorkspace":"ws-active","defaultWorkspace":"ws-default"}`))
		case r.URL.Path == "/v1/workspaces/ws-active/user/user-1/time-entries":
			w.Header().Set("Last-Page", "true")
			_, _ = w.Write([]byte(`[
				{"id":"entry-1","description":"Clockify work","timeInterval":{"start":"2026-04-02T06:00:00Z","end":"2026-04-02T07:00:00Z"}}
			]`))
		default:
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
	}))
	defer clockifyServer.Close()
	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = clockifyServer.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	for _, args := range [][]string{
		{"worklogs", "add", "--issue", "AAPP-100", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "1h", "--description", "Alpha cloud", "--output", "json"},
		{"worklogs", "add", "--issue", "ZAPP-100", "--started-utc", "2026-04-02T10:00:00Z", "--duration", "1h", "--description", "Zeta cloud", "--output", "json"},
		{"worklogs", "add", "--issue", "OPS-200", "--started-utc", "2026-04-02T12:00:00Z", "--duration", "1h", "--description", "Ops data", "--output", "json"},
		{"worklogs", "add", "--issue", "COR-200", "--started-utc", "2026-04-02T14:00:00Z", "--duration", "1h", "--description", "Core data", "--output", "json"},
		{"worklogs", "add", "--issue", "LOC-999", "--started-utc", "2026-04-02T16:00:00Z", "--duration", "1h", "--description", "Not routed", "--output", "json"},
	} {
		add := runCLI(t, args...)
		if add.code != 0 {
			t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
		}
	}

	totals := runCLI(t, "totals", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if totals.code != 0 {
		t.Fatalf("totals failed: code=%d stdout=%s stderr=%s", totals.code, totals.stdout, totals.stderr)
	}

	items := totalsItems(t, totals.stdout)
	if len(items) != 5 {
		t.Fatalf("expected 5 totals items, got %s", totals.stdout)
	}
	expected := []struct {
		adapter  string
		instance any
	}{
		{"clockify", "clockify"},
		{"jira-cloud", "alpha"},
		{"jira-cloud", "zeta"},
		{"jira-data-center", "core"},
		{"jira-data-center", "ops"},
	}
	for i, want := range expected {
		if items[i]["adapter"] != want.adapter || items[i]["instance"] != want.instance {
			t.Fatalf("unexpected item order at %d: %v", i, items[i])
		}
		if items[i]["from"] != "2026-04-02T00:00:00Z" || items[i]["to"] != "2026-04-02T23:59:59Z" || items[i]["timezone"] != "UTC" {
			t.Fatalf("unexpected window metadata %v", items[i])
		}
		if items[i]["summary"] == nil {
			t.Fatalf("expected summary for item %v", items[i])
		}
	}
}

func TestTotalsBareContinuesRenderingWhenOneAdapterFails(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	jiraCloudServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rest/api/3/myself" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, "<html><body>"+strings.Repeat("Jira web resource ", 4096)+"</body></html>")
			return
		}
		t.Fatalf("unexpected request path %s", r.URL.Path)
	}))
	defer jiraCloudServer.Close()
	jiraDataServer := newJiraDataTotalsTestServer(t, map[string][]string{
		"OPS-200": {
			`{"id":"wl-ops","started":"2026-04-02T12:00:00.000+0000","timeSpentSeconds":3600,"comment":"Ops data","author":{"name":"user-1","key":"user-1"}}`,
		},
	})
	defer jiraDataServer.Close()
	writeConfigWithUTCAndBareTotalsAdapters(
		t,
		map[string]string{"product": jiraCloudServer.URL},
		map[string]string{"ops": jiraDataServer.URL},
		map[string]string{"product": "AAPP"},
		map[string]string{"ops": "OPS"},
	)

	clockifyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/user":
			_, _ = w.Write([]byte(`{"id":"user-1","activeWorkspace":"ws-active","defaultWorkspace":"ws-default"}`))
		case r.URL.Path == "/v1/workspaces/ws-active/user/user-1/time-entries":
			w.Header().Set("Last-Page", "true")
			_, _ = w.Write([]byte(`[
				{"id":"entry-1","description":"Clockify work","timeInterval":{"start":"2026-04-02T06:00:00Z","end":"2026-04-02T07:00:00Z"}}
			]`))
		default:
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
	}))
	defer clockifyServer.Close()
	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = clockifyServer.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	for _, args := range [][]string{
		{"worklogs", "add", "--issue", "AAPP-100", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "1h", "--description", "Cloud work", "--output", "json"},
		{"worklogs", "add", "--issue", "OPS-200", "--started-utc", "2026-04-02T12:00:00Z", "--duration", "1h", "--description", "Ops data", "--output", "json"},
	} {
		add := runCLI(t, args...)
		if add.code != 0 {
			t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
		}
	}

	totals := runCLI(t, "totals", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if totals.code != 4 {
		t.Fatalf("expected auth exit 4, got code=%d stdout=%s stderr=%s", totals.code, totals.stdout, totals.stderr)
	}
	items := totalsItems(t, totals.stdout)
	if len(items) != 3 {
		t.Fatalf("expected 3 totals items, got %s", totals.stdout)
	}
	if items[0]["adapter"] != "clockify" || items[0]["summary"] == nil {
		t.Fatalf("expected successful clockify item, got %v", items[0])
	}
	const authMessage = "jira cloud request failed: 401 Unauthorized"
	if items[1]["adapter"] != "jira-cloud" || items[1]["instance"] != "product" || items[1]["status"] != "auth_error" || items[1]["message"] != authMessage {
		t.Fatal("expected jira cloud auth failure item with a status-only message")
	}
	if items[2]["adapter"] != "jira-data-center" || items[2]["summary"] == nil {
		t.Fatalf("expected successful jira data item, got %v", items[2])
	}

	table := runCLI(t, "totals", "--from", "2026-04-02", "--to", "2026-04-02")
	lines := strings.Split(strings.TrimSpace(table.stdout), "\n")
	if table.code != 4 || len(lines) != 4 {
		t.Fatalf("expected auth exit 4 and three instance rows, got exit %d and %d lines", table.code, len(lines))
	}
	if !strings.HasSuffix(lines[2], "auth_error  "+authMessage) ||
		!strings.HasPrefix(lines[1], "clockify") || !strings.HasPrefix(lines[3], "jira-data-center") {
		t.Fatal("expected successful instance rows alongside a concise Jira Cloud error")
	}
}

func TestTotalsBareTableFlattensMultilineErrorsIntoSingleRow(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	clockifyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/user":
			_, _ = w.Write([]byte(`{"id":"user-1","activeWorkspace":"ws-active","defaultWorkspace":"ws-default"}`))
		case r.URL.Path == "/v1/workspaces/ws-active/user/user-1/time-entries":
			w.Header().Set("Last-Page", "true")
			_, _ = w.Write([]byte(`[]`))
		default:
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
	}))
	defer clockifyServer.Close()
	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = clockifyServer.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	jiraCloudServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/api/3/myself":
			_, _ = w.Write([]byte(`{"accountId":"user-1","displayName":"User One"}`))
		case "/rest/api/3/search/jql":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("{\n    \"errorMessages\": [\n        \"You're unable to access content because your IP address is not listed in the IP allowlist. Contact your admin for help.\"\n    ],\n    \"errors\": {}\n}"))
			return
		default:
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
	}))
	defer jiraCloudServer.Close()
	writeConfigWithUTCAndBareTotalsAdapters(
		t,
		map[string]string{"product": jiraCloudServer.URL},
		nil,
		map[string]string{"product": "AAPP"},
		nil,
	)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-100", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "1h", "--description", "Cloud work", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	totals := runCLI(t, "totals", "--from", "2026-04-02", "--to", "2026-04-02")
	if totals.code != 4 {
		t.Fatalf("expected auth exit 4, got code=%d stdout=%s stderr=%s", totals.code, totals.stdout, totals.stderr)
	}
	if strings.Count(totals.stdout, "\n") != 3 {
		t.Fatalf("expected header plus two data rows, stdout=%q", totals.stdout)
	}
	if !strings.Contains(totals.stdout, "auth_error") {
		t.Fatalf("expected auth_error state, stdout=%q", totals.stdout)
	}
	if !regexp.MustCompile(`jira-cloud\s+product\s+\S+\s+\S+\s+UTC\s+1h\s+auth_error`).MatchString(totals.stdout) {
		t.Fatalf("expected failed jira-cloud row to keep local total, stdout=%q", totals.stdout)
	}
	if strings.Contains(totals.stdout, "\"errorMessages\": [\n") {
		t.Fatalf("expected multiline error body to be flattened, stdout=%q", totals.stdout)
	}
	if !strings.Contains(totals.stdout, "jira cloud request failed: 403 Forbidden: You're unable to access content because your IP address is not listed in the IP allowlist. Contact your admin for help.") {
		t.Fatalf("expected flattened error message, stdout=%q", totals.stdout)
	}
}

func TestTotalsBareReturnsEmptyItemsWhenNoAdaptersConfigured(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	totals := runCLI(t, "totals", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if totals.code != 0 {
		t.Fatalf("expected success, got code=%d stdout=%s stderr=%s", totals.code, totals.stdout, totals.stderr)
	}
	if len(totalsItems(t, totals.stdout)) != 0 {
		t.Fatalf("expected empty items, got %s", totals.stdout)
	}
}

func TestTotalsBareTableShowsClockifyImplicitInstance(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTCAndBareTotalsAdapters(t, nil, nil, nil, nil)

	clockifyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/user":
			_, _ = w.Write([]byte(`{"id":"user-1","activeWorkspace":"ws-active","defaultWorkspace":"ws-default"}`))
		case r.URL.Path == "/v1/workspaces/ws-active/user/user-1/time-entries":
			w.Header().Set("Last-Page", "true")
			_, _ = w.Write([]byte(`[]`))
		default:
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
	}))
	defer clockifyServer.Close()

	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = clockifyServer.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	totals := runCLI(t, "totals", "--from", "2026-04-02", "--to", "2026-04-02")
	if totals.code != 0 {
		t.Fatalf("totals failed: code=%d stdout=%s stderr=%s", totals.code, totals.stdout, totals.stderr)
	}
	if !strings.Contains(totals.stdout, "clockify") {
		t.Fatalf("expected clockify instance in table output, stdout=%q", totals.stdout)
	}
}

func TestTotalsUnsupportedAdapterValidationMessage(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	invalid := runCLI(t, "totals", "--adapter", "jira_cloud", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if invalid.code != 2 {
		t.Fatalf("expected validation error, got code=%d stdout=%s stderr=%s", invalid.code, invalid.stdout, invalid.stderr)
	}
	if !strings.Contains(invalid.stdout, "supported adapters are clockify, jira-cloud, and jira-data-center") &&
		!strings.Contains(invalid.stderr, "supported adapters are clockify, jira-cloud, and jira-data-center") {
		t.Fatalf("expected supported adapters message, got stdout=%s stderr=%s", invalid.stdout, invalid.stderr)
	}
}

func TestTotalsClockifyMismatchRunningAndAuthFailure(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTCAndClockify(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/user":
			_, _ = w.Write([]byte(`{"id":"user-1","activeWorkspace":"ws-active","defaultWorkspace":"ws-default"}`))
		case r.URL.Path == "/v1/workspaces/ws-active/user/user-1/time-entries":
			w.Header().Set("Last-Page", "true")
			_, _ = w.Write([]byte(`[
				{"id":"entry-1","description":"Mismatch","timeInterval":{"start":"2026-04-02T08:00:00Z","end":"2026-04-02T09:00:00Z"}}
			]`))
		default:
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "2h", "--description", "Mismatch", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	mismatch := runCLI(t, "totals", "--adapter", "clockify", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if mismatch.code != 0 {
		t.Fatalf("mismatch totals failed: code=%d stdout=%s stderr=%s", mismatch.code, mismatch.stdout, mismatch.stderr)
	}
	mismatchPayload := decodeJSONMap(t, []byte(mismatch.stdout))
	mismatchSummary := mismatchPayload["summary"].(map[string]any)
	if mismatchSummary["state"] != "mismatch" || mismatchSummary["delta_seconds"].(float64) != 3600 {
		t.Fatalf("unexpected mismatch summary %s", mismatch.stdout)
	}

	runningServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/user":
			_, _ = w.Write([]byte(`{"id":"user-1","activeWorkspace":"ws-active","defaultWorkspace":"ws-default"}`))
		case r.URL.Path == "/v1/workspaces/ws-active/user/user-1/time-entries":
			w.Header().Set("Last-Page", "true")
			_, _ = w.Write([]byte(`[
				{"id":"running-1","description":"Running","timeInterval":{"start":"2026-04-02T08:00:00Z","end":""}}
			]`))
		default:
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
	}))
	defer runningServer.Close()

	clockifyadapter.BaseURL = runningServer.URL
	indeterminate := runCLI(t, "totals", "--adapter", "clockify", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if indeterminate.code != 0 {
		t.Fatalf("indeterminate totals failed: code=%d stdout=%s stderr=%s", indeterminate.code, indeterminate.stdout, indeterminate.stderr)
	}
	indeterminatePayload := decodeJSONMap(t, []byte(indeterminate.stdout))
	indeterminateSummary := indeterminatePayload["summary"].(map[string]any)
	if indeterminateSummary["state"] != "indeterminate" || indeterminateSummary["running_remote_entry_detected"] != true {
		t.Fatalf("unexpected indeterminate summary %s", indeterminate.stdout)
	}

	authServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer authServer.Close()

	clockifyadapter.BaseURL = authServer.URL
	auth := runCLI(t, "totals", "--adapter", "clockify", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if auth.code != 4 {
		t.Fatalf("expected auth failure, got code=%d stdout=%s stderr=%s", auth.code, auth.stdout, auth.stderr)
	}
}

func TestTotalsClockifyTableCompactByDefaultAndDetailedWhenRequested(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTCAndClockify(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/user":
			_, _ = w.Write([]byte(`{"id":"user-1","activeWorkspace":"ws-active","defaultWorkspace":"ws-default"}`))
		case r.URL.Path == "/v1/workspaces/ws-active/user/user-1/time-entries":
			w.Header().Set("Last-Page", "true")
			_, _ = w.Write([]byte(`[
				{"id":"entry-1","description":"Night work","timeInterval":{"start":"2026-04-01T23:30:00Z","end":"2026-04-02T01:30:00Z"}}
			]`))
		default:
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", "2026-04-01T23:30:00Z", "--duration", "2h", "--description", "Night work", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	compact := runCLI(t, "totals", "--adapter", "clockify", "--from", "2026-04-01", "--to", "2026-04-02")
	if compact.code != 0 {
		t.Fatalf("compact totals failed: code=%d stdout=%s stderr=%s", compact.code, compact.stdout, compact.stderr)
	}
	if !strings.Contains(compact.stdout, "TOTAL") {
		t.Fatalf("expected TOTAL row, stdout=%q", compact.stdout)
	}
	if strings.Contains(compact.stdout, "\n2026-04-01") || strings.Contains(compact.stdout, "\n2026-04-02") {
		t.Fatalf("expected compact output without day rows, stdout=%q", compact.stdout)
	}
	if !strings.Contains(compact.stdout, "adapter=clockify from=2026-04-01T00:00:00Z to=2026-04-02T23:59:59Z timezone=UTC instance=clockify state=match") {
		t.Fatalf("expected totals footer, stdout=%q", compact.stdout)
	}

	detailed := runCLI(t, "totals", "--adapter", "clockify", "--from", "2026-04-01", "--to", "2026-04-02", "--details")
	if detailed.code != 0 {
		t.Fatalf("detailed totals failed: code=%d stdout=%s stderr=%s", detailed.code, detailed.stdout, detailed.stderr)
	}
	if !strings.Contains(detailed.stdout, "2026-04-01") || !strings.Contains(detailed.stdout, "2026-04-02") {
		t.Fatalf("expected detailed day rows, stdout=%q", detailed.stdout)
	}
	if !strings.Contains(detailed.stdout, "TOTAL") {
		t.Fatalf("expected TOTAL row in detailed output, stdout=%q", detailed.stdout)
	}
}

func TestTotalsTableCompactByDefaultForMismatchAndIndeterminate(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTCAndClockify(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/user":
			_, _ = w.Write([]byte(`{"id":"user-1","activeWorkspace":"ws-active","defaultWorkspace":"ws-default"}`))
		case r.URL.Path == "/v1/workspaces/ws-active/user/user-1/time-entries":
			w.Header().Set("Last-Page", "true")
			_, _ = w.Write([]byte(`[
				{"id":"entry-1","description":"Mismatch","timeInterval":{"start":"2026-04-02T08:00:00Z","end":"2026-04-02T09:00:00Z"}}
			]`))
		default:
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "2h", "--description", "Mismatch", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	mismatch := runCLI(t, "totals", "--adapter", "clockify", "--from", "2026-04-02", "--to", "2026-04-02")
	if mismatch.code != 0 {
		t.Fatalf("mismatch totals failed: code=%d stdout=%s stderr=%s", mismatch.code, mismatch.stdout, mismatch.stderr)
	}
	if strings.Contains(mismatch.stdout, "\n2026-04-02") {
		t.Fatalf("expected compact mismatch output without day rows, stdout=%q", mismatch.stdout)
	}
	if !strings.Contains(mismatch.stdout, "state=mismatch") {
		t.Fatalf("expected mismatch footer state, stdout=%q", mismatch.stdout)
	}

	runningServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/user":
			_, _ = w.Write([]byte(`{"id":"user-1","activeWorkspace":"ws-active","defaultWorkspace":"ws-default"}`))
		case r.URL.Path == "/v1/workspaces/ws-active/user/user-1/time-entries":
			w.Header().Set("Last-Page", "true")
			_, _ = w.Write([]byte(`[
				{"id":"running-1","description":"Running","timeInterval":{"start":"2026-04-02T08:00:00Z","end":""}}
			]`))
		default:
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
	}))
	defer runningServer.Close()

	clockifyadapter.BaseURL = runningServer.URL
	indeterminate := runCLI(t, "totals", "--adapter", "clockify", "--from", "2026-04-02", "--to", "2026-04-02")
	if indeterminate.code != 0 {
		t.Fatalf("indeterminate totals failed: code=%d stdout=%s stderr=%s", indeterminate.code, indeterminate.stdout, indeterminate.stderr)
	}
	if strings.Contains(indeterminate.stdout, "\n2026-04-02") {
		t.Fatalf("expected compact indeterminate output without day rows, stdout=%q", indeterminate.stdout)
	}
	if !strings.Contains(indeterminate.stdout, "state=indeterminate") {
		t.Fatalf("expected indeterminate footer state, stdout=%q", indeterminate.stdout)
	}
}

func TestTotalsJiraDataRespectsRoutedPrefixesAcrossProfiles(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraDataTotalsTestServer(t, map[string][]string{
		"AAPP-123": {
			`{"id":"wl-1","started":"2026-04-01T23:30:00.000+0000","timeSpentSeconds":7200,"comment":"Night work","author":{"name":"user-1","key":"user-1"}}`,
		},
		"BAPP-222": {
			`{"id":"wl-2","started":"2026-04-02T10:00:00.000+0000","timeSpentSeconds":3600,"comment":"Second route","author":{"name":"user-1","key":"user-1"}}`,
		},
		"ZAPP-999": {
			`{"id":"wl-3","started":"2026-04-02T12:00:00.000+0000","timeSpentSeconds":1800,"comment":"Unrouted remote","author":{"name":"user-1","key":"user-1"}}`,
		},
	})
	defer server.Close()
	writeConfigWithUTCAndJiraData(t, map[string]string{"main": server.URL}, map[string]string{
		"main": "      pull:\n        exclude_issues:\n          - MAIN-1\n      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n          secondary:\n            issue_prefixes:\n              - BAPP\n          reporting-only:\n            reporting_targets:\n              RAPP: MAIN-1\n",
	})

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", "2026-04-01T23:30:00Z", "--duration", "2h", "--description", "Night work", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}
	add = runCLI(t, "worklogs", "add", "--issue", "BAPP-222", "--started-utc", "2026-04-02T10:00:00Z", "--duration", "1h", "--description", "Second route", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}
	add = runCLI(t, "worklogs", "add", "--issue", "ZAPP-999", "--started-utc", "2026-04-02T12:00:00Z", "--duration", "2h", "--description", "Unrouted local", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	totals := runCLI(t, "totals", "--adapter", "jira-data-center", "--from", "2026-04-01", "--to", "2026-04-02", "--output", "json")
	if totals.code != 0 {
		t.Fatalf("totals failed: code=%d stdout=%s stderr=%s", totals.code, totals.stdout, totals.stderr)
	}

	payload := decodeJSONMap(t, []byte(totals.stdout))
	filters := payload["filters"].(map[string]any)
	raw := filters["raw"].(map[string]any)
	effective := filters["effective"].(map[string]any)
	if raw["instance"] != "main" || effective["instance"] != "main" {
		t.Fatalf("expected instance filters in output, got %s", totals.stdout)
	}
	summary := payload["summary"].(map[string]any)
	if summary["state"] != "match" || summary["delta_seconds"].(float64) != 0 {
		t.Fatalf("unexpected summary %s", totals.stdout)
	}
	days := payload["days"].([]any)
	if len(days) != 2 {
		t.Fatalf("expected 2 day rows, got %s", totals.stdout)
	}
	firstDay := days[0].(map[string]any)
	secondDay := days[1].(map[string]any)
	if firstDay["date"] != "2026-04-01" || firstDay["local_total_seconds"].(float64) != 1800 || firstDay["remote_total_seconds"].(float64) != 1800 {
		t.Fatalf("unexpected first day %s", totals.stdout)
	}
	if secondDay["date"] != "2026-04-02" || secondDay["local_total_seconds"].(float64) != 9000 || secondDay["remote_total_seconds"].(float64) != 9000 {
		t.Fatalf("unexpected second day %s", totals.stdout)
	}
}

func TestTotalsJiraDataMismatchOnlyCountsRoutedScope(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraDataTotalsTestServer(t, map[string][]string{
		"AAPP-123": {
			`{"id":"wl-1","started":"2026-04-02T08:00:00.000+0000","timeSpentSeconds":3600,"comment":"Routed remote","author":{"name":"user-1","key":"user-1"}}`,
		},
		"ZAPP-999": {
			`{"id":"wl-2","started":"2026-04-02T12:00:00.000+0000","timeSpentSeconds":14400,"comment":"Unrouted remote","author":{"name":"user-1","key":"user-1"}}`,
		},
	})
	defer server.Close()
	writeConfigWithUTCAndJiraData(t, map[string]string{"main": server.URL, "backup": server.URL}, map[string]string{
		"main":   "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n",
		"backup": "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - BAPP\n",
	})

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "2h", "--description", "Routed local", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}
	add = runCLI(t, "worklogs", "add", "--issue", "ZAPP-999", "--started-utc", "2026-04-02T12:00:00Z", "--duration", "8h", "--description", "Unrouted local", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	missingInstance := runCLI(t, "totals", "--adapter", "jira-data-center", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if missingInstance.code != 2 {
		t.Fatalf("expected instance validation failure, got code=%d stdout=%s stderr=%s", missingInstance.code, missingInstance.stdout, missingInstance.stderr)
	}

	unknownInstance := runCLI(t, "totals", "--adapter", "jira-data-center", "--instance", "missing", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if unknownInstance.code != 2 {
		t.Fatalf("expected unknown instance validation failure, got code=%d stdout=%s stderr=%s", unknownInstance.code, unknownInstance.stdout, unknownInstance.stderr)
	}

	mismatch := runCLI(t, "totals", "--adapter", "jira-data-center", "--instance", "main", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if mismatch.code != 0 {
		t.Fatalf("mismatch totals failed: code=%d stdout=%s stderr=%s", mismatch.code, mismatch.stdout, mismatch.stderr)
	}
	payload := decodeJSONMap(t, []byte(mismatch.stdout))
	summary := payload["summary"].(map[string]any)
	if summary["state"] != "mismatch" || summary["delta_seconds"].(float64) != 3600 {
		t.Fatalf("unexpected mismatch summary %s", mismatch.stdout)
	}
}

func TestTotalsJiraDataTableCompactFooterIncludesInstance(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraDataTotalsTestServer(t, map[string][]string{
		"AAPP-123": {
			`{"id":"wl-1","started":"2026-04-02T08:00:00.000+0000","timeSpentSeconds":3600,"comment":"Routed remote","author":{"name":"user-1","key":"user-1"}}`,
		},
	})
	defer server.Close()
	writeConfigWithUTCAndJiraData(t, map[string]string{"main": server.URL}, map[string]string{
		"main": "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n",
	})

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "1h", "--description", "Routed local", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	totals := runCLI(t, "totals", "--adapter", "jira-data-center", "--from", "2026-04-02", "--to", "2026-04-02")
	if totals.code != 0 {
		t.Fatalf("totals failed: code=%d stdout=%s stderr=%s", totals.code, totals.stdout, totals.stderr)
	}
	if strings.Contains(totals.stdout, "\n2026-04-02") {
		t.Fatalf("expected compact jira data output without day rows, stdout=%q", totals.stdout)
	}
	if !strings.Contains(totals.stdout, "instance=main") {
		t.Fatalf("expected instance in footer, stdout=%q", totals.stdout)
	}
}

func TestTotalsJiraDataValidatesRoutedScope(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraDataTotalsTestServer(t, map[string][]string{})
	defer server.Close()

	writeConfigWithUTCAndJiraData(t, map[string]string{"main": server.URL}, nil)
	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	missingRouting := runCLI(t, "totals", "--adapter", "jira-data-center", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if missingRouting.code != 2 {
		t.Fatalf("expected missing routing validation, got code=%d stdout=%s stderr=%s", missingRouting.code, missingRouting.stdout, missingRouting.stderr)
	}
	if !strings.Contains(missingRouting.stdout, "routing is required for totals") && !strings.Contains(missingRouting.stderr, "routing is required for totals") {
		t.Fatalf("expected missing routing message, got stdout=%s stderr=%s", missingRouting.stdout, missingRouting.stderr)
	}

	writeConfigWithUTCAndJiraData(t, map[string]string{"main": server.URL}, map[string]string{
		"main": "      routing:\n        profiles:\n          default:\n            issue_prefixes: []\n",
	})
	noPrefixes := runCLI(t, "totals", "--adapter", "jira-data-center", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if noPrefixes.code != 2 {
		t.Fatalf("expected missing issue_prefixes validation, got code=%d stdout=%s stderr=%s", noPrefixes.code, noPrefixes.stdout, noPrefixes.stderr)
	}
	if !strings.Contains(noPrefixes.stdout, "routed issue_prefixes are required for totals") && !strings.Contains(noPrefixes.stderr, "routed issue_prefixes are required for totals") {
		t.Fatalf("expected issue_prefixes message, got stdout=%s stderr=%s", noPrefixes.stdout, noPrefixes.stderr)
	}
}

func TestTotalsJiraDataExcludesReportingTargetsAndManualExcludedIssues(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraDataTotalsTestServer(t, map[string][]string{
		"ACIU-123": {
			`{"id":"wl-1","started":"2026-04-02T08:00:00.000+0000","timeSpentSeconds":3600,"comment":"Routed remote","author":{"name":"user-1","key":"user-1"}}`,
		},
		"ACIU-999": {
			`{"id":"wl-2","started":"2026-04-02T10:00:00.000+0000","timeSpentSeconds":7200,"comment":"Reporting target remote","author":{"name":"user-1","key":"user-1"}}`,
		},
	})
	defer server.Close()
	writeConfigWithUTCAndJiraData(t, map[string]string{"main": server.URL}, map[string]string{
		"main": "      pull:\n        exclude_issues:\n          - MANUAL-1\n      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - ACIU\n          reporting-only:\n            reporting_targets:\n              RAPP: ACIU-999\n",
	})

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "ACIU-123", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "1h", "--description", "Routed local", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}
	add = runCLI(t, "worklogs", "add", "--issue", "ACIU-999", "--started-utc", "2026-04-02T10:00:00Z", "--duration", "2h", "--description", "Reporting target local", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	totals := runCLI(t, "totals", "--adapter", "jira-data-center", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if totals.code != 0 {
		t.Fatalf("totals failed: code=%d stdout=%s stderr=%s", totals.code, totals.stdout, totals.stderr)
	}

	payload := decodeJSONMap(t, []byte(totals.stdout))
	summary := payload["summary"].(map[string]any)
	if summary["state"] != "match" || summary["local_total_seconds"].(float64) != 3600 || summary["remote_total_seconds"].(float64) != 3600 || summary["delta_seconds"].(float64) != 0 {
		t.Fatalf("unexpected summary %s", totals.stdout)
	}
}

func TestTotalsJiraCloudMatchAcrossMultiDayWindow(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraCloudTestServer(t, map[string][]string{
		"AAPP-123": {
			`{"id":"wl-1","started":"2026-04-01T23:30:00.000+0000","timeSpentSeconds":7200,"comment":"Night work","author":{"accountId":"user-1"}}`,
		},
		"BAPP-222": {
			`{"id":"wl-2","started":"2026-04-02T10:00:00.000+0000","timeSpentSeconds":3600,"comment":"Second route","author":{"accountId":"user-1"}}`,
		},
		"ZAPP-999": {
			`{"id":"wl-3","started":"2026-04-02T12:00:00.000+0000","timeSpentSeconds":7200,"comment":"Unrouted remote","author":{"accountId":"user-1"}}`,
		},
	})
	defer server.Close()
	writeConfigWithUTCAndJiraCloud(t, map[string]string{"product": server.URL}, map[string]string{
		"product": "      pull:\n        exclude_issues:\n          - REPORT-1\n      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n          secondary:\n            issue_prefixes:\n              - BAPP\n          reporting-only:\n            reporting_targets:\n              RAPP: REPORT-1\n",
	})

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", "2026-04-01T23:30:00Z", "--duration", "2h", "--description", "Night work", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}
	add = runCLI(t, "worklogs", "add", "--issue", "BAPP-222", "--started-utc", "2026-04-02T10:00:00Z", "--duration", "1h", "--description", "Second route", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}
	add = runCLI(t, "worklogs", "add", "--issue", "ZAPP-999", "--started-utc", "2026-04-02T12:00:00Z", "--duration", "2h", "--description", "Unrouted local", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	totals := runCLI(t, "totals", "--adapter", "jira-cloud", "--from", "2026-04-01", "--to", "2026-04-02", "--output", "json")
	if totals.code != 0 {
		t.Fatalf("totals failed: code=%d stdout=%s stderr=%s", totals.code, totals.stdout, totals.stderr)
	}

	payload := decodeJSONMap(t, []byte(totals.stdout))
	filters := payload["filters"].(map[string]any)
	raw := filters["raw"].(map[string]any)
	effective := filters["effective"].(map[string]any)
	if raw["instance"] != "product" || effective["instance"] != "product" {
		t.Fatalf("expected instance filters in output, got %s", totals.stdout)
	}
	summary := payload["summary"].(map[string]any)
	if summary["state"] != "match" || summary["delta_seconds"].(float64) != 0 {
		t.Fatalf("unexpected summary %s", totals.stdout)
	}
	days := payload["days"].([]any)
	if len(days) != 2 {
		t.Fatalf("expected 2 day rows, got %s", totals.stdout)
	}
	firstDay := days[0].(map[string]any)
	secondDay := days[1].(map[string]any)
	if firstDay["date"] != "2026-04-01" || firstDay["local_total_seconds"].(float64) != 1800 || firstDay["remote_total_seconds"].(float64) != 1800 {
		t.Fatalf("unexpected first day %s", totals.stdout)
	}
	if secondDay["date"] != "2026-04-02" || firstDay["state"] != "match" || secondDay["local_total_seconds"].(float64) != 9000 || secondDay["remote_total_seconds"].(float64) != 9000 {
		t.Fatalf("unexpected second day %s", totals.stdout)
	}
}

func TestTotalsJiraCloudMismatchOnlyCountsRoutedScope(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraCloudTestServer(t, map[string][]string{
		"AAPP-123": {
			`{"id":"wl-1","started":"2026-04-02T08:00:00.000+0000","timeSpentSeconds":3600,"comment":"Routed remote","author":{"accountId":"user-1"}}`,
		},
		"ZAPP-999": {
			`{"id":"wl-2","started":"2026-04-02T12:00:00.000+0000","timeSpentSeconds":14400,"comment":"Unrouted remote","author":{"accountId":"user-1"}}`,
		},
	})
	defer server.Close()
	writeConfigWithUTCAndJiraCloud(t, map[string]string{"product": server.URL, "backup": server.URL}, map[string]string{
		"product": "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n",
		"backup":  "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - BAPP\n",
	})

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "2h", "--description", "Routed local", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}
	add = runCLI(t, "worklogs", "add", "--issue", "ZAPP-999", "--started-utc", "2026-04-02T12:00:00Z", "--duration", "8h", "--description", "Unrouted local", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	missingInstance := runCLI(t, "totals", "--adapter", "jira-cloud", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if missingInstance.code != 2 {
		t.Fatalf("expected instance validation failure, got code=%d stdout=%s stderr=%s", missingInstance.code, missingInstance.stdout, missingInstance.stderr)
	}

	unknownInstance := runCLI(t, "totals", "--adapter", "jira-cloud", "--instance", "missing", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if unknownInstance.code != 2 {
		t.Fatalf("expected unknown instance validation failure, got code=%d stdout=%s stderr=%s", unknownInstance.code, unknownInstance.stdout, unknownInstance.stderr)
	}

	mismatch := runCLI(t, "totals", "--adapter", "jira-cloud", "--instance", "product", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if mismatch.code != 0 {
		t.Fatalf("mismatch totals failed: code=%d stdout=%s stderr=%s", mismatch.code, mismatch.stdout, mismatch.stderr)
	}
	payload := decodeJSONMap(t, []byte(mismatch.stdout))
	summary := payload["summary"].(map[string]any)
	if summary["state"] != "mismatch" || summary["delta_seconds"].(float64) != 3600 {
		t.Fatalf("unexpected mismatch summary %s", mismatch.stdout)
	}
}

func TestTotalsJiraCloudTableCompactFooterIncludesInstance(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraCloudTestServer(t, map[string][]string{
		"AAPP-123": {
			`{"id":"wl-1","started":"2026-04-02T08:00:00.000+0000","timeSpentSeconds":3600,"comment":"Routed remote","author":{"accountId":"user-1"}}`,
		},
	})
	defer server.Close()
	writeConfigWithUTCAndJiraCloud(t, map[string]string{"product": server.URL}, map[string]string{
		"product": "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n",
	})

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "1h", "--description", "Routed local", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	totals := runCLI(t, "totals", "--adapter", "jira-cloud", "--from", "2026-04-02", "--to", "2026-04-02")
	if totals.code != 0 {
		t.Fatalf("totals failed: code=%d stdout=%s stderr=%s", totals.code, totals.stdout, totals.stderr)
	}
	if strings.Contains(totals.stdout, "\n2026-04-02") {
		t.Fatalf("expected compact jira cloud output without day rows, stdout=%q", totals.stdout)
	}
	if !strings.Contains(totals.stdout, "instance=product") {
		t.Fatalf("expected instance in footer, stdout=%q", totals.stdout)
	}
}

func TestTotalsJiraCloudValidatesRoutedScope(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraCloudTestServer(t, map[string][]string{})
	defer server.Close()

	writeConfigWithUTCAndJiraCloud(t, map[string]string{"product": server.URL}, nil)
	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	missingRouting := runCLI(t, "totals", "--adapter", "jira-cloud", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if missingRouting.code != 2 {
		t.Fatalf("expected missing routing validation, got code=%d stdout=%s stderr=%s", missingRouting.code, missingRouting.stdout, missingRouting.stderr)
	}
	if !strings.Contains(missingRouting.stdout, "routing is required for totals") && !strings.Contains(missingRouting.stderr, "routing is required for totals") {
		t.Fatalf("expected missing routing message, got stdout=%s stderr=%s", missingRouting.stdout, missingRouting.stderr)
	}

	writeConfigWithUTCAndJiraCloud(t, map[string]string{"product": server.URL}, map[string]string{
		"product": "      routing:\n        profiles:\n          default:\n            issue_prefixes: []\n",
	})
	noPrefixes := runCLI(t, "totals", "--adapter", "jira-cloud", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if noPrefixes.code != 2 {
		t.Fatalf("expected missing issue_prefixes validation, got code=%d stdout=%s stderr=%s", noPrefixes.code, noPrefixes.stdout, noPrefixes.stderr)
	}
	if !strings.Contains(noPrefixes.stdout, "routed issue_prefixes are required for totals") && !strings.Contains(noPrefixes.stderr, "routed issue_prefixes are required for totals") {
		t.Fatalf("expected issue_prefixes message, got stdout=%s stderr=%s", noPrefixes.stdout, noPrefixes.stderr)
	}
}

func TestTotalsJiraCloudExcludesReportingTargetsAndManualExcludedIssues(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraCloudTestServer(t, map[string][]string{
		"ACIU-123": {
			`{"id":"wl-1","started":"2026-04-02T08:00:00.000+0000","timeSpentSeconds":3600,"comment":"Routed remote","author":{"accountId":"user-1"}}`,
		},
		"ACIU-999": {
			`{"id":"wl-2","started":"2026-04-02T10:00:00.000+0000","timeSpentSeconds":7200,"comment":"Reporting target remote","author":{"accountId":"user-1"}}`,
		},
	})
	defer server.Close()
	writeConfigWithUTCAndJiraCloud(t, map[string]string{"product": server.URL}, map[string]string{
		"product": "      pull:\n        exclude_issues:\n          - MANUAL-1\n      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - ACIU\n          reporting-only:\n            reporting_targets:\n              RAPP: ACIU-999\n",
	})

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "ACIU-123", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "1h", "--description", "Routed local", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}
	add = runCLI(t, "worklogs", "add", "--issue", "ACIU-999", "--started-utc", "2026-04-02T10:00:00Z", "--duration", "2h", "--description", "Reporting target local", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	totals := runCLI(t, "totals", "--adapter", "jira-cloud", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if totals.code != 0 {
		t.Fatalf("totals failed: code=%d stdout=%s stderr=%s", totals.code, totals.stdout, totals.stderr)
	}

	payload := decodeJSONMap(t, []byte(totals.stdout))
	summary := payload["summary"].(map[string]any)
	if summary["state"] != "match" || summary["local_total_seconds"].(float64) != 3600 || summary["remote_total_seconds"].(float64) != 3600 || summary["delta_seconds"].(float64) != 0 {
		t.Fatalf("unexpected summary %s", totals.stdout)
	}
}

func TestTotalsRouteProfileRequiresJiraAdapter(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTCAndClockify(t)

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	bare := runCLI(t, "totals", "--route-profile", "reporting", "--today", "--output", "json")
	if bare.code != 2 {
		t.Fatalf("expected bare route-profile validation, got code=%d stdout=%s stderr=%s", bare.code, bare.stdout, bare.stderr)
	}
	barePayload := decodeJSONMap(t, []byte(bare.stdout))
	bareError := barePayload["error"].(map[string]any)
	if bareError["message"] != "--route-profile requires --adapter jira-cloud or jira-data-center, or --instance <name> for a configured Jira target" {
		t.Fatalf("unexpected bare validation message stdout=%s stderr=%s", bare.stdout, bare.stderr)
	}

	clockify := runCLI(t, "totals", "--adapter", "clockify", "--route-profile", "reporting", "--today", "--output", "json")
	if clockify.code != 2 {
		t.Fatalf("expected clockify route-profile validation, got code=%d stdout=%s stderr=%s", clockify.code, clockify.stdout, clockify.stderr)
	}
	if !strings.Contains(clockify.stdout, "--route-profile is supported only for jira-cloud and jira-data-center totals") && !strings.Contains(clockify.stderr, "--route-profile is supported only for jira-cloud and jira-data-center totals") {
		t.Fatalf("unexpected clockify validation message stdout=%s stderr=%s", clockify.stdout, clockify.stderr)
	}
}

func TestTotalsJiraCloudRouteProfileResolvesFamilyFromInstance(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraCloudTestServer(t, map[string][]string{
		"AAPP-123": {
			`{"id":"wl-1","started":"2026-04-02T08:00:00.000+0000","timeSpentSeconds":3600,"comment":"Default route","author":{"accountId":"user-1"}}`,
		},
	})
	defer server.Close()
	writeConfigWithUTCAndJiraCloud(t, map[string]string{"product": server.URL}, map[string]string{
		"product": "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n",
	})

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "1h", "--description", "Default route", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	totals := runCLI(t, "totals", "--instance", "product", "--route-profile", "default", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if totals.code != 0 {
		t.Fatalf("totals failed: code=%d stdout=%s stderr=%s", totals.code, totals.stdout, totals.stderr)
	}

	payload := decodeJSONMap(t, []byte(totals.stdout))
	filters := payload["filters"].(map[string]any)
	effective := filters["effective"].(map[string]any)
	if effective["adapter"] != "jira-cloud" || effective["instance"] != "product" || effective["route_profile"] != "default" {
		t.Fatalf("expected route_profile filter, got %s", totals.stdout)
	}
}

func TestTotalsJiraDataRouteProfileResolvesFamilyFromInstance(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraDataTotalsTestServer(t, map[string][]string{
		"AAPP-123": {
			`{"id":"wl-1","started":"2026-04-02T08:00:00.000+0000","timeSpentSeconds":3600,"comment":"Default route","author":{"accountId":"user-1"}}`,
		},
	})
	defer server.Close()
	writeConfigWithUTCAndJiraData(t, map[string]string{"main": server.URL}, map[string]string{
		"main": "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n",
	})

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "1h", "--description", "Default route", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	totals := runCLI(t, "totals", "--instance", "main", "--route-profile", "default", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if totals.code != 0 {
		t.Fatalf("totals failed: code=%d stdout=%s stderr=%s", totals.code, totals.stdout, totals.stderr)
	}

	payload := decodeJSONMap(t, []byte(totals.stdout))
	filters := payload["filters"].(map[string]any)
	effective := filters["effective"].(map[string]any)
	if effective["adapter"] != "jira-data-center" || effective["instance"] != "main" || effective["route_profile"] != "default" {
		t.Fatalf("expected route_profile filter, got %s", totals.stdout)
	}
}

func TestTotalsRouteProfileRequiresExplicitAdapterForCrossFamilyInstanceNameCollision(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cloudServer := newJiraCloudTestServer(t, map[string][]string{})
	defer cloudServer.Close()
	dataServer := newJiraDataTotalsTestServer(t, map[string][]string{})
	defer dataServer.Close()
	writeConfigWithUTCAndJiraCloudAndJiraData(t, map[string]string{"shared": cloudServer.URL}, map[string]string{"shared": dataServer.URL}, map[string]string{
		"shared": "      routing:\n        profiles:\n          reporting:\n            issue_prefixes:\n              - AAPP\n",
	}, map[string]string{
		"shared": "      routing:\n        profiles:\n          reporting:\n            issue_prefixes:\n              - AAPP\n",
	})

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	totals := runCLI(t, "totals", "--instance", "shared", "--route-profile", "reporting", "--today", "--output", "json")
	if totals.code != 2 {
		t.Fatalf("expected validation error, got code=%d stdout=%s stderr=%s", totals.code, totals.stdout, totals.stderr)
	}
	payload := decodeJSONMap(t, []byte(totals.stdout))
	errPayload := payload["error"].(map[string]any)
	if errPayload["message"] != `instance "shared" exists in both jira_cloud and jira_data_center; use --adapter jira-cloud or --adapter jira-data-center` {
		t.Fatalf("unexpected collision message stdout=%s stderr=%s", totals.stdout, totals.stderr)
	}
}

func TestTotalsJiraCloudRouteProfileDefaultRestrictsToSelectedProfile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraCloudTestServer(t, map[string][]string{
		"AAPP-123": {
			`{"id":"wl-1","started":"2026-04-02T08:00:00.000+0000","timeSpentSeconds":3600,"comment":"Default route","author":{"accountId":"user-1"}}`,
		},
		"BAPP-222": {
			`{"id":"wl-2","started":"2026-04-02T10:00:00.000+0000","timeSpentSeconds":7200,"comment":"Secondary route","author":{"accountId":"user-1"}}`,
		},
	})
	defer server.Close()
	writeConfigWithUTCAndJiraCloud(t, map[string]string{"product": server.URL}, map[string]string{
		"product": "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n          secondary:\n            issue_prefixes:\n              - BAPP\n",
	})

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "1h", "--description", "Default route", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}
	add = runCLI(t, "worklogs", "add", "--issue", "BAPP-222", "--started-utc", "2026-04-02T10:00:00Z", "--duration", "3h", "--description", "Secondary route local mismatch", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	totals := runCLI(t, "totals", "--adapter", "jira-cloud", "--instance", "product", "--route-profile", "default", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if totals.code != 0 {
		t.Fatalf("totals failed: code=%d stdout=%s stderr=%s", totals.code, totals.stdout, totals.stderr)
	}

	payload := decodeJSONMap(t, []byte(totals.stdout))
	filters := payload["filters"].(map[string]any)
	effective := filters["effective"].(map[string]any)
	if effective["route_profile"] != "default" {
		t.Fatalf("expected route_profile filter, got %s", totals.stdout)
	}
	summary := payload["summary"].(map[string]any)
	if summary["state"] != "match" || summary["local_total_seconds"].(float64) != 3600 || summary["remote_total_seconds"].(float64) != 3600 {
		t.Fatalf("unexpected summary %s", totals.stdout)
	}
}

func TestTotalsJiraCloudRouteProfileReportingComparesReportingTargets(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/rest/api/3/myself":
			_, _ = w.Write([]byte(`{"accountId":"user-1","displayName":"User One"}`))
		case r.URL.Path == "/rest/api/3/search/jql":
			t.Fatalf("reporting totals should not search routed issues")
		case r.URL.Path == "/rest/api/3/issue/REPORT-1/worklog":
			_, _ = w.Write([]byte(`{"startAt":0,"maxResults":100,"total":1,"worklogs":[{"id":"wl-1","started":"2026-04-02T08:00:00.000+0000","timeSpentSeconds":3600,"comment":"Reporting total","author":{"accountId":"user-1"}}]}`))
		default:
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	writeConfigWithUTCAndJiraCloud(t, map[string]string{"product": server.URL}, map[string]string{
		"product": "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - BAPP\n          reporting:\n            reporting_targets:\n              AAPP: REPORT-1\n",
	})

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "1h", "--description", "Reporting source", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}
	add = runCLI(t, "worklogs", "add", "--issue", "BAPP-222", "--started-utc", "2026-04-02T10:00:00Z", "--duration", "2h", "--description", "Default route local noise", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	totals := runCLI(t, "totals", "--adapter", "jira-cloud", "--instance", "product", "--route-profile", "reporting", "--from", "2026-04-02", "--to", "2026-04-02")
	if totals.code != 0 {
		t.Fatalf("totals failed: code=%d stdout=%s stderr=%s", totals.code, totals.stdout, totals.stderr)
	}
	if !strings.Contains(totals.stdout, "route_profile=reporting") {
		t.Fatalf("expected route profile footer, stdout=%q", totals.stdout)
	}
	if strings.Contains(totals.stdout, "-2h") {
		t.Fatalf("unexpected default-route mismatch leaked into reporting totals, stdout=%q", totals.stdout)
	}
}

func TestTotalsJiraDataRouteProfileReportingComparesReportingTargets(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraDataTotalsTestServer(t, map[string][]string{
		"REPORT-1": {
			`{"id":"wl-1","started":"2026-04-02T08:00:00.000+0000","timeSpentSeconds":3600,"comment":"Reporting total","author":{"name":"user-1","key":"user-1"}}`,
		},
	})
	defer server.Close()
	writeConfigWithUTCAndJiraData(t, map[string]string{"main": server.URL}, map[string]string{
		"main": "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - DAPP\n          reporting:\n            reporting_targets:\n              AAPP: REPORT-1\n",
	})

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "1h", "--description", "Reporting source", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}
	add = runCLI(t, "worklogs", "add", "--issue", "DAPP-222", "--started-utc", "2026-04-02T10:00:00Z", "--duration", "2h", "--description", "Default route local noise", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	totals := runCLI(t, "totals", "--adapter", "jira-data-center", "--instance", "main", "--route-profile", "reporting", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if totals.code != 0 {
		t.Fatalf("totals failed: code=%d stdout=%s stderr=%s", totals.code, totals.stdout, totals.stderr)
	}

	payload := decodeJSONMap(t, []byte(totals.stdout))
	filters := payload["filters"].(map[string]any)
	effective := filters["effective"].(map[string]any)
	if effective["route_profile"] != "reporting" {
		t.Fatalf("expected route_profile filter, got %s", totals.stdout)
	}
	summary := payload["summary"].(map[string]any)
	if summary["state"] != "match" || summary["local_total_seconds"].(float64) != 3600 || summary["remote_total_seconds"].(float64) != 3600 {
		t.Fatalf("unexpected summary %s", totals.stdout)
	}
}

func TestTotalsJiraCloudCurrentMonthWorks(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	now := time.Now().UTC()
	startedAt := time.Date(now.Year(), now.Month(), 3, 8, 0, 0, 0, time.UTC)
	issueKey := "AAPP-123"
	server := newJiraCloudTestServer(t, map[string][]string{
		issueKey: {
			`{"id":"wl-1","started":"` + startedAt.Format("2006-01-02T15:04:05.000-0700") + `","timeSpentSeconds":3600,"comment":"Current month","author":{"accountId":"user-1"}}`,
		},
	})
	defer server.Close()
	writeConfigWithUTCAndJiraCloud(t, map[string]string{"product": server.URL}, map[string]string{
		"product": "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n",
	})

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", issueKey, "--started-utc", startedAt.Format(time.RFC3339), "--duration", "1h", "--description", "Current month", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	totals := runCLI(t, "totals", "--adapter", "jira-cloud", "--current-month", "--output", "json")
	if totals.code != 0 {
		t.Fatalf("totals failed: code=%d stdout=%s stderr=%s", totals.code, totals.stdout, totals.stderr)
	}

	payload := decodeJSONMap(t, []byte(totals.stdout))
	summary := payload["summary"].(map[string]any)
	if summary["state"] != "match" || summary["delta_seconds"].(float64) != 0 {
		t.Fatalf("unexpected current month summary %s", totals.stdout)
	}
}

func TestTotalsJiraCloudResolvesIdOnlySearchResults(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	now := time.Now().UTC()
	startedAt := time.Date(now.Year(), now.Month(), 3, 8, 0, 0, 0, time.UTC)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/rest/api/3/myself":
			_, _ = w.Write([]byte(`{"accountId":"user-1","displayName":"User One"}`))
		case r.URL.Path == "/rest/api/3/search/jql":
			_, _ = w.Write([]byte(`{"isLast":true,"issues":[{"id":"48218"}]}`))
		case r.URL.Path == "/rest/api/3/issue/48218":
			_, _ = w.Write([]byte(`{"id":"48218","key":"AAPP-123"}`))
		case r.URL.Path == "/rest/api/3/issue/48218/worklog":
			_, _ = w.Write([]byte(`{"startAt":0,"maxResults":100,"total":1,"worklogs":[{"id":"wl-1","started":"` + startedAt.Format("2006-01-02T15:04:05.000-0700") + `","timeSpentSeconds":3600,"comment":"Current month","author":{"accountId":"user-1"}}]}`))
		default:
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	writeConfigWithUTCAndJiraCloud(t, map[string]string{"product": server.URL}, map[string]string{
		"product": "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n",
	})

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", startedAt.Format(time.RFC3339), "--duration", "1h", "--description", "Current month", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	totals := runCLI(t, "totals", "--adapter", "jira-cloud", "--current-month", "--output", "json")
	if totals.code != 0 {
		t.Fatalf("totals failed: code=%d stdout=%s stderr=%s", totals.code, totals.stdout, totals.stderr)
	}

	payload := decodeJSONMap(t, []byte(totals.stdout))
	summary := payload["summary"].(map[string]any)
	if summary["state"] != "match" || summary["delta_seconds"].(float64) != 0 {
		t.Fatalf("unexpected id-only search summary %s", totals.stdout)
	}
}

func TestTotalsJiraCloudResolvesAndExcludesIdOnlyReportingTargetSearchResults(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	now := time.Now().UTC()
	startedAt := time.Date(now.Year(), now.Month(), 3, 8, 0, 0, 0, time.UTC)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/rest/api/3/myself":
			_, _ = w.Write([]byte(`{"accountId":"user-1","displayName":"User One"}`))
		case r.URL.Path == "/rest/api/3/search/jql":
			_, _ = w.Write([]byte(`{"isLast":true,"issues":[{"id":"48218"},{"key":"ACIU-123"}]}`))
		case r.URL.Path == "/rest/api/3/issue/48218":
			_, _ = w.Write([]byte(`{"id":"48218","key":"ACIU-999"}`))
		case r.URL.Path == "/rest/api/3/issue/ACIU-123/worklog":
			_, _ = w.Write([]byte(`{"startAt":0,"maxResults":100,"total":1,"worklogs":[{"id":"wl-1","started":"` + startedAt.Format("2006-01-02T15:04:05.000-0700") + `","timeSpentSeconds":3600,"comment":"Current month","author":{"accountId":"user-1"}}]}`))
		case r.URL.Path == "/rest/api/3/issue/48218/worklog":
			t.Fatalf("excluded reporting target worklogs should not be loaded")
		default:
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	writeConfigWithUTCAndJiraCloud(t, map[string]string{"product": server.URL}, map[string]string{
		"product": "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - ACIU\n          reporting:\n            reporting_targets:\n              RAPP: ACIU-999\n",
	})

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "ACIU-123", "--started-utc", startedAt.Format(time.RFC3339), "--duration", "1h", "--description", "Current month", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}
	add = runCLI(t, "worklogs", "add", "--issue", "ACIU-999", "--started-utc", startedAt.Add(2*time.Hour).Format(time.RFC3339), "--duration", "2h", "--description", "Excluded reporting target", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	totals := runCLI(t, "totals", "--adapter", "jira-cloud", "--current-month", "--output", "json")
	if totals.code != 0 {
		t.Fatalf("totals failed: code=%d stdout=%s stderr=%s", totals.code, totals.stdout, totals.stderr)
	}

	payload := decodeJSONMap(t, []byte(totals.stdout))
	summary := payload["summary"].(map[string]any)
	if summary["state"] != "match" || summary["local_total_seconds"].(float64) != 3600 || summary["remote_total_seconds"].(float64) != 3600 || summary["delta_seconds"].(float64) != 0 {
		t.Fatalf("unexpected id-only exclusion summary %s", totals.stdout)
	}
}

func TestClockifyPlanReconcileAndApply(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTCAndClockify(t)

	server := newClockifyTestServer(t)
	defer server.Close()
	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	reconcileResult := runCLI(t, "plan", "reconcile", "--pull", "--adapter", "clockify", "--from", "2026-04-01", "--to", "2026-04-30", "--output", "json")
	if reconcileResult.code != 0 {
		t.Fatalf("reconcile failed: code=%d stdout=%s stderr=%s", reconcileResult.code, reconcileResult.stdout, reconcileResult.stderr)
	}
	plan := decodeJSONMap(t, []byte(reconcileResult.stdout))
	if plan["plan_direction"].(string) != "pull" {
		t.Fatalf("unexpected plan direction %s", reconcileResult.stdout)
	}
	if plan["planning_status"] != "ready" || plan["execution_state"] != "ready" {
		t.Fatalf("unexpected initial plan lifecycle %s", reconcileResult.stdout)
	}
	if _, exists := plan["aggregate_status"]; exists {
		t.Fatalf("obsolete aggregate_status remained in plan output %s", reconcileResult.stdout)
	}
	summary := plan["summary"].(map[string]any)
	if summary["actionable_items"].(float64) != 1 {
		t.Fatalf("expected one ready item, got %s", reconcileResult.stdout)
	}
	if summary["invalid_findings"].(float64) != 2 {
		t.Fatalf("expected two invalid findings, got %s", reconcileResult.stdout)
	}
	planID := plan["plan_id"].(string)

	apply := runCLI(t, "plan", "apply", planID, "--output", "json")
	if apply.code != 0 {
		t.Fatalf("apply failed: code=%d stdout=%s stderr=%s", apply.code, apply.stdout, apply.stderr)
	}
	appliedPlanResult := runCLI(t, "plan", "show", planID, "--output", "json")
	if appliedPlanResult.code != 0 {
		t.Fatalf("show applied plan failed: code=%d stdout=%s stderr=%s", appliedPlanResult.code, appliedPlanResult.stdout, appliedPlanResult.stderr)
	}
	appliedPlan := decodeJSONMap(t, []byte(appliedPlanResult.stdout))
	if appliedPlan["planning_status"] != "ready" || appliedPlan["execution_state"] != "succeeded" || appliedPlan["applied_at"] == nil {
		t.Fatalf("expected terminally succeeded plan, got %s", appliedPlanResult.stdout)
	}
	appliedSummary := appliedPlan["summary"].(map[string]any)
	if appliedSummary["open_items"].(float64) != 0 || appliedSummary["succeeded_items"].(float64) != 1 {
		t.Fatalf("unexpected terminal plan summary %s", appliedPlanResult.stdout)
	}

	list := runCLI(t, "worklogs", "list", "--from", "2026-04-01", "--to", "2026-04-30", "--output", "json")
	if list.code != 0 {
		t.Fatalf("worklogs list failed: code=%d stdout=%s stderr=%s", list.code, list.stdout, list.stderr)
	}
	listPayload := decodeJSONMap(t, []byte(list.stdout))
	if listPayload["total"].(float64) != 1 {
		t.Fatalf("expected one imported worklog, got %s", list.stdout)
	}

	second := runCLI(t, "plan", "reconcile", "--pull", "--adapter", "clockify", "--from", "2026-04-01", "--to", "2026-04-30", "--output", "json")
	if second.code != 0 {
		t.Fatalf("second reconcile failed: code=%d stdout=%s stderr=%s", second.code, second.stdout, second.stderr)
	}
	secondPayload := decodeJSONMap(t, []byte(second.stdout))
	secondSummary := secondPayload["summary"].(map[string]any)
	if secondSummary["actionable_items"].(float64) != 0 {
		t.Fatalf("expected zero ready items after apply, got %s", second.stdout)
	}
}

func TestPlanReconcilePullJiraCloudAcrossMultipleInstancesCreatesSinglePlan(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraCloudTestServer(t, map[string][]string{
		"AAPP-123": {
			`{"id":"wl-1","started":"2026-05-12T08:00:00.000+0000","timeSpentSeconds":3600,"comment":"Build feature","author":{"accountId":"user-1"}}`,
		},
		"BAPP-456": {
			`{"id":"wl-2","started":"2026-05-12T10:00:00.000+0000","timeSpentSeconds":1800,"comment":"Review PR","author":{"accountId":"user-1"}}`,
		},
	})
	defer server.Close()

	writeConfigWithUTCAndJiraCloud(t, map[string]string{
		"maxima_lt_jira": server.URL,
		"ito_jira":       server.URL,
	}, map[string]string{
		"maxima_lt_jira": "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n",
		"ito_jira":       "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - BAPP\n",
	})

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	result := runCLI(t, "plan", "reconcile", "--pull", "--adapter", "jira-cloud", "--current-week", "--output", "json")
	if result.code != 0 {
		t.Fatalf("reconcile failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	payload := decodeJSONMap(t, []byte(result.stdout))
	if payload["adapter_family"] != "jira-cloud" {
		t.Fatalf("unexpected adapter summary %s", result.stdout)
	}
	if got := payload["adapter_families"].([]any); len(got) != 1 || got[0] != "jira-cloud" {
		t.Fatalf("unexpected adapter families %s", result.stdout)
	}
	if got := payload["target_instances"].([]any); len(got) != 2 {
		t.Fatalf("expected two target instances, got %s", result.stdout)
	}
	if count := countSavedPlans(t); count != 1 {
		t.Fatalf("expected one saved plan, got %d", count)
	}
}

func TestPlanReconcilePullInfersJiraCloudAdapterFromInstance(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraCloudTestServer(t, map[string][]string{
		"AAPP-123": {
			`{"id":"wl-1","started":"2026-05-12T08:00:00.000+0000","timeSpentSeconds":3600,"comment":"Build feature","author":{"accountId":"user-1"}}`,
		},
	})
	defer server.Close()

	writeConfigWithUTCAndJiraCloud(t, map[string]string{"maxima_lt_jira": server.URL}, map[string]string{
		"maxima_lt_jira": "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n",
	})

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	result := runCLI(t, "plan", "reconcile", "--pull", "--instance", "maxima_lt_jira", "--current-week", "--output", "json")
	if result.code != 0 {
		t.Fatalf("expected success, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	payload := decodeJSONMap(t, []byte(result.stdout))
	if payload["adapter_family"] != "jira-cloud" {
		t.Fatalf("unexpected adapter summary %s", result.stdout)
	}
	if got := payload["adapter_families"].([]any); len(got) != 1 || got[0] != "jira-cloud" {
		t.Fatalf("unexpected adapter families %s", result.stdout)
	}
	if got := payload["target_instances"].([]any); len(got) != 1 || got[0] != "maxima_lt_jira" {
		t.Fatalf("unexpected target instances %s", result.stdout)
	}
}

func TestPlanReconcilePullInfersClockifyFromInstance(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTCAndClockify(t)

	server := newClockifyTestServer(t)
	defer server.Close()
	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	result := runCLI(t, "plan", "reconcile", "--pull", "--instance", "clockify", "--current-week", "--output", "json")
	if result.code != 0 {
		t.Fatalf("expected success, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	payload := decodeJSONMap(t, []byte(result.stdout))
	if payload["adapter_family"] != "clockify" {
		t.Fatalf("unexpected adapter summary %s", result.stdout)
	}
	if got := payload["adapter_families"].([]any); len(got) != 1 || got[0] != "clockify" {
		t.Fatalf("unexpected adapter families %s", result.stdout)
	}
	if got := payload["target_instances"].([]any); len(got) != 1 || got[0] != "clockify" {
		t.Fatalf("unexpected target instances %s", result.stdout)
	}
}

func TestPlanReconcilePullInfersMixedJiraFamiliesFromInstances(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	jiraCloudServer := newJiraCloudTestServer(t, map[string][]string{
		"AAPP-123": {
			`{"id":"wl-1","started":"2026-05-12T08:00:00.000+0000","timeSpentSeconds":3600,"comment":"Build feature","author":{"accountId":"user-1"}}`,
		},
	})
	defer jiraCloudServer.Close()
	jiraDataServer := newJiraDataTotalsTestServer(t, map[string][]string{
		"BAPP-456": {
			`{"id":"wl-2","started":"2026-05-12T10:00:00.000+0000","timeSpentSeconds":1800,"comment":"Review PR","author":{"name":"user-1"}}`,
		},
	})
	defer jiraDataServer.Close()

	writeConfigWithUTCAndBareTotalsAdapters(
		t,
		map[string]string{"maxima_lt_jira": jiraCloudServer.URL},
		map[string]string{"ito_jira": jiraDataServer.URL},
		map[string]string{"maxima_lt_jira": "AAPP"},
		map[string]string{"ito_jira": "BAPP"},
	)

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	result := runCLI(t, "plan", "reconcile", "--pull", "--instance", "maxima_lt_jira", "--instance", "ito_jira", "--current-week", "--output", "json")
	if result.code != 0 {
		t.Fatalf("expected success, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	payload := decodeJSONMap(t, []byte(result.stdout))
	if payload["adapter_family"] != "multiple" {
		t.Fatalf("unexpected adapter summary %s", result.stdout)
	}
	if got := payload["adapter_families"].([]any); len(got) != 2 || got[0] != "jira-cloud" || got[1] != "jira-data-center" {
		t.Fatalf("unexpected adapter families %s", result.stdout)
	}
	if got := payload["target_instances"].([]any); len(got) != 2 || got[0] != "ito_jira" || got[1] != "maxima_lt_jira" {
		t.Fatalf("unexpected target instances %s", result.stdout)
	}
}

func TestPlanReconcilePullRejectsInstanceOutsideSelectedAdapter(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	jiraCloudServer := newJiraCloudTestServer(t, map[string][]string{
		"AAPP-123": {
			`{"id":"wl-1","started":"2026-05-12T08:00:00.000+0000","timeSpentSeconds":3600,"comment":"Build feature","author":{"accountId":"user-1"}}`,
		},
	})
	defer jiraCloudServer.Close()
	jiraDataServer := newJiraDataTotalsTestServer(t, map[string][]string{
		"BAPP-456": {
			`{"id":"wl-2","started":"2026-05-12T10:00:00.000+0000","timeSpentSeconds":1800,"comment":"Review PR","author":{"name":"user-1"}}`,
		},
	})
	defer jiraDataServer.Close()

	writeConfigWithUTCAndBareTotalsAdapters(
		t,
		map[string]string{"maxima_lt_jira": jiraCloudServer.URL},
		map[string]string{"ito_jira": jiraDataServer.URL},
		map[string]string{"maxima_lt_jira": "AAPP"},
		map[string]string{"ito_jira": "BAPP"},
	)

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	result := runCLI(t, "plan", "reconcile", "--pull", "--adapter", "jira-cloud", "--instance", "maxima_lt_jira", "--instance", "ito_jira", "--current-week", "--output", "json")
	if result.code != 2 {
		t.Fatalf("expected validation error, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if !strings.Contains(result.stdout, `instance \"ito_jira\" belongs to adapter jira-data-center, not selected adapters jira-cloud`) &&
		!strings.Contains(result.stderr, `instance "ito_jira" belongs to adapter jira-data-center, not selected adapters jira-cloud`) {
		t.Fatalf("unexpected validation message stdout=%s stderr=%s", result.stdout, result.stderr)
	}
}

func TestPlanReconcilePullWithoutSelectorsUsesAllConfiguredTargets(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTCAndClockify(t)

	server := newClockifyTestServer(t)
	defer server.Close()
	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	result := runCLI(t, "plan", "reconcile", "--pull", "--current-week", "--output", "json")
	if result.code != 0 {
		t.Fatalf("expected success, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	payload := decodeJSONMap(t, []byte(result.stdout))
	if payload["plan_direction"] != "pull" {
		t.Fatalf("expected pull plan, got %s", result.stdout)
	}
	if got := payload["target_instances"].([]any); len(got) != 1 || got[0] != "clockify" {
		t.Fatalf("unexpected target instances %s", result.stdout)
	}
}

func TestPlanReconcilePullRejectsClockifyInstanceOutsideSelectedJiraAdapter(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	clockifyServer := newClockifyTestServer(t)
	defer clockifyServer.Close()
	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = clockifyServer.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	jiraCloudServer := newJiraCloudTestServer(t, map[string][]string{
		"AAPP-123": {
			`{"id":"wl-1","started":"2026-05-12T08:00:00.000+0000","timeSpentSeconds":3600,"comment":"Build feature","author":{"accountId":"user-1"}}`,
		},
	})
	defer jiraCloudServer.Close()

	writeConfigWithUTCAndBareTotalsAdapters(
		t,
		map[string]string{"maxima_lt_jira": jiraCloudServer.URL},
		nil,
		map[string]string{"maxima_lt_jira": "AAPP"},
		nil,
	)

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	result := runCLI(t, "plan", "reconcile", "--pull", "--adapter", "jira-cloud", "--instance", "clockify", "--current-week", "--output", "json")
	if result.code != 2 {
		t.Fatalf("expected validation error, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if !strings.Contains(result.stdout, `instance \"clockify\" belongs to adapter clockify, not selected adapters jira-cloud`) &&
		!strings.Contains(result.stderr, `instance "clockify" belongs to adapter clockify, not selected adapters jira-cloud`) {
		t.Fatalf("unexpected validation message stdout=%s stderr=%s", result.stdout, result.stderr)
	}
}

func TestPlanReconcilePullRejectsAmbiguousInstanceWithoutAdapter(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	jiraCloudServer := newJiraCloudTestServer(t, map[string][]string{
		"AAPP-123": {
			`{"id":"wl-1","started":"2026-05-12T08:00:00.000+0000","timeSpentSeconds":3600,"comment":"Build feature","author":{"accountId":"user-1"}}`,
		},
	})
	defer jiraCloudServer.Close()
	jiraDataServer := newJiraDataTotalsTestServer(t, map[string][]string{
		"BAPP-456": {
			`{"id":"wl-2","started":"2026-05-12T10:00:00.000+0000","timeSpentSeconds":1800,"comment":"Review PR","author":{"name":"user-1"}}`,
		},
	})
	defer jiraDataServer.Close()

	writeConfigWithUTCAndBareTotalsAdapters(
		t,
		map[string]string{"shared": jiraCloudServer.URL},
		map[string]string{"shared": jiraDataServer.URL},
		map[string]string{"shared": "AAPP"},
		map[string]string{"shared": "BAPP"},
	)

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	result := runCLI(t, "plan", "reconcile", "--pull", "--instance", "shared", "--current-week", "--output", "json")
	if result.code != 2 {
		t.Fatalf("expected validation error, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if !strings.Contains(result.stdout, `instance \"shared\" exists in both jira_cloud and jira_data_center; use --adapter jira-cloud or --adapter jira-data-center`) &&
		!strings.Contains(result.stderr, `instance "shared" exists in both jira_cloud and jira_data_center; use --adapter jira-cloud or --adapter jira-data-center`) {
		t.Fatalf("unexpected validation message stdout=%s stderr=%s", result.stdout, result.stderr)
	}
}

func TestPlanReconcilePullMixedInstanceClockifyAuthFailurePersistsCheckFailedPlan(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	clockifyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message":"401 Unauthorized"}`, http.StatusUnauthorized)
	}))
	defer clockifyServer.Close()
	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = clockifyServer.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	jiraCloudServer := newJiraCloudTestServer(t, map[string][]string{
		"AAPP-123": {
			`{"id":"wl-1","started":"2026-05-12T08:00:00.000+0000","timeSpentSeconds":3600,"comment":"Build feature","author":{"accountId":"user-1"}}`,
		},
	})
	defer jiraCloudServer.Close()

	writeConfigWithUTCAndBareTotalsAdapters(
		t,
		map[string]string{"maxima_lt_jira": jiraCloudServer.URL},
		nil,
		map[string]string{"maxima_lt_jira": "AAPP"},
		nil,
	)

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	result := runCLI(t, "plan", "reconcile", "--pull", "--instance", "maxima_lt_jira", "--instance", "clockify", "--current-week")
	if result.code != 6 {
		t.Fatalf("expected partial-plan exit 6, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if !strings.Contains(result.stdout, "check_failed") && !strings.Contains(result.stderr, "check_failed") {
		t.Fatalf("expected saved check_failed plan output, got stdout=%s stderr=%s", result.stdout, result.stderr)
	}
}

func TestPlanReconcilePullMixedInstancesPersistsPartialPlanOnAdapterFailures(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	clockifyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message":"401 Unauthorized"}`, http.StatusUnauthorized)
	}))
	defer clockifyServer.Close()
	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = clockifyServer.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	jiraCloudServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rest/api/3/myself" {
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer jiraCloudServer.Close()

	writeConfigWithUTCAndBareTotalsAdapters(
		t,
		map[string]string{"maxima_lt_jira": jiraCloudServer.URL},
		nil,
		map[string]string{"maxima_lt_jira": "AAPP"},
		nil,
	)

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	result := runCLI(t, "plan", "reconcile", "--pull", "--instance", "maxima_lt_jira", "--instance", "clockify", "--current-week", "--output", "json")
	if result.code != 6 {
		t.Fatalf("expected partial-plan exit 6, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	payload := decodeJSONMap(t, []byte(result.stdout))
	if payload["planning_status"] != "check_failed" {
		t.Fatalf("expected check_failed plan, got %s", result.stdout)
	}
	items := payload["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("expected two failed adapter-scope items, got %s", result.stdout)
	}

	got := map[string]map[string]any{}
	for _, raw := range items {
		item := raw.(map[string]any)
		got[item["target_adapter_instance"].(string)] = item
	}

	if got["clockify"]["plan_status"] != "check_failed" || got["clockify"]["reason_code"] != "auth_error" {
		t.Fatalf("unexpected clockify failed item %#v", got["clockify"])
	}
	if got["maxima_lt_jira"]["plan_status"] != "check_failed" || got["maxima_lt_jira"]["reason_code"] != "auth_error" {
		t.Fatalf("unexpected jira failed item %#v", got["maxima_lt_jira"])
	}
	if countSavedPlans(t) != 1 {
		t.Fatalf("expected one saved plan, got %d", countSavedPlans(t))
	}
}

func TestPlanReconcileImplicitAllSkipsInvalidTargets(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	setClockifyTestEnv(t)
	setJiraCloudTestEnv(t)

	clockifyServer := newClockifyTestServer(t)
	defer clockifyServer.Close()
	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = clockifyServer.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	home := os.Getenv("HOME")
	sqlitePath := filepath.Join(home, ".local", "share", "workledger", "worklogs.db")
	writeConfigContent(t, "default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: "+sqlitePath+"\nworklogs:\n  minimum_duration_seconds: 900\nclockify:\n  workspace_id: ws-active\n  user_id: user-1\n  auth:\n    api_key_env: WORKLEDGER_TEST_CLOCKIFY_API_KEY\n  project_mapping:\n    issue_prefixes:\n      AAPP: App Project\n    default_project: App Project\njira_cloud:\n  instances:\n    product:\n      base_url: https://cloud.example\n      auth:\n        email: user@example.com\n        token_env: WORKLEDGER_TEST_JIRA_CLOUD_TOKEN\n")

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	result := runCLI(t, "plan", "reconcile", "--today", "--output", "json")
	if result.code != 6 {
		t.Fatalf("expected partial result exit 6, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	payload := decodeJSONMap(t, []byte(result.stdout))
	if payload["plan_direction"] != "push" {
		t.Fatalf("expected implicit push plan, got %s", result.stdout)
	}
	skipped := payload["skipped_targets"].([]any)
	if len(skipped) != 1 {
		t.Fatalf("expected one skipped target, got %s", result.stdout)
	}
	skippedTarget := skipped[0].(map[string]any)
	if skippedTarget["target_adapter_family"] != "jira-cloud" || skippedTarget["target_adapter_instance"] != "product" {
		t.Fatalf("unexpected skipped target %#v", skippedTarget)
	}
	if !strings.Contains(skippedTarget["reason"].(string), `jira_cloud instance "product" does not define an implicit push route profile (default or reporting_targets)`) {
		t.Fatalf("unexpected skipped target reason %#v", skippedTarget)
	}
}

func TestPlanReconcilePushMixedAdaptersPersistsPartialPlanWhenJiraCloudSearchFails(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	setClockifyTestEnv(t)
	setJiraCloudTestEnv(t)

	clockifyServer := newClockifyTestServer(t)
	defer clockifyServer.Close()
	originalClockifyBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = clockifyServer.URL
	defer func() { clockifyadapter.BaseURL = originalClockifyBaseURL }()

	jiraCloudServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/api/3/search/jql":
			w.WriteHeader(http.StatusUnauthorized)
		default:
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
	}))
	defer jiraCloudServer.Close()

	home := os.Getenv("HOME")
	sqlitePath := filepath.Join(home, ".local", "share", "workledger", "worklogs.db")
	writeConfigContent(t, "default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: "+sqlitePath+"\nworklogs:\n  minimum_duration_seconds: 900\nclockify:\n  workspace_id: ws-active\n  user_id: user-1\n  auth:\n    api_key_env: WORKLEDGER_TEST_CLOCKIFY_API_KEY\n  project_mapping:\n    issue_prefixes:\n      AAPP: App Project\n    default_project: App Project\njira_cloud:\n  instances:\n    product:\n      base_url: "+jiraCloudServer.URL+"\n      auth:\n        email: user@example.com\n        token_env: WORKLEDGER_TEST_JIRA_CLOUD_TOKEN\n      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n")

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started", "todayT09:00", "--duration", "1h", "--description", "Investigated bug", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	result := runCLI(t, "plan", "reconcile", "--current-month", "--progress", "plain", "--output", "json")
	if result.code != 6 {
		t.Fatalf("expected partial-success exit 6, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	payload := decodeJSONMap(t, []byte(result.stdout))
	if payload["planning_status"] != "check_failed" {
		t.Fatalf("expected check_failed planning status, got %s", result.stdout)
	}
	items := payload["items"].([]any)
	foundClockify := false
	foundJiraFailure := false
	for _, raw := range items {
		item := raw.(map[string]any)
		switch item["target_adapter_family"] {
		case "clockify":
			foundClockify = true
		case "jira-cloud":
			if item["plan_status"] == "check_failed" && item["reason_code"] == "auth_error" && item["target_adapter_instance"] == "product" {
				foundJiraFailure = true
			}
		}
	}
	if !foundClockify || !foundJiraFailure {
		t.Fatalf("expected mixed partial plan, got %s", result.stdout)
	}
	breakdown := payload["profile_breakdown"].([]any)
	foundJiraSummary := false
	for _, raw := range breakdown {
		summary := raw.(map[string]any)
		if summary["adapter_family"] == "jira-cloud" && summary["resolved_target_instances"].([]any)[0] == "product" {
			foundJiraSummary = true
			if summary["reason"] != "auth_error" || summary["actionable_scope_count"] != float64(0) || summary["plan_created"] != true {
				t.Fatalf("unexpected jira profile summary %#v", summary)
			}
		}
	}
	if !foundJiraSummary {
		t.Fatalf("expected jira profile summary, got %s", result.stdout)
	}
	if countSavedPlans(t) != 1 {
		t.Fatalf("expected one saved plan, got %d", countSavedPlans(t))
	}
}

func TestPlanReconcilePushTextSummaryIncludesCheckFailedReason(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	setJiraCloudTestEnv(t)

	jiraCloudServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/api/3/search/jql":
			w.WriteHeader(http.StatusUnauthorized)
		default:
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
	}))
	defer jiraCloudServer.Close()

	home := os.Getenv("HOME")
	sqlitePath := filepath.Join(home, ".local", "share", "workledger", "worklogs.db")
	writeConfigContent(t, "default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: "+sqlitePath+"\nworklogs:\n  minimum_duration_seconds: 900\njira_cloud:\n  instances:\n    product:\n      base_url: "+jiraCloudServer.URL+"\n      auth:\n        email: user@example.com\n        token_env: WORKLEDGER_TEST_JIRA_CLOUD_TOKEN\n      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n")

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started", "todayT09:00", "--duration", "1h", "--description", "Investigated bug", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	result := runCLI(t, "plan", "reconcile", "--adapter", "jira-cloud", "--current-month")
	if result.code != 6 {
		t.Fatalf("expected partial-success exit 6, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if !regexp.MustCompile(`(?m)^jira-cloud\s+default\s+product\s+1\s+0\s+true\s+auth_error$`).MatchString(result.stdout) {
		t.Fatalf("expected jira summary row with auth_error, got %q", result.stdout)
	}
}

func TestPlanReconcileImplicitAllInvalidTargetsReturnsSkippedReasons(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	setJiraCloudTestEnv(t)

	home := os.Getenv("HOME")
	sqlitePath := filepath.Join(home, ".local", "share", "workledger", "worklogs.db")
	writeConfigContent(t, "default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: "+sqlitePath+"\nworklogs:\n  minimum_duration_seconds: 900\njira_cloud:\n  instances:\n    product:\n      base_url: https://cloud.example\n      auth:\n        email: user@example.com\n        token_env: WORKLEDGER_TEST_JIRA_CLOUD_TOKEN\n")

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	result := runCLI(t, "plan", "reconcile", "--today", "--output", "json")
	if result.code != 2 {
		t.Fatalf("expected validation error, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	errorPayload := decodeErrorPayload(t, result.stdout)
	if !strings.Contains(errorPayload["message"].(string), `jira-cloud/product: jira_cloud instance "product" does not define an implicit push route profile (default or reporting_targets)`) {
		t.Fatalf("expected concrete skipped-target reason, got %s", result.stdout)
	}
	details, ok := errorPayload["details"].([]any)
	if !ok || len(details) != 1 {
		t.Fatalf("expected one skipped-target detail, got %s", result.stdout)
	}
	detail := details[0].(map[string]any)
	if detail["target_adapter_family"] != "jira-cloud" || detail["target_adapter_instance"] != "product" {
		t.Fatalf("unexpected skipped-target detail %#v", detail)
	}
}

func TestPlanReconcilePushRouteProfileRequiresJiraTarget(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTCAndClockifyPush(t)

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	result := runCLI(t, "plan", "reconcile", "--route-profile", "reporting", "--today", "--output", "json")
	if result.code != 2 {
		t.Fatalf("expected validation error, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if !strings.Contains(result.stdout, "--route-profile can only be used when all selected reconcile targets are jira-cloud or jira-data-center") &&
		!strings.Contains(result.stderr, "--route-profile can only be used when all selected reconcile targets are jira-cloud or jira-data-center") {
		t.Fatalf("unexpected route-profile validation output stdout=%s stderr=%s", result.stdout, result.stderr)
	}
}

func TestPlanReconcilePushRouteProfileRejectsMixedClockifyTargetsJSON(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	setClockifyTestEnv(t)
	setJiraCloudTestEnv(t)

	clockifyServer := newClockifyTestServer(t)
	defer clockifyServer.Close()
	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = clockifyServer.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	jiraCloudServer := newJiraCloudTestServer(t, map[string][]string{})
	defer jiraCloudServer.Close()

	home := os.Getenv("HOME")
	sqlitePath := filepath.Join(home, ".local", "share", "workledger", "worklogs.db")
	writeConfigContent(t, "default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: "+sqlitePath+"\nworklogs:\n  minimum_duration_seconds: 900\nclockify:\n  workspace_id: ws-active\n  user_id: user-1\n  auth:\n    api_key_env: WORKLEDGER_TEST_CLOCKIFY_API_KEY\n  project_mapping:\n    issue_prefixes:\n      AAPP: App Project\n    default_project: App Project\n    create_issue_tag_if_missing: true\njira_cloud:\n  instances:\n    product:\n      base_url: "+jiraCloudServer.URL+"\n      auth:\n        email: user@example.com\n        token_env: WORKLEDGER_TEST_JIRA_CLOUD_TOKEN\n      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n          reporting:\n            reporting_targets:\n              AAPP: REPORT-1\n")

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}
	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "1h", "--description", "Build feature", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	reconcileResult := runCLI(t, "plan", "reconcile", "--adapter", "clockify", "--adapter", "jira-cloud", "--route-profile", "reporting", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if reconcileResult.code != 2 {
		t.Fatalf("expected validation error, got code=%d stdout=%s stderr=%s", reconcileResult.code, reconcileResult.stdout, reconcileResult.stderr)
	}
	payload := decodeJSONMap(t, []byte(reconcileResult.stdout))
	errorPayload := payload["error"].(map[string]any)
	if !strings.Contains(errorPayload["message"].(string), "--route-profile can only be used when all selected reconcile targets are jira-cloud or jira-data-center") {
		t.Fatalf("unexpected error payload %s", reconcileResult.stdout)
	}
}

func TestPlanReconcilePushRouteProfileRejectsMixedClockifyTargetsText(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	setClockifyTestEnv(t)
	setJiraCloudTestEnv(t)

	clockifyServer := newClockifyTestServer(t)
	defer clockifyServer.Close()
	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = clockifyServer.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	jiraCloudServer := newJiraCloudTestServer(t, map[string][]string{})
	defer jiraCloudServer.Close()

	home := os.Getenv("HOME")
	sqlitePath := filepath.Join(home, ".local", "share", "workledger", "worklogs.db")
	writeConfigContent(t, "default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: "+sqlitePath+"\nworklogs:\n  minimum_duration_seconds: 900\nclockify:\n  workspace_id: ws-active\n  user_id: user-1\n  auth:\n    api_key_env: WORKLEDGER_TEST_CLOCKIFY_API_KEY\n  project_mapping:\n    issue_prefixes:\n      AAPP: App Project\n    default_project: App Project\n    create_issue_tag_if_missing: true\njira_cloud:\n  instances:\n    product:\n      base_url: "+jiraCloudServer.URL+"\n      auth:\n        email: user@example.com\n        token_env: WORKLEDGER_TEST_JIRA_CLOUD_TOKEN\n      routing:\n        profiles:\n          reporting:\n            reporting_targets:\n              AAPP: REPORT-1\n")

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}
	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "1h", "--description", "Build feature", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	reconcileResult := runCLI(t, "plan", "reconcile", "--adapter", "clockify", "--adapter", "jira-cloud", "--route-profile", "reporting", "--from", "2026-04-02", "--to", "2026-04-02")
	if reconcileResult.code != 2 {
		t.Fatalf("expected validation error, got code=%d stdout=%s stderr=%s", reconcileResult.code, reconcileResult.stdout, reconcileResult.stderr)
	}
	if !strings.Contains(reconcileResult.stdout, "--route-profile can only be used when all selected reconcile targets are jira-cloud or jira-data-center") &&
		!strings.Contains(reconcileResult.stderr, "--route-profile can only be used when all selected reconcile targets are jira-cloud or jira-data-center") {
		t.Fatalf("unexpected route-profile validation output stdout=%s stderr=%s", reconcileResult.stdout, reconcileResult.stderr)
	}
}

func TestPlanReconcilePushAutoAllowsReportingOnlyJiraTargets(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraCloudTestServer(t, map[string][]string{})
	defer server.Close()
	writeConfigWithUTCAndJiraCloud(t, map[string]string{"product": server.URL}, map[string]string{
		"product": "      routing:\n        profiles:\n          reporting:\n            reporting_targets:\n              AAPP: REPORT-1\n",
	})

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "1h", "--description", "Build feature", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	reconcileResult := runCLI(t, "plan", "reconcile", "--push", "--adapter", "jira-cloud", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if reconcileResult.code != 0 {
		t.Fatalf("reconcile failed: code=%d stdout=%s stderr=%s", reconcileResult.code, reconcileResult.stdout, reconcileResult.stderr)
	}

	payload := decodeJSONMap(t, []byte(reconcileResult.stdout))
	items := payload["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("expected one reporting item, got %s", reconcileResult.stdout)
	}
	item := items[0].(map[string]any)
	if item["target_adapter_family"] != "jira-cloud" || item["target_adapter_instance"] != "product" || item["target_issue"] != "REPORT-1" || item["route_profile"] != "reporting" {
		t.Fatalf("unexpected reporting-only item %#v", item)
	}
}

func TestIssueMetadataRefreshJiraDataCenterFiltersToSelectedInstancePrefixes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraDataIssueMetadataTestServer(t, map[string]*int64{
		"AAPP-123": int64Ptr(7200),
	})
	defer server.Close()

	writeConfigWithUTCAndJiraData(t, map[string]string{
		"main":   server.URL,
		"backup": server.URL,
	}, map[string]string{
		"main":   "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n",
		"backup": "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - BAPP\n",
	})

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	first := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started", "todayT09:00", "--duration", "1h", "--description", "Main issue", "--output", "json")
	if first.code != 0 {
		t.Fatalf("first add failed: code=%d stdout=%s stderr=%s", first.code, first.stdout, first.stderr)
	}
	second := runCLI(t, "worklogs", "add", "--issue", "BAPP-123", "--started", "todayT10:00", "--duration", "1h", "--description", "Backup issue", "--output", "json")
	if second.code != 0 {
		t.Fatalf("second add failed: code=%d stdout=%s stderr=%s", second.code, second.stdout, second.stderr)
	}

	refresh := runCLI(t, "issues", "refresh", "--adapter", "jira-data-center", "--instance", "main", "--field", "max-estimate", "--current-month", "--output", "json")
	if refresh.code != 0 {
		t.Fatalf("refresh failed: code=%d stdout=%s stderr=%s", refresh.code, refresh.stdout, refresh.stderr)
	}

	payload := decodeJSONMap(t, []byte(refresh.stdout))
	if payload["updated"].(float64) != 1 {
		t.Fatalf("expected one refreshed issue, got %s", refresh.stdout)
	}
	issues := payload["issues"].([]any)
	if len(issues) != 1 {
		t.Fatalf("expected one issue payload, got %s", refresh.stdout)
	}
	item := issues[0].(map[string]any)
	if item["issue_key"] != "AAPP-123" {
		t.Fatalf("expected AAPP-123 refresh payload, got %s", refresh.stdout)
	}
	if item["max_estimate_seconds"].(float64) != 7200 {
		t.Fatalf("expected 7200-second estimate, got %s", refresh.stdout)
	}
}

func TestIssueMetadataRefreshJiraCloudFiltersToSelectedInstancePrefixes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraCloudIssueMetadataTestServer(t, map[string]*int64{
		"AAPP-123": int64Ptr(7200),
		"AAPP-456": nil,
	})
	defer server.Close()

	writeConfigWithUTCAndJiraCloud(t, map[string]string{
		"product": server.URL,
		"backup":  server.URL,
	}, map[string]string{
		"product": "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n",
		"backup":  "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - BAPP\n",
	})

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	for _, args := range [][]string{
		{"worklogs", "add", "--issue", "AAPP-123", "--started", "todayT09:00", "--duration", "1h", "--description", "Main issue", "--output", "json"},
		{"worklogs", "add", "--issue", "AAPP-456", "--started", "todayT10:00", "--duration", "1h", "--description", "No estimate issue", "--output", "json"},
		{"worklogs", "add", "--issue", "BAPP-123", "--started", "todayT11:00", "--duration", "1h", "--description", "Backup issue", "--output", "json"},
	} {
		add := runCLI(t, args...)
		if add.code != 0 {
			t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
		}
	}

	if set := runCLI(t, "issues", "set", "--issue", "AAPP-123", "--title", "Local lifecycle title", "--max-estimate", "3h", "--epic", "Product documents"); set.code != 0 {
		t.Fatal(set)
	}
	refresh := runCLI(t, "issues", "refresh", "--adapter", "jira-cloud", "--instance", "product", "--field", "max-estimate", "--current-month", "--output", "json")
	if refresh.code != 0 {
		t.Fatalf("refresh failed: code=%d stdout=%s stderr=%s", refresh.code, refresh.stdout, refresh.stderr)
	}

	payload := decodeJSONMap(t, []byte(refresh.stdout))
	if payload["updated"].(float64) != 2 {
		t.Fatalf("expected two refreshed issues, got %s", refresh.stdout)
	}
	issues := payload["issues"].([]any)
	if len(issues) != 2 {
		t.Fatalf("expected two issue payloads, got %s", refresh.stdout)
	}
	got := map[string]any{}
	for _, raw := range issues {
		item := raw.(map[string]any)
		got[item["issue_key"].(string)] = item["max_estimate_seconds"]
	}
	if got["AAPP-123"].(float64) != 7200 {
		t.Fatalf("expected 7200-second estimate, got %s", refresh.stdout)
	}
	if got["AAPP-456"] != nil {
		t.Fatalf("expected null estimate, got %s", refresh.stdout)
	}
	listed := runCLI(t, "issues", "list", "--issue", "AAPP-123", "--output", "json")
	if listed.code != 0 {
		t.Fatal(listed)
	}
	item := decodeJSONMap(t, []byte(listed.stdout))["items"].([]any)[0].(map[string]any)
	if item["title"] != "Local lifecycle title" || item["epic"] != "Product documents" || item["max_estimate_seconds"] != float64(10800) || item["cached_max_estimate_seconds"] != float64(7200) {
		t.Fatalf("refresh replaced local metadata: %s", listed.stdout)
	}

}

func TestJiraCloudPlanReconcileAndApply(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraCloudTestServer(t, map[string][]string{
		"AAPP-123": {
			`{"id":"wl-1","started":"2026-04-02T08:00:00.000+0000","timeSpentSeconds":3600,"comment":"Build feature","author":{"accountId":"user-1"}}`,
		},
	})
	defer server.Close()
	writeConfigWithUTCAndJiraCloud(t, map[string]string{"product": server.URL}, map[string]string{
		"product": "      pull:\n        exclude_issues:\n          - REPORT-1\n      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n",
	})

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	reconcileResult := runCLI(t, "plan", "reconcile", "--pull", "--adapter", "jira-cloud", "--from", "2026-04-01", "--to", "2026-04-30", "--output", "json")
	if reconcileResult.code != 0 {
		t.Fatalf("reconcile failed: code=%d stdout=%s stderr=%s", reconcileResult.code, reconcileResult.stdout, reconcileResult.stderr)
	}
	plan := decodeJSONMap(t, []byte(reconcileResult.stdout))
	if plan["adapter_family"] != "jira-cloud" || plan["plan_direction"] != "pull" {
		t.Fatalf("unexpected plan payload %s", reconcileResult.stdout)
	}
	planID := plan["plan_id"].(string)

	apply := runCLI(t, "plan", "apply", planID, "--output", "json")
	if apply.code != 0 {
		t.Fatalf("apply failed: code=%d stdout=%s stderr=%s", apply.code, apply.stdout, apply.stderr)
	}

	list := runCLI(t, "worklogs", "list", "--from", "2026-04-01", "--to", "2026-04-30", "--output", "json")
	if list.code != 0 {
		t.Fatalf("worklogs list failed: code=%d stdout=%s stderr=%s", list.code, list.stdout, list.stderr)
	}
	listPayload := decodeJSONMap(t, []byte(list.stdout))
	if listPayload["total"].(float64) != 1 {
		t.Fatalf("expected one imported worklog, got %s", list.stdout)
	}
}

func TestJiraCloudPushPlanAndApply(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	startedAt := time.Now().UTC().AddDate(0, 0, -7).Format(time.RFC3339)

	server := newJiraCloudTestServer(t, map[string][]string{})
	defer server.Close()
	writeConfigWithUTCAndJiraCloud(t, map[string]string{"product": server.URL}, map[string]string{
		"product": "      pull:\n        exclude_issues:\n          - REPORT-1\n      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n",
	})

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", startedAt, "--duration", "1h", "--description", "Build feature", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	reconcileResult := runCLI(t, "plan", "reconcile", "--push", "--adapter", "jira-cloud", "--last-week", "--output", "json")
	if reconcileResult.code != 0 {
		t.Fatalf("push reconcile failed: code=%d stdout=%s stderr=%s", reconcileResult.code, reconcileResult.stdout, reconcileResult.stderr)
	}
	payload := decodeJSONMap(t, []byte(reconcileResult.stdout))
	if payload["adapter_family"] != "jira-cloud" || payload["plan_direction"] != "push" {
		t.Fatalf("unexpected plan payload %s", reconcileResult.stdout)
	}
	planID := payload["plan_id"].(string)

	apply := runCLI(t, "plan", "apply", planID, "--output", "json")
	if apply.code != 0 {
		t.Fatalf("apply failed: code=%d stdout=%s stderr=%s", apply.code, apply.stdout, apply.stderr)
	}
	applyPayload := decodeJSONMap(t, []byte(apply.stdout))
	if applyPayload["applied_count"].(float64) != 1 {
		t.Fatalf("expected one applied item, got %s", apply.stdout)
	}

	show := runCLI(t, "plan", "show", planID, "--output", "json")
	if show.code != 0 {
		t.Fatalf("show failed: code=%d stdout=%s stderr=%s", show.code, show.stdout, show.stderr)
	}
	showPayload := decodeJSONMap(t, []byte(show.stdout))
	items := showPayload["items"].([]any)
	item := items[0].(map[string]any)
	if item["execution_state"] != "succeeded" {
		t.Fatalf("unexpected execution state %s", show.stdout)
	}
	if _, ok := item["applied_state"]; ok {
		t.Fatalf("legacy applied_state leaked into plan JSON: %s", show.stdout)
	}
	if _, ok := item["apply_message"]; ok {
		t.Fatalf("legacy apply_message leaked into plan JSON: %s", show.stdout)
	}
}

func TestJiraCloudPushReconcileCheckFailedPlanUsesExitSixAndNormalJSON(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	startedAt := time.Now().UTC().AddDate(0, 0, -7).Format(time.RFC3339)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/api/3/search/jql":
			_, _ = w.Write([]byte(`{"issues":[]}`))
		case "/rest/api/3/myself":
			w.WriteHeader(http.StatusUnauthorized)
		default:
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	writeConfigWithUTCAndJiraCloud(t, map[string]string{"product": server.URL}, map[string]string{
		"product": "      pull:\n        exclude_issues:\n          - REPORT-1\n      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n",
	})

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", startedAt, "--duration", "1h", "--description", "Build feature", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	reconcileResult := runCLI(t, "plan", "reconcile", "--push", "--adapter", "jira-cloud", "--last-week", "--progress", "plain", "--output", "json")
	if reconcileResult.code != 6 {
		t.Fatalf("expected partial-success exit 6, got code=%d stdout=%s stderr=%s", reconcileResult.code, reconcileResult.stdout, reconcileResult.stderr)
	}

	payload := decodeJSONMap(t, []byte(reconcileResult.stdout))
	if payload["planning_status"] != "check_failed" {
		t.Fatalf("expected check_failed planning status, got %s", reconcileResult.stdout)
	}
	if payload["error"] != nil {
		t.Fatalf("expected normal plan payload, got %s", reconcileResult.stdout)
	}
	items := payload["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("expected one planned scope, got %s", reconcileResult.stdout)
	}
	item := items[0].(map[string]any)
	if item["plan_status"] != "check_failed" || item["comparison_status"] != "check_failed" || item["reason_code"] != "auth_error" {
		t.Fatalf("unexpected failed item %s", reconcileResult.stdout)
	}
	if countSavedPlans(t) != 1 {
		t.Fatalf("expected one saved plan, got %d", countSavedPlans(t))
	}
	if !strings.Contains(reconcileResult.stderr, "[progress]") {
		t.Fatalf("expected progress on stderr, got %q", reconcileResult.stderr)
	}
	if strings.Contains(reconcileResult.stdout, "[progress]") {
		t.Fatalf("expected stdout to remain pure json, got %q", reconcileResult.stdout)
	}
}

func TestJiraCloudReportingReconcileExactMatchReturnsNoPlanJSON(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraCloudTestServer(t, map[string][]string{
		"REPORT-1": {
			`{"id":"wl-1","started":"2026-04-02T08:00:00.000+0000","timeSpentSeconds":3600,"comment":"AAPP-123 | Build feature","author":{"accountId":"user-1"}}`,
		},
	})
	defer server.Close()
	writeConfigWithUTCAndJiraCloud(t, map[string]string{"product": server.URL}, map[string]string{
		"product": "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n          reporting:\n            reporting_targets:\n              AAPP: REPORT-1\n",
	})

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "1h", "--description", "Build feature", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	reconcileResult := runCLI(t, "plan", "reconcile", "--push", "--adapter", "jira-cloud", "--route-profile", "reporting", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if reconcileResult.code != 0 {
		t.Fatalf("reconcile failed: code=%d stdout=%s stderr=%s", reconcileResult.code, reconcileResult.stdout, reconcileResult.stderr)
	}
	payload := decodeJSONMap(t, []byte(reconcileResult.stdout))
	if payload["plan_created"] != false || payload["reason"] != "exact_match" {
		t.Fatalf("unexpected no-plan payload %s", reconcileResult.stdout)
	}
	if payload["plan_id"] != nil {
		t.Fatalf("expected no plan_id, got %s", reconcileResult.stdout)
	}
	if payload["route_profile"] != "reporting" || payload["matched_scope_count"].(float64) != 1 || payload["actionable_scope_count"].(float64) != 0 {
		t.Fatalf("unexpected no-plan metadata %s", reconcileResult.stdout)
	}
	instances := payload["resolved_target_instances"].([]any)
	if len(instances) != 1 || instances[0] != "product" {
		t.Fatalf("unexpected resolved instances %s", reconcileResult.stdout)
	}
	if count := countSavedPlans(t); count != 0 {
		t.Fatalf("expected no saved plans, got %d", count)
	}
}

func TestJiraCloudReportingReconcileNoMatchingRoutesReturnsNoPlanTable(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraCloudTestServer(t, map[string][]string{})
	defer server.Close()
	writeConfigWithUTCAndJiraCloud(t, map[string]string{"product": server.URL}, map[string]string{
		"product": "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n          reporting:\n            reporting_targets:\n              AAPP: REPORT-1\n",
	})

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	add := runCLI(t, "worklogs", "add", "--issue", "ZAPP-999", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "1h", "--description", "Unmapped", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	reconcileResult := runCLI(t, "plan", "reconcile", "--push", "--adapter", "jira-cloud", "--route-profile", "reporting", "--from", "2026-04-02", "--to", "2026-04-02")
	if reconcileResult.code != 0 {
		t.Fatalf("reconcile failed: code=%d stdout=%s stderr=%s", reconcileResult.code, reconcileResult.stdout, reconcileResult.stderr)
	}
	if !strings.Contains(reconcileResult.stdout, "PLAN_ID") || !strings.Contains(reconcileResult.stdout, "blocked") || !strings.Contains(reconcileResult.stdout, "PLAN_CREATED") || !strings.Contains(reconcileResult.stdout, "true") {
		t.Fatalf("unexpected reporting plan table %q", reconcileResult.stdout)
	}
	if count := countSavedPlans(t); count != 1 {
		t.Fatalf("expected one saved blocked plan, got %d", count)
	}
}

func TestPlanReconcilePushAutoIncludesReportingProfiles(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraCloudTestServer(t, map[string][]string{})
	defer server.Close()
	writeConfigWithUTCAndJiraCloud(t, map[string]string{"product": server.URL}, map[string]string{
		"product": "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n          reporting:\n            reporting_targets:\n              AAPP: REPORT-1\n",
	})

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "1h", "--description", "Build feature", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	reconcileResult := runCLI(t, "plan", "reconcile", "--push", "--adapter", "jira-cloud", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if reconcileResult.code != 0 {
		t.Fatalf("reconcile failed: code=%d stdout=%s stderr=%s", reconcileResult.code, reconcileResult.stdout, reconcileResult.stderr)
	}
	payload := decodeJSONMap(t, []byte(reconcileResult.stdout))
	items := payload["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("expected default and reporting items, got %s", reconcileResult.stdout)
	}
	first := items[0].(map[string]any)
	second := items[1].(map[string]any)
	if first["route_profile"] != "default" || second["route_profile"] != "reporting" {
		t.Fatalf("unexpected item route profiles %s", reconcileResult.stdout)
	}
	breakdown := payload["profile_breakdown"].([]any)
	if len(breakdown) != 2 {
		t.Fatalf("expected profile breakdown, got %s", reconcileResult.stdout)
	}
	if breakdown[0].(map[string]any)["route_profile"] != "default" || breakdown[1].(map[string]any)["route_profile"] != "reporting" {
		t.Fatalf("unexpected profile breakdown order %s", reconcileResult.stdout)
	}

	show := runCLI(t, "plan", "show")
	if show.code != 0 {
		t.Fatalf("show failed: code=%d stdout=%s stderr=%s", show.code, show.stdout, show.stderr)
	}
	if !strings.Contains(show.stdout, "PROFILE") || !strings.Contains(show.stdout, "default") || !strings.Contains(show.stdout, "reporting") {
		t.Fatalf("expected plan show profile column, got %q", show.stdout)
	}
}

func TestPlanReconcilePushAutoPersistsExactMatchReportingProfileInShowAll(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraDataTotalsTestServer(t, map[string][]string{
		"AAPP-123": {
			`{"id":"wl-default","started":"2026-04-02T08:00:00.000+0000","timeSpentSeconds":3600,"comment":"Build feature","author":{"name":"user-1","key":"user-1"}}`,
		},
		"REPORT-1": {
			`{"id":"wl-reporting","started":"2026-04-02T08:00:00.000+0000","timeSpentSeconds":3600,"comment":"AAPP-123 | Build feature","author":{"name":"user-1","key":"user-1"}}`,
		},
	})
	defer server.Close()
	writeConfigWithUTCAndJiraData(t, map[string]string{"main": server.URL}, map[string]string{
		"main": "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n          reporting:\n            reporting_targets:\n              AAPP: REPORT-1\n",
	})

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "1h", "--description", "Build feature", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	reconcileResult := runCLI(t, "plan", "reconcile", "--push", "--adapter", "jira-data-center", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if reconcileResult.code != 0 {
		t.Fatalf("reconcile failed: code=%d stdout=%s stderr=%s", reconcileResult.code, reconcileResult.stdout, reconcileResult.stderr)
	}
	payload := decodeJSONMap(t, []byte(reconcileResult.stdout))
	items := payload["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("expected default and exact-match reporting items, got %s", reconcileResult.stdout)
	}
	breakdown := payload["profile_breakdown"].([]any)
	if breakdown[1].(map[string]any)["route_profile"] != "reporting" || breakdown[1].(map[string]any)["plan_created"] != true || breakdown[1].(map[string]any)["reason"] != "exact_match" {
		t.Fatalf("expected persisted exact-match reporting summary, got %s", reconcileResult.stdout)
	}

	show := runCLI(t, "plan", "show", payload["plan_id"].(string), "--all", "--output", "json")
	if show.code != 0 {
		t.Fatalf("show failed: code=%d stdout=%s stderr=%s", show.code, show.stdout, show.stderr)
	}
	showPayload := decodeJSONMap(t, []byte(show.stdout))
	showItems := showPayload["items"].([]any)
	reportingFound := false
	for _, raw := range showItems {
		item := raw.(map[string]any)
		if item["route_profile"] == "reporting" && item["target_issue"] == "REPORT-1" {
			reportingFound = true
			if item["plan_status"] != "skipped" || item["reason_code"] != "exact_match" {
				t.Fatalf("unexpected reporting show item %#v", item)
			}
		}
	}
	if !reportingFound {
		t.Fatalf("expected reporting item in plan show --all, got %s", show.stdout)
	}
}

func TestPlanReconcilePushAutoIgnoresSameNamedNonReportingProfiles(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraCloudTestServer(t, map[string][]string{})
	defer server.Close()
	writeConfigWithUTCAndJiraCloud(t, map[string]string{"product": server.URL, "ops": server.URL}, map[string]string{
		"product": "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n          reporting:\n            reporting_targets:\n              AAPP: REPORT-1\n",
		"ops":     "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - OPS\n          reporting:\n            issue_prefixes:\n              - OPS\n",
	})

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	for _, args := range [][]string{
		{"worklogs", "add", "--issue", "AAPP-123", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "1h", "--description", "Build feature", "--output", "json"},
		{"worklogs", "add", "--issue", "OPS-77", "--started-utc", "2026-04-02T10:00:00Z", "--duration", "30m", "--description", "Ops work", "--output", "json"},
	} {
		add := runCLI(t, args...)
		if add.code != 0 {
			t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
		}
	}

	reconcileResult := runCLI(t, "plan", "reconcile", "--push", "--adapter", "jira-cloud", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if reconcileResult.code != 0 {
		t.Fatalf("reconcile failed: code=%d stdout=%s stderr=%s", reconcileResult.code, reconcileResult.stdout, reconcileResult.stderr)
	}
	payload := decodeJSONMap(t, []byte(reconcileResult.stdout))
	items := payload["items"].([]any)
	if len(items) != 3 {
		t.Fatalf("expected product default, product reporting, and ops default items, got %s", reconcileResult.stdout)
	}

	reportingItems := 0
	for _, raw := range items {
		item := raw.(map[string]any)
		if item["route_profile"] != "reporting" {
			continue
		}
		reportingItems++
		if item["target_adapter_instance"] != "product" || item["target_issue"] != "REPORT-1" {
			t.Fatalf("unexpected auto reporting item %s", reconcileResult.stdout)
		}
	}
	if reportingItems != 1 {
		t.Fatalf("expected exactly one reporting item, got %s", reconcileResult.stdout)
	}
}

func TestPlanReconcilePushAutoNoPlanBreakdownKeepsConcreteInstance(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraCloudTestServer(t, map[string][]string{})
	defer server.Close()
	writeConfigWithUTCAndJiraCloud(t, map[string]string{"product": server.URL, "ops": server.URL}, map[string]string{
		"product": "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n          reporting:\n            reporting_targets:\n              AAPP: REPORT-1\n",
		"ops":     "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - OPS\n          reporting:\n            issue_prefixes:\n              - OPS\n",
	})

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	reconcileResult := runCLI(t, "plan", "reconcile", "--push", "--adapter", "jira-cloud", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if reconcileResult.code != 0 {
		t.Fatalf("reconcile failed: code=%d stdout=%s stderr=%s", reconcileResult.code, reconcileResult.stdout, reconcileResult.stderr)
	}
	payload := decodeJSONMap(t, []byte(reconcileResult.stdout))
	if payload["plan_created"] != false {
		t.Fatalf("expected no-plan payload, got %s", reconcileResult.stdout)
	}

	breakdown := payload["profile_breakdown"].([]any)
	reportingFound := false
	for _, raw := range breakdown {
		summary := raw.(map[string]any)
		if summary["route_profile"] != "reporting" {
			continue
		}
		reportingFound = true
		instances := summary["resolved_target_instances"].([]any)
		if len(instances) != 1 || instances[0] != "product" {
			t.Fatalf("expected concrete reporting instance in breakdown, got %s", reconcileResult.stdout)
		}
	}
	if !reportingFound {
		t.Fatalf("expected reporting breakdown entry, got %s", reconcileResult.stdout)
	}
}

func TestPlanReconcilePushAutoReportingOverlapFailsValidation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	server := newJiraCloudTestServer(t, map[string][]string{})
	defer server.Close()
	writeConfigWithUTCAndJiraCloud(t, map[string]string{"product": server.URL}, map[string]string{
		"product": "      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - AAPP\n          reporting-a:\n            reporting_targets:\n              AAPP: REPORT-1\n          reporting-b:\n            reporting_targets:\n              AAPP: REPORT-2\n",
	})

	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	add := runCLI(t, "worklogs", "add", "--issue", "AAPP-123", "--started-utc", "2026-04-02T08:00:00Z", "--duration", "1h", "--description", "Build feature", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	result := runCLI(t, "plan", "reconcile", "--push", "--adapter", "jira-cloud", "--from", "2026-04-02", "--to", "2026-04-02", "--output", "json")
	if result.code != 2 {
		t.Fatalf("expected validation failure, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if !strings.Contains(result.stdout, "rerun with --route-profile") && !strings.Contains(result.stderr, "rerun with --route-profile") {
		t.Fatalf("expected overlap guidance, got stdout=%s stderr=%s", result.stdout, result.stderr)
	}
}

func TestPlanReconcileRejectsJiraCloudSnakeCaseAndUnsupportedCommandsStayDeterministic(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	server := newJiraCloudTestServer(t, map[string][]string{})
	defer server.Close()
	writeConfigWithUTCAndJiraCloud(t, map[string]string{
		"product": server.URL,
		"backup":  server.URL,
	}, nil)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	invalid := runCLI(t, "plan", "reconcile", "--pull", "--adapter", "jira_cloud", "--today", "--output", "json")
	if invalid.code != 2 {
		t.Fatalf("expected validation error, got code=%d stdout=%s stderr=%s", invalid.code, invalid.stdout, invalid.stderr)
	}
	if !strings.Contains(invalid.stdout, "supported adapters are clockify, jira-cloud, and jira-data-center") && !strings.Contains(invalid.stderr, "supported adapters are clockify, jira-cloud, and jira-data-center") {
		t.Fatalf("expected adapter validation message, got stdout=%s stderr=%s", invalid.stdout, invalid.stderr)
	}

	status := runCLI(t, "status", "--output", "json")
	if status.code != 0 {
		t.Fatalf("expected status success, got code=%d stdout=%s stderr=%s", status.code, status.stdout, status.stderr)
	}
	items := connectivityItems(statusItems(t, status.stdout))
	if len(items) != 2 {
		t.Fatalf("expected two jira-cloud connectivity rows, got %s", status.stdout)
	}

	missingInstance := runCLI(t, "issues", "refresh", "--adapter", "jira-cloud", "--field", "max-estimate", "--today", "--output", "json")
	if missingInstance.code != 2 {
		t.Fatalf("expected jira-cloud issues missing-instance validation, got code=%d stdout=%s stderr=%s", missingInstance.code, missingInstance.stdout, missingInstance.stderr)
	}
	if !strings.Contains(missingInstance.stdout, "--instance is required when more than one jira_cloud instance is configured") && !strings.Contains(missingInstance.stderr, "--instance is required when more than one jira_cloud instance is configured") {
		t.Fatalf("unexpected missing-instance message stdout=%s stderr=%s", missingInstance.stdout, missingInstance.stderr)
	}

	unknownInstance := runCLI(t, "issues", "refresh", "--adapter", "jira-cloud", "--instance", "missing", "--field", "max-estimate", "--today", "--output", "json")
	if unknownInstance.code != 2 {
		t.Fatalf("expected unknown jira-cloud instance validation, got code=%d stdout=%s stderr=%s", unknownInstance.code, unknownInstance.stdout, unknownInstance.stderr)
	}
	if !(strings.Contains(unknownInstance.stdout, "jira_cloud instance") && strings.Contains(unknownInstance.stdout, "is not configured")) &&
		!(strings.Contains(unknownInstance.stderr, "jira_cloud instance") && strings.Contains(unknownInstance.stderr, "is not configured")) {
		t.Fatalf("unexpected unknown-instance message stdout=%s stderr=%s", unknownInstance.stdout, unknownInstance.stderr)
	}

	unsupported := runCLI(t, "issues", "refresh", "--adapter", "clockify", "--field", "max-estimate", "--today", "--output", "json")
	if unsupported.code != 2 {
		t.Fatalf("expected unsupported adapter validation, got code=%d stdout=%s stderr=%s", unsupported.code, unsupported.stdout, unsupported.stderr)
	}
	if !strings.Contains(unsupported.stdout, "supported adapters are jira-cloud and jira-data-center") && !strings.Contains(unsupported.stderr, "supported adapters are jira-cloud and jira-data-center") {
		t.Fatalf("unexpected issues adapter message stdout=%s stderr=%s", unsupported.stdout, unsupported.stderr)
	}
}

func TestPlanTableOutputIsAligned(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTCAndClockify(t)

	server := newClockifyTestServer(t)
	defer server.Close()
	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	reconcile := runCLI(t, "plan", "reconcile", "--pull", "--adapter", "clockify", "--from", "2026-04-01", "--to", "2026-04-30")
	if reconcile.code != 0 {
		t.Fatalf("reconcile failed: code=%d stdout=%s stderr=%s", reconcile.code, reconcile.stdout, reconcile.stderr)
	}
	if strings.Contains(reconcile.stdout, "\t") {
		t.Fatalf("expected aligned table output without raw tabs, got %q", reconcile.stdout)
	}
	if !strings.Contains(reconcile.stdout, "PLAN_ID") || !strings.Contains(reconcile.stdout, "INVALID_FINDINGS") {
		t.Fatalf("expected reconcile headers, got %q", reconcile.stdout)
	}
	if !strings.Contains(reconcile.stdout, "\nNext:\n") || !strings.Contains(reconcile.stdout, "workledger plan show ") {
		t.Fatalf("expected reconcile next-step footer, got %q", reconcile.stdout)
	}
	if !strings.Contains(reconcile.stdout, "workledger plan apply ") {
		t.Fatalf("expected reconcile apply next step when ready items exist, got %q", reconcile.stdout)
	}

	show := runCLI(t, "plan", "show")
	if show.code != 0 {
		t.Fatalf("show failed: code=%d stdout=%s stderr=%s", show.code, show.stdout, show.stderr)
	}
	if strings.Contains(show.stdout, "\t") {
		t.Fatalf("expected aligned plan show output without raw tabs, got %q", show.stdout)
	}
	if !strings.Contains(show.stdout, "TARGET") || !strings.Contains(show.stdout, "ISSUE") || !strings.Contains(show.stdout, "LOCAL") || !strings.Contains(show.stdout, "MATCH") {
		t.Fatalf("expected plan show headers, got %q", show.stdout)
	}
	if strings.Contains(show.stdout, "TARGET_INSTANCE") || strings.Contains(show.stdout, "ROWS") || strings.Contains(show.stdout, "CHANGES") {
		t.Fatalf("expected diff-aware row headers, got %q", show.stdout)
	}
	if !strings.Contains(show.stdout, "\nclockify") {
		t.Fatalf("expected plan show target value, got %q", show.stdout)
	}
	if !strings.Contains(show.stdout, "2026-04-01 - 2026-04-30") {
		t.Fatalf("expected plan show window value, got %q", show.stdout)
	}

	showJSON := runCLI(t, "plan", "show", "--output", "json")
	if showJSON.code != 0 {
		t.Fatalf("show json failed: code=%d stdout=%s stderr=%s", showJSON.code, showJSON.stdout, showJSON.stderr)
	}
	planPayload := decodeJSONMap(t, []byte(showJSON.stdout))
	items := planPayload["items"].([]any)
	if len(items) == 0 {
		t.Fatalf("expected at least one plan item, got %s", showJSON.stdout)
	}
	inspection := items[0].(map[string]any)["inspection_summary"].(map[string]any)
	matchedCount := int(inspection["matched_row_count"].(float64))
	createCount := int(inspection["create_row_count"].(float64))
	deleteCount := int(inspection["delete_row_count"].(float64))
	if !strings.Contains(show.stdout, fmt.Sprintf(" %d ", matchedCount)) || !strings.Contains(show.stdout, fmt.Sprintf(" %d ", createCount)) || !strings.Contains(show.stdout, fmt.Sprintf(" %d ", deleteCount)) {
		t.Fatalf("expected plan show to render saved diff counts, got %q", show.stdout)
	}
}

func TestPlanReconcileTableOutputOmitsApplyNextStepWhenNoReadyItems(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTCAndClockify(t)

	server := newClockifyTestServer(t)
	defer server.Close()
	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	first := runCLI(t, "plan", "reconcile", "--pull", "--adapter", "clockify", "--from", "2026-04-01", "--to", "2026-04-30", "--output", "json")
	if first.code != 0 {
		t.Fatalf("first reconcile failed: code=%d stdout=%s stderr=%s", first.code, first.stdout, first.stderr)
	}
	planID := decodeJSONMap(t, []byte(first.stdout))["plan_id"].(string)

	apply := runCLI(t, "plan", "apply", planID, "--output", "json")
	if apply.code != 0 {
		t.Fatalf("apply failed: code=%d stdout=%s stderr=%s", apply.code, apply.stdout, apply.stderr)
	}

	second := runCLI(t, "plan", "reconcile", "--pull", "--adapter", "clockify", "--from", "2026-04-01", "--to", "2026-04-30")
	if second.code != 0 {
		t.Fatalf("second reconcile failed: code=%d stdout=%s stderr=%s", second.code, second.stdout, second.stderr)
	}
	if !strings.Contains(second.stdout, "\nNext:\n") || !strings.Contains(second.stdout, "workledger plan show ") {
		t.Fatalf("expected reconcile show next step, got %q", second.stdout)
	}
	if strings.Contains(second.stdout, "workledger plan apply ") {
		t.Fatalf("expected reconcile output without apply next step when no ready items exist, got %q", second.stdout)
	}
}

func TestPlanReconcileJSONOutputDoesNotIncludeNextStepFooter(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTCAndClockify(t)

	server := newClockifyTestServer(t)
	defer server.Close()
	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	result := runCLI(t, "plan", "reconcile", "--pull", "--adapter", "clockify", "--from", "2026-04-01", "--to", "2026-04-30", "--output", "json")
	if result.code != 0 {
		t.Fatalf("reconcile failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if strings.Contains(result.stdout, "Next:") || strings.Contains(result.stdout, "workledger plan show ") || strings.Contains(result.stdout, "workledger plan apply ") {
		t.Fatalf("expected reconcile json output without next-step footer, got %q", result.stdout)
	}
}

func TestPlanListTableIncludesWindow(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	seedSavedPlan(t, savedPlanSeed{
		planID:      "plan-1",
		fingerprint: "fp",
		itemID:      "item-1",
		direction:   "pull",
		adapter:     "clockify",
		target:      "AAPP-1",
		action:      "merge",
		payloadJSON: "[]",
	})

	result := runCLI(t, "plan", "list")
	if result.code != 0 {
		t.Fatalf("plan list failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if strings.Contains(result.stdout, "\t") {
		t.Fatalf("expected aligned plan list output without raw tabs, got %q", result.stdout)
	}
	if !strings.Contains(result.stdout, "WINDOW") || !strings.Contains(result.stdout, "2026-05-01 - 2026-05-01") {
		t.Fatalf("expected plan list window column, got %q", result.stdout)
	}
}

func TestSavedPlanTableWindowsUseEffectiveLocalTimezone(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	sqlitePath := filepath.Join(os.Getenv("HOME"), ".local", "share", "workledger", "worklogs.db")
	writeConfigContent(t, "default_output: table\nlocal_timezone: Europe/Vilnius\nstorage:\n  sqlite_path: "+sqlitePath+"\nworklogs:\n  minimum_duration_seconds: 900\n")

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	seedSavedPlan(t, savedPlanSeed{
		planID:      "plan-vilnius-window",
		fingerprint: "fp",
		itemID:      "item-vilnius-window",
		direction:   "push",
		adapter:     "jira-data-center",
		target:      "ACIU-4393",
		action:      "replace",
		payloadJSON: "[]",
	})

	db := openTestDB(t)
	defer db.Close()

	if _, err := db.Exec(`UPDATE saved_plans SET window_from_utc = ?, window_to_utc = ? WHERE id = ?`, "2026-04-30T21:00:00Z", "2026-05-31T20:59:59Z", "plan-vilnius-window"); err != nil {
		t.Fatalf("update saved plan window: %v", err)
	}
	if _, err := db.Exec(`UPDATE saved_plan_items SET window_from_utc = ?, window_to_utc = ? WHERE plan_id = ?`, "2026-04-30T21:00:00Z", "2026-05-31T20:59:59Z", "plan-vilnius-window"); err != nil {
		t.Fatalf("update saved plan item window: %v", err)
	}

	show := runCLI(t, "plan", "show", "plan-vilnius-window")
	if show.code != 0 {
		t.Fatalf("plan show failed: code=%d stdout=%s stderr=%s", show.code, show.stdout, show.stderr)
	}
	if !strings.Contains(show.stdout, "2026-05-01 - 2026-05-31") {
		t.Fatalf("expected localized plan show window, got %q", show.stdout)
	}
	if strings.Contains(show.stdout, "2026-04-30T21:00:00Z") {
		t.Fatalf("expected no raw UTC window in plan show table, got %q", show.stdout)
	}

	list := runCLI(t, "plan", "list")
	if list.code != 0 {
		t.Fatalf("plan list failed: code=%d stdout=%s stderr=%s", list.code, list.stdout, list.stderr)
	}
	if !strings.Contains(list.stdout, "2026-05-01 - 2026-05-31") {
		t.Fatalf("expected localized plan list window, got %q", list.stdout)
	}

	showJSON := runCLI(t, "plan", "show", "plan-vilnius-window", "--output", "json")
	if showJSON.code != 0 {
		t.Fatalf("plan show json failed: code=%d stdout=%s stderr=%s", showJSON.code, showJSON.stdout, showJSON.stderr)
	}
	payload := decodeJSONMap(t, []byte(showJSON.stdout))
	if payload["window_from_utc"] != "2026-04-30T21:00:00Z" || payload["window_to_utc"] != "2026-05-31T20:59:59Z" {
		t.Fatalf("expected canonical UTC plan window in json, got %#v", payload)
	}
}

func TestPlanShowRemoteOwnedCleanupScopeReportsZeroLocalRows(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTCAndClockifyPush(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/user":
			_, _ = w.Write([]byte(`{"id":"user-1","activeWorkspace":"ws-active","defaultWorkspace":"ws-default"}`))
		case r.URL.Path == "/v1/workspaces/ws-active/user/user-1/time-entries":
			w.Header().Set("Last-Page", "true")
			_, _ = w.Write([]byte(`[
				{"id":"valid-1","projectId":"proj-1","description":"Remote row","tagIds":["tag-123"],"timeInterval":{"start":"2026-05-01T08:00:00Z","end":"2026-05-01T09:00:00Z"}}
			]`))
		case r.URL.Path == "/v1/workspaces/ws-active/tags":
			w.Header().Set("Last-Page", "true")
			_, _ = w.Write([]byte(`[{"id":"tag-123","name":"AAPP-123"}]`))
		case r.URL.Path == "/v1/workspaces/ws-active/projects":
			w.Header().Set("Last-Page", "true")
			_, _ = w.Write([]byte(`[{"id":"proj-1","name":"App Project"}]`))
		default:
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
	}))
	defer server.Close()
	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	reconcile := runCLI(t, "plan", "reconcile", "--push", "--adapter", "clockify", "--from", "2026-05-01", "--to", "2026-05-31", "--output", "json")
	if reconcile.code != 0 {
		t.Fatalf("reconcile failed: code=%d stdout=%s stderr=%s", reconcile.code, reconcile.stdout, reconcile.stderr)
	}

	show := runCLI(t, "plan", "show", "--all", "--output", "json")
	if show.code != 0 {
		t.Fatalf("show failed: code=%d stdout=%s stderr=%s", show.code, show.stdout, show.stderr)
	}
	payload := decodeJSONMap(t, []byte(show.stdout))
	items := payload["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("expected one saved plan item, got %#v", payload["items"])
	}
	item := items[0].(map[string]any)
	if item["local_row_count"].(float64) != 0 {
		t.Fatalf("expected cleanup scope local_row_count=0, got %#v", item["local_row_count"])
	}
	if item["plan_status"] != "ready" || item["planned_action"] != "replace" || item["comparison_status"] != "remote_diff" {
		t.Fatalf("expected remote-owned cleanup scope, got %#v", item)
	}
}

func TestPlanShowTableUsesDiffCountsForSameRowTotals(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	seedSavedPlan(t, savedPlanSeed{
		planID:      "plan-diff-aware",
		fingerprint: "fp",
		itemID:      "item-diff-aware",
		direction:   "push",
		adapter:     "clockify",
		target:      "APPS-993",
		action:      "replace",
		payloadJSON: "[]",
	})

	db := openTestDB(t)
	defer db.Close()

	if _, err := db.Exec(
		`UPDATE saved_plan_items
		 SET local_row_count = ?, local_total_seconds = ?, remote_row_count = ?, remote_total_seconds = ?, inspection_summary_json = ?
		 WHERE id = ?`,
		8, 28800, 8, 28800, `{"matched_row_count":6,"create_row_count":2,"delete_row_count":2}`, "item-diff-aware",
	); err != nil {
		t.Fatalf("update saved diff-aware plan item: %v", err)
	}

	result := runCLI(t, "plan", "show", "plan-diff-aware")
	if result.code != 0 {
		t.Fatalf("plan show failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if !strings.Contains(result.stdout, "clockify") || !strings.Contains(result.stdout, "APPS-993") || !strings.Contains(result.stdout, " 8  ") || !strings.Contains(result.stdout, " 6  ") || !strings.Contains(result.stdout, " 2  ") {
		t.Fatalf("expected explicit diff columns, got %q", result.stdout)
	}

	showJSON := runCLI(t, "plan", "show", "plan-diff-aware", "--output", "json")
	if showJSON.code != 0 {
		t.Fatalf("plan show json failed: code=%d stdout=%s stderr=%s", showJSON.code, showJSON.stdout, showJSON.stderr)
	}
	payload := decodeJSONMap(t, []byte(showJSON.stdout))
	items := payload["items"].([]any)
	summary := items[0].(map[string]any)["inspection_summary"].(map[string]any)
	if summary["matched_row_count"].(float64) != 6 || summary["create_row_count"].(float64) != 2 || summary["delete_row_count"].(float64) != 2 {
		t.Fatalf("expected inspection summary diff counts in json, got %#v", summary)
	}
}

func TestPlanShowTableFallsBackWhenLegacyPlanLacksDiffCounts(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	seedSavedPlan(t, savedPlanSeed{
		planID:      "plan-legacy-diff",
		fingerprint: "fp",
		itemID:      "item-legacy-diff",
		direction:   "push",
		adapter:     "clockify",
		target:      "APPS-993",
		action:      "replace",
		payloadJSON: "[]",
	})

	db := openTestDB(t)
	defer db.Close()
	if _, err := db.Exec(`UPDATE saved_plan_items SET local_row_count = ?, remote_row_count = ? WHERE id = ?`, 8, 8, "item-legacy-diff"); err != nil {
		t.Fatalf("update legacy saved plan item: %v", err)
	}

	result := runCLI(t, "plan", "show", "plan-legacy-diff")
	if result.code != 0 {
		t.Fatalf("plan show failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if !strings.Contains(result.stdout, "APPS-993") || !strings.Contains(result.stdout, " 8  ") {
		t.Fatalf("expected row counts in legacy plan output, got %q", result.stdout)
	}
	if !strings.Contains(result.stdout, "MATCH  CREATE  DELETE") || !strings.Contains(result.stdout, "-      -       -") {
		t.Fatalf("expected legacy plan to show unknown diff metrics, got %q", result.stdout)
	}
	if strings.Contains(result.stdout, "+0/-0") || strings.Contains(result.stdout, "matched,") {
		t.Fatalf("expected legacy plan to suppress missing diff metrics, got %q", result.stdout)
	}
}

func TestPlanShowDefaultFiltersToReady(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	seedSavedPlan(t, savedPlanSeed{
		planID:      "plan-ready-filter",
		fingerprint: "fp",
		items: []savedPlanItemSeed{
			{
				itemID:      "item-ready",
				direction:   "push",
				adapter:     "clockify",
				target:      "AAPP-1",
				action:      "create",
				payloadJSON: "[]",
			},
			{
				itemID:      "item-failed",
				direction:   "push",
				adapter:     "clockify",
				target:      "BAPP-1",
				action:      "none",
				payloadJSON: "[]",
			},
		},
	})

	db := openTestDB(t)
	defer db.Close()

	if _, err := db.Exec(`UPDATE saved_plan_items SET plan_status = 'check_failed', comparison_status = 'check_failed', reason_code = 'auth_error', reason_detail = 'seeded failed' WHERE id = ?`, "item-failed"); err != nil {
		t.Fatalf("mark saved plan item failed: %v", err)
	}
	if _, err := db.Exec(`UPDATE saved_plans SET aggregate_status = 'check_failed' WHERE id = ?`, "plan-ready-filter"); err != nil {
		t.Fatalf("mark saved plan failed: %v", err)
	}

	t.Run("default shows only ready", func(t *testing.T) {
		result := runCLI(t, "plan", "show", "plan-ready-filter", "--output", "json")
		if result.code != 0 {
			t.Fatalf("plan show failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
		}

		payload := decodeJSONMap(t, []byte(result.stdout))
		items := payload["items"].([]any)
		if len(items) != 1 {
			t.Fatalf("expected one ready item, got %s", result.stdout)
		}
		item := items[0].(map[string]any)
		if item["id"] != "item-ready" || item["plan_status"] != "ready" {
			t.Fatalf("expected only ready item, got %#v", item)
		}
		summary := payload["summary"].(map[string]any)
		if summary["total_items"].(float64) != 1 || summary["actionable_items"].(float64) != 1 {
			t.Fatalf("expected filtered summary counts, got %#v", summary)
		}
	})

	t.Run("--all shows all items", func(t *testing.T) {
		result := runCLI(t, "plan", "show", "plan-ready-filter", "--all", "--output", "json")
		if result.code != 0 {
			t.Fatalf("plan show --all failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
		}

		payload := decodeJSONMap(t, []byte(result.stdout))
		items := payload["items"].([]any)
		if len(items) != 2 {
			t.Fatalf("expected two items with --all, got %s", result.stdout)
		}
	})
}

func TestPlanRetryValidatesOnlyAndNotFound(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	missing := runCLI(t, "plan", "retry", "--output", "json")
	if missing.code != 2 {
		t.Fatalf("expected missing --only validation, got code=%d stdout=%s stderr=%s", missing.code, missing.stdout, missing.stderr)
	}

	invalid := runCLI(t, "plan", "retry", "--only", "later", "--output", "json")
	if invalid.code != 2 {
		t.Fatalf("expected invalid --only validation, got code=%d stdout=%s stderr=%s", invalid.code, invalid.stdout, invalid.stderr)
	}

	writeConfigWithUTC(t)
	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	notFound := runCLI(t, "plan", "retry", "missing-plan", "--only", "failed", "--output", "json")
	if notFound.code != 3 {
		t.Fatalf("expected not-found exit 3, got code=%d stdout=%s stderr=%s", notFound.code, notFound.stdout, notFound.stderr)
	}

	effective, err := config.LoadEffective()
	if err != nil {
		t.Fatalf("load effective config: %v", err)
	}
	fingerprint, err := config.FingerprintEffective(effective)
	if err != nil {
		t.Fatalf("fingerprint config: %v", err)
	}
	seedSavedPlan(t, savedPlanSeed{
		planID:      "plan-succeeded",
		fingerprint: fingerprint,
		itemID:      "item-succeeded",
		direction:   "pull",
		adapter:     "clockify",
		target:      "AAPP-1",
		action:      "merge",
		payloadJSON: `[]`,
		attempts: []savedAttemptSeed{
			{state: "succeeded", createdAt: "2026-05-02T10:00:00Z"},
		},
	})

	for _, scope := range []string{"failed", "uncertain"} {
		result := runCLI(t, "plan", "retry", "plan-succeeded", "--only", scope, "--output", "json")
		if result.code != 2 || !strings.Contains(result.stdout+result.stderr, "saved plan has no "+scope+" ready scopes") {
			t.Fatalf("expected unavailable %s scope validation, got code=%d stdout=%s stderr=%s", scope, result.code, result.stdout, result.stderr)
		}
	}

	apply := runCLI(t, "plan", "apply", "plan-succeeded", "--output", "json")
	if apply.code != 2 || !strings.Contains(apply.stdout+apply.stderr, "saved plan has no unapplied ready scopes") {
		t.Fatalf("expected unavailable apply validation, got code=%d stdout=%s stderr=%s", apply.code, apply.stdout, apply.stderr)
	}
}

func TestPlanRetryExitCodesMatchApply(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	effective, err := config.LoadEffective()
	if err != nil {
		t.Fatalf("load effective config: %v", err)
	}
	fingerprint, err := config.FingerprintEffective(effective)
	if err != nil {
		t.Fatalf("fingerprint config: %v", err)
	}

	t.Run("success", func(t *testing.T) {
		seedSavedPlan(t, savedPlanSeed{
			planID:      "plan-success",
			fingerprint: fingerprint,
			itemID:      "item-success",
			direction:   "pull",
			adapter:     "clockify",
			target:      "AAPP-1",
			action:      "merge",
			payloadJSON: `[{"issue_key":"AAPP-1","started_at_utc":"2026-05-01T08:00:00Z","duration_seconds":3600,"description":"Sync docs"}]`,
			attempts: []savedAttemptSeed{
				{state: "failed", createdAt: "2026-05-02T10:00:00Z"},
			},
		})

		result := runCLI(t, "plan", "retry", "plan-success", "--only", "failed", "--output", "json")
		if result.code != 0 {
			t.Fatalf("expected success exit 0, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
		}
		payload := decodeJSONMap(t, []byte(result.stdout))
		if payload["retry_scope"] != "failed" || payload["applied_count"].(float64) != 1 {
			t.Fatalf("unexpected success payload %#v", payload)
		}
	})

	t.Run("failed", func(t *testing.T) {
		seedSavedPlan(t, savedPlanSeed{
			planID:      "plan-failed",
			fingerprint: fingerprint,
			itemID:      "item-failed",
			direction:   "push",
			adapter:     "unsupported",
			target:      "AAPP-2",
			action:      "create",
			payloadJSON: `[{"issue_key":"AAPP-2","started_at_utc":"2026-05-01T09:00:00Z","duration_seconds":3600,"description":"Will fail"}]`,
			attempts: []savedAttemptSeed{
				{state: "failed", createdAt: "2026-05-02T09:00:00Z"},
			},
		})

		result := runCLI(t, "plan", "retry", "plan-failed", "--only", "failed", "--output", "json")
		if result.code != 1 {
			t.Fatalf("expected failed exit 1, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
		}
		payload := decodeJSONMap(t, []byte(result.stdout))
		if payload["failed_count"].(float64) != 1 {
			t.Fatalf("unexpected failed payload %#v", payload)
		}
	})

	t.Run("mixed", func(t *testing.T) {
		seedSavedPlan(t, savedPlanSeed{
			planID:      "plan-mixed",
			fingerprint: fingerprint,
			items: []savedPlanItemSeed{
				{
					itemID:      "item-mixed-pull",
					direction:   "pull",
					adapter:     "clockify",
					target:      "AAPP-3",
					action:      "merge",
					payloadJSON: `[{"issue_key":"AAPP-3","started_at_utc":"2026-05-01T10:00:00Z","duration_seconds":3600,"description":"Pull ok"}]`,
					attempts: []savedAttemptSeed{
						{state: "failed", createdAt: "2026-05-02T10:00:00Z"},
					},
				},
				{
					itemID:      "item-mixed-push",
					direction:   "push",
					adapter:     "unsupported",
					target:      "AAPP-4",
					action:      "create",
					payloadJSON: `[{"issue_key":"AAPP-4","started_at_utc":"2026-05-01T11:00:00Z","duration_seconds":3600,"description":"Push bad"}]`,
					attempts: []savedAttemptSeed{
						{state: "failed", createdAt: "2026-05-02T10:00:00Z"},
					},
				},
			},
		})

		result := runCLI(t, "plan", "retry", "plan-mixed", "--only", "failed", "--output", "json")
		if result.code != 6 {
			t.Fatalf("expected mixed exit 6, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
		}
		payload := decodeJSONMap(t, []byte(result.stdout))
		if payload["mixed_result"] != true {
			t.Fatalf("unexpected mixed payload %#v", payload)
		}
	})
}

func TestPlanProgressModesKeepStdoutStable(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	effective, err := config.LoadEffective()
	if err != nil {
		t.Fatalf("load effective config: %v", err)
	}
	fingerprint, err := config.FingerprintEffective(effective)
	if err != nil {
		t.Fatalf("fingerprint config: %v", err)
	}

	t.Run("apply plain writes stderr only", func(t *testing.T) {
		seedSavedPlan(t, savedPlanSeed{
			planID:      "plan-progress-apply",
			fingerprint: fingerprint,
			itemID:      "item-progress-apply",
			direction:   "pull",
			adapter:     "clockify",
			target:      "AAPP-1",
			action:      "merge",
			payloadJSON: `[{"issue_key":"AAPP-1","started_at_utc":"2026-05-01T08:00:00Z","duration_seconds":3600,"description":"Sync docs"}]`,
		})

		result := runCLI(t, "plan", "apply", "plan-progress-apply", "--progress", "plain", "--output", "json")
		if result.code != 0 {
			t.Fatalf("apply failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
		}
		decodeJSONMap(t, []byte(result.stdout))
		if !strings.Contains(result.stderr, "[progress]") {
			t.Fatalf("expected progress on stderr, got %q", result.stderr)
		}
		if strings.Contains(result.stdout, "[progress]") {
			t.Fatalf("expected stdout to remain pure json, got %q", result.stdout)
		}
	})

	t.Run("retry auto stays silent on non tty", func(t *testing.T) {
		seedSavedPlan(t, savedPlanSeed{
			planID:      "plan-progress-retry",
			fingerprint: fingerprint,
			itemID:      "item-progress-retry",
			direction:   "pull",
			adapter:     "clockify",
			target:      "AAPP-2",
			action:      "merge",
			payloadJSON: `[{"issue_key":"AAPP-2","started_at_utc":"2026-05-01T09:00:00Z","duration_seconds":3600,"description":"Retry me"}]`,
			attempts: []savedAttemptSeed{
				{state: "failed", createdAt: "2026-05-02T10:00:00Z"},
			},
		})

		result := runCLI(t, "plan", "retry", "plan-progress-retry", "--only", "failed", "--progress", "auto", "--output", "json")
		if result.code != 0 {
			t.Fatalf("retry failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
		}
		decodeJSONMap(t, []byte(result.stdout))
		if result.stderr != "" {
			t.Fatalf("expected auto progress to stay silent on non-tty stderr, got %q", result.stderr)
		}
	})
}

func TestTrashListSearchAndShowJSON(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	seedTrashRecord(t, trashSeed{
		id:               "trash-local-1",
		storageScope:     "local",
		sourceWorklogID:  "row-1",
		issueKey:         "ABC-123",
		startedAtUTC:     "2026-05-03T06:00:00Z",
		durationSeconds:  3600,
		description:      "API docs review",
		trashedAt:        "2026-05-04T08:00:00Z",
		reasonCode:       "pull_merge_removed_local",
		reasonDetail:     "Removed from local ledger during pull plan apply",
		planDirection:    "pull",
		originPlanID:     "plan-1",
		originPlanItemID: "item-1",
	})
	seedTrashRecord(t, trashSeed{
		id:               "trash-remote-1",
		storageScope:     "remote",
		issueKey:         "ABC-123",
		startedAtUTC:     "2026-05-03T09:00:00Z",
		durationSeconds:  1800,
		description:      "Remote cleanup",
		trashedAt:        "2026-05-04T09:00:00Z",
		reasonCode:       "push_cleanup_deleted_remote",
		reasonDetail:     "Deleted from remote target during push plan apply cleanup",
		planDirection:    "push",
		originPlanID:     "plan-2",
		originPlanItemID: "item-2",
		adapterFamily:    "clockify",
		adapterInstance:  "clockify",
	})

	list := runCLI(t, "trash", "list", "--from", "2026-05-03", "--to", "2026-05-03", "--output", "json")
	if list.code != 0 {
		t.Fatalf("trash list failed: code=%d stdout=%s stderr=%s", list.code, list.stdout, list.stderr)
	}
	listPayload := decodeJSONMap(t, []byte(list.stdout))
	if listPayload["total"].(float64) != 2 {
		t.Fatalf("expected two trash rows, got %s", list.stdout)
	}
	listItems := listPayload["items"].([]any)
	first := listItems[0].(map[string]any)
	if first["storage_scope"] != "local" || first["source_worklog_id"] != "row-1" {
		t.Fatalf("unexpected first trash row %#v", first)
	}
	localOnly := runCLI(t, "trash", "list", "--from", "2026-05-03", "--to", "2026-05-03", "--scope", "local", "--output", "json")
	if localOnly.code != 0 {
		t.Fatalf("scope list failed: %s %s", localOnly.stdout, localOnly.stderr)
	}
	localPayload := decodeJSONMap(t, []byte(localOnly.stdout))
	if localPayload["total"].(float64) != 1 || localPayload["filters"].(map[string]any)["effective"].(map[string]any)["scope"] != "local" {
		t.Fatalf("unexpected scoped trash: %s", localOnly.stdout)
	}

	search := runCLI(t, "trash", "search", "remote cleanup", "--from", "2026-05-03", "--to", "2026-05-03", "--output", "json")
	if search.code != 0 {
		t.Fatalf("trash search failed: code=%d stdout=%s stderr=%s", search.code, search.stdout, search.stderr)
	}
	searchPayload := decodeJSONMap(t, []byte(search.stdout))
	if searchPayload["total"].(float64) != 1 {
		t.Fatalf("expected one trash match, got %s", search.stdout)
	}
	searchItem := searchPayload["items"].([]any)[0].(map[string]any)
	if searchItem["storage_scope"] != "remote" {
		t.Fatalf("expected remote trash match, got %#v", searchItem)
	}

	show := runCLI(t, "trash", "show", "trash-remote-1", "--output", "json")
	if show.code != 0 {
		t.Fatalf("trash show failed: code=%d stdout=%s stderr=%s", show.code, show.stdout, show.stderr)
	}
	showPayload := decodeJSONMap(t, []byte(show.stdout))
	if showPayload["id"] != "trash-remote-1" || showPayload["storage_scope"] != "remote" {
		t.Fatalf("unexpected trash show payload %#v", showPayload)
	}
	origin := showPayload["origin"].(map[string]any)
	if origin["plan_direction"] != "push" || origin["adapter_family"] != "clockify" || origin["adapter_instance"] != "clockify" {
		t.Fatalf("unexpected trash origin %#v", origin)
	}
	remoteRestore := runCLI(t, "trash", "restore", "trash-remote-1", "--output", "json")
	if remoteRestore.code != 2 {
		t.Fatalf("remote restore code=%d stdout=%s stderr=%s", remoteRestore.code, remoteRestore.stdout, remoteRestore.stderr)
	}
}

func TestTrashPermanentDeleteAndClearCLI(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)
	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: %+v", init)
	}
	keeper := runCLI(t, "worklogs", "add", "--issue", "ABC-100", "--started-utc", "2026-05-03T05:00:00Z", "--duration", "15m", "--description", "Keep active", "--output", "json")
	doomed := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started-utc", "2026-05-03T06:00:00Z", "--duration", "15m", "--description", "Move to trash", "--output", "json")
	if keeper.code != 0 || doomed.code != 0 {
		t.Fatalf("seed active rows: keeper=%+v doomed=%+v", keeper, doomed)
	}
	doomedID := decodeJSONMap(t, []byte(doomed.stdout))["id"].(string)
	archived := runCLI(t, "worklogs", "delete", doomedID, "--output", "json")
	if archived.code != 0 {
		t.Fatalf("archive worklog: %+v", archived)
	}
	localTrashID := decodeJSONMap(t, []byte(archived.stdout))["trash_id"].(string)
	seedTrashRecord(t, trashSeed{
		id: "remote-recent", storageScope: "remote", issueKey: "ABC-123",
		startedAtUTC: "2026-05-03T07:00:00Z", durationSeconds: 900, description: "Remote audit",
		trashedAt: time.Now().UTC().Add(-time.Minute).Format(time.RFC3339), reasonCode: "remote_deleted", planDirection: "push",
	})

	missingMode := runCLI(t, "trash", "delete", localTrashID, "--output", "json")
	if missingMode.code != 2 {
		t.Fatalf("missing delete mode: %+v", missingMode)
	}
	bothModes := runCLI(t, "trash", "delete", localTrashID, "--dry", "--yes", "--output", "json")
	if bothModes.code != 2 {
		t.Fatalf("conflicting delete modes: %+v", bothModes)
	}
	conflict := runCLI(t, "trash", "delete", localTrashID, "--scope", "local", "--dry", "--output", "json")
	if conflict.code != 2 {
		t.Fatalf("single/filter conflict: %+v", conflict)
	}

	singleDry := runCLI(t, "trash", "delete", localTrashID, "--dry", "--output", "json")
	if singleDry.code != 0 {
		t.Fatalf("single dry delete: %+v", singleDry)
	}
	singlePayload := decodeJSONMap(t, []byte(singleDry.stdout))
	if singlePayload["matched_count"].(float64) != 1 || singlePayload["deleted_count"].(float64) != 0 || singlePayload["items"].([]any)[0].(map[string]any)["id"] != localTrashID {
		t.Fatalf("unexpected single preview: %s", singleDry.stdout)
	}
	table := runCLI(t, "trash", "delete", localTrashID, "--dry")
	if table.code != 0 || !strings.Contains(table.stdout, "TRASHED") || !strings.Contains(table.stdout, localTrashID) || !strings.Contains(table.stdout, "Matched: 1 trash records") {
		t.Fatalf("unexpected single table preview: %+v", table)
	}
	singleExec := runCLI(t, "trash", "delete", localTrashID, "--yes", "--output", "json")
	if singleExec.code != 0 || decodeJSONMap(t, []byte(singleExec.stdout))["deleted_count"].(float64) != 1 {
		t.Fatalf("single permanent delete: %+v", singleExec)
	}
	notFound := runCLI(t, "trash", "delete", localTrashID, "--yes", "--output", "json")
	if notFound.code != 3 {
		t.Fatalf("second permanent delete: %+v", notFound)
	}

	filtered := runCLI(t, "trash", "delete", "--scope", "remote", "--trashed-within", "15m", "--dry", "--output", "json")
	if filtered.code != 0 {
		t.Fatalf("filtered preview: %+v", filtered)
	}
	filteredPayload := decodeJSONMap(t, []byte(filtered.stdout))
	filters := filteredPayload["filters"].(map[string]any)
	if filteredPayload["matched_count"].(float64) != 1 || filters["raw"].(map[string]any)["trashed_within"] != "15m" || filters["effective"].(map[string]any)["trashed_from"] == nil || filters["effective"].(map[string]any)["trashed_to"] == nil {
		t.Fatalf("unexpected filtered preview: %s", filtered.stdout)
	}
	for _, value := range []string{"invalid", "0s", "-1s", "1500ms"} {
		invalid := runCLI(t, "trash", "delete", "--trashed-within="+value, "--dry", "--output", "json")
		if invalid.code != 2 {
			t.Fatalf("trashed-within %q: %+v", value, invalid)
		}
	}

	clearMissingMode := runCLI(t, "trash", "clear", "--output", "json")
	if clearMissingMode.code != 2 {
		t.Fatalf("clear missing mode: %+v", clearMissingMode)
	}
	clearBothModes := runCLI(t, "trash", "clear", "--dry", "--yes", "--output", "json")
	if clearBothModes.code != 2 {
		t.Fatalf("clear conflicting modes: %+v", clearBothModes)
	}
	clearDry := runCLI(t, "trash", "clear", "--dry", "--output", "json")
	if clearDry.code != 0 {
		t.Fatalf("clear preview: %+v", clearDry)
	}
	clearDryPayload := decodeJSONMap(t, []byte(clearDry.stdout))
	if clearDryPayload["matched_count"].(float64) != 1 || clearDryPayload["scope_counts"].(map[string]any)["remote"].(float64) != 1 {
		t.Fatalf("unexpected clear preview: %s", clearDry.stdout)
	}
	clearExec := runCLI(t, "trash", "clear", "--yes", "--output", "json")
	if clearExec.code != 0 || decodeJSONMap(t, []byte(clearExec.stdout))["deleted_count"].(float64) != 1 {
		t.Fatalf("clear execute: %+v", clearExec)
	}
	clearZero := runCLI(t, "trash", "clear", "--yes", "--output", "json")
	if clearZero.code != 0 || decodeJSONMap(t, []byte(clearZero.stdout))["deleted_count"].(float64) != 0 {
		t.Fatalf("zero clear: %+v", clearZero)
	}
	active := runCLI(t, "worklogs", "show", decodeJSONMap(t, []byte(keeper.stdout))["id"].(string), "--output", "json")
	if active.code != 0 {
		t.Fatalf("clear changed active worklog: %+v", active)
	}
}

func TestPlanApplyJSONIncludesTrashSummary(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTCAndClockify(t)

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	first := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started-utc", "2026-05-01T08:00:00Z", "--duration", "1h", "--description", "Keep me", "--output", "json")
	if first.code != 0 {
		t.Fatalf("seed first worklog failed: %s", first.stdout)
	}
	second := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started-utc", "2026-05-01T10:00:00Z", "--duration", "30m", "--description", "Remove me", "--output", "json")
	if second.code != 0 {
		t.Fatalf("seed second worklog failed: %s", second.stdout)
	}

	effective, err := config.LoadEffective()
	if err != nil {
		t.Fatalf("load effective config: %v", err)
	}
	fingerprint, err := config.FingerprintEffective(effective)
	if err != nil {
		t.Fatalf("fingerprint config: %v", err)
	}

	seedSavedPlan(t, savedPlanSeed{
		planID:      "plan-trash-summary",
		fingerprint: fingerprint,
		itemID:      "item-trash-summary",
		direction:   "pull",
		adapter:     "clockify",
		target:      "ABC-123",
		action:      "merge",
		payloadJSON: `[{"issue_key":"ABC-123","started_at_utc":"2026-05-01T08:00:00Z","duration_seconds":3600,"description":"Keep me"},{"issue_key":"ABC-123","started_at_utc":"2026-05-01T09:00:00Z","duration_seconds":900,"description":"Add me"}]`,
	})

	result := runCLI(t, "plan", "apply", "plan-trash-summary", "--output", "json")
	if result.code != 0 {
		t.Fatalf("plan apply failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	payload := decodeJSONMap(t, []byte(result.stdout))
	if payload["trash_archived_count"].(float64) != 1 {
		t.Fatalf("expected one archived trash row in payload, got %#v", payload)
	}
	scopeResults := payload["scope_results"].([]any)
	if len(scopeResults) != 1 {
		t.Fatalf("expected one scope result, got %#v", payload)
	}
	scope := scopeResults[0].(map[string]any)
	if scope["trash_archived_count"].(float64) != 1 || scope["plan_direction"] != "pull" {
		t.Fatalf("unexpected scope result %#v", scope)
	}
}

func TestPlanApplyPlainOutputOmitsPerScopeTrashLines(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTCAndClockify(t)

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	first := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started-utc", "2026-05-01T08:00:00Z", "--duration", "1h", "--description", "Keep me", "--output", "json")
	if first.code != 0 {
		t.Fatalf("seed first worklog failed: %s", first.stdout)
	}
	second := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started-utc", "2026-05-01T10:00:00Z", "--duration", "30m", "--description", "Remove me", "--output", "json")
	if second.code != 0 {
		t.Fatalf("seed second worklog failed: %s", second.stdout)
	}

	effective, err := config.LoadEffective()
	if err != nil {
		t.Fatalf("load effective config: %v", err)
	}
	fingerprint, err := config.FingerprintEffective(effective)
	if err != nil {
		t.Fatalf("fingerprint config: %v", err)
	}

	seedSavedPlan(t, savedPlanSeed{
		planID:      "plan-trash-summary-plain",
		fingerprint: fingerprint,
		itemID:      "item-trash-summary-plain",
		direction:   "pull",
		adapter:     "clockify",
		target:      "ABC-123",
		action:      "merge",
		payloadJSON: `[{"issue_key":"ABC-123","started_at_utc":"2026-05-01T08:00:00Z","duration_seconds":3600,"description":"Keep me"},{"issue_key":"ABC-123","started_at_utc":"2026-05-01T09:00:00Z","duration_seconds":900,"description":"Add me"}]`,
	})

	result := runCLI(t, "plan", "apply", "plan-trash-summary-plain")
	if result.code != 0 {
		t.Fatalf("plan apply failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if !strings.Contains(result.stdout, "plan_id=plan-trash-summary-plain applied=1 failed=0 skipped=0 mixed_result=false noop=false trashed=1\n") {
		t.Fatalf("expected summary trash count in plain output, got %q", result.stdout)
	}
	if strings.Contains(result.stdout, "scope=ABC-123") || strings.Contains(result.stdout, "plan_item_id=item-trash-summary-plain trashed=1") {
		t.Fatalf("expected no per-scope trash lines in plain output, got %q", result.stdout)
	}
}

func TestPlanReconcilePlainProgressWritesStderrOnly(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTCAndClockify(t)

	server := newClockifyTestServer(t)
	defer server.Close()
	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	result := runCLI(t, "plan", "reconcile", "--pull", "--adapter", "clockify", "--from", "2026-04-01", "--to", "2026-04-30", "--progress", "plain", "--output", "json")
	if result.code != 0 {
		t.Fatalf("reconcile failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	decodeJSONMap(t, []byte(result.stdout))
	if !strings.Contains(result.stderr, "[progress]") {
		t.Fatalf("expected progress on stderr, got %q", result.stderr)
	}
	if strings.Contains(result.stdout, "[progress]") {
		t.Fatalf("expected stdout to remain pure json, got %q", result.stdout)
	}
}

func TestTotalsProgressWritesStderrOnlyAndRespectsModes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTCAndClockify(t)

	server := newClockifyTestServer(t)
	defer server.Close()
	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	plain := runCLI(t, "totals", "--adapter", "clockify", "--from", "2026-04-02", "--to", "2026-04-02", "--progress", "plain", "--output", "json")
	if plain.code != 0 {
		t.Fatalf("plain totals failed: code=%d stdout=%s stderr=%s", plain.code, plain.stdout, plain.stderr)
	}
	decodeJSONMap(t, []byte(plain.stdout))
	if !strings.Contains(plain.stderr, "[progress]") {
		t.Fatalf("expected plain progress on stderr, got %q", plain.stderr)
	}
	if strings.Contains(plain.stdout, "[progress]") {
		t.Fatalf("expected stdout to remain pure json, got %q", plain.stdout)
	}

	bar := runCLI(t, "totals", "--adapter", "clockify", "--from", "2026-04-02", "--to", "2026-04-02", "--progress", "bar", "--output", "json")
	if bar.code != 0 {
		t.Fatalf("bar totals failed: code=%d stdout=%s stderr=%s", bar.code, bar.stdout, bar.stderr)
	}
	decodeJSONMap(t, []byte(bar.stdout))
	if !strings.Contains(bar.stderr, "[progress]") {
		t.Fatalf("expected bar to fall back to plain progress on non-tty stderr, got %q", bar.stderr)
	}
	if strings.Contains(bar.stdout, "[progress]") {
		t.Fatalf("expected stdout to remain pure json, got %q", bar.stdout)
	}

	off := runCLI(t, "totals", "--adapter", "clockify", "--from", "2026-04-02", "--to", "2026-04-02", "--progress", "off", "--output", "json")
	if off.code != 0 {
		t.Fatalf("off totals failed: code=%d stdout=%s stderr=%s", off.code, off.stdout, off.stderr)
	}
	decodeJSONMap(t, []byte(off.stdout))
	if off.stderr != "" {
		t.Fatalf("expected off progress to stay silent, got %q", off.stderr)
	}

	auto := runCLI(t, "totals", "--adapter", "clockify", "--from", "2026-04-02", "--to", "2026-04-02", "--progress", "auto", "--output", "json")
	if auto.code != 0 {
		t.Fatalf("auto totals failed: code=%d stdout=%s stderr=%s", auto.code, auto.stdout, auto.stderr)
	}
	decodeJSONMap(t, []byte(auto.stdout))
	if auto.stderr != "" {
		t.Fatalf("expected auto progress to stay silent on non-tty stderr, got %q", auto.stderr)
	}
}

func TestProgressReporterForMode(t *testing.T) {
	t.Run("bar on tty uses tty reporter", func(t *testing.T) {
		reporter, err := progressReporterForMode(progress.ModeBar, true, &bytes.Buffer{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := fmt.Sprintf("%T", reporter); got != "*progress.ttyReporter" {
			t.Fatalf("expected tty reporter, got %s", got)
		}
	})

	t.Run("bar on non tty falls back to plain reporter", func(t *testing.T) {
		reporter, err := progressReporterForMode(progress.ModeBar, false, &bytes.Buffer{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := fmt.Sprintf("%T", reporter); got != "*progress.plainReporter" {
			t.Fatalf("expected plain reporter, got %s", got)
		}
	})

	t.Run("auto on non tty stays noop", func(t *testing.T) {
		reporter, err := progressReporterForMode(progress.ModeAuto, false, &bytes.Buffer{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := fmt.Sprintf("%T", reporter); got != "progress.noopReporter" {
			t.Fatalf("expected noop reporter, got %s", got)
		}
	})
}

func TestParsePlanWindowAtWeekShortcutsAndRelativeDates(t *testing.T) {
	cfg := config.EffectiveConfig{Location: time.UTC}
	fixedNow := func() time.Time {
		return time.Date(2026, 5, 6, 12, 0, 0, 0, time.UTC)
	}

	todayFrom, todayTo, err := parsePlanWindowAt(cfg, true, false, false, false, false, false, false, false, false, false, false, false, false, false, "", "", 0, false, fixedNow)
	if err != nil {
		t.Fatalf("today parse failed: %v", err)
	}
	if got := todayFrom.Format(time.RFC3339); got != "2026-05-06T00:00:00Z" {
		t.Fatalf("unexpected today from %s", got)
	}
	if got := todayTo.Format(time.RFC3339); got != "2026-05-06T23:59:59Z" {
		t.Fatalf("unexpected today to %s", got)
	}

	yesterdayFrom, yesterdayTo, err := parsePlanWindowAt(cfg, false, true, false, false, false, false, false, false, false, false, false, false, false, false, "", "", 0, false, fixedNow)
	if err != nil {
		t.Fatalf("yesterday parse failed: %v", err)
	}
	if got := yesterdayFrom.Format(time.RFC3339); got != "2026-05-05T00:00:00Z" {
		t.Fatalf("unexpected yesterday from %s", got)
	}
	if got := yesterdayTo.Format(time.RFC3339); got != "2026-05-05T23:59:59Z" {
		t.Fatalf("unexpected yesterday to %s", got)
	}

	tomorrowFrom, tomorrowTo, err := parsePlanWindowAt(cfg, false, false, true, false, false, false, false, false, false, false, false, false, false, false, "", "", 0, false, fixedNow)
	if err != nil {
		t.Fatalf("tomorrow parse failed: %v", err)
	}
	if got := tomorrowFrom.Format(time.RFC3339); got != "2026-05-07T00:00:00Z" {
		t.Fatalf("unexpected tomorrow from %s", got)
	}
	if got := tomorrowTo.Format(time.RFC3339); got != "2026-05-07T23:59:59Z" {
		t.Fatalf("unexpected tomorrow to %s", got)
	}

	currentFrom, currentTo, err := parsePlanWindowAt(cfg, false, false, false, false, false, false, false, false, false, false, true, false, false, false, "", "", 0, false, fixedNow)
	if err != nil {
		t.Fatalf("current week parse failed: %v", err)
	}
	if got := currentFrom.Format(time.RFC3339); got != "2026-05-04T00:00:00Z" {
		t.Fatalf("unexpected current week from %s", got)
	}
	if got := currentTo.Format(time.RFC3339); got != "2026-05-10T23:59:59Z" {
		t.Fatalf("unexpected current week to %s", got)
	}

	lastFrom, lastTo, err := parsePlanWindowAt(cfg, false, false, false, false, false, false, false, false, false, false, false, true, false, false, "", "", 0, false, fixedNow)
	if err != nil {
		t.Fatalf("last week parse failed: %v", err)
	}
	if got := lastFrom.Format(time.RFC3339); got != "2026-04-27T00:00:00Z" {
		t.Fatalf("unexpected last week from %s", got)
	}
	if got := lastTo.Format(time.RFC3339); got != "2026-05-03T23:59:59Z" {
		t.Fatalf("unexpected last week to %s", got)
	}

	currentMonthFrom, currentMonthTo, err := parsePlanWindowAt(cfg, false, false, false, false, false, false, false, false, false, false, false, false, true, false, "", "", 0, false, fixedNow)
	if err != nil {
		t.Fatalf("current month parse failed: %v", err)
	}
	if got := currentMonthFrom.Format(time.RFC3339); got != "2026-05-01T00:00:00Z" {
		t.Fatalf("unexpected current month from %s", got)
	}
	if got := currentMonthTo.Format(time.RFC3339); got != "2026-05-31T23:59:59Z" {
		t.Fatalf("unexpected current month to %s", got)
	}

	lastMonthFrom, lastMonthTo, err := parsePlanWindowAt(cfg, false, false, false, false, false, false, false, false, false, false, false, false, false, true, "", "", 0, false, fixedNow)
	if err != nil {
		t.Fatalf("last month parse failed: %v", err)
	}
	if got := lastMonthFrom.Format(time.RFC3339); got != "2026-04-01T00:00:00Z" {
		t.Fatalf("unexpected last month from %s", got)
	}
	if got := lastMonthTo.Format(time.RFC3339); got != "2026-04-30T23:59:59Z" {
		t.Fatalf("unexpected last month to %s", got)
	}

	januaryNow := func() time.Time {
		return time.Date(2026, 1, 6, 12, 0, 0, 0, time.UTC)
	}
	lastMonthFrom, lastMonthTo, err = parsePlanWindowAt(cfg, false, false, false, false, false, false, false, false, false, false, false, false, false, true, "", "", 0, false, januaryNow)
	if err != nil {
		t.Fatalf("year-boundary last month parse failed: %v", err)
	}
	if got := lastMonthFrom.Format(time.RFC3339); got != "2025-12-01T00:00:00Z" {
		t.Fatalf("unexpected year-boundary last month from %s", got)
	}
	if got := lastMonthTo.Format(time.RFC3339); got != "2025-12-31T23:59:59Z" {
		t.Fatalf("unexpected year-boundary last month to %s", got)
	}

	relativeFrom, relativeTo, err := parsePlanWindowAt(cfg, false, false, false, false, false, false, false, false, false, false, false, false, false, false, "-2d", "today", 0, false, fixedNow)
	if err != nil {
		t.Fatalf("relative parse failed: %v", err)
	}
	if got := relativeFrom.Format(time.RFC3339); got != "2026-05-04T00:00:00Z" {
		t.Fatalf("unexpected relative from %s", got)
	}
	if got := relativeTo.Format(time.RFC3339); got != "2026-05-06T23:59:59Z" {
		t.Fatalf("unexpected relative to %s", got)
	}

	if _, _, err := parsePlanWindowAt(cfg, true, false, false, false, false, false, false, false, false, false, true, false, false, false, "", "", 0, false, fixedNow); err == nil {
		t.Fatal("expected mutually exclusive shortcut validation error")
	}
}

func TestParsePlanWindowAtWeekdayShortcuts(t *testing.T) {
	cfg := config.EffectiveConfig{Location: time.UTC}
	fixedNow := func() time.Time {
		return time.Date(2026, 5, 6, 12, 0, 0, 0, time.UTC)
	}

	mondayFrom, mondayTo, err := parsePlanWindowAt(cfg, false, false, false, true, false, false, false, false, false, false, false, false, false, false, "", "", 0, false, fixedNow)
	if err != nil {
		t.Fatalf("monday parse failed: %v", err)
	}
	if got := mondayFrom.Format(time.RFC3339); got != "2026-05-04T00:00:00Z" {
		t.Fatalf("unexpected monday from %s", got)
	}
	if got := mondayTo.Format(time.RFC3339); got != "2026-05-04T23:59:59Z" {
		t.Fatalf("unexpected monday to %s", got)
	}

	sundayFrom, sundayTo, err := parsePlanWindowAt(cfg, false, false, false, false, false, false, false, false, false, true, false, false, false, false, "", "", 0, false, fixedNow)
	if err != nil {
		t.Fatalf("sunday parse failed: %v", err)
	}
	if got := sundayFrom.Format(time.RFC3339); got != "2026-05-10T00:00:00Z" {
		t.Fatalf("unexpected sunday from %s", got)
	}
	if got := sundayTo.Format(time.RFC3339); got != "2026-05-10T23:59:59Z" {
		t.Fatalf("unexpected sunday to %s", got)
	}
}

func TestParsePlanWindowAtWeekdayShortcutsWithWeekOffset(t *testing.T) {
	cfg := config.EffectiveConfig{Location: time.UTC}
	fixedNow := func() time.Time {
		return time.Date(2026, 5, 6, 12, 0, 0, 0, time.UTC)
	}

	previousMondayFrom, previousMondayTo, err := parsePlanWindowAt(cfg, false, false, false, true, false, false, false, false, false, false, false, false, false, false, "", "", -1, true, fixedNow)
	if err != nil {
		t.Fatalf("previous monday parse failed: %v", err)
	}
	if got := previousMondayFrom.Format(time.RFC3339); got != "2026-04-27T00:00:00Z" {
		t.Fatalf("unexpected previous monday from %s", got)
	}
	if got := previousMondayTo.Format(time.RFC3339); got != "2026-04-27T23:59:59Z" {
		t.Fatalf("unexpected previous monday to %s", got)
	}

	nextFridayFrom, nextFridayTo, err := parsePlanWindowAt(cfg, false, false, false, false, false, false, false, true, false, false, false, false, false, false, "", "", 1, true, fixedNow)
	if err != nil {
		t.Fatalf("next friday parse failed: %v", err)
	}
	if got := nextFridayFrom.Format(time.RFC3339); got != "2026-05-15T00:00:00Z" {
		t.Fatalf("unexpected next friday from %s", got)
	}
	if got := nextFridayTo.Format(time.RFC3339); got != "2026-05-15T23:59:59Z" {
		t.Fatalf("unexpected next friday to %s", got)
	}
}

func TestParsePlanWindowAtRejectsInvalidWeekOffsetUsage(t *testing.T) {
	cfg := config.EffectiveConfig{Location: time.UTC}
	fixedNow := func() time.Time {
		return time.Date(2026, 5, 6, 12, 0, 0, 0, time.UTC)
	}

	if _, _, err := parsePlanWindowAt(cfg, false, false, false, false, false, false, false, false, false, false, false, false, false, false, "", "", -1, true, fixedNow); err == nil || err.Error() != worklogs.WeekOffsetRequiresWeekdayMessage() {
		t.Fatalf("expected exact week-offset weekday error, got %v", err)
	}
	if _, _, err := parsePlanWindowAt(cfg, true, false, false, false, false, false, false, false, false, false, false, false, false, false, "", "", -1, true, fixedNow); err == nil || !strings.Contains(err.Error(), "only modifies weekday filters") {
		t.Fatalf("expected standalone-selector conflict, got %v", err)
	}
	if _, _, err := parsePlanWindowAt(cfg, false, false, true, false, false, false, false, false, false, false, false, false, false, false, "", "", -1, true, fixedNow); err == nil || !strings.Contains(err.Error(), "only modifies weekday filters") {
		t.Fatalf("expected tomorrow-selector conflict, got %v", err)
	}
}

func TestPlanReconcileAcceptsShortcutFlags(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	today := runCLI(t, "plan", "reconcile", "--pull", "--adapter", "clockify", "--today", "--output", "json")
	if today.code != 2 {
		t.Fatalf("expected validation error for missing clockify config, got code=%d stdout=%s stderr=%s", today.code, today.stdout, today.stderr)
	}
	if strings.Contains(today.stderr, "unknown flag: --today") || strings.Contains(today.stdout, "unknown flag: --today") {
		t.Fatalf("expected --today to be recognized, got stdout=%s stderr=%s", today.stdout, today.stderr)
	}

	yesterday := runCLI(t, "plan", "reconcile", "--pull", "--adapter", "clockify", "--yesterday", "--output", "json")
	if yesterday.code != 2 {
		t.Fatalf("expected validation error for missing clockify config, got code=%d stdout=%s stderr=%s", yesterday.code, yesterday.stdout, yesterday.stderr)
	}
	if strings.Contains(yesterday.stderr, "unknown flag: --yesterday") || strings.Contains(yesterday.stdout, "unknown flag: --yesterday") {
		t.Fatalf("expected --yesterday to be recognized, got stdout=%s stderr=%s", yesterday.stdout, yesterday.stderr)
	}

	monday := runCLI(t, "plan", "reconcile", "--pull", "--adapter", "clockify", "--mon", "--output", "json")
	if monday.code != 2 {
		t.Fatalf("expected validation error for missing clockify config, got code=%d stdout=%s stderr=%s", monday.code, monday.stdout, monday.stderr)
	}
	if strings.Contains(monday.stderr, "unknown flag: --mon") || strings.Contains(monday.stdout, "unknown flag: --mon") {
		t.Fatalf("expected --mon to be recognized, got stdout=%s stderr=%s", monday.stdout, monday.stderr)
	}

	currentMonth := runCLI(t, "plan", "reconcile", "--pull", "--adapter", "clockify", "--current-month", "--output", "json")
	if currentMonth.code != 2 {
		t.Fatalf("expected validation error for missing clockify config, got code=%d stdout=%s stderr=%s", currentMonth.code, currentMonth.stdout, currentMonth.stderr)
	}
	if strings.Contains(currentMonth.stderr, "unknown flag: --current-month") || strings.Contains(currentMonth.stdout, "unknown flag: --current-month") {
		t.Fatalf("expected --current-month to be recognized, got stdout=%s stderr=%s", currentMonth.stdout, currentMonth.stderr)
	}

	lastMonth := runCLI(t, "plan", "reconcile", "--pull", "--adapter", "clockify", "--last-month", "--output", "json")
	if lastMonth.code != 2 {
		t.Fatalf("expected validation error for missing clockify config, got code=%d stdout=%s stderr=%s", lastMonth.code, lastMonth.stdout, lastMonth.stderr)
	}
	if strings.Contains(lastMonth.stderr, "unknown flag: --last-month") || strings.Contains(lastMonth.stdout, "unknown flag: --last-month") {
		t.Fatalf("expected --last-month to be recognized, got stdout=%s stderr=%s", lastMonth.stdout, lastMonth.stderr)
	}

	previousMonday := runCLI(t, "plan", "reconcile", "--pull", "--adapter", "clockify", "--mon", "--week-offset", "-1", "--output", "json")
	if previousMonday.code != 2 {
		t.Fatalf("expected validation error for missing clockify config, got code=%d stdout=%s stderr=%s", previousMonday.code, previousMonday.stdout, previousMonday.stderr)
	}
	if strings.Contains(previousMonday.stderr, "unknown flag: --week-offset") || strings.Contains(previousMonday.stdout, "unknown flag: --week-offset") {
		t.Fatalf("expected --week-offset to be recognized, got stdout=%s stderr=%s", previousMonday.stdout, previousMonday.stderr)
	}
}

func TestPlanListSupportsDateWindowSelectors(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	if init := runCLI(t, "init", "--output", "json"); init.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", init.code, init.stdout, init.stderr)
	}

	seedSavedPlan(t, savedPlanSeed{
		planID:      "plan-old",
		fingerprint: "fp",
		itemID:      "item-old",
		direction:   "pull",
		adapter:     "clockify",
		target:      "AAPP-1",
		action:      "merge",
		payloadJSON: "[]",
		createdAt:   time.Now().UTC().AddDate(0, 0, -2).Format(time.RFC3339),
	})
	seedSavedPlan(t, savedPlanSeed{
		planID:      "plan-today",
		fingerprint: "fp",
		itemID:      "item-today",
		direction:   "pull",
		adapter:     "clockify",
		target:      "AAPP-2",
		action:      "merge",
		payloadJSON: "[]",
		createdAt:   time.Now().UTC().Format(time.RFC3339),
	})

	result := runCLI(t, "plan", "list", "--today", "--output", "json")
	if result.code != 0 {
		t.Fatalf("plan list failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	payload := decodeJSONMap(t, []byte(result.stdout))
	items, ok := payload["plans"].([]any)
	if !ok {
		t.Fatalf("expected plans array, got %s", result.stdout)
	}
	if len(items) != 1 {
		t.Fatalf("expected one plan for today, got %s", result.stdout)
	}
	item, ok := items[0].(map[string]any)
	if !ok {
		t.Fatalf("expected plan object, got %T", items[0])
	}
	if item["plan_id"] != "plan-today" {
		t.Fatalf("expected only today's plan, got %s", result.stdout)
	}
}

func TestTotalsAcceptsMonthShortcutFlags(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	currentMonth := runCLI(t, "totals", "--adapter", "clockify", "--current-month", "--output", "json")
	if currentMonth.code != 2 {
		t.Fatalf("expected validation error for missing clockify config, got code=%d stdout=%s stderr=%s", currentMonth.code, currentMonth.stdout, currentMonth.stderr)
	}
	if strings.Contains(currentMonth.stderr, "unknown flag: --current-month") || strings.Contains(currentMonth.stdout, "unknown flag: --current-month") {
		t.Fatalf("expected --current-month to be recognized, got stdout=%s stderr=%s", currentMonth.stdout, currentMonth.stderr)
	}

	friday := runCLI(t, "totals", "--adapter", "clockify", "--fri", "--output", "json")
	if friday.code != 2 {
		t.Fatalf("expected validation error for missing clockify config, got code=%d stdout=%s stderr=%s", friday.code, friday.stdout, friday.stderr)
	}
	if strings.Contains(friday.stderr, "unknown flag: --fri") || strings.Contains(friday.stdout, "unknown flag: --fri") {
		t.Fatalf("expected --fri to be recognized, got stdout=%s stderr=%s", friday.stdout, friday.stderr)
	}

	lastMonth := runCLI(t, "totals", "--adapter", "clockify", "--last-month", "--output", "json")
	if lastMonth.code != 2 {
		t.Fatalf("expected validation error for missing clockify config, got code=%d stdout=%s stderr=%s", lastMonth.code, lastMonth.stdout, lastMonth.stderr)
	}
	if strings.Contains(lastMonth.stderr, "unknown flag: --last-month") || strings.Contains(lastMonth.stdout, "unknown flag: --last-month") {
		t.Fatalf("expected --last-month to be recognized, got stdout=%s stderr=%s", lastMonth.stdout, lastMonth.stderr)
	}

	nextFriday := runCLI(t, "totals", "--adapter", "clockify", "--fri", "--week-offset", "1", "--output", "json")
	if nextFriday.code != 2 {
		t.Fatalf("expected validation error for missing clockify config, got code=%d stdout=%s stderr=%s", nextFriday.code, nextFriday.stdout, nextFriday.stderr)
	}
	if strings.Contains(nextFriday.stderr, "unknown flag: --week-offset") || strings.Contains(nextFriday.stdout, "unknown flag: --week-offset") {
		t.Fatalf("expected --week-offset to be recognized, got stdout=%s stderr=%s", nextFriday.stdout, nextFriday.stderr)
	}
}

func TestPlanReconcileTodayDefaultsToPush(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTCAndClockifyPush(t)

	server := newClockifyTestServer(t)
	defer server.Close()
	originalBaseURL := clockifyadapter.BaseURL
	clockifyadapter.BaseURL = server.URL
	defer func() { clockifyadapter.BaseURL = originalBaseURL }()

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	reconcileResult := runCLI(t, "plan", "reconcile", "--today", "--output", "json")
	if reconcileResult.code != 0 {
		t.Fatalf("push reconcile failed: code=%d stdout=%s stderr=%s", reconcileResult.code, reconcileResult.stdout, reconcileResult.stderr)
	}
	payload := decodeJSONMap(t, []byte(reconcileResult.stdout))
	if payload["plan_direction"].(string) != "push" {
		t.Fatalf("expected push plan, got %s", reconcileResult.stdout)
	}
	summary := payload["summary"].(map[string]any)
	if summary["total_items"].(float64) != 0 {
		t.Fatalf("expected empty push plan, got %s", reconcileResult.stdout)
	}
}

func TestPlanReconcileRejectsOnlyDeletedWithPull(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTCAndClockifyPush(t)

	result := runCLI(t, "plan", "reconcile", "--pull", "--adapter", "clockify", "--today", "--only-deleted", "--output", "json")
	if result.code != 1 {
		t.Fatalf("expected unknown-flag failure, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if !strings.Contains(result.stderr, "unknown flag: --only-deleted") {
		t.Fatalf("expected unknown flag error, got stdout=%s stderr=%s", result.stdout, result.stderr)
	}
}

func TestAddUpdateDeleteAndRestoreFlow(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started", "2026-05-03T09:00", "--duration", "1h", "--description", "  Investigated   bug  ", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}
	added := decodeJSONMap(t, []byte(add.stdout))
	id := added["id"].(string)

	list := runCLI(t, "worklogs", "list", "--from", "2026-05-03", "--to", "2026-05-03", "--fields", "id", "--output", "json")
	if list.code != 0 {
		t.Fatalf("list failed: code=%d stdout=%s stderr=%s", list.code, list.stdout, list.stderr)
	}
	listPayload := decodeJSONMap(t, []byte(list.stdout))
	items := listPayload["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("expected one active worklog, got %#v", listPayload["items"])
	}
	listItem := items[0].(map[string]any)
	if listItem["id"].(string) != id {
		t.Fatalf("expected listed worklog id %s, got %s", id, listItem["id"].(string))
	}

	update := runCLI(t, "worklogs", "update", id, "--duration", "2h", "--output", "json")
	if update.code != 0 {
		t.Fatalf("update failed: code=%d stdout=%s stderr=%s", update.code, update.stdout, update.stderr)
	}

	del := runCLI(t, "worklogs", "delete", id, "--output", "json")
	if del.code != 0 {
		t.Fatalf("delete failed: code=%d stdout=%s stderr=%s", del.code, del.stdout, del.stderr)
	}
	deleted := decodeJSONMap(t, []byte(del.stdout))
	trashID, ok := deleted["trash_id"].(string)
	if !ok || trashID == "" {
		t.Fatalf("delete did not expose trash_id: %s", del.stdout)
	}

	afterDelete := runCLI(t, "worklogs", "list", "--from", "2026-05-03", "--to", "2026-05-03", "--fields", "id", "--output", "json")
	if afterDelete.code != 0 {
		t.Fatalf("list after delete failed: code=%d stdout=%s stderr=%s", afterDelete.code, afterDelete.stdout, afterDelete.stderr)
	}
	afterDeletePayload := decodeJSONMap(t, []byte(afterDelete.stdout))
	afterDeleteItems := afterDeletePayload["items"].([]any)
	if len(afterDeleteItems) != 0 {
		t.Fatalf("expected no active worklogs after delete, got %#v", afterDeletePayload["items"])
	}
	restore := runCLI(t, "trash", "restore", trashID, "--output", "json")
	if restore.code != 0 {
		t.Fatalf("restore failed: code=%d stdout=%s stderr=%s", restore.code, restore.stdout, restore.stderr)
	}
	restored := decodeJSONMap(t, []byte(restore.stdout))
	if restored["trash_id"] != trashID || restored["record"].(map[string]any)["id"] != id {
		t.Fatalf("unexpected restore output: %s", restore.stdout)
	}
	second := runCLI(t, "trash", "restore", trashID, "--output", "json")
	if second.code != 3 {
		t.Fatalf("second restore code=%d stdout=%s stderr=%s", second.code, second.stdout, second.stderr)
	}
}

func TestWorklogsDeleteRejectsHardFlag(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started", "2026-05-03T09:00", "--duration", "1h", "--description", "Investigated bug", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}
	id := decodeJSONMap(t, []byte(add.stdout))["id"].(string)

	del := runCLI(t, "worklogs", "delete", id, "--hard", "--output", "json")
	if del.code != 1 {
		t.Fatalf("expected unknown-flag failure, got code=%d stdout=%s stderr=%s", del.code, del.stdout, del.stderr)
	}
	if !strings.Contains(del.stderr, "unknown flag: --hard") {
		t.Fatalf("expected unknown flag error, got stdout=%s stderr=%s", del.stdout, del.stderr)
	}
}

func TestWorklogsDeleteCreatedWithinPreviewExecuteAndValidation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)
	if result := runCLI(t, "init", "--output", "json"); result.code != 0 {
		t.Fatalf("init failed: %+v", result)
	}
	add := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started-utc", "2026-05-03T06:00:00Z", "--duration", "15m", "--description", "Recent local row", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: %+v", add)
	}
	id := decodeJSONMap(t, []byte(add.stdout))["id"].(string)

	dry := runCLI(t, "worklogs", "delete", "--created-within", "15m", "--dry", "--output", "json")
	if dry.code != 0 {
		t.Fatalf("dry delete failed: %+v", dry)
	}
	payload := decodeJSONMap(t, []byte(dry.stdout))
	if payload["matched"].(float64) != 1 {
		t.Fatalf("unexpected match count: %s", dry.stdout)
	}
	filters := payload["filters"].(map[string]any)
	if filters["raw"].(map[string]any)["created_within"] != "15m" {
		t.Fatalf("missing raw creation filter: %s", dry.stdout)
	}
	effective := filters["effective"].(map[string]any)
	if effective["created_from"] == nil || effective["created_to"] == nil {
		t.Fatalf("missing effective creation bounds: %s", dry.stdout)
	}
	item := payload["items"].([]any)[0].(map[string]any)
	if item["id"] != id || item["created_at"] == nil {
		t.Fatalf("preview is not creation-auditable: %s", dry.stdout)
	}

	table := runCLI(t, "worklogs", "delete", "--created-within", "15m", "--dry")
	if table.code != 0 || !strings.Contains(table.stdout, "CREATED") || !strings.Contains(table.stdout, id) {
		t.Fatalf("unexpected table preview: %+v", table)
	}

	combined := runCLI(t, "worklogs", "delete", id, "--created-within", "15m", "--output", "json")
	if combined.code != 2 || !strings.Contains(combined.stdout, "single delete cannot be combined") {
		t.Fatalf("expected single/batch mode conflict: %+v", combined)
	}
	for _, value := range []string{"invalid", "0s", "-1s", "1500ms"} {
		invalid := runCLI(t, "worklogs", "delete", "--created-within="+value, "--dry", "--output", "json")
		if invalid.code != 2 {
			t.Fatalf("created-within %q code=%d stdout=%s stderr=%s", value, invalid.code, invalid.stdout, invalid.stderr)
		}
	}

	exec := runCLI(t, "worklogs", "delete", "--created-within", "15m", "--yes", "--output", "json")
	if exec.code != 0 {
		t.Fatalf("execute delete failed: %+v", exec)
	}
	executed := decodeJSONMap(t, []byte(exec.stdout))
	if executed["deleted_count"].(float64) != 1 || executed["items"].([]any)[0].(map[string]any)["trash_id"] == "" {
		t.Fatalf("unexpected execution output: %s", exec.stdout)
	}
	zero := runCLI(t, "worklogs", "delete", "--created-within", "15m", "--yes", "--output", "json")
	if zero.code != 0 || decodeJSONMap(t, []byte(zero.stdout))["deleted_count"].(float64) != 0 {
		t.Fatalf("zero-match execution failed: %+v", zero)
	}
}

func TestOverlapConflictAndBatchDelete(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	first := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started-utc", "2026-05-03T06:00:00Z", "--duration", "1h", "--description", "Investigated bug", "--output", "json")
	if first.code != 0 {
		t.Fatalf("first add failed: code=%d stdout=%s stderr=%s", first.code, first.stdout, first.stderr)
	}

	conflict := runCLI(t, "worklogs", "add", "--issue", "ABC-124", "--started-utc", "2026-05-03T06:30:00Z", "--duration", "1h", "--description", "Second task", "--output", "json")
	if conflict.code != 2 {
		t.Fatalf("expected overlap conflict exit 2, got %d stdout=%s stderr=%s", conflict.code, conflict.stdout, conflict.stderr)
	}

	dry := runCLI(t, "worklogs", "delete", "--issue", "ABC-123", "--dry", "--output", "json")
	if dry.code != 0 {
		t.Fatalf("dry batch delete failed: code=%d stdout=%s stderr=%s", dry.code, dry.stdout, dry.stderr)
	}

	exec := runCLI(t, "worklogs", "delete", "--issue", "ABC-123", "--yes", "--output", "json")
	if exec.code != 0 {
		t.Fatalf("batch delete failed: code=%d stdout=%s stderr=%s", exec.code, exec.stdout, exec.stderr)
	}
	executed := decodeJSONMap(t, []byte(exec.stdout))
	if executed["deleted_count"].(float64) != 1 || executed["items"].([]any)[0].(map[string]any)["trash_id"] == "" {
		t.Fatalf("unexpected batch delete mapping: %s", exec.stdout)
	}

	list := runCLI(t, "worklogs", "list", "--from", "2026-05-03", "--to", "2026-05-03", "--output", "json")
	if list.code != 0 {
		t.Fatalf("list failed: code=%d stdout=%s stderr=%s", list.code, list.stdout, list.stderr)
	}
	payload := decodeJSONMap(t, []byte(list.stdout))
	if payload["total"].(float64) != 0 {
		t.Fatalf("expected zero active rows, got %#v", payload["total"])
	}
	restoreDry := runCLI(t, "trash", "restore", "--from", "2026-05-03", "--to", "2026-05-03", "--dry", "--output", "json")
	if restoreDry.code != 0 {
		t.Fatalf("restore dry failed: %s %s", restoreDry.stdout, restoreDry.stderr)
	}
	dryPayload := decodeJSONMap(t, []byte(restoreDry.stdout))
	if dryPayload["matched_count"].(float64) != 1 || dryPayload["restored_count"].(float64) != 0 {
		t.Fatalf("unexpected restore preview: %s", restoreDry.stdout)
	}
	restoreExec := runCLI(t, "trash", "restore", "--from", "2026-05-03", "--to", "2026-05-03", "--yes", "--output", "json")
	if restoreExec.code != 0 {
		t.Fatalf("restore execute failed: %s %s", restoreExec.stdout, restoreExec.stderr)
	}
	restorePayload := decodeJSONMap(t, []byte(restoreExec.stdout))
	if restorePayload["restored_count"].(float64) != 1 {
		t.Fatalf("unexpected restore execution: %s", restoreExec.stdout)
	}
}

func TestWorklogsBatchDeleteRejectsHardFlag(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started-utc", "2026-05-03T06:00:00Z", "--duration", "1h", "--description", "Investigated bug", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	dry := runCLI(t, "worklogs", "delete", "--issue", "ABC-123", "--dry", "--hard", "--output", "json")
	if dry.code != 1 {
		t.Fatalf("expected unknown-flag failure, got code=%d stdout=%s stderr=%s", dry.code, dry.stdout, dry.stderr)
	}
	if !strings.Contains(dry.stderr, "unknown flag: --hard") {
		t.Fatalf("expected unknown flag error, got stdout=%s stderr=%s", dry.stdout, dry.stderr)
	}
}

func TestTombstonesCommandIsUnknown(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	result := runCLI(t, "tombstones", "list", "--from", "2026-05-03", "--to", "2026-05-03", "--output", "json")
	if result.code != 1 {
		t.Fatalf("expected unknown-command failure, got code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}
	if !strings.Contains(result.stderr, "unknown command \"tombstones\"") {
		t.Fatalf("expected unknown tombstones command error, got stdout=%s stderr=%s", result.stdout, result.stderr)
	}
}

func TestWorklogOutputsExcludeMaxEstimateAndIssueMetadataOwnsIt(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	assertIssueMetadataTableExists(t)
	seedIssueMetadata(t, "ABC-123", int64Ptr(7200))

	add := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started", "2026-05-03T09:00", "--duration", "1h", "--description", "Investigated bug", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}
	added := decodeJSONMap(t, []byte(add.stdout))
	if _, ok := added["max_estimate_seconds"]; ok {
		t.Fatalf("expected add output without max_estimate_seconds, got %#v", added)
	}

	id := added["id"].(string)
	listByID := runCLI(t, "worklogs", "list", "--from", "2026-05-03", "--to", "2026-05-03", "--fields", "id,issue_key,started_at,duration_seconds,description", "--output", "json")
	if listByID.code != 0 {
		t.Fatalf("list failed: code=%d stdout=%s stderr=%s", listByID.code, listByID.stdout, listByID.stderr)
	}
	listed := decodeJSONMap(t, []byte(listByID.stdout))
	listItems := listed["items"].([]any)
	if len(listItems) != 1 {
		t.Fatalf("expected one listed worklog, got %#v", listed["items"])
	}
	listItem := listItems[0].(map[string]any)
	if listItem["id"].(string) != id {
		t.Fatalf("expected listed worklog id %s, got %s", id, listItem["id"].(string))
	}
	if _, ok := listItem["max_estimate_seconds"]; ok {
		t.Fatalf("expected listed output without max_estimate_seconds, got %#v", listItem)
	}

	update := runCLI(t, "worklogs", "update", id, "--duration", "2h", "--output", "json")
	if update.code != 0 {
		t.Fatalf("update failed: code=%d stdout=%s stderr=%s", update.code, update.stdout, update.stderr)
	}
	updated := decodeJSONMap(t, []byte(update.stdout))
	if _, ok := updated["max_estimate_seconds"]; ok {
		t.Fatalf("expected update output without max_estimate_seconds, got %#v", updated)
	}

	list := runCLI(t, "worklogs", "list", "--from", "2026-05-03", "--to", "2026-05-03", "--fields", "issue_key,max_estimate_seconds", "--output", "json")
	if list.code != 2 {
		t.Fatalf("expected fields validation failure, got code=%d stdout=%s stderr=%s", list.code, list.stdout, list.stderr)
	}
	if !strings.Contains(list.stdout, "max_estimate_seconds") {
		t.Fatalf("expected invalid field error, stdout=%s", list.stdout)
	}

	table := runCLI(t, "worklogs", "list", "--from", "2026-05-03", "--to", "2026-05-03")
	if table.code != 0 {
		t.Fatalf("table list failed: code=%d stdout=%s stderr=%s", table.code, table.stdout, table.stderr)
	}
	if bytes.Contains([]byte(table.stdout), []byte("MAX_ESTIMATE")) {
		t.Fatalf("expected no MAX_ESTIMATE column, stdout=%s", table.stdout)
	}

	metadataList := runCLI(t, "issues", "list", "--issue", "ABC-123", "--output", "json")
	if metadataList.code != 0 {
		t.Fatalf("issues list failed: code=%d stdout=%s stderr=%s", metadataList.code, metadataList.stdout, metadataList.stderr)
	}
	listPayload := decodeJSONMap(t, []byte(metadataList.stdout))
	items := listPayload["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("expected one metadata row, got %#v", listPayload)
	}
	record := items[0].(map[string]any)
	if record["max_estimate_seconds"].(float64) != 7200 {
		t.Fatalf("expected issue metadata max_estimate_seconds, got %#v", record["max_estimate_seconds"])
	}

}

func TestWorklogsListTableTruncatesDescription(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	longDescription := strings.Repeat("x", listDescriptionMaxWidth+10)
	add := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started", "2026-05-03T09:00", "--duration", "1h", "--description", longDescription, "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	list := runCLI(t, "worklogs", "list", "--from", "2026-05-03", "--to", "2026-05-03")
	if list.code != 0 {
		t.Fatalf("list failed: code=%d stdout=%s stderr=%s", list.code, list.stdout, list.stderr)
	}

	expectedDescription := strings.Repeat("x", listDescriptionMaxWidth-3) + "..."
	if !strings.Contains(list.stdout, expectedDescription) {
		t.Fatalf("expected truncated description %q, stdout=%q", expectedDescription, list.stdout)
	}
	if strings.Contains(list.stdout, longDescription) {
		t.Fatalf("expected full description to be truncated, stdout=%q", list.stdout)
	}
	if !strings.Contains(list.stdout, "Totals: 1 worklogs, 1h") {
		t.Fatalf("expected totals footer, stdout=%q", list.stdout)
	}
}

func TestWorklogsListCurrentWeekSelector(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started", "todayT09:00", "--duration", "1h", "--description", "Current week item", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	currentWeek := runCLI(t, "worklogs", "list", "--current-week", "--output", "json")
	if currentWeek.code != 0 {
		t.Fatalf("current week list failed: code=%d stdout=%s stderr=%s", currentWeek.code, currentWeek.stdout, currentWeek.stderr)
	}
	currentWeekPayload := decodeJSONMap(t, []byte(currentWeek.stdout))
	if currentWeekPayload["total"].(float64) != 1 {
		t.Fatalf("expected one current-week row, got %s", currentWeek.stdout)
	}
	rawFilters := currentWeekPayload["filters"].(map[string]any)["raw"].(map[string]any)
	if rawFilters["current_week"] != true {
		t.Fatalf("expected current_week raw filter, got %#v", rawFilters)
	}

	lastWeek := runCLI(t, "worklogs", "list", "--last-week", "--output", "json")
	if lastWeek.code != 0 {
		t.Fatalf("last week list failed: code=%d stdout=%s stderr=%s", lastWeek.code, lastWeek.stdout, lastWeek.stderr)
	}
	lastWeekPayload := decodeJSONMap(t, []byte(lastWeek.stdout))
	if lastWeekPayload["total"].(float64) != 0 {
		t.Fatalf("expected zero last-week rows, got %s", lastWeek.stdout)
	}
}

func TestWorklogsListMonthSelectorsAndSearchContextJSON(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	now := time.Now().UTC()
	currentMonthDate := time.Date(now.Year(), now.Month(), 3, 9, 0, 0, 0, time.UTC)
	lastMonthDate := currentMonthDate.AddDate(0, -1, 0)
	currentMonthDay := currentMonthDate.Format("2006-01-02")
	lastMonthDay := lastMonthDate.Format("2006-01-02")

	currentAdd := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started", currentMonthDay+"T09:00", "--duration", "1h", "--description", "Current month item", "--output", "json")
	if currentAdd.code != 0 {
		t.Fatalf("current month add failed: code=%d stdout=%s stderr=%s", currentAdd.code, currentAdd.stdout, currentAdd.stderr)
	}
	lastAdd := runCLI(t, "worklogs", "add", "--issue", "ABC-124", "--started", lastMonthDay+"T09:00", "--duration", "30m", "--description", "Last month item", "--output", "json")
	if lastAdd.code != 0 {
		t.Fatalf("last month add failed: code=%d stdout=%s stderr=%s", lastAdd.code, lastAdd.stdout, lastAdd.stderr)
	}

	currentMonth := runCLI(t, "worklogs", "list", "--current-month", "--output", "json")
	if currentMonth.code != 0 {
		t.Fatalf("current month list failed: code=%d stdout=%s stderr=%s", currentMonth.code, currentMonth.stdout, currentMonth.stderr)
	}
	currentPayload := decodeJSONMap(t, []byte(currentMonth.stdout))
	if currentPayload["total"].(float64) != 1 {
		t.Fatalf("expected one current-month row, got %s", currentMonth.stdout)
	}
	currentRaw := currentPayload["filters"].(map[string]any)["raw"].(map[string]any)
	if currentRaw["current_month"] != true || currentRaw["last_month"] != false {
		t.Fatalf("expected current_month raw filter state, got %#v", currentRaw)
	}

	lastMonth := runCLI(t, "worklogs", "list", "--last-month", "--output", "json")
	if lastMonth.code != 0 {
		t.Fatalf("last month list failed: code=%d stdout=%s stderr=%s", lastMonth.code, lastMonth.stdout, lastMonth.stderr)
	}
	lastPayload := decodeJSONMap(t, []byte(lastMonth.stdout))
	if lastPayload["total"].(float64) != 1 {
		t.Fatalf("expected one last-month row, got %s", lastMonth.stdout)
	}
	lastRaw := lastPayload["filters"].(map[string]any)["raw"].(map[string]any)
	if lastRaw["last_month"] != true || lastRaw["current_month"] != false {
		t.Fatalf("expected last_month raw filter state, got %#v", lastRaw)
	}

	search := runCLI(t, "worklogs", "search", "item", "--current-month", "--output", "json")
	if search.code != 0 {
		t.Fatalf("current month search failed: code=%d stdout=%s stderr=%s", search.code, search.stdout, search.stderr)
	}
	searchPayload := decodeJSONMap(t, []byte(search.stdout))
	if searchPayload["total"].(float64) != 1 {
		t.Fatalf("expected one current-month search match, got %s", search.stdout)
	}
	searchRaw := searchPayload["filters"].(map[string]any)["raw"].(map[string]any)
	if searchRaw["current_month"] != true {
		t.Fatalf("expected current_month search raw filter, got %#v", searchRaw)
	}

	contextResult := runCLI(t, "worklogs", "context", "--current-month", "--output", "json")
	if contextResult.code != 0 {
		t.Fatalf("context failed: code=%d stdout=%s stderr=%s", contextResult.code, contextResult.stdout, contextResult.stderr)
	}
	contextPayload := decodeJSONMap(t, []byte(contextResult.stdout))
	contextRaw := contextPayload["filters"].(map[string]any)["raw"].(map[string]any)
	if contextRaw["current_month"] != true || contextRaw["last_month"] != false {
		t.Fatalf("expected current_month context raw filter, got %#v", contextRaw)
	}

	defaultContext := runCLI(t, "worklogs", "context", "--output", "json")
	if defaultContext.code != 0 {
		t.Fatalf("default context failed: code=%d stdout=%s stderr=%s", defaultContext.code, defaultContext.stdout, defaultContext.stderr)
	}
	defaultPayload := decodeJSONMap(t, []byte(defaultContext.stdout))
	defaultRaw := defaultPayload["filters"].(map[string]any)["raw"].(map[string]any)
	if defaultRaw["current_month"] != false || defaultRaw["last_month"] != false {
		t.Fatalf("expected default context raw month selectors to be false, got %#v", defaultRaw)
	}
	defaultEffective := defaultPayload["filters"].(map[string]any)["effective"].(map[string]any)
	if defaultEffective["from"] != now.Format("2006-01-02")+"T00:00:00Z" {
		t.Fatalf("expected default context to preserve today semantics, got %#v", defaultEffective)
	}
}

func TestWorklogsIssuePrefixSelectorAcrossListSearchAndDeleteDryRun(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	now := time.Now().UTC()
	currentMonthDate := time.Date(now.Year(), now.Month(), 3, 9, 0, 0, 0, time.UTC)
	currentMonthDay := currentMonthDate.Format("2006-01-02")

	for _, args := range [][]string{
		{"worklogs", "add", "--issue", "IRW-123", "--started", currentMonthDay + "T09:00", "--duration", "1h", "--description", "IRW current month item", "--output", "json"},
		{"worklogs", "add", "--issue", "IRW2-123", "--started", currentMonthDay + "T10:30", "--duration", "30m", "--description", "IRW2 current month item", "--output", "json"},
		{"worklogs", "add", "--issue", "IRW-124", "--started", currentMonthDay + "T11:30", "--duration", "45m", "--description", "IRW second item", "--output", "json"},
	} {
		add := runCLI(t, args...)
		if add.code != 0 {
			t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
		}
	}

	list := runCLI(t, "worklogs", "list", "--issue-prefix", "IRW", "--current-month", "--output", "json")
	if list.code != 0 {
		t.Fatalf("list failed: code=%d stdout=%s stderr=%s", list.code, list.stdout, list.stderr)
	}
	listPayload := decodeJSONMap(t, []byte(list.stdout))
	if listPayload["total"].(float64) != 2 {
		t.Fatalf("expected two IRW rows, got %s", list.stdout)
	}
	listFilters := listPayload["filters"].(map[string]any)
	listRaw := listFilters["raw"].(map[string]any)
	listEffective := listFilters["effective"].(map[string]any)
	if listRaw["issue_prefix"] != "IRW" || listEffective["issue_prefix"] != "IRW" {
		t.Fatalf("expected issue prefix filters, got raw=%#v effective=%#v", listRaw, listEffective)
	}

	search := runCLI(t, "worklogs", "search", "item", "--issue-prefix", "IRW", "--current-month", "--output", "json")
	if search.code != 0 {
		t.Fatalf("search failed: code=%d stdout=%s stderr=%s", search.code, search.stdout, search.stderr)
	}
	searchPayload := decodeJSONMap(t, []byte(search.stdout))
	if searchPayload["total"].(float64) != 2 {
		t.Fatalf("expected two IRW search rows, got %s", search.stdout)
	}
	searchFilters := searchPayload["filters"].(map[string]any)
	searchRaw := searchFilters["raw"].(map[string]any)
	searchEffective := searchFilters["effective"].(map[string]any)
	if searchRaw["issue_prefix"] != "IRW" || searchEffective["issue_prefix"] != "IRW" {
		t.Fatalf("expected search issue prefix filters, got raw=%#v effective=%#v", searchRaw, searchEffective)
	}

	deleteDry := runCLI(t, "worklogs", "delete", "--issue-prefix", "IRW", "--current-month", "--dry", "--output", "json")
	if deleteDry.code != 0 {
		t.Fatalf("delete dry-run failed: code=%d stdout=%s stderr=%s", deleteDry.code, deleteDry.stdout, deleteDry.stderr)
	}
	deletePayload := decodeJSONMap(t, []byte(deleteDry.stdout))
	if deletePayload["matched"].(float64) != 2 {
		t.Fatalf("expected two dry-run matches, got %s", deleteDry.stdout)
	}
	deleteFilters := deletePayload["filters"].(map[string]any)
	deleteRaw := deleteFilters["raw"].(map[string]any)
	deleteEffective := deleteFilters["effective"].(map[string]any)
	if deleteRaw["issue_prefix"] != "IRW" || deleteEffective["issue_prefix"] != "IRW" {
		t.Fatalf("expected delete issue prefix filters, got raw=%#v effective=%#v", deleteRaw, deleteEffective)
	}

	invalid := runCLI(t, "worklogs", "list", "--issue-prefix", "irw", "--current-month", "--output", "json")
	if invalid.code != 2 {
		t.Fatalf("expected invalid issue-prefix to fail, got code=%d stdout=%s stderr=%s", invalid.code, invalid.stdout, invalid.stderr)
	}
	if !strings.Contains(invalid.stdout, "issue_prefix") && !strings.Contains(invalid.stderr, "issue_prefix") {
		t.Fatalf("expected issue_prefix validation message, got stdout=%s stderr=%s", invalid.stdout, invalid.stderr)
	}
}

func TestWorklogsListTableFooterIncludesCountAndHumanDuration(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	first := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started", "todayT09:00", "--duration", "1h", "--description", "First", "--output", "json")
	if first.code != 0 {
		t.Fatalf("first add failed: code=%d stdout=%s stderr=%s", first.code, first.stdout, first.stderr)
	}

	second := runCLI(t, "worklogs", "add", "--issue", "ABC-124", "--started", "todayT10:30", "--duration", "30m", "--description", "Second", "--output", "json")
	if second.code != 0 {
		t.Fatalf("second add failed: code=%d stdout=%s stderr=%s", second.code, second.stdout, second.stderr)
	}

	list := runCLI(t, "worklogs", "list", "--current-week")
	if list.code != 0 {
		t.Fatalf("list failed: code=%d stdout=%s stderr=%s", list.code, list.stdout, list.stderr)
	}
	if !strings.Contains(list.stdout, "Totals: 2 worklogs, 1h 30m") {
		t.Fatalf("expected human-readable totals footer, stdout=%q", list.stdout)
	}
}

func TestWorklogsListTableFooterShowsZeroForEmptyResults(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	list := runCLI(t, "worklogs", "list", "--current-week")
	if list.code != 0 {
		t.Fatalf("list failed: code=%d stdout=%s stderr=%s", list.code, list.stdout, list.stderr)
	}
	if !strings.Contains(list.stdout, "Totals: 0 worklogs, 0m") {
		t.Fatalf("expected zero totals footer, stdout=%q", list.stdout)
	}
}

func TestWorklogsSearchWithoutDateSelectorFindsAcrossDays(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	first := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started", "2026-05-03T09:00", "--duration", "1h", "--description", "API docs review", "--output", "json")
	if first.code != 0 {
		t.Fatalf("first add failed: code=%d stdout=%s stderr=%s", first.code, first.stdout, first.stderr)
	}
	second := runCLI(t, "worklogs", "add", "--issue", "ABC-124", "--started", "2026-05-04T09:00", "--duration", "30m", "--description", "api DOCS follow-up", "--output", "json")
	if second.code != 0 {
		t.Fatalf("second add failed: code=%d stdout=%s stderr=%s", second.code, second.stdout, second.stderr)
	}

	search := runCLI(t, "worklogs", "search", "Api Docs", "--output", "json")
	if search.code != 0 {
		t.Fatalf("search failed: code=%d stdout=%s stderr=%s", search.code, search.stdout, search.stderr)
	}
	payload := decodeJSONMap(t, []byte(search.stdout))
	if payload["total"].(float64) != 2 {
		t.Fatalf("expected two matches, got %s", search.stdout)
	}
	filters := payload["filters"].(map[string]any)
	raw := filters["raw"].(map[string]any)
	effective := filters["effective"].(map[string]any)
	if raw["query"].(string) != "Api Docs" {
		t.Fatalf("expected raw query, got %#v", raw["query"])
	}
	if effective["query"].(string) != "Api Docs" {
		t.Fatalf("expected effective query, got %#v", effective["query"])
	}
	items := payload["items"].([]any)
	firstRecord := items[0].(map[string]any)
	secondRecord := items[1].(map[string]any)
	if firstRecord["started_at_utc"].(string) != "2026-05-04T09:00:00Z" || secondRecord["started_at_utc"].(string) != "2026-05-03T09:00:00Z" {
		t.Fatalf("unexpected search ordering: %#v", items)
	}
}

func TestWorklogsSearchValidationZeroMatchAndLiteralAfterDelete(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	blank := runCLI(t, "worklogs", "search", "   ", "--output", "json")
	if blank.code != 2 {
		t.Fatalf("expected blank-query validation error, got code=%d stdout=%s stderr=%s", blank.code, blank.stdout, blank.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started", "2026-05-03T09:00", "--duration", "45m", "--description", "Fix 100%_done behavior", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}
	id := decodeJSONMap(t, []byte(add.stdout))["id"].(string)

	zero := runCLI(t, "worklogs", "search", "missing", "--issue", "ABC-123", "--today", "--output", "json")
	if zero.code != 0 {
		t.Fatalf("zero-match search failed: code=%d stdout=%s stderr=%s", zero.code, zero.stdout, zero.stderr)
	}
	if decodeJSONMap(t, []byte(zero.stdout))["total"].(float64) != 0 {
		t.Fatalf("expected zero matches, got %s", zero.stdout)
	}

	active := runCLI(t, "worklogs", "search", "%_done", "--from", "2026-05-03", "--to", "2026-05-03")
	if active.code != 0 {
		t.Fatalf("literal search failed: code=%d stdout=%s stderr=%s", active.code, active.stdout, active.stderr)
	}
	if !strings.Contains(active.stdout, "Fix 100%_done behavior") || !strings.Contains(active.stdout, "Totals: 1 worklogs, 45m") {
		t.Fatalf("expected literal active match with totals footer, stdout=%q", active.stdout)
	}

	del := runCLI(t, "worklogs", "delete", id, "--output", "json")
	if del.code != 0 {
		t.Fatalf("delete failed: code=%d stdout=%s stderr=%s", del.code, del.stdout, del.stderr)
	}

	activeAfterDelete := runCLI(t, "worklogs", "search", "%_done", "--from", "2026-05-03", "--to", "2026-05-03", "--output", "json")
	if activeAfterDelete.code != 0 {
		t.Fatalf("active search after delete failed: code=%d stdout=%s stderr=%s", activeAfterDelete.code, activeAfterDelete.stdout, activeAfterDelete.stderr)
	}
	if decodeJSONMap(t, []byte(activeAfterDelete.stdout))["total"].(float64) != 0 {
		t.Fatalf("expected no active matches after delete, got %s", activeAfterDelete.stdout)
	}
}

func TestWorklogsListTableFooterIgnoresSelectedFields(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started", "todayT09:00", "--duration", "1h", "--description", "Field filter", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	list := runCLI(t, "worklogs", "list", "--current-week", "--fields", "issue_key,description")
	if list.code != 0 {
		t.Fatalf("list failed: code=%d stdout=%s stderr=%s", list.code, list.stdout, list.stderr)
	}
	if !strings.Contains(list.stdout, "ISSUE") || !strings.Contains(list.stdout, "DESCRIPTION") {
		t.Fatalf("expected selected columns, stdout=%q", list.stdout)
	}
	if strings.Contains(list.stdout, "DURATION") {
		t.Fatalf("expected duration column to be hidden, stdout=%q", list.stdout)
	}
	if !strings.Contains(list.stdout, "Totals: 1 worklogs, 1h") {
		t.Fatalf("expected totals footer independent of fields, stdout=%q", list.stdout)
	}
}

func TestContextIncludesPlanningMetadataAndCollisions(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	seedIssueMetadata(t, "ABC-123", int64Ptr(7200))
	seedIssueMetadata(t, "ABC-124", nil)

	first := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started", "todayT09:00", "--duration", "1h", "--description", "First", "--output", "json")
	if first.code != 0 {
		t.Fatalf("first add failed: code=%d stdout=%s stderr=%s", first.code, first.stdout, first.stderr)
	}

	second := runCLI(t, "worklogs", "add", "--issue", "ABC-124", "--started", "todayT09:30", "--duration", "1h", "--description", "Second", "--force", "--output", "json")
	if second.code != 0 {
		t.Fatalf("second add failed: code=%d stdout=%s stderr=%s", second.code, second.stdout, second.stderr)
	}

	contextResult := runCLI(t, "worklogs", "context", "--today", "--issue", "ABC-123", "--issue", "ABC-124", "--output", "json")
	if contextResult.code != 0 {
		t.Fatalf("context failed: code=%d stdout=%s stderr=%s", contextResult.code, contextResult.stdout, contextResult.stderr)
	}

	payload := decodeJSONMap(t, []byte(contextResult.stdout))
	planning := payload["planning"].(map[string]any)
	issueOrder := planning["issue_order"].([]any)
	if issueOrder[0].(string) != "ABC-123" || issueOrder[1].(string) != "ABC-124" {
		t.Fatalf("unexpected issue order %#v", issueOrder)
	}
	issues := planning["issues"].([]any)
	firstIssue := issues[0].(map[string]any)
	secondIssue := issues[1].(map[string]any)
	if firstIssue["max_estimate_seconds"].(float64) != 7200 {
		t.Fatalf("expected first planning issue max estimate, got %#v", firstIssue["max_estimate_seconds"])
	}
	if secondIssue["max_estimate_seconds"] != nil {
		t.Fatalf("expected second planning issue null max estimate, got %#v", secondIssue["max_estimate_seconds"])
	}

	summary := payload["summary"].(map[string]any)
	if summary["collision_count"].(float64) != 1 {
		t.Fatalf("expected one collision, got %#v", summary["collision_count"])
	}
	if summary["until_quota_seconds"].(float64) != 21600 {
		t.Fatalf("expected 21600 until_quota_seconds, got %#v", summary["until_quota_seconds"])
	}

	settings := payload["settings"].(map[string]any)
	if settings["daily_minimum_quota_seconds"].(float64) != 28800 {
		t.Fatalf("expected daily minimum quota in settings, got %#v", settings["daily_minimum_quota_seconds"])
	}
	lunch := settings["lunch"].(map[string]any)
	if lunch["start"] != "12:00" || lunch["end"] != "12:45" {
		t.Fatalf("expected default lunch in settings, got %#v", lunch)
	}

	days := payload["days"].([]any)
	day := days[0].(map[string]any)
	if day["until_quota_seconds"].(float64) != 21600 {
		t.Fatalf("expected day until_quota_seconds, got %#v", day["until_quota_seconds"])
	}
	worklogs := day["worklogs"].([]any)
	if len(worklogs) != 2 {
		t.Fatalf("expected two worklogs for today, got %#v", worklogs)
	}
	if _, ok := worklogs[0].(map[string]any)["max_estimate_seconds"]; ok {
		t.Fatalf("expected day worklog rows without max_estimate_seconds, got %#v", worklogs[0])
	}
	collisions := day["collisions"].([]any)
	if len(collisions) != 1 {
		t.Fatalf("expected one collision segment, got %#v", collisions)
	}
}

func TestContextTableShowsUntilQuota(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started", "todayT09:00", "--duration", "1h", "--description", "First", "--output", "json")
	if add.code != 0 {
		t.Fatalf("add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	contextResult := runCLI(t, "worklogs", "context", "--today")
	if contextResult.code != 0 {
		t.Fatalf("context failed: code=%d stdout=%s stderr=%s", contextResult.code, contextResult.stdout, contextResult.stderr)
	}
	if !strings.Contains(contextResult.stdout, "UNTIL_QUOTA") {
		t.Fatalf("expected UNTIL_QUOTA header, got %s", contextResult.stdout)
	}
	if !strings.Contains(contextResult.stdout, "25200") {
		t.Fatalf("expected quota delta of 25200 seconds, got %s", contextResult.stdout)
	}
}

func TestContextUsesConfiguredDailyLunchByDefault(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	sqlitePath := filepath.Join(os.Getenv("HOME"), ".local", "share", "workledger", "worklogs.db")
	writeConfigContent(t, "default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: "+sqlitePath+"\nworklogs:\n  minimum_duration_seconds: 900\n  daily_minimum_quota_seconds: 28800\n  daily_lunch: 11:30-12:15\n")

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	contextResult := runCLI(t, "worklogs", "context", "--from", "2026-05-03", "--to", "2026-05-03", "--output", "json")
	if contextResult.code != 0 {
		t.Fatalf("context failed: code=%d stdout=%s stderr=%s", contextResult.code, contextResult.stdout, contextResult.stderr)
	}

	settings := decodeJSONMap(t, []byte(contextResult.stdout))["settings"].(map[string]any)
	lunch := settings["lunch"].(map[string]any)
	if lunch["start"] != "11:30" || lunch["end"] != "12:15" {
		t.Fatalf("expected configured lunch, got %#v", lunch)
	}
}

func TestContextUsesConfiguredWorkdayByDefault(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	sqlitePath := filepath.Join(os.Getenv("HOME"), ".local", "share", "workledger", "worklogs.db")
	writeConfigContent(t, "default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: "+sqlitePath+"\nworklogs:\n  minimum_duration_seconds: 900\n  day_start: 09:00\n  day_end: 17:30\n  daily_lunch: 12:00-12:45\n")

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	contextResult := runCLI(t, "worklogs", "context", "--from", "2026-05-03", "--to", "2026-05-03", "--output", "json")
	if contextResult.code != 0 {
		t.Fatalf("context failed: code=%d stdout=%s stderr=%s", contextResult.code, contextResult.stdout, contextResult.stderr)
	}

	settings := decodeJSONMap(t, []byte(contextResult.stdout))["settings"].(map[string]any)
	if settings["day_start"] != "09:00" || settings["day_end"] != "17:30" {
		t.Fatalf("expected configured workday, got %#v", settings)
	}
}

func TestContextDayFlagsOverrideConfiguredWorkday(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	sqlitePath := filepath.Join(os.Getenv("HOME"), ".local", "share", "workledger", "worklogs.db")
	writeConfigContent(t, "default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: "+sqlitePath+"\nworklogs:\n  minimum_duration_seconds: 900\n  day_start: 09:00\n  day_end: 17:30\n  daily_lunch: 12:00-12:45\n")

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	contextResult := runCLI(t, "worklogs", "context", "--from", "2026-05-03", "--to", "2026-05-03", "--day-start", "10:00", "--day-end", "18:00", "--output", "json")
	if contextResult.code != 0 {
		t.Fatalf("context failed: code=%d stdout=%s stderr=%s", contextResult.code, contextResult.stdout, contextResult.stderr)
	}

	settings := decodeJSONMap(t, []byte(contextResult.stdout))["settings"].(map[string]any)
	if settings["day_start"] != "10:00" || settings["day_end"] != "18:00" {
		t.Fatalf("expected workday flag override, got %#v", settings)
	}
}

func TestContextLunchFlagOverridesConfiguredDailyLunch(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	sqlitePath := filepath.Join(os.Getenv("HOME"), ".local", "share", "workledger", "worklogs.db")
	writeConfigContent(t, "default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: "+sqlitePath+"\nworklogs:\n  minimum_duration_seconds: 900\n  daily_lunch: 11:30-12:15\n")

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	contextResult := runCLI(t, "worklogs", "context", "--from", "2026-05-03", "--to", "2026-05-03", "--lunch", "13:00-13:30", "--output", "json")
	if contextResult.code != 0 {
		t.Fatalf("context failed: code=%d stdout=%s stderr=%s", contextResult.code, contextResult.stdout, contextResult.stderr)
	}

	settings := decodeJSONMap(t, []byte(contextResult.stdout))["settings"].(map[string]any)
	lunch := settings["lunch"].(map[string]any)
	if lunch["start"] != "13:00" || lunch["end"] != "13:30" {
		t.Fatalf("expected flag lunch override, got %#v", lunch)
	}
}

func TestContextNoLunchDisablesConfiguredDailyLunch(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	sqlitePath := filepath.Join(os.Getenv("HOME"), ".local", "share", "workledger", "worklogs.db")
	writeConfigContent(t, "default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: "+sqlitePath+"\nworklogs:\n  minimum_duration_seconds: 900\n  daily_lunch: 11:30-12:15\n")

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	contextResult := runCLI(t, "worklogs", "context", "--from", "2026-05-03", "--to", "2026-05-03", "--no-lunch", "--output", "json")
	if contextResult.code != 0 {
		t.Fatalf("context failed: code=%d stdout=%s stderr=%s", contextResult.code, contextResult.stdout, contextResult.stderr)
	}

	settings := decodeJSONMap(t, []byte(contextResult.stdout))["settings"].(map[string]any)
	if settings["lunch"] != nil {
		t.Fatalf("expected lunch to be disabled, got %#v", settings["lunch"])
	}
}

func TestContextConfiguredDailyLunchMustFitEffectiveWorkday(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	sqlitePath := filepath.Join(os.Getenv("HOME"), ".local", "share", "workledger", "worklogs.db")
	writeConfigContent(t, "default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: "+sqlitePath+"\nworklogs:\n  minimum_duration_seconds: 900\n  day_start: 07:00\n  day_end: 08:00\n  daily_lunch: 07:15-07:45\n")

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	contextResult := runCLI(t, "worklogs", "context", "--from", "2026-05-03", "--to", "2026-05-03", "--day-start", "08:00", "--day-end", "17:00", "--output", "json")
	if contextResult.code != 2 {
		t.Fatalf("expected validation failure, got code=%d stdout=%s stderr=%s", contextResult.code, contextResult.stdout, contextResult.stderr)
	}
	if !strings.Contains(contextResult.stdout, "lunch must fit strictly inside the effective workday") {
		t.Fatalf("expected workday fit error, got stdout=%s stderr=%s", contextResult.stdout, contextResult.stderr)
	}
}

func TestShiftDryRunAndExecute(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	first := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started-utc", "2026-05-03T06:00:00Z", "--duration", "1h", "--description", "First", "--output", "json")
	if first.code != 0 {
		t.Fatalf("first add failed: code=%d stdout=%s stderr=%s", first.code, first.stdout, first.stderr)
	}
	second := runCLI(t, "worklogs", "add", "--issue", "ABC-124", "--started-utc", "2026-05-03T08:00:00Z", "--duration", "1h", "--description", "Second", "--output", "json")
	if second.code != 0 {
		t.Fatalf("second add failed: code=%d stdout=%s stderr=%s", second.code, second.stdout, second.stderr)
	}

	dry := runCLI(t, "worklogs", "shift", "--issue", "ABC-123", "--by", "15m", "--dry", "--output", "json")
	if dry.code != 0 {
		t.Fatalf("shift dry-run failed: code=%d stdout=%s stderr=%s", dry.code, dry.stdout, dry.stderr)
	}
	dryPayload := decodeJSONMap(t, []byte(dry.stdout))
	if dryPayload["dry_run"] != true {
		t.Fatalf("expected dry_run=true, got %#v", dryPayload["dry_run"])
	}
	if dryPayload["delta_seconds"].(float64) != 900 {
		t.Fatalf("expected delta_seconds=900, got %#v", dryPayload["delta_seconds"])
	}
	items := dryPayload["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("expected one preview item, got %#v", dryPayload["items"])
	}
	preview := items[0].(map[string]any)
	if preview["started_at_utc_before"].(string) != "2026-05-03T06:00:00Z" {
		t.Fatalf("unexpected preview before %#v", preview)
	}
	if preview["started_at_utc_after"].(string) != "2026-05-03T06:15:00Z" {
		t.Fatalf("unexpected preview after %#v", preview)
	}

	beforeExecute := runCLI(t, "worklogs", "list", "--issue", "ABC-123", "--from", "2026-05-03", "--to", "2026-05-03", "--output", "json")
	beforePayload := decodeJSONMap(t, []byte(beforeExecute.stdout))
	beforeRecord := beforePayload["items"].([]any)[0].(map[string]any)
	if beforeRecord["started_at_utc"].(string) != "2026-05-03T06:00:00Z" {
		t.Fatalf("dry-run should not mutate record, got %#v", beforeRecord)
	}

	exec := runCLI(t, "worklogs", "shift", "--issue", "ABC-123", "--by", "15m", "--output", "json")
	if exec.code != 0 {
		t.Fatalf("shift execute failed: code=%d stdout=%s stderr=%s", exec.code, exec.stdout, exec.stderr)
	}
	execPayload := decodeJSONMap(t, []byte(exec.stdout))
	if execPayload["dry_run"] != false {
		t.Fatalf("expected dry_run=false, got %#v", execPayload["dry_run"])
	}
	execItems := execPayload["items"].([]any)
	execRecord := execItems[0].(map[string]any)
	if execRecord["started_at_utc"].(string) != "2026-05-03T06:15:00Z" {
		t.Fatalf("expected shifted started_at_utc, got %#v", execRecord)
	}
}

func TestShiftRejectsConflictAndNoMatches(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	first := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started-utc", "2026-05-03T06:00:00Z", "--duration", "1h", "--description", "First", "--output", "json")
	if first.code != 0 {
		t.Fatalf("first add failed: code=%d stdout=%s stderr=%s", first.code, first.stdout, first.stderr)
	}
	second := runCLI(t, "worklogs", "add", "--issue", "ABC-124", "--started-utc", "2026-05-03T07:30:00Z", "--duration", "1h", "--description", "Second", "--output", "json")
	if second.code != 0 {
		t.Fatalf("second add failed: code=%d stdout=%s stderr=%s", second.code, second.stdout, second.stderr)
	}

	conflict := runCLI(t, "worklogs", "shift", "--issue", "ABC-123", "--by", "90m", "--output", "json")
	if conflict.code != 2 {
		t.Fatalf("expected conflict exit 2, got %d stdout=%s stderr=%s", conflict.code, conflict.stdout, conflict.stderr)
	}

	list := runCLI(t, "worklogs", "list", "--issue", "ABC-123", "--from", "2026-05-03", "--to", "2026-05-03", "--output", "json")
	payload := decodeJSONMap(t, []byte(list.stdout))
	record := payload["items"].([]any)[0].(map[string]any)
	if record["started_at_utc"].(string) != "2026-05-03T06:00:00Z" {
		t.Fatalf("conflict should not mutate record, got %#v", record)
	}

	notFound := runCLI(t, "worklogs", "shift", "--issue", "ZZZ-999", "--by", "15m", "--output", "json")
	if notFound.code != 3 {
		t.Fatalf("expected no-match exit 3, got %d stdout=%s stderr=%s", notFound.code, notFound.stdout, notFound.stderr)
	}
}

func TestApplyDryRunFromStdinAndExecuteFromFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	payload := `{"adds":[{"issue_key":"ABC-123","started_at_utc":"2026-05-03T06:00:00Z","duration_seconds":1800,"description":"First"},{"issue_key":"ABC-124","started_at_utc":"2026-05-03T06:30:00Z","duration_seconds":1800,"description":"Second"}]}`
	dry := runCLIWithInput(t, payload, "worklogs", "apply", "--stdin", "--dry", "--output", "json")
	if dry.code != 0 {
		t.Fatalf("apply dry-run failed: code=%d stdout=%s stderr=%s", dry.code, dry.stdout, dry.stderr)
	}
	dryPayload := decodeJSONMap(t, []byte(dry.stdout))
	if dryPayload["dry_run"] != true {
		t.Fatalf("expected dry_run=true, got %#v", dryPayload["dry_run"])
	}
	summary := dryPayload["summary"].(map[string]any)
	if summary["add_count"].(float64) != 2 {
		t.Fatalf("expected add_count=2, got %#v", summary)
	}
	items := dryPayload["items"].([]any)
	first := items[0].(map[string]any)
	if first["index"].(float64) != 0 {
		t.Fatalf("expected first index 0, got %#v", first)
	}
	if first["id"] != nil {
		t.Fatalf("expected dry-run id to be null, got %#v", first["id"])
	}

	listBefore := runCLI(t, "worklogs", "list", "--from", "2026-05-03", "--to", "2026-05-03", "--output", "json")
	if decodeJSONMap(t, []byte(listBefore.stdout))["total"].(float64) != 0 {
		t.Fatalf("dry-run should not create rows")
	}

	payloadPath := filepath.Join(t.TempDir(), "payload.json")
	if err := os.WriteFile(payloadPath, []byte(payload), 0o600); err != nil {
		t.Fatalf("write payload: %v", err)
	}
	exec := runCLI(t, "worklogs", "apply", "--file", payloadPath, "--output", "json")
	if exec.code != 0 {
		t.Fatalf("apply execute failed: code=%d stdout=%s stderr=%s", exec.code, exec.stdout, exec.stderr)
	}
	execPayload := decodeJSONMap(t, []byte(exec.stdout))
	if execPayload["dry_run"] != false {
		t.Fatalf("expected dry_run=false, got %#v", execPayload["dry_run"])
	}
	execItems := execPayload["items"].([]any)
	if execItems[0].(map[string]any)["id"] == nil {
		t.Fatalf("expected persisted id in execute response, got %#v", execItems[0])
	}

	listAfter := runCLI(t, "worklogs", "list", "--from", "2026-05-03", "--to", "2026-05-03", "--output", "json")
	if decodeJSONMap(t, []byte(listAfter.stdout))["total"].(float64) != 2 {
		t.Fatalf("expected two rows after apply, got %s", listAfter.stdout)
	}
}

func TestApplyRejectsConflictWithoutForceAndAllowsForce(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeConfigWithUTC(t)

	result := runCLI(t, "init", "--output", "json")
	if result.code != 0 {
		t.Fatalf("init failed: code=%d stdout=%s stderr=%s", result.code, result.stdout, result.stderr)
	}

	add := runCLI(t, "worklogs", "add", "--issue", "ABC-123", "--started-utc", "2026-05-03T06:00:00Z", "--duration", "30m", "--description", "Existing", "--output", "json")
	if add.code != 0 {
		t.Fatalf("seed add failed: code=%d stdout=%s stderr=%s", add.code, add.stdout, add.stderr)
	}

	conflictPayload := `{"adds":[{"issue_key":"ABC-124","started_at_utc":"2026-05-03T06:15:00Z","duration_seconds":1800,"description":"Conflict"}]}`
	conflictPath := filepath.Join(t.TempDir(), "conflict.json")
	if err := os.WriteFile(conflictPath, []byte(conflictPayload), 0o600); err != nil {
		t.Fatalf("write conflict payload: %v", err)
	}

	conflict := runCLI(t, "worklogs", "apply", "--file", conflictPath, "--output", "json")
	if conflict.code != 2 {
		t.Fatalf("expected conflict exit 2, got %d stdout=%s stderr=%s", conflict.code, conflict.stdout, conflict.stderr)
	}
	list := runCLI(t, "worklogs", "list", "--from", "2026-05-03", "--to", "2026-05-03", "--output", "json")
	if decodeJSONMap(t, []byte(list.stdout))["total"].(float64) != 1 {
		t.Fatalf("conflicting apply should not partially write, got %s", list.stdout)
	}

	forced := runCLI(t, "worklogs", "apply", "--file", conflictPath, "--force", "--output", "json")
	if forced.code != 0 {
		t.Fatalf("forced apply failed: code=%d stdout=%s stderr=%s", forced.code, forced.stdout, forced.stderr)
	}
	listAfter := runCLI(t, "worklogs", "list", "--from", "2026-05-03", "--to", "2026-05-03", "--output", "json")
	if decodeJSONMap(t, []byte(listAfter.stdout))["total"].(float64) != 2 {
		t.Fatalf("forced apply should create second row, got %s", listAfter.stdout)
	}
}

type cliResult struct {
	code   int
	stdout string
	stderr string
}

func runCLI(t *testing.T, args ...string) cliResult {
	t.Helper()

	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	code := Run(context.Background(), args, stdout, stderr)

	return cliResult{
		code:   code,
		stdout: stdout.String(),
		stderr: stderr.String(),
	}
}

func runCLIWithInput(t *testing.T, input string, args ...string) cliResult {
	t.Helper()

	originalStdin := os.Stdin
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe stdin: %v", err)
	}
	if _, err := io.WriteString(writer, input); err != nil {
		t.Fatalf("write stdin: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close stdin writer: %v", err)
	}
	os.Stdin = reader
	defer func() {
		os.Stdin = originalStdin
		_ = reader.Close()
	}()

	return runCLI(t, args...)
}

func decodeJSONMap(t *testing.T, data []byte) map[string]any {
	t.Helper()

	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatalf("failed to decode json: %v\n%s", err, string(data))
	}

	return payload
}

func decodeErrorPayload(t *testing.T, raw string) map[string]any {
	t.Helper()

	payload := decodeJSONMap(t, []byte(raw))
	errorPayload, ok := payload["error"].(map[string]any)
	if !ok {
		t.Fatalf("expected error object, got %s", raw)
	}
	return errorPayload
}

func statusItems(t *testing.T, raw string) []map[string]any {
	t.Helper()

	payload := decodeJSONMap(t, []byte(raw))
	itemsRaw, ok := payload["items"].([]any)
	if !ok {
		t.Fatalf("expected items array, got %s", raw)
	}

	items := make([]map[string]any, 0, len(itemsRaw))
	for _, item := range itemsRaw {
		record, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("expected item object, got %T in %s", item, raw)
		}
		items = append(items, record)
	}

	return items
}

func connectivityItems(items []map[string]any) []map[string]any {
	filtered := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if item["category"] == "connectivity" {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

func totalsItems(t *testing.T, raw string) []map[string]any {
	t.Helper()

	payload := decodeJSONMap(t, []byte(raw))
	itemsRaw, ok := payload["items"].([]any)
	if !ok {
		t.Fatalf("expected items array, got %s", raw)
	}

	items := make([]map[string]any, 0, len(itemsRaw))
	for _, item := range itemsRaw {
		record, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("expected item object, got %T in %s", item, raw)
		}
		items = append(items, record)
	}

	return items
}

func writeConfigWithUTC(t *testing.T) {
	t.Helper()

	home := os.Getenv("HOME")
	sqlitePath := filepath.Join(home, ".local", "share", "workledger", "worklogs.db")
	writeConfigAtPath(t, sqlitePath)
}

func writeConfigAtPath(t *testing.T, sqlitePath string) {
	t.Helper()

	home := os.Getenv("HOME")
	configDir := filepath.Join(home, ".config", "workledger")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}

	content := []byte("default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: " + sqlitePath + "\nworklogs:\n  minimum_duration_seconds: 900\n  daily_minimum_quota_seconds: 28800\n")
	if err := os.WriteFile(filepath.Join(configDir, "config.yaml"), content, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

func writeConfigContent(t *testing.T, content string) {
	t.Helper()

	home := os.Getenv("HOME")
	configDir := filepath.Join(home, ".config", "workledger")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "config.yaml"), []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

func seedLegacySQLiteStoreMissingTrashTable(t *testing.T, sqlitePath string) {
	t.Helper()

	db, err := sql.Open("sqlite", sqlitePath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	statements := []string{
		`CREATE TABLE worklogs (
			id TEXT PRIMARY KEY,
			issue_key TEXT NOT NULL,
			started_at_utc TEXT NOT NULL,
			duration_seconds INTEGER NOT NULL,
			description TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE worklog_tombstones (
			worklog_id TEXT PRIMARY KEY,
			issue_key TEXT NOT NULL,
			started_at_utc TEXT NOT NULL,
			duration_seconds INTEGER NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			deleted_at TEXT NOT NULL
		)`,
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("seed legacy schema: %v", err)
		}
	}
}

func seedLegacySQLiteStoreMissingSavedPlanItemDeliveryKey(t *testing.T, sqlitePath string) {
	t.Helper()

	db, err := sql.Open("sqlite", sqlitePath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	statements := []string{
		`CREATE TABLE worklogs (
			id TEXT PRIMARY KEY,
			issue_key TEXT NOT NULL,
			started_at_utc TEXT NOT NULL,
			duration_seconds INTEGER NOT NULL,
			description TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE worklog_tombstones (
			worklog_id TEXT PRIMARY KEY,
			issue_key TEXT NOT NULL,
			started_at_utc TEXT NOT NULL,
			duration_seconds INTEGER NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			deleted_at TEXT NOT NULL
		)`,
		`CREATE TABLE trashed_worklogs (
			id TEXT PRIMARY KEY,
			storage_scope TEXT NOT NULL,
			source_worklog_id TEXT NULL,
			issue_key TEXT NOT NULL,
			started_at_utc TEXT NOT NULL,
			duration_seconds INTEGER NOT NULL,
			description TEXT NOT NULL,
			trashed_at TEXT NOT NULL,
			reason_code TEXT NOT NULL,
			reason_detail TEXT NOT NULL,
			plan_direction TEXT NOT NULL,
			origin_plan_id TEXT NULL,
			origin_plan_item_id TEXT NULL,
			adapter_family TEXT NULL,
			adapter_instance TEXT NULL
		)`,
		`CREATE TABLE issue_metadata (
			issue_key TEXT PRIMARY KEY,
			max_estimate_seconds INTEGER NULL,
			source_adapter_family TEXT NOT NULL,
			source_adapter_instance TEXT NOT NULL,
			refreshed_at TEXT NOT NULL
		)`,
		`CREATE TABLE saved_plans (
			id TEXT PRIMARY KEY,
			plan_direction TEXT NOT NULL,
			adapter_family TEXT NOT NULL,
			adapter_families_json TEXT NOT NULL DEFAULT '[]',
			target_instances_json TEXT NOT NULL DEFAULT '[]',
			config_fingerprint TEXT NOT NULL,
			window_from_utc TEXT NOT NULL,
			window_to_utc TEXT NOT NULL,
			created_at TEXT NOT NULL,
			aggregate_status TEXT NOT NULL,
			applied_at TEXT NULL
		)`,
		`CREATE TABLE saved_plan_items (
			id TEXT PRIMARY KEY,
			plan_id TEXT NOT NULL,
			issue_key TEXT NOT NULL,
			plan_direction TEXT NOT NULL DEFAULT 'pull',
			target_adapter_family TEXT NOT NULL DEFAULT '',
			target_adapter_instance TEXT NOT NULL DEFAULT '',
			target_issue TEXT NOT NULL DEFAULT '',
			route_profile TEXT NULL,
			window_from_utc TEXT NOT NULL,
			window_to_utc TEXT NOT NULL,
			plan_status TEXT NOT NULL,
			planned_action TEXT NOT NULL,
			comparison_status TEXT NOT NULL,
			reason_code TEXT NOT NULL,
			reason_detail TEXT NOT NULL,
			payload_json TEXT NOT NULL,
			inspection_summary_json TEXT NOT NULL DEFAULT '{}',
			content_hash TEXT NOT NULL,
			local_row_count INTEGER NOT NULL,
			local_total_seconds INTEGER NOT NULL,
			remote_row_count INTEGER NOT NULL,
			remote_total_seconds INTEGER NOT NULL,
			applied_state TEXT NOT NULL,
			applied_at TEXT NULL,
			apply_message TEXT NOT NULL
		)`,
		`CREATE TABLE saved_plan_findings (
			id TEXT PRIMARY KEY,
			plan_id TEXT NOT NULL,
			source_row_id TEXT NOT NULL,
			reason_code TEXT NOT NULL,
			reason_detail TEXT NOT NULL,
			payload_json TEXT NOT NULL
		)`,
		`CREATE TABLE delivery_attempts (
			id TEXT PRIMARY KEY,
			plan_id TEXT NOT NULL,
			plan_item_id TEXT NOT NULL,
			attempt_state TEXT NOT NULL,
			message TEXT NOT NULL,
			created_at TEXT NOT NULL
		)`,
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("seed legacy schema: %v", err)
		}
	}
}

func setClockifyTestEnv(t *testing.T) {
	t.Helper()
	t.Setenv("WORKLEDGER_TEST_CLOCKIFY_API_KEY", "clockify-key")
}

func setJiraCloudTestEnv(t *testing.T) {
	t.Helper()
	t.Setenv("WORKLEDGER_TEST_JIRA_CLOUD_TOKEN", "jira-token")
}

func setJiraDataTestEnv(t *testing.T) {
	t.Helper()
	t.Setenv("WORKLEDGER_TEST_JIRA_DATA_TOKEN", "jira-token")
}

func writeConfigWithUTCAndClockify(t *testing.T) {
	t.Helper()
	setClockifyTestEnv(t)

	home := os.Getenv("HOME")
	configDir := filepath.Join(home, ".config", "workledger")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}

	sqlitePath := filepath.Join(home, ".local", "share", "workledger", "worklogs.db")
	content := []byte("default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: " + sqlitePath + "\nworklogs:\n  minimum_duration_seconds: 900\nclockify:\n  workspace_id: ws-active\n  user_id: user-1\n  auth:\n    api_key_env: WORKLEDGER_TEST_CLOCKIFY_API_KEY\n")
	if err := os.WriteFile(filepath.Join(configDir, "config.yaml"), content, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

func writeConfigWithUTCAndMissingClockifySecretEnv(t *testing.T) {
	t.Helper()

	home := os.Getenv("HOME")
	configDir := filepath.Join(home, ".config", "workledger")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}

	sqlitePath := filepath.Join(home, ".local", "share", "workledger", "worklogs.db")
	content := []byte("default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: " + sqlitePath + "\nworklogs:\n  minimum_duration_seconds: 900\nclockify:\n  workspace_id: ws-active\n  user_id: user-1\n  auth:\n    api_key_env: WORKLEDGER_TEST_CLOCKIFY_API_KEY_MISSING\n")
	if err := os.WriteFile(filepath.Join(configDir, "config.yaml"), content, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

func writeConfigWithUTCAndClockifyPush(t *testing.T) {
	t.Helper()
	setClockifyTestEnv(t)

	home := os.Getenv("HOME")
	configDir := filepath.Join(home, ".config", "workledger")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}

	sqlitePath := filepath.Join(home, ".local", "share", "workledger", "worklogs.db")
	content := []byte("default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: " + sqlitePath + "\nworklogs:\n  minimum_duration_seconds: 900\nclockify:\n  workspace_id: ws-active\n  user_id: user-1\n  auth:\n    api_key_env: WORKLEDGER_TEST_CLOCKIFY_API_KEY\n  project_mapping:\n    issue_prefixes:\n      AAPP: App Project\n    default_project: App Project\n    create_issue_tag_if_missing: true\n")
	if err := os.WriteFile(filepath.Join(configDir, "config.yaml"), content, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

func writeConfigWithUTCAndStatusAdapters(t *testing.T, includeClockify bool, jiraCloudInstances map[string]string, jiraDataInstances map[string]string) {
	t.Helper()

	home := os.Getenv("HOME")
	configDir := filepath.Join(home, ".config", "workledger")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}

	sqlitePath := filepath.Join(home, ".local", "share", "workledger", "worklogs.db")
	var b strings.Builder
	b.WriteString("default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: ")
	b.WriteString(sqlitePath)
	b.WriteString("\nworklogs:\n  minimum_duration_seconds: 900\n")

	if includeClockify {
		setClockifyTestEnv(t)
		b.WriteString("clockify:\n  workspace_id: ws-active\n  user_id: user-1\n  auth:\n    api_key_env: WORKLEDGER_TEST_CLOCKIFY_API_KEY\n\n")
	}
	if len(jiraCloudInstances) > 0 {
		setJiraCloudTestEnv(t)
		b.WriteString("jira_cloud:\n  instances:\n")
		for name, baseURL := range jiraCloudInstances {
			b.WriteString("    ")
			b.WriteString(name)
			b.WriteString(":\n      base_url: ")
			b.WriteString(baseURL)
			b.WriteString("\n      auth:\n        email: user@example.com\n        token_env: WORKLEDGER_TEST_JIRA_CLOUD_TOKEN\n")
		}
		b.WriteString("\n")
	}
	if len(jiraDataInstances) > 0 {
		setJiraDataTestEnv(t)
		b.WriteString("jira_data_center:\n  instances:\n")
		for name, baseURL := range jiraDataInstances {
			b.WriteString("    ")
			b.WriteString(name)
			b.WriteString(":\n      base_url: ")
			b.WriteString(baseURL)
			b.WriteString("\n      auth:\n        bearer:\n          token_env: WORKLEDGER_TEST_JIRA_DATA_TOKEN\n")
		}
	}

	if err := os.WriteFile(filepath.Join(configDir, "config.yaml"), []byte(b.String()), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

func writeConfigWithUTCAndAllStatusFamilies(t *testing.T, jiraCloudURL, jiraDataURL string) {
	t.Helper()
	setClockifyTestEnv(t)
	setJiraCloudTestEnv(t)
	setJiraDataTestEnv(t)

	home := os.Getenv("HOME")
	configDir := filepath.Join(home, ".config", "workledger")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}

	sqlitePath := filepath.Join(home, ".local", "share", "workledger", "worklogs.db")
	content := []byte("default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: " + sqlitePath + "\nworklogs:\n  minimum_duration_seconds: 900\nclockify:\n  workspace_id: ws-active\n  user_id: user-1\n  auth:\n    api_key_env: WORKLEDGER_TEST_CLOCKIFY_API_KEY\n\njira_cloud:\n  instances:\n    product:\n      base_url: " + jiraCloudURL + "\n      auth:\n        email: user@example.com\n        token_env: WORKLEDGER_TEST_JIRA_CLOUD_TOKEN\n\njira_data_center:\n  instances:\n    internal:\n      base_url: " + jiraDataURL + "\n      auth:\n        bearer:\n          token_env: WORKLEDGER_TEST_JIRA_DATA_TOKEN\n")
	if err := os.WriteFile(filepath.Join(configDir, "config.yaml"), content, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

func writeConfigWithUTCAndBareTotalsAdapters(t *testing.T, jiraCloudInstances map[string]string, jiraDataInstances map[string]string, jiraCloudPrefixes map[string]string, jiraDataPrefixes map[string]string) {
	t.Helper()
	setClockifyTestEnv(t)
	if len(jiraCloudInstances) > 0 {
		setJiraCloudTestEnv(t)
	}
	if len(jiraDataInstances) > 0 {
		setJiraDataTestEnv(t)
	}

	home := os.Getenv("HOME")
	configDir := filepath.Join(home, ".config", "workledger")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}

	sqlitePath := filepath.Join(home, ".local", "share", "workledger", "worklogs.db")
	var b strings.Builder
	b.WriteString("default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: ")
	b.WriteString(sqlitePath)
	b.WriteString("\nworklogs:\n  minimum_duration_seconds: 900\nclockify:\n  workspace_id: ws-active\n  user_id: user-1\n  auth:\n    api_key_env: WORKLEDGER_TEST_CLOCKIFY_API_KEY\n")
	if len(jiraCloudInstances) > 0 {
		b.WriteString("\njira_cloud:\n  instances:\n")
		for name, baseURL := range jiraCloudInstances {
			b.WriteString("    ")
			b.WriteString(name)
			b.WriteString(":\n      base_url: ")
			b.WriteString(baseURL)
			b.WriteString("\n      auth:\n        email: user@example.com\n        token_env: WORKLEDGER_TEST_JIRA_CLOUD_TOKEN\n      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - ")
			b.WriteString(jiraCloudPrefixes[name])
			b.WriteString("\n")
		}
	}
	if len(jiraDataInstances) > 0 {
		b.WriteString("\njira_data_center:\n  instances:\n")
		for name, baseURL := range jiraDataInstances {
			b.WriteString("    ")
			b.WriteString(name)
			b.WriteString(":\n      base_url: ")
			b.WriteString(baseURL)
			b.WriteString("\n      auth:\n        bearer:\n          token_env: WORKLEDGER_TEST_JIRA_DATA_TOKEN\n      routing:\n        profiles:\n          default:\n            issue_prefixes:\n              - ")
			b.WriteString(jiraDataPrefixes[name])
			b.WriteString("\n")
		}
	}

	if err := os.WriteFile(filepath.Join(configDir, "config.yaml"), []byte(b.String()), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

func writeConfigWithUTCAndJiraData(t *testing.T, instances map[string]string, routing map[string]string) {
	t.Helper()
	setJiraDataTestEnv(t)

	home := os.Getenv("HOME")
	configDir := filepath.Join(home, ".config", "workledger")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}

	sqlitePath := filepath.Join(home, ".local", "share", "workledger", "worklogs.db")
	var b strings.Builder
	b.WriteString("default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: ")
	b.WriteString(sqlitePath)
	b.WriteString("\nworklogs:\n  minimum_duration_seconds: 900\njira_data_center:\n  instances:\n")
	for name, baseURL := range instances {
		b.WriteString("    ")
		b.WriteString(name)
		b.WriteString(":\n      base_url: ")
		b.WriteString(baseURL)
		b.WriteString("\n      auth:\n        bearer:\n          token_env: WORKLEDGER_TEST_JIRA_DATA_TOKEN\n")
		if block, ok := routing[name]; ok {
			b.WriteString(block)
		}
	}
	if err := os.WriteFile(filepath.Join(configDir, "config.yaml"), []byte(b.String()), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

func writeConfigWithUTCAndJiraCloud(t *testing.T, instances map[string]string, routing map[string]string) {
	t.Helper()
	setJiraCloudTestEnv(t)

	home := os.Getenv("HOME")
	configDir := filepath.Join(home, ".config", "workledger")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}

	sqlitePath := filepath.Join(home, ".local", "share", "workledger", "worklogs.db")
	var b strings.Builder
	b.WriteString("default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: ")
	b.WriteString(sqlitePath)
	b.WriteString("\nworklogs:\n  minimum_duration_seconds: 900\njira_cloud:\n  instances:\n")
	for name, baseURL := range instances {
		b.WriteString("    ")
		b.WriteString(name)
		b.WriteString(":\n      base_url: ")
		b.WriteString(baseURL)
		b.WriteString("\n      auth:\n        email: user@example.com\n        token_env: WORKLEDGER_TEST_JIRA_CLOUD_TOKEN\n")
		if block, ok := routing[name]; ok {
			b.WriteString(block)
		}
	}
	if err := os.WriteFile(filepath.Join(configDir, "config.yaml"), []byte(b.String()), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

func writeConfigWithUTCAndJiraCloudAndJiraData(t *testing.T, jiraCloudInstances, jiraDataInstances map[string]string, jiraCloudRouting, jiraDataRouting map[string]string) {
	t.Helper()
	setJiraCloudTestEnv(t)
	setJiraDataTestEnv(t)

	home := os.Getenv("HOME")
	configDir := filepath.Join(home, ".config", "workledger")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}

	sqlitePath := filepath.Join(home, ".local", "share", "workledger", "worklogs.db")
	var b strings.Builder
	b.WriteString("default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: ")
	b.WriteString(sqlitePath)
	b.WriteString("\nworklogs:\n  minimum_duration_seconds: 900\njira_cloud:\n  instances:\n")
	for name, baseURL := range jiraCloudInstances {
		b.WriteString("    ")
		b.WriteString(name)
		b.WriteString(":\n      base_url: ")
		b.WriteString(baseURL)
		b.WriteString("\n      auth:\n        email: user@example.com\n        token_env: WORKLEDGER_TEST_JIRA_CLOUD_TOKEN\n")
		if block, ok := jiraCloudRouting[name]; ok {
			b.WriteString(block)
		}
	}
	b.WriteString("jira_data_center:\n  instances:\n")
	for name, baseURL := range jiraDataInstances {
		b.WriteString("    ")
		b.WriteString(name)
		b.WriteString(":\n      base_url: ")
		b.WriteString(baseURL)
		b.WriteString("\n      auth:\n        bearer:\n          token_env: WORKLEDGER_TEST_JIRA_DATA_TOKEN\n")
		if block, ok := jiraDataRouting[name]; ok {
			b.WriteString(block)
		}
	}
	if err := os.WriteFile(filepath.Join(configDir, "config.yaml"), []byte(b.String()), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

func writeBrokenClockifyConfig(t *testing.T) {
	t.Helper()
	setClockifyTestEnv(t)

	home := os.Getenv("HOME")
	configDir := filepath.Join(home, ".config", "workledger")
	sqlitePath := filepath.Join(home, ".local", "share", "workledger", "worklogs.db")
	content := []byte("default_output: table\nlocal_timezone: UTC\nstorage:\n  sqlite_path: " + sqlitePath + "\nworklogs:\n  minimum_duration_seconds: 900\nclockify:\n  workspace_id: ws-active\n  auth:\n    api_key_env: WORKLEDGER_TEST_CLOCKIFY_API_KEY\n")
	if err := os.WriteFile(filepath.Join(configDir, "config.yaml"), content, 0o600); err != nil {
		t.Fatalf("write broken config: %v", err)
	}
}

func newClockifyTestServer(t *testing.T) *httptest.Server {
	t.Helper()

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/user":
			_, _ = w.Write([]byte(`{"id":"user-1","activeWorkspace":"ws-active","defaultWorkspace":"ws-default"}`))
		case r.URL.Path == "/v1/workspaces/ws-active/user/user-1/time-entries":
			w.Header().Set("Last-Page", "true")
			_, _ = w.Write([]byte(`[
				{"id":"valid-1","description":"  Sync   docs ","tagIds":["tag-123"],"timeInterval":{"start":"2026-04-02T08:00:00Z","end":"2026-04-02T09:00:00Z"}},
				{"id":"missing-tag","description":"No issue","tagIds":["tag-misc"],"timeInterval":{"start":"2026-04-03T08:00:00Z","end":"2026-04-03T09:00:00Z"}},
				{"id":"ambiguous-tag","description":"Two issues","tagIds":["tag-123","tag-124"],"timeInterval":{"start":"2026-04-04T08:00:00Z","end":"2026-04-04T09:00:00Z"}},
				{"id":"running","description":"Running","tagIds":["tag-999"],"timeInterval":{"start":"2026-04-05T08:00:00Z","end":""}}
			]`))
		case r.URL.Path == "/v1/workspaces/ws-active/tags":
			w.Header().Set("Last-Page", "true")
			_, _ = w.Write([]byte(`[
				{"id":"tag-123","name":"AAPP-123"},
				{"id":"tag-124","name":"AAPP-124"},
				{"id":"tag-999","name":"AAPP-999"},
				{"id":"tag-misc","name":"misc"}
			]`))
		case r.URL.Path == "/v1/workspaces/ws-active/projects":
			w.Header().Set("Last-Page", "true")
			_, _ = w.Write([]byte(`[{"id":"proj-1","name":"App Project"}]`))
		default:
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
	}))
}

func newJiraDataTotalsTestServer(t *testing.T, issues map[string][]string) *httptest.Server {
	t.Helper()

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/rest/api/2/myself":
			_, _ = w.Write([]byte(`{"name":"user-1","key":"user-1","displayName":"User One"}`))
		case r.URL.Path == "/rest/api/2/search":
			items := make([]string, 0, len(issues))
			for issueKey := range issues {
				items = append(items, `{"id":"`+issueKey+`","key":"`+issueKey+`"}`)
			}
			_, _ = w.Write([]byte(`{"startAt":0,"maxResults":100,"total":` + strconv.Itoa(len(items)) + `,"issues":[` + strings.Join(items, ",") + `]}`))
		case strings.HasPrefix(r.URL.Path, "/rest/api/2/issue/") && strings.HasSuffix(r.URL.Path, "/worklog"):
			parts := strings.Split(r.URL.Path, "/")
			if len(parts) < 7 {
				t.Fatalf("unexpected jira worklog path %s", r.URL.Path)
			}
			issueKey := parts[5]
			worklogs, ok := issues[issueKey]
			if !ok {
				t.Fatalf("unexpected issue key %s", issueKey)
			}
			_, _ = w.Write([]byte(`{"startAt":0,"maxResults":100,"total":` + strconv.Itoa(len(worklogs)) + `,"worklogs":[` + strings.Join(worklogs, ",") + `]}`))
		default:
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
	}))
}

func newJiraDataIssueMetadataTestServer(t *testing.T, estimates map[string]*int64) *httptest.Server {
	t.Helper()

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/rest/api/2/issue/") && r.Method == http.MethodGet:
			parts := strings.Split(r.URL.Path, "/")
			if len(parts) < 6 {
				t.Fatalf("unexpected jira issue path %s", r.URL.Path)
			}
			issueKey := parts[5]
			estimate, ok := estimates[issueKey]
			if !ok {
				http.NotFound(w, r)
				return
			}
			if estimate == nil {
				_, _ = w.Write([]byte(`{"id":"` + issueKey + `","key":"` + issueKey + `","fields":{"timetracking":null}}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":"` + issueKey + `","key":"` + issueKey + `","fields":{"timetracking":{"originalEstimateSeconds":` + strconv.FormatInt(*estimate, 10) + `}}}`))
		default:
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
	}))
}

func newJiraCloudIssueMetadataTestServer(t *testing.T, estimates map[string]*int64) *httptest.Server {
	t.Helper()

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/rest/api/3/issue/") && r.Method == http.MethodGet:
			parts := strings.Split(r.URL.Path, "/")
			if len(parts) < 6 {
				t.Fatalf("unexpected jira cloud issue path %s", r.URL.Path)
			}
			issueKey := parts[5]
			estimate, ok := estimates[issueKey]
			if !ok {
				http.NotFound(w, r)
				return
			}
			if estimate == nil {
				_, _ = w.Write([]byte(`{"id":"` + issueKey + `","key":"` + issueKey + `","fields":{"timetracking":null}}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":"` + issueKey + `","key":"` + issueKey + `","fields":{"timetracking":{"originalEstimateSeconds":` + strconv.FormatInt(*estimate, 10) + `}}}`))
		default:
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
	}))
}

func newJiraCloudTestServer(t *testing.T, issues map[string][]string) *httptest.Server {
	t.Helper()

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/rest/api/3/myself":
			_, _ = w.Write([]byte(`{"accountId":"user-1","displayName":"User One"}`))
		case r.URL.Path == "/rest/api/3/search/jql":
			items := make([]string, 0, len(issues))
			for issueKey := range issues {
				items = append(items, `{"id":"`+issueKey+`","key":"`+issueKey+`"}`)
			}
			_, _ = w.Write([]byte(`{"isLast":true,"issues":[` + strings.Join(items, ",") + `]}`))
		case strings.HasPrefix(r.URL.Path, "/rest/api/3/issue/") && r.Method == http.MethodGet && !strings.HasSuffix(r.URL.Path, "/worklog"):
			parts := strings.Split(r.URL.Path, "/")
			if len(parts) < 6 {
				t.Fatalf("unexpected jira cloud issue path %s", r.URL.Path)
			}
			issueRef := parts[5]
			_, _ = w.Write([]byte(`{"id":"` + issueRef + `","key":"` + issueRef + `"}`))
		case strings.HasPrefix(r.URL.Path, "/rest/api/3/issue/") && strings.HasSuffix(r.URL.Path, "/worklog") && r.Method == http.MethodGet:
			parts := strings.Split(r.URL.Path, "/")
			if len(parts) < 7 {
				t.Fatalf("unexpected jira cloud worklog path %s", r.URL.Path)
			}
			issueKey := parts[5]
			worklogs, ok := issues[issueKey]
			if !ok {
				worklogs = []string{}
			}
			_, _ = w.Write([]byte(`{"startAt":0,"maxResults":100,"total":` + strconv.Itoa(len(worklogs)) + `,"worklogs":[` + strings.Join(worklogs, ",") + `]}`))
		case strings.HasPrefix(r.URL.Path, "/rest/api/3/issue/") && strings.HasSuffix(r.URL.Path, "/worklog") && r.Method == http.MethodPost:
			parts := strings.Split(r.URL.Path, "/")
			issueKey := parts[5]
			var entry map[string]any
			if err := json.NewDecoder(r.Body).Decode(&entry); err != nil {
				t.Fatal(err)
			}
			entry["id"] = "created-1"
			entry["author"] = map[string]any{"accountId": "user-1"}
			encoded, err := json.Marshal(entry)
			if err != nil {
				t.Fatal(err)
			}
			issues[issueKey] = append(issues[issueKey], string(encoded))
			_, _ = w.Write(encoded)
		case strings.Contains(r.URL.Path, "/worklog/") && r.Method == http.MethodDelete:
			_, _ = w.Write([]byte(`{}`))
		default:
			t.Fatalf("unexpected request path %s", r.URL.Path)
		}
	}))
}

func assertIssueMetadataTableExists(t *testing.T) {
	t.Helper()

	db := openTestDB(t)
	defer db.Close()

	var name string
	if err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='issue_metadata'`).Scan(&name); err != nil {
		t.Fatalf("issue_metadata table missing: %v", err)
	}
}

func seedIssueMetadata(t *testing.T, issueKey string, maxEstimateSeconds *int64) {
	t.Helper()

	db := openTestDB(t)
	defer db.Close()

	if _, err := db.Exec(
		`INSERT INTO issue_metadata(issue_key, max_estimate_seconds, source_adapter_family, source_adapter_instance, refreshed_at) VALUES(?, ?, ?, ?, ?)`,
		issueKey,
		maxEstimateSeconds,
		"jira-cloud",
		"product",
		time.Now().UTC().Format(time.RFC3339),
	); err != nil {
		t.Fatalf("seed issue_metadata: %v", err)
	}
}

type savedAttemptSeed struct {
	state     string
	createdAt string
}

type savedPlanItemSeed struct {
	itemID      string
	direction   string
	adapter     string
	target      string
	action      string
	payloadJSON string
	attempts    []savedAttemptSeed
}

type savedPlanSeed struct {
	planID      string
	fingerprint string
	itemID      string
	direction   string
	adapter     string
	target      string
	action      string
	payloadJSON string
	attempts    []savedAttemptSeed
	items       []savedPlanItemSeed
	createdAt   string
}

type trashSeed struct {
	id               string
	storageScope     string
	sourceWorklogID  string
	issueKey         string
	startedAtUTC     string
	durationSeconds  int
	description      string
	trashedAt        string
	reasonCode       string
	reasonDetail     string
	planDirection    string
	originPlanID     string
	originPlanItemID string
	adapterFamily    string
	adapterInstance  string
}

func seedSavedPlan(t *testing.T, seed savedPlanSeed) {
	t.Helper()

	items := seed.items
	if len(items) == 0 {
		items = []savedPlanItemSeed{{
			itemID:      seed.itemID,
			direction:   seed.direction,
			adapter:     seed.adapter,
			target:      seed.target,
			action:      seed.action,
			payloadJSON: seed.payloadJSON,
			attempts:    seed.attempts,
		}}
	}

	db := openTestDB(t)
	defer db.Close()

	createdAt := seed.createdAt
	if createdAt == "" {
		createdAt = "2026-05-02T12:00:00Z"
	}

	if _, err := db.Exec(
		`INSERT INTO saved_plans(id, plan_direction, adapter_family, config_fingerprint, window_from_utc, window_to_utc, created_at, aggregate_status, applied_at) VALUES(?, ?, ?, ?, ?, ?, ?, ?, NULL)`,
		seed.planID, items[0].direction, items[0].adapter, seed.fingerprint, "2026-05-01T00:00:00Z", "2026-05-01T23:59:59Z", createdAt, "ready",
	); err != nil {
		t.Fatalf("seed saved plan: %v", err)
	}

	for _, item := range items {
		if _, err := db.Exec(
			`INSERT INTO saved_plan_items(
				id, plan_id, issue_key, plan_direction, target_adapter_family, target_adapter_instance, target_issue, route_profile,
				window_from_utc, window_to_utc, plan_status, planned_action, comparison_status, reason_code, reason_detail,
				payload_json, inspection_summary_json, delivery_key, content_hash, local_row_count, local_total_seconds,
				remote_row_count, remote_total_seconds
			) VALUES(?, ?, ?, ?, ?, '', ?, NULL, ?, ?, 'ready', ?, 'remote_diff', 'remote_diff', 'seeded', ?, '{}', ?, 'hash', 1, 3600, 0, 0)`,
			item.itemID, seed.planID, item.target, item.direction, item.adapter, item.target,
			"2026-05-01T00:00:00Z", "2026-05-01T23:59:59Z", item.action, item.payloadJSON, item.itemID+"-delivery",
		); err != nil {
			t.Fatalf("seed saved plan item: %v", err)
		}
		for i, attempt := range item.attempts {
			if _, err := db.Exec(
				`INSERT INTO delivery_attempts(id, plan_id, plan_item_id, attempt_state, message, created_at) VALUES(?, ?, ?, ?, ?, ?)`,
				item.itemID+"-attempt-"+strconv.Itoa(i), seed.planID, item.itemID, attempt.state, attempt.state, attempt.createdAt,
			); err != nil {
				t.Fatalf("seed delivery attempt: %v", err)
			}
		}
	}
}

func seedTrashRecord(t *testing.T, seed trashSeed) {
	t.Helper()

	db := openTestDB(t)
	defer db.Close()

	if _, err := db.Exec(
		`INSERT INTO trashed_worklogs(id, storage_scope, source_worklog_id, issue_key, started_at_utc, duration_seconds, description, trashed_at, reason_code, reason_detail, plan_direction, origin_plan_id, origin_plan_item_id, adapter_family, adapter_instance) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		seed.id,
		seed.storageScope,
		emptyToNil(seed.sourceWorklogID),
		seed.issueKey,
		seed.startedAtUTC,
		seed.durationSeconds,
		seed.description,
		seed.trashedAt,
		seed.reasonCode,
		seed.reasonDetail,
		seed.planDirection,
		emptyToNil(seed.originPlanID),
		emptyToNil(seed.originPlanItemID),
		emptyToNil(seed.adapterFamily),
		emptyToNil(seed.adapterInstance),
	); err != nil {
		t.Fatalf("seed trash record: %v", err)
	}
}

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()

	path := filepath.Join(os.Getenv("HOME"), ".local", "share", "workledger", "worklogs.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	return db
}

func countActiveCLIWorklogs(t *testing.T) int {
	t.Helper()

	db := openTestDB(t)
	defer db.Close()

	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM worklogs`).Scan(&count); err != nil {
		t.Fatalf("count worklogs: %v", err)
	}
	return count
}

func countSavedPlans(t *testing.T) int {
	t.Helper()

	db := openTestDB(t)
	defer db.Close()

	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM saved_plans`).Scan(&count); err != nil {
		t.Fatalf("count saved plans: %v", err)
	}
	return count
}

func int64Ptr(value int64) *int64 {
	return &value
}
