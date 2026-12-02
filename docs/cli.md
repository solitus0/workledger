# CLI reference

[Documentation](README.md) · [Daily workflows](usage.md)

The CLI is Workledger’s primary interface for people, agents, and scripts. Use JSON output, previews on supported mutations, and batch payloads for automation. The [optional TUI](keybindings.md) provides interactive review of the same local ledger.

Run `workledger --help` for command groups and `workledger <command> --help` for exact flags and examples. Bare `workledger` displays help. Use `workledger version` or `--version` to inspect the installed version. `-h` shows concise usage. Run `workledger help worklogs add --json` to inspect the flags and examples programmatically. View the manual with `workledger help worklogs add --man | man -l -`.

## Dates and local time

Use one date selector per command, or the explicit inclusive `--from`/`--to` pair when supported.

| Selector | Window |
| --- | --- |
| `--today`, `--yesterday`, `--tomorrow` | One local day |
| `--mon` through `--sun` | One day in the current local Monday–Sunday week |
| `--current-week`, `--last-week` | Current or previous local Monday–Sunday week |
| `--current-month`, `--last-month` | Current or previous local calendar month |
| `--from <date> --to <date>` | Explicit inclusive local date range |
| `--week-offset <n>` | Shift a weekday selector by whole weeks; valid only with `--mon` through `--sun` |

Dates accept `YYYY-MM-DD`, `today`, `yesterday`, `tomorrow`, `mon` through `sun`, and signed day offsets such as `+2d` or `-3d`.

Date windows skip calendar dates that never occurred in the configured timezone, including at a range endpoint. A window that contains no local dates returns an error.

Lists and date-filtered worklog mutations use the actual local dates even when a historical clock rollback splits them. If a rollback splits a window for `plan reconcile` or `totals`, the command suggests a range that includes the intervening dates.

For split date filters, JSON reports the exact ranges in `filters.effective.date_spans` alongside the outer `from` and `to` limits. Each span has UTC `from_inclusive` and `to_exclusive` bounds. An open endpoint is `null`.

Local start timestamps use those date forms followed by `THH:MM`, for example `2026-11-03T09:00`, `todayT09:00`, or `monT09:00`. Weekdays resolve within the current local week. `--started-utc` uses RFC3339 UTC, such as `2026-11-03T07:00:00Z`.

## Daily schedules

