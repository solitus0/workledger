# Workledger setup command reference

Use only for onboarding, configuration, routing checks, and diagnostics.

## Core commands

```text
workledger init
workledger config
workledger status check
```

`workledger config` validates the effective config. `workledger status` reports local readiness and `workledger status check` also probes storage writability and tracker connectivity.

Clockify is optional. Status diagnostics report Clockify project-mapping warnings only when an active `clockify` configuration block exists. Jira routing without Clockify configured does not require Clockify mappings.

## Shell completion

Workledger generates completion scripts for Bash, Zsh, Fish, and PowerShell. Completion generation writes to stdout and does not require valid config or initialized SQLite storage.

For Zsh, install the script and initialize its completion directory before `compinit`:

```zsh
mkdir -p ~/.zfunc
workledger completion zsh > ~/.zfunc/_workledger
```

```zsh
fpath=(~/.zfunc $fpath)
autoload -Uz compinit
compinit
```

For Bash, load completion in the current session:

```bash
source <(workledger completion bash)
```

Add that command to the user's Bash startup file when persistent completion is wanted.

For Fish, install the script in the standard user completion directory:

```fish
mkdir -p ~/.config/fish/completions
workledger completion fish > ~/.config/fish/completions/workledger.fish
```

Regenerate installed scripts after upgrading to a release that changes commands or flags.

## Adapter setup

### Jira Cloud

```text
workledger jira-cloud add main --base-url https://example.atlassian.net --email user@example.com --token-env JIRA_TOKEN --issue-prefix PROJ
```

Use for Atlassian Cloud with email + API token.

`--issue-prefix` is required for routing. It is the project key before the dash in a Jira issue key: `PROJ` for `PROJ-123`. It tells Workledger that issues beginning with `PROJ-` belong to the `main` Jira instance, so later reads, totals, and sync plans can select the correct Jira destination. It does not filter anything during setup and is not a display label.

If one instance handles several Jira projects, repeat the flag:

```text
workledger jira-cloud add main --base-url https://example.atlassian.net --email user@example.com --token-env JIRA_TOKEN --issue-prefix PROJ --issue-prefix APP
```

### Jira Data Center

```text
workledger jira-data-center add dc --base-url https://jira.example.com --token-env JIRA_DC_TOKEN --issue-prefix OPS
```

Use for self-hosted Jira with token auth and no Cloud email/API-token pairing.

The same routing rule applies: `--issue-prefix OPS` tells Workledger that issue keys such as `OPS-42` belong to the `dc` Jira instance. Repeat `--issue-prefix` for every Jira project owned by that instance.

### Clockify

```text
workledger clockify setup --workspace-id <workspace-id> --user-id <user-id> --api-key-env CLOCKIFY_API_KEY --project-map PROJ=Engineering
```

Validate project mappings before any push workflow.

## Environment variables

Use placeholders, never real token values:

```text
export JIRA_TOKEN=...
export JIRA_DC_TOKEN=...
export CLOCKIFY_API_KEY=...
```

## Routing checks

```text
workledger routing list
workledger routing explain PROJ-123
workledger clockify mappings validate
```

Use a real issue key for `route explain` when possible.

After Jira setup, explain the expected result in plain language and verify it:

```text
workledger routing explain PROJ-123
```

The result should identify the Jira family and instance configured with `--issue-prefix PROJ`. If it is unmatched, add the missing project prefix to the correct instance. If it is ambiguous, remove the duplicate ownership rather than guessing which instance should receive worklogs.

## Initial remote pull

After `workledger status check` succeeds, make the first reconciliation action a pull covering every intended remote source and the complete window of the first push:

```text
workledger plan pull --from <earliest-date-to-preserve> --to <end-of-first-push-window>
workledger plan show <plan-id>
workledger plan apply <plan-id>
```

Omit `--adapter` and `--instance` to select every configured reconcile-capable target. If the user intentionally wants only some sources, repeat the bootstrap pull for every source that a later push will target.

The reconcile command only creates a saved plan. Review and apply that pull plan so existing remote worklogs become canonical local rows before any push. Treat a no-plan result as complete only when no intended target was skipped or failed. If a saved plan contains `check_failed` scopes, or output reports skipped targets, resolve those sources and repeat the pull before pushing.

The pull window must contain the whole intended push window. Otherwise, push reconciliation can classify remote-only worklogs as cleanup and delete them. Pull and apply any newly introduced date window before a later push expands beyond the initial import range.

## Troubleshooting map

| Symptom | Layer | First command |
| --- | --- | --- |
| Config exists but setup seems ignored | config | `workledger config` |
| Missing token error | env | `workledger status check` |
| Issue prefix routes incorrectly | routing | `workledger routing explain PROJ-123` |
| Clockify project not selected | routing | `workledger clockify mappings validate` |
| SQLite/local DB write failure | storage | `workledger status check` |
| Auth or API failure | connectivity | `workledger status check` |

## Boundary

After onboarding succeeds and the initial pull has been applied for the intended first-push window, hand off to the worklog workflow for entries, totals, metadata, reconcile plans, or sync.