`worklogs schedule show` and `worklogs schedule set` take a literal local `--date YYYY-MM-DD`. The [daily workflow](usage.md#override-a-daily-schedule) shows setting, clearing, and inheritance. Run `workledger init` after upgrading if status reports outdated storage.

In schedule JSON, `overrides` represents inheritance as `null`, explicit no lunch as `"none"`, a custom lunch as `"HH:MM-HH:MM"`, and quota in whole seconds. A read can return saved inputs and `issues` together if a configuration change makes the schedule invalid. On a clock-change date, each effective start, end, and lunch time must exist exactly once in the configured timezone.

`--clear-all` removes the saved override even when the inherited clocks are invalid on that date. The result still reports any inherited validation issues.

`worklogs context --json` exposes the command-wide defaults in `settings` and each date’s resolved values in `days[*].settings`. The per-day free slots and quota deltas use those resolved values. Explicit `--day-start`, `--day-end`, `--lunch`, and `--no-lunch` flags take precedence for that invocation of Context or automatic placement. If a date in the selected window has an invalid schedule, the command reports the date and field so you can repair it with `schedule set`.

## Batch worklogs

`worklogs apply` accepts a JSON object with an `adds` array. Supply exactly one of `started_at` or `started_at_utc` per entry:

```json
{
  "adds": [
    {
      "issue_key": "PROJ-123",
      "started_at": "2026-11-03T09:00",
      "duration_seconds": 3600,
      "description": "Implement retry handling",
      "metadata": {"codex": {"thread_ids": ["THREAD_ID"]}}
    }
  ]
}
```

```sh
workledger worklogs apply --file payload.json --preview --json
workledger worklogs apply --file payload.json --json
```

Use `--file -` (or `--stdin`) to read a payload from stdin. An explicit payload pipe works with `--no-input` and honors `--timeout`. Issue keys may be omitted for unassigned work. Issue metadata uses a separate JSON-array patch format described in [daily workflows](usage.md#issues-epics-and-effort-budgets).

## Local worklog metadata

Each worklog can store any JSON value. Metadata stays local and is preserved through edits, moves, and trash and restore. On upgrade, run `workledger init` to add the metadata columns to an existing database.

Use `--metadata JSON` or `--metadata-file PATH` with `worklogs add` and `worklogs update`. Use `-` as the metadata file path to read JSON from stdin. Prefer a file or stdin for private values. Setting metadata replaces the whole value. `--metadata null` stores JSON null and `--clear-metadata` unsets it. `update --preview` shows the before and after records without saving.

```sh
workledger worklogs add --started todayT09:00 --duration 20m --description 'Review changes' --metadata-file - --preview < metadata.json
workledger worklogs update <id> --clear-metadata --preview --json
workledger worklogs list --metadata-path /codex/thread_ids --metadata-value '"THREAD_ID"' --fields id,metadata --json
```

`--metadata-path` and `--metadata-value` work together on `list`, including with date or issue filters. Use a JSON Pointer for the path and an empty string for the root. The value must be a JSON scalar. It matches the selected value or an immediate member of an array at that path. Values match by type and numbers match by spelling, so `1` and `1.0` are distinct.

JSON add, update, and apply results include metadata when set. Use `--fields metadata` to include it in bulk list and search results. An unset value is omitted from JSON and a stored null appears as `null`. JSON planning context advertises support in `planning.payload_features`. Metadata-specific input errors use exit code `2` and stderr.

## Output and exit codes

Terminal stdout defaults to a table. Redirected stdout defaults to headerless tab-separated records. Plain worklog listing streams records in order and emits zero bytes when empty. Explicit formats are `--json`, `--plain`, and `--output table|json|plain`.

```sh
workledger worklogs list --today --json
workledger activity list --source tui --limit 20 --json
```

Stdout contains requested results. Stderr carries diagnostics and progress. JSON mode suppresses progress and emits one diagnostic object on failure. Commands that support `--fields` can select record fields; consult their help for allowed names. The interactive TUI accepts terminal display only. Shell completion emits raw scripts by default and wraps the script in a JSON object when explicitly requested with `--json`.

| Exit | Meaning |
| --- | --- |
| `0` | Success, including empty results |
| `1` | Runtime or upstream failure |
| `2` | Invalid usage or input |
| `3` | Authentication or permission failure |
| `4` | Requested resource absent |
| `5` | Conflict or failed precondition |
| `6` | Partial success |
| `130` | Interrupted or canceled |
| `143` | Terminated by SIGTERM |

A JSON error is written to stderr as `{"error":{"code":"…","exit_code":2,"message":"…","run":"…","retryable":false}}`. Completed results can remain on stdout after partial success. Existing JSON success envelopes and the legacy `--output json` spelling remain supported.

`--preview` (short `-n`) shows proposed changes. `--dry` remains accepted. Automatic placement and shift previews return a review token for `--if-match`, which detects a changed placement or selected worklog revisions. `--offline` blocks tracker access. Workledger sends no telemetry. It accepts `--no-telemetry` and honors `DO_NOT_TRACK`. `--timeout` sets a duration for context-aware work. Prompts require terminal stdin and stderr and are disabled in CI, JSON, or with `--no-input`. `--interactive` can opt in with terminal streams.

An interrupted plan can have committed scopes. JSON retains output for completed work and reports unfinished scopes in the stderr diagnostic. Saved-plan outcomes and uncertainty need the recovery flow in [synchronization](synchronization.md#handle-partial-results).
