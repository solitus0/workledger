# Functional Requirements

Status: Draft

Rule format:
- [ ] FUNC-000: Single auditable functional rule.

Placement rule:
- Add new requirements under the most specific existing group.
- Create a new group only when no existing group fits.
- Do not duplicate a rule across groups.

## Product Scope
- [ ] FUNC-001: Workledger shall ship as one agent-friendly local CLI binary named `workledger`, with an optional TUI for interactive use.
- [ ] FUNC-002: Workledger shall provide local configuration bootstrap, configuration validation, reusable worklog preset management, and canonical local worklog management from the CLI.
- [ ] FUNC-003: Workledger shall provide adapter status, totals comparison, issues, reconcile planning, plan review, plan apply, and plan retry command surfaces from the CLI.

## Root and Help
- [ ] FUNC-005: Bare `workledger` shall render root help to stdout and exit `0`.
- [ ] FUNC-006: `workledger -h` shall render root help to stdout and exit `0`.
- [ ] FUNC-007: `workledger --help` shall render root help to stdout and exit `0`.
- [ ] FUNC-008: `workledger help` shall render root help to stdout and exit `0`.
- [ ] FUNC-009: Every root, group, and leaf command shall accept `-h` and render concise command-specific help to stdout with exit code `0`.
- [ ] FUNC-010: Every root, group, and leaf command shall accept `--help` and render command-specific plain-text help to stdout with exit code `0`.
- [ ] FUNC-010a: Help for commands that accept date or time input shall name the accepted grammar for each relevant flag.
- [ ] FUNC-010b: Help for commands that accept date or time input shall include at least one concrete accepted example per command.
- [ ] FUNC-011: `workledger version` shall return the application version without requiring config presence.
- [ ] FUNC-012: `workledger --version` shall behave like `workledger version`.
- [ ] FUNC-013: `-v` shall request verbose diagnostics. `version` and `--version` shall report the version.
- [ ] FUNC-013a: Root help shall expose a Workledger-owned `completion` command.
- [ ] FUNC-013b: `workledger completion` shall generate scripts for Bash, Zsh, Fish, and PowerShell. Explicit JSON mode shall wrap the shell and script fields in an object.
- [ ] FUNC-013c: Completion script generation shall write the generated script to stdout and shall not require config or initialized SQLite storage.
- [ ] FUNC-013e: Shell completion shall suggest fixed CLI enum values plus locally known worklog IDs, plan IDs, issue keys, local epic names, configured adapter instances, and configured Jira route profiles where relevant, including IDs for `worklogs show` and configured instances for both `plan pull` and `plan push`.
- [ ] FUNC-013f: Missing or invalid local config or storage shall suppress only affected dynamic completion candidates without emitting an operator-facing error.
- [ ] FUNC-013g: Locally known issue-key completion shall use the durable local issue catalog; rank used keys by latest active worklog `created_at`, unused issues by latest local update or cache refresh, and ties by issue key.

## CLI Conventions
- [ ] FUNC-CLI-01: Commands that return records shall accept `--json`, `--plain`, and `--output` with deterministic handling of mutually exclusive format selectors.
- [ ] FUNC-CLI-02: Mutations that offer previews shall use `--preview` and accept the previous `--dry` spelling for compatibility.
- [ ] FUNC-CLI-03: Required-input prompts shall use stderr and require terminals on stdin and stderr. CI, `--no-input`, and JSON shall suppress prompts by default. Explicit payload pipes remain available.
- [ ] FUNC-CLI-04: `workledger help <command> --json` shall describe command paths, examples, flags, and visible children. Full help shall include command examples and a versioned documentation link.
- [ ] FUNC-CLI-05: `--offline` shall reject actions that require remote access before requests or mutations.
- [ ] FUNC-CLI-06: Permanent preset deletion shall require terminal confirmation or `--yes`.
- [ ] FUNC-CLI-07: Push apply and retry shall require `--confirm <plan-id>` for selected execution groups that can delete records. Human output shall identify the scope and reviewed deletions before execution.
- [ ] FUNC-CLI-08: Missing worklog duration and description shall prompt only in an eligible terminal. A duration shall always come from the operator.
- [ ] FUNC-CLI-09: `issues apply --preview` shall show existing and proposed local fields. Automatic booking and relative shifts shall have an explicit replay guard for callers retrying the same request.
- [ ] FUNC-CLI-10: `workledger help <command> --man` shall render a manual page from the same command definition as text and JSON help.
- [ ] FUNC-CLI-11: Explicit payload reads from stdin shall honor interruption and `--timeout`. Invalid or missing batch input shall fail before provisioning the ledger.
- [ ] FUNC-CLI-12: Single-worklog deletion shall support a read-only preview showing the complete row. A declined terminal confirmation for permanent deletion shall leave the target intact and report cancellation.

## Workspace Bootstrap
- [ ] FUNC-014: `workledger init` shall prepare the local config path.
- [ ] FUNC-015: `workledger init` shall create the config directory when it is missing.
- [ ] FUNC-016: `workledger init` shall write a starter YAML config when the config file does not already exist.
- [ ] FUNC-017: `workledger init` shall succeed as a no-op when a valid config file already exists.
- [ ] FUNC-018: `workledger init` table output shall explicitly say when a valid config file already existed and was reused.
- [ ] FUNC-019: `workledger init` shall fail clearly when the existing config file is invalid.
- [ ] FUNC-020: `workledger init` shall write the active local base config plus a full commented adapter reference scaffold.
- [ ] FUNC-021: `workledger init` shall leave output selection to the effective config and stdout terminal defaults.
- [ ] FUNC-022: A new starter config shall leave the local timezone unset so commands use the system timezone unless an operator overrides it.
- [ ] FUNC-023: A new starter config shall use the platform state directory for the ledger.
- [ ] FUNC-024: `workledger init` shall bootstrap `worklogs.minimum_duration_seconds: 900`, `worklogs.daily_minimum_quota_seconds: 28800`, `worklogs.day_start: 08:00`, `worklogs.day_end: 17:00`, and `worklogs.daily_lunch: 12:00-12:45` in a new starter config, with comments that `daily_minimum_quota_seconds` is for `workledger worklogs context` and that `day_start`, `day_end`, and `daily_lunch` are for context analysis and automatic worklog placement.
- [ ] FUNC-025: `workledger init` shall write commented adapter reference scaffolds for `clockify`, `jira_cloud`, and `jira_data_center`.
- [ ] FUNC-026: The commented Clockify reference scaffold shall include a `project_mapping` example.
- [ ] FUNC-027: The commented Jira Cloud reference scaffold shall include `pull.exclude_issues` and a non-default reporting route profile example.
- [ ] FUNC-028: The commented Jira Data Center reference scaffold shall include `pull.exclude_issues` and a non-default reporting route profile example.
- [ ] FUNC-029: `workledger init` shall create the SQLite parent directory for the validated configured `storage.sqlite_path` when it is missing.
- [ ] FUNC-030: `workledger init` shall create the SQLite file when the database does not exist.
- [ ] FUNC-031: `workledger init` shall initialize the full empty local schema when the database does not exist.
- [ ] FUNC-032: `workledger init` shall leave an existing compatible SQLite file unchanged.
- [ ] FUNC-033: `workledger init` shall repair an existing SQLite file when required local tables are missing, shall migrate legacy saved-plan item lifecycle results into delivery attempts before removing the legacy lifecycle columns, and shall preserve table rows when rebuilding explicit indexes after a single missing final database page is referenced exclusively by those indexes.
- [ ] FUNC-034: `workledger init` shall fail clearly when an existing SQLite file is incompatible, has table or auto-index corruption, or otherwise cannot be repaired without guessing at persisted data, identifying local storage corruption or incompatibility, naming the configured `storage.sqlite_path`, and telling the operator to inspect, replace, or restore the SQLite file before rerunning init.
- [ ] FUNC-035: `workledger init` shall attempt SQLite path provisioning and schema bootstrap from configured `storage.sqlite_path` even when a valid config file already exists.
- [ ] FUNC-036: `workledger init` shall support `table` output.
- [ ] FUNC-037: `workledger init` shall support `json` output.
- [ ] FUNC-037a: Read commands and previews shall never create or repair SQLite storage.
- [ ] FUNC-037b: When the default ledger is absent, local reads and previews shall operate on an empty ledger and the first local write may provision it. An explicitly configured missing ledger shall require `workledger init`.
- [ ] FUNC-037c: Ordinary commands shall fail clearly before feature SQL runs when the configured SQLite schema is outdated or mismatched, telling the operator to run `workledger init` to repair it.
- [ ] FUNC-037d: Ordinary commands shall reject saved-plan schemas that still contain legacy item-level `applied_state`, `applied_at`, or `apply_message` columns until `workledger init` migrates them.

## Configuration Commands
- [ ] FUNC-038: `workledger config` shall validate the effective local config before rendering configuration details.
- [ ] FUNC-039: `workledger config` shall support `table` output.
- [ ] FUNC-040: `workledger config` shall support `json` output.
- [ ] FUNC-041: `workledger config` shall report config path, effective settings, configured-adapter counts, env-var counts, routing counts, reporting-target counts, and Clockify mapping counts.
- [ ] FUNC-042: `workledger config` shall expose the effective `day_start`, `day_end`, and `daily_lunch` settings in table and JSON output.
- [ ] FUNC-043: `workledger config` shall return a JSON error payload with all discovered validation errors on failure in JSON output.
- [ ] FUNC-044: `workledger setup jira-cloud` shall append one Jira Cloud instance block to an existing valid local config.
- [ ] FUNC-045: `workledger setup jira-cloud` shall accept `--instance`, `--base-url`, `--email`, `--token-env`, and repeated `--issue-prefix`.
- [ ] FUNC-045a: Jira Cloud and Jira Data Center setup shall require at least one `--issue-prefix`, where each value is the project-key portion before the dash in an issue key, such as `PROJ` in `PROJ-123`.
- [ ] FUNC-045b: Jira setup documentation and command help shall explain in plain language that `--issue-prefix` creates the default routing rule used to decide which configured Jira instance owns an issue; it is not a setup-time filter or display label.
- [ ] FUNC-045c: Jira Cloud setup shall write every `--issue-prefix` value to `jira_cloud.instances.<instance>.routing.profiles.default.issue_prefixes`.
- [ ] FUNC-046: `workledger setup jira-cloud` shall fail when the target instance name already exists.
- [ ] FUNC-047: Jira Cloud setup shall send the token environment-variable hint to stderr.
- [ ] FUNC-048: Jira Cloud setup shall send the `workledger status check` hint to stderr.
- [ ] FUNC-049: `workledger setup jira-data-center` shall append one Jira Data Center instance block to an existing valid local config.
- [ ] FUNC-050: `workledger setup jira-data-center` shall accept `--instance`, `--base-url`, `--token-env`, and repeated `--issue-prefix`.
- [ ] FUNC-051: `workledger setup jira-data-center` shall write `jira_data_center.instances.<instance>.auth.bearer.token_env`.
- [ ] FUNC-052: `workledger setup jira-data-center` shall write `jira_data_center.instances.<instance>.routing.profiles.default.issue_prefixes`.
- [ ] FUNC-053: Jira Data Center setup shall send the token environment-variable hint to stderr.
- [ ] FUNC-054: Jira Data Center setup shall send the `workledger status check` hint to stderr.
- [ ] FUNC-055: `workledger setup clockify` shall append one active Clockify block to an existing valid local config.
- [ ] FUNC-056: `workledger setup clockify` shall accept `--workspace-id`, `--user-id`, `--api-key-env`, and repeated `--project-map PREFIX=PROJECT`.
- [ ] FUNC-057: `workledger setup clockify` shall default `--api-key-env` to `CLOCKIFY_API_KEY`.
- [ ] FUNC-058: `workledger setup clockify` shall fail when an active `clockify` block already exists.
- [ ] FUNC-059: `workledger setup clockify` shall write `clockify.auth.api_key_env`.
- [ ] FUNC-060: `workledger setup clockify` may write `clockify.project_mapping.issue_prefixes`.
- [ ] FUNC-061: `workledger status` shall report local config, storage, environment, and routing state without contacting services or writing to disk.
- [ ] FUNC-061a: Status diagnostics shall emit Clockify project-mapping warnings only when an active `clockify` configuration block exists.
- [ ] FUNC-070a: `workledger status check` shall check local file and directory writability, including SQLite sidecar feasibility, and check configured adapters.
- [ ] FUNC-070b: Bare `workledger status` shall succeed with no config or ledger and describe the effective defaults and initialization state.

## Routing Commands
- [ ] FUNC-071: `workledger routing list` shall emit configured Jira routing inventory across all configured Jira families and instances.
- [ ] FUNC-072: Each `workledger routing list` output row shall include adapter family, instance name, route profile, mode, source prefix, and target issue when present.
- [ ] FUNC-073: `workledger route explain <issue-key>` shall inspect routing matches for one issue key across all configured Jira profiles.
- [ ] FUNC-074: `workledger route explain <issue-key>` shall report all ownership matches without guessing.
- [ ] FUNC-075: `workledger route explain <issue-key>` shall report all reporting-target matches without guessing.
- [ ] FUNC-076: `workledger route explain <issue-key>` shall report the effective Clockify project mapping resolution.
- [ ] FUNC-077: `workledger route explain <issue-key>` shall report default-project fallback when Clockify fallback is used.
- [ ] FUNC-078: `workledger route explain <issue-key>` shall return an explicit `owned`, `reporting`, `unmatched`, or `ambiguous` result.
- [ ] FUNC-079: `workledger clockify mappings validate` shall validate configured Clockify project mappings against local Jira routing and live Clockify projects.
- [ ] FUNC-080: `workledger clockify mappings validate` shall validate configured mapping prefixes against known Jira routing inventory.
- [ ] FUNC-081: `workledger clockify mappings validate` shall validate mapped project names against live Clockify projects in the configured workspace.

## Status Connectivity
- [ ] FUNC-082: `workledger status check` shall inspect every configured adapter family and configured adapter instance owned by each family.
- [ ] FUNC-083: `workledger status check` connectivity checks shall cover `clockify`, `jira-cloud`, and `jira-data-center`.
- [ ] FUNC-084: Clockify connectivity checks shall expose one implicit configured adapter instance named `clockify` at runtime without changing the YAML `clockify:` block shape.
- [ ] FUNC-087: `workledger status check` shall verify Clockify API reachability and credential acceptance when Clockify is configured.
- [ ] FUNC-088: `workledger status check` shall confirm the authenticated Clockify user `id` exactly matches configured `clockify.user_id`.
- [ ] FUNC-089: `workledger status check` shall confirm the configured `clockify.workspace_id` is visible through `activeWorkspace` or `defaultWorkspace`.
- [ ] FUNC-090: `workledger status check` shall confirm configured Clockify workspaces and configured Jira targets are readable.
- [ ] FUNC-091: `workledger status check` shall return no connectivity rows when no adapter families are configured.
- [ ] FUNC-092: `workledger status check` shall skip connectivity rows for adapter families with zero configured targets.

## Totals Commands
- [ ] FUNC-093: `workledger totals` shall compare canonical local booked time against every configured adapter target for one selected date window.
- [ ] FUNC-094: `workledger totals --adapter=clockify` shall compare canonical local booked time against Clockify remote booked time for one selected date window.
- [ ] FUNC-095: `workledger totals --adapter=jira-cloud` shall compare canonical local booked time against Jira Cloud remote booked time for one selected date window.
- [ ] FUNC-096: `workledger totals --adapter=jira-data-center` shall compare canonical local booked time against Jira Data Center remote booked time for one selected date window.
- [ ] FUNC-097: `workledger totals` shall default to today when a date window is omitted.
- [ ] FUNC-098: `workledger totals` shall support `--progress=auto|bar|plain|off`.
- [ ] FUNC-098a: `workledger totals --adapter=clockify --instance clockify` shall select the implicit configured Clockify instance.
- [ ] FUNC-099: `workledger totals --adapter=jira-cloud` shall require `--instance <name>` when more than one `jira_cloud` instance is configured.
- [ ] FUNC-100: `workledger totals --adapter=jira-data-center` shall require `--instance <name>` when more than one `jira_data_center` instance is configured.
- [ ] FUNC-101: `workledger totals --adapter=jira-cloud` shall discover candidate issues with `worklogAuthor = currentUser() AND worklogDate >= "<from>" AND worklogDate <= "<to>"`.
- [ ] FUNC-102: `workledger totals --adapter=jira-data-center` shall discover candidate issues with `worklogAuthor = currentUser() AND worklogDate >= "<from>" AND worklogDate <= "<to>"`.
- [ ] FUNC-102a: `workledger totals --route-profile <name>` shall be accepted with `--adapter=jira-cloud`, `--adapter=jira-data-center`, or `--instance <name>` when that instance resolves to exactly one configured Jira family.
- [ ] FUNC-102aa: `workledger totals --instance <name> --route-profile <name>` shall fail validation and require explicit `--adapter` when that instance name exists in both configured Jira families.
- [ ] FUNC-102b: `workledger totals --adapter=<jira-family> --route-profile <name>` shall limit totals scope to the selected route profile on the selected instance.
- [ ] FUNC-102c: `workledger totals --adapter=<jira-family> --route-profile <reporting-profile>` shall compare local source-prefix work matched by that profile against remote worklogs on that profile's configured `reporting_targets` issues.
- [ ] FUNC-103: `workledger totals --details` shall expand explicit single-result table output to include per-day rows.
- [ ] FUNC-104: `workledger totals --details` shall not change JSON output.

## Worklog Selectors
- [ ] FUNC-105: Date-window selectors shall support `--today`, `--yesterday`, `--tomorrow`, `--mon`, `--tue`, `--wed`, `--thu`, `--fri`, `--sat`, `--sun`, `--current-week`, `--last-week`, `--current-month`, `--last-month`, `--from`, and `--to`.
- [ ] FUNC-105a: Shared date-window selectors shall support `--week-offset <int>` only as a modifier for exactly one selected weekday selector from `--mon` through `--sun`.
- [ ] FUNC-106: Active-worklog selectors shall support `--issue`, `--issue-prefix`, `--today`, `--yesterday`, `--tomorrow`, `--mon`, `--tue`, `--wed`, `--thu`, `--fri`, `--sat`, `--sun`, `--current-week`, `--last-week`, `--current-month`, `--last-month`, `--from`, and `--to`.
- [ ] FUNC-107: Active-worklog selectors shall support at most one `--issue` filter value per invocation.
- [ ] FUNC-107a: Active-worklog selectors shall support at most one `--issue-prefix` filter value per invocation.
- [ ] FUNC-109: `--fields` shall accept a comma-separated ordered subset of the selected record shape.
- [ ] FUNC-110: Planning issue selectors shall allow repeated `--issue <KEY>` values.
- [ ] FUNC-111: Planning issue selectors shall preserve operator-supplied issue order.

## Worklog Listing
- [ ] FUNC-112: `workledger worklogs list` shall default to today. Epic, unassigned, and metadata filters without a time selector shall search all dates.
- [ ] FUNC-113: `workledger worklogs list` shall render active local worklogs within the selected time scope, excluding trash and additional remote rows.
- [ ] FUNC-115: `workledger worklogs list` shall support active-worklog selectors.
- [ ] FUNC-115a: `workledger worklogs list --epic <NAME>` shall match the exact trimmed, case-sensitive local epic name through each issue's current catalog membership, intersect with supplied issue, issue-prefix, and date selectors, and return an empty successful result for an unknown or unused epic. Blank or non-single-line names shall fail validation.
- [ ] FUNC-117: `workledger worklogs list` shall support the field selector.
- [ ] FUNC-118: `workledger worklogs list` shall return the full filtered result set without pagination.
- [ ] FUNC-119: `workledger worklogs list` shall expose active worklog JSON items using the default active-worklog record shape when `--fields` is not set.
- [ ] FUNC-119a: `worklogs list` shall accept a paired JSON Pointer and JSON scalar filter, alone or with existing selectors. The scalar shall match the value at the pointer or an immediate array member of that value. List and search shall expose metadata only when requested with `--fields metadata`.

- [ ] FUNC-115b: `worklogs list --unassigned` shall select only active empty-key records, intersect optional date selectors, order by UTC start then ID ascending, and reject issue, issue-prefix, and epic filters. JSON shall retain an empty `issue_key`; human output shall show `Unassigned`.

## Worklog Search
- [ ] FUNC-121: `workledger worklogs search <query>` shall require one positional `<query>` argument.
- [ ] FUNC-122: `workledger worklogs search <query>` shall search canonical stored normalized `description` values by partial, case-insensitive substring match.
- [ ] FUNC-123: `workledger worklogs search <query>` shall treat `<query>` as a literal substring rather than wildcard syntax.
- [ ] FUNC-124: `workledger worklogs search <query>` shall search active local worklogs across all stored dates.
- [ ] FUNC-126: `workledger worklogs search <query>` shall reuse active-worklog selectors.
- [ ] FUNC-128: `workledger worklogs search <query>` shall reuse the field selector.
- [ ] FUNC-129: `workledger worklogs search <query>` shall return the full filtered result set without pagination.
- [ ] FUNC-130: `workledger worklogs search <query>` shall return exit code `0` when zero matches are found.

## Worklog Creation
- [ ] FUNC-136: `workledger worklogs add` shall accept optional `--issue <KEY>`; omitted or empty keys shall create independent unassigned local worklogs, while supplied nonempty keys shall pass canonical validation.
- [ ] FUNC-137: `workledger worklogs add` shall fit by default unless an explicit start or legacy placement mode is supplied. `worklogs fit` and `worklogs fill` shall select the corresponding placement directly.
- [ ] FUNC-138: `workledger worklogs add` shall require `--duration <GoDuration>`.
- [ ] FUNC-139: `workledger worklogs add` shall require `--description <text>`.
- [ ] FUNC-140: `workledger worklogs add` shall accept description input through a flag.
- [ ] FUNC-141: `workledger worklogs add --force` shall allow the operator to bypass duplicate or overlap rejection explicitly.
- [ ] FUNC-141a: `workledger worklogs add --dry` shall validate and preview one would-be local worklog without writing it.
- [ ] FUNC-141b: `workledger worklogs add --dry` shall use the same normalization, duplicate validation, overlap validation, and `--force` behavior as executed `worklogs add`.
- [ ] FUNC-141c: `workledger worklogs add --fit` and `workledger worklogs add --fill` shall reuse the `worklogs context` date-window selectors and workday-analysis inputs: `--today`, `--yesterday`, `--tomorrow`, `--mon`, `--tue`, `--wed`, `--thu`, `--fri`, `--sat`, `--sun`, `--current-week`, `--last-week`, `--current-month`, `--last-month`, `--from`, `--to`, `--day-start`, `--day-end`, `--lunch`, and `--no-lunch`.
- [ ] FUNC-141d: `workledger worklogs add --fit` and `workledger worklogs add --fill` shall apply `--week-offset` with the same weekday-only validation and week-shift semantics as `worklogs context`.
- [ ] FUNC-141e: `workledger worklogs add --fit` and `workledger worklogs add --fill` without an explicit date selector shall search the current local day.
- [ ] FUNC-141f: `workledger worklogs add --fit` shall search selected dates in ascending order, choose the earliest continuous free slot that contains the full requested duration, and create exactly one worklog.
- [ ] FUNC-141g: `workledger worklogs add --fit` shall not split across lunch, occupied gaps, dates, or local midnight.
- [ ] FUNC-141h: `workledger worklogs add --fill` shall search selected dates and free slots in ascending order and allocate the exact requested duration across one or more created worklogs.
- [ ] FUNC-141i: `workledger worklogs add --fill` may split across lunch, occupied gaps, and selected dates, but shall not cross local midnight within any fragment.
- [ ] FUNC-141j: `workledger worklogs add --fit` and `workledger worklogs add --fill` shall respect `day_start`, lunch exclusion unless `--no-lunch` is supplied, and occupied active local worklogs.
- [ ] FUNC-141k: Without `--overtime`, `workledger worklogs add --fit` and `workledger worklogs add --fill` shall consider only free slots whose actual local start is strictly earlier than the effective `day_end`; an eligible record may extend past `day_end` but shall not cross local midnight.
- [ ] FUNC-141ka: Without `--overtime`, an automatic placement slot beginning at or after `day_end` shall be skipped in favor of the next selected date, and automatic placement shall never extend beyond the selected date window.
- [ ] FUNC-141kb: `workledger worklogs add --fit --overtime` and `workledger worklogs add --fill --overtime` shall ignore `day_end` as a candidate-start limit while preserving `day_start`, lunch exclusion, occupied-worklog, minimum-duration, selected-date, and local-midnight constraints.
- [ ] FUNC-141kc: `workledger worklogs add --overtime` shall require `--fit` or `--fill` and shall not classify or persist created records as overtime.
- [ ] FUNC-141l: `workledger worklogs add --fit` and `workledger worklogs add --fill` shall fail validation with `no free slot available in the current time window` when placement is impossible even with overtime placement eligibility.
- [ ] FUNC-141la: When automatic placement without `--overtime` fails but the same request would succeed with overtime placement eligibility, validation shall append `use --overtime to allow placement starting at or after day_end` to the no-slot error.
- [ ] FUNC-142: `workledger worklogs add` shall auto-generate the created worklog `id`.
- [ ] FUNC-143: `workledger worklogs add` shall return the created canonical worklog on success.
- [ ] FUNC-143a: manual `workledger worklogs add` success output shall keep the single-record contract.
- [ ] FUNC-143b: automatic `workledger worklogs add --fit` and `workledger worklogs add --fill` success output shall return one `records` item per created worklog.

## Worklog Update
- [ ] FUNC-144: `workledger worklogs update <id>` shall use patch-style flags `--issue`, `--started`, `--started-utc`, `--duration`, and `--description`; explicit `--issue ""` shall clear assignment while an omitted flag shall retain it.
- [ ] FUNC-145: `workledger worklogs update <id>` shall require at least one patch flag.
- [ ] FUNC-146: `workledger worklogs update <id>` shall reject an invocation that supplies both `--started` and `--started-utc`.
- [ ] FUNC-147: `workledger worklogs update <id>` shall validate the full resulting record after patching.
- [ ] FUNC-148: `workledger worklogs update <id>` shall succeed and return the canonical record when normalization makes the patch a semantic no-op.
- [ ] FUNC-149: `workledger worklogs update <id> --force` shall allow the operator to bypass duplicate or overlap rejection explicitly.
- [ ] FUNC-150: `workledger worklogs update <id>` shall return not found when the requested active local worklog ID does not exist.
- [ ] FUNC-151: `workledger worklogs update <id>` shall return the updated canonical worklog on success.
- [ ] FUNC-151n: `worklogs add` and `worklogs update` shall accept local metadata in inline JSON, from a file, or from explicitly selected stdin. Update shall replace or clear metadata and shall support a read-only before-and-after preview.

## Worklog Presets
- [ ] FUNC-151a: `workledger presets` shall provide `add`, `list`, `show`, `update`, `delete`, and `apply` subcommands for operator-local reusable worklog presets.
- [ ] FUNC-151b: A preset shall contain a unique lowercase slug, optional issue key, local `HH:MM` start time, duration, and description; a keyless preset shall create independent unassigned worklogs.
- [ ] FUNC-151c: `workledger presets update <slug>` shall support patch-style `--name`, `--issue`, `--start`, `--duration`, and `--description` flags and require at least one field.
- [ ] FUNC-151d: `workledger presets apply <slug> --date <value>` shall create exactly one canonical local worklog by combining the requested date with the preset start. The date defaults to today.
- [ ] FUNC-151e: Preset application shall accept one-off `--issue`, `--start`, `--duration`, and `--description` overrides without mutating the preset.
- [ ] FUNC-151f: Preset application shall support `--dry` and `--force` with the same preview, duplicate, and overlap semantics as single-record `worklogs add`.
- [ ] FUNC-151g: Preset `--date` shall accept `YYYY-MM-DD`, `today`, `yesterday`, `tomorrow`, `mon`, `tue`, `wed`, `thu`, `fri`, `sat`, `sun`, and signed day offsets in `+Nd` or `-Nd` form.
- [ ] FUNC-151h: Non-dry preset application shall atomically create the worklog and update preset recency without changing the preset content revision; a stale selected preset shall create neither change, and dry application shall remain read-only.
- [ ] FUNC-151i: Renaming or deleting a preset shall not mutate worklogs previously created from it.
- [ ] FUNC-151j: Shell completion shall suggest bounded, recency-ordered local preset slugs for preset show, update, delete, and apply commands.

## Worklog assignment
- [ ] FUNC-151k: `worklogs assign <id>... --issue <KEY> [--dry]` shall require unique explicit IDs and a valid nonempty destination, and assign only currently unassigned records. The entire validated batch shall commit atomically; missing, already assigned, stale expected revisions, or duplicate/overlap conflicts shall change no worklogs or issue identities. Dry runs shall preview the destination without writing.
- [ ] FUNC-151l: Assignment and clearing shall preserve worklog identity, creation time, timing, duration, and description, changing only the issue and mutation metadata. Key-only edits, including TUI submissions with unchanged timing fields, shall retain historically valid duration without reapplying the current creation minimum. Timing or duration edits shall retain existing validation.
- [ ] FUNC-151m: Assignment conflicts shall identify conflicting local IDs and time windows and direct operators to existing show, update, or delete commands for manual resolution. Pulling overlapping keyed remote work shall retain current pull behavior; later assignment shall not automatically merge or delete either record.

## Batch Shift
- [ ] FUNC-152: `workledger worklogs shift` shall shift selected active local worklogs by one signed duration delta.
- [ ] FUNC-153: `workledger worklogs shift` shall reuse active-worklog selectors.
- [ ] FUNC-154: `workledger worklogs shift` shall require at least one explicit selector.
- [ ] FUNC-155: `workledger worklogs shift` shall require `--by <GoDuration>`.
- [ ] FUNC-156: `workledger worklogs shift --dry` shall preview validation and shifted timestamps without writing.
- [ ] FUNC-157: `workledger worklogs shift` shall change only the canonical `started_at` instant.
- [ ] FUNC-158: `workledger worklogs shift` shall preserve `id`, `issue_key`, `duration_seconds`, and `description`.
- [ ] FUNC-159: `workledger worklogs shift` shall return shifted canonical records on successful non-dry execution.

## Worklog Apply
- [ ] FUNC-160: `workledger worklogs apply` shall apply many local add operations from one payload.
- [ ] FUNC-161: `workledger worklogs apply` shall mutate canonical SQLite worklogs only.
- [ ] FUNC-162: `workledger worklogs apply --dry` shall validate and preview without writing.
- [ ] FUNC-163: `workledger worklogs apply --force` shall bypass duplicate or overlap rejection explicitly.
- [ ] FUNC-164: `workledger worklogs apply` shall support exactly one payload source per invocation: `--file <path>` or `--stdin`.
- [ ] FUNC-165: Batch apply shall accept explicitly selected stdin via `--file -` or the retained `--stdin` flag. Missing input shall produce a usage error.
- [ ] FUNC-166: `workledger worklogs apply` shall reject an invocation when both payload sources are provided.
- [ ] FUNC-167: `workledger worklogs apply` shall treat payload construction as external to the CLI.
- [ ] FUNC-168: `workledger worklogs apply` shall return a deterministic would-apply summary plus per-operation results for successful dry-runs.
- [ ] FUNC-169: `workledger worklogs apply` shall return a deterministic applied summary plus per-operation results for successful non-dry runs.
- [ ] FUNC-169a: Each `worklogs apply` addition may supply any valid JSON value as metadata. JSON add, update, and apply results shall echo set metadata in previews and saved records.
- [ ] FUNC-170: `workledger worklogs apply` per-operation results shall identify the operation type and resulting local worklog `id`.
- [ ] FUNC-170a: `workledger` commands that persist local SQLite state shall preflight local storage writability before starting a write transaction.

## Worklog Delete
- [ ] FUNC-171: `workledger worklogs delete <id>` shall delete exactly one active local worklog.
- [ ] FUNC-172: `workledger worklogs delete <id>` shall remove the selected worklog from the active worklog set.
- [ ] FUNC-173: `workledger worklogs delete <id>` shall atomically move the selected active local worklog into local trash.
- [ ] FUNC-174: `workledger worklogs delete` shall support read-only previews for ID and filtered selectors.
- [ ] FUNC-175: `workledger worklogs delete <id>` shall remain non-interactive once validation passes.
- [ ] FUNC-176: `workledger worklogs delete <id>` shall return deterministic success output with `id`, `trash_id`, `issue_key`, and `deleted_at`.
- [ ] FUNC-177: `workledger worklogs delete <id>` shall be local-only.

## Batch Delete
- [ ] FUNC-178: Filtered batch delete shall be available through the `workledger worklogs delete` command family.
- [ ] FUNC-179: Filtered batch delete shall reuse active-worklog selectors.
- [ ] FUNC-180: Filtered batch delete shall accept any non-empty valid selector subset from the active-worklog selector set.
- [ ] FUNC-181: Filtered batch deletion shall execute without confirmation after validating a nonempty selector. `--yes` shall remain accepted.
- [ ] FUNC-182: Filtered batch delete shall atomically move every matched active worklog into local trash when executed.
- [ ] FUNC-183: Single-delete by `<id>` and filtered batch-delete selectors shall be mutually exclusive modes.
- [ ] FUNC-184: Filtered batch delete shall be a valid no-op when zero active worklogs match the selector set.
- [ ] FUNC-185: Filtered batch delete shall apply to active worklogs only.
- [ ] FUNC-186: Filtered batch delete shall remain valid when exactly one active worklog matches.
- [ ] FUNC-187: Filtered batch delete shall support `--dry` to preview matched active worklogs without deleting them.
- [ ] FUNC-188: Batch-delete dry-run shall return the full matched active records together with the matched count.
- [ ] FUNC-189: Executed filtered batch delete shall return ordered `{id, trash_id}` mappings and deleted count rather than full deleted records.
- [ ] FUNC-189a: CLI filtered batch delete shall accept `--created-within <GoDuration>` as a delete-specific selector over local-ledger `created_at`.
- [ ] FUNC-189b: `--created-within` shall select active worklogs created during the inclusive interval from captured command time minus the duration through captured command time.
- [ ] FUNC-189c: `--created-within` shall be sufficient by itself for batch-delete mode and shall combine with issue and work-start selectors using AND semantics.
- [ ] FUNC-189d: `--created-within` shall remain CLI-only and shall not add a TUI creation-time delete control.
- [ ] FUNC-189e: Worklogs inserted by an applied reconciliation pull shall be eligible according to the time they entered the local ledger.

## Worklog Context
- [ ] FUNC-204: `workledger worklogs context` shall return read-only planning snapshots over canonical local worklogs.
- [ ] FUNC-205: `workledger worklogs context` shall reuse date-window selectors.
- [ ] FUNC-206: `workledger worklogs context` shall reuse repeated planning issue selectors.
- [ ] FUNC-207: `workledger worklogs context` shall support optional workday-analysis inputs `--day-start`, `--day-end`, `--lunch`, and `--no-lunch`.
- [ ] FUNC-207a: Context and automatic placement shall resolve each selected date’s workday settings in this order: explicit invocation flags, saved date overrides, YAML defaults, built-in defaults.
- [ ] FUNC-208: `workledger worklogs context` shall return one first-class planning snapshot for the selected scope.
- [ ] FUNC-209: `workledger worklogs context` shall structure the planning snapshot per selected local day.
- [ ] FUNC-210: `workledger worklogs context` shall include days with no worklogs. Date windows shall skip dates that did not occur in the effective timezone, including at either range endpoint, and reject windows with no existing dates.
- [ ] FUNC-211: `workledger worklogs context` shall support `table` output.
- [ ] FUNC-212: `workledger worklogs context` shall support `json` output.
- [ ] FUNC-213: `workledger worklogs context` JSON output shall include `filters`, `summary`, `settings`, `planning`, and `days`. Top-level `settings` describes invocation-wide defaults. Each day shall expose its resolved `settings`.
- [ ] FUNC-214: Each `workledger worklogs context` day shall include active local worklogs already present for that day.
- [ ] FUNC-215: Each `workledger worklogs context` day shall include total booked duration for that day.
- [ ] FUNC-216: Each `workledger worklogs context` day shall include free slots inside the effective workday.
- [ ] FUNC-217: Each `workledger worklogs context` day shall include collisions already present in local state for that day.
- [ ] FUNC-218: `workledger worklogs context` table output shall render one row per selected day and include the delta against that date’s effective quota.

## Daily schedules
- [ ] FUNC-218a: CLI and TUI shall share one saved override per local calendar date. Day start, day end, lunch, and quota may independently inherit YAML defaults. Lunch may also reserve a custom interval or explicitly reserve no time.
- [ ] FUNC-218b: `workledger worklogs schedule show --date YYYY-MM-DD` shall report saved overrides, defaults, effective settings, and validation issues in table or JSON format.
- [ ] FUNC-218c: `workledger worklogs schedule set --date YYYY-MM-DD` shall atomically set or clear any combination of fields through `--day-start`, `--day-end`, `--lunch`, `--no-lunch`, `--quota`, and their corresponding `--clear-*` flags. Clearing the last override shall restore inheritance even if the inherited clocks are invalid on that date. The command shall return the same schedule data and validation issues as show.
- [ ] FUNC-218d: A saved quota of zero shall mean the target is met with no work logged. Worklogs on that date shall count as overtime. A quota shall measure booked effort without acting as an automatic placement cap.
- [ ] FUNC-218e: TUI Worklogs Day, Week, and Month shall offer `s` and an Actions menu entry to edit the selected date. The editor shall show saved overrides and inherited defaults, save with `Ctrl+S`, and cancel with Esc. Timeline, free windows, Fit, Fill, and Move shall use the selected date’s effective boundaries and lunch. The automatic placement and Move previews shall show the schedule and occupancy used to calculate their proposals.

## Issues
- [ ] FUNC-219: `workledger issues list` shall read durable issues with effective optional metadata and lifetime active local budgets from SQLite only; without time selectors it shall include every local issue, including key-only and unused issues.
- [ ] FUNC-220: `workledger issues list` shall support `--issue`, exact local-group `--epic`, and the shared explicit time selectors.
- [ ] FUNC-221: `workledger issues list --issue <KEY>` without a time selector shall return that local issue or a not-found result.
- [ ] FUNC-222: `workledger issues list` with time selectors shall select distinct issues referenced by matching active local worklogs; each selected issue's budget shall still use its lifetime active local worklogs.
- [ ] FUNC-223: `workledger issues list` JSON output shall return `filters`, `items`, `total`, and a summary with issue counts, estimate coverage, logged duration, known estimated duration, known remaining duration, and overrun duration.
- [ ] FUNC-224: `workledger issues refresh --adapter=jira-cloud --field=max-estimate` shall refresh Jira Cloud original-estimate metadata into local SQLite.
- [ ] FUNC-225: `workledger issues refresh --adapter=jira-data-center --field=max-estimate` shall refresh Jira Data Center original-estimate metadata into local SQLite.
- [ ] FUNC-226: `workledger issues refresh` shall reuse active local-worklog selectors.
- [ ] FUNC-227: `workledger issues refresh` shall upsert local metadata rows for distinct selected issue keys.
- [ ] FUNC-228: `workledger issues refresh` shall report deterministic per-issue outcomes in `table` or `json` output.

- [ ] FUNC-228a: `workledger issues set --issue <KEY>` shall create a key-only issue or patch its optional local title, maximum estimate, and one epic group through `--title`, `--max-estimate`, `--epic`, `--clear-title`, `--clear-max-estimate`, and `--clear-epic`; omitted fields shall remain unchanged and setting and clearing the same field shall fail validation.
- [ ] FUNC-228b: `workledger issues apply --file <FILE>|--stdin` shall accept one non-empty JSON array of `{issue_key, title, max_estimate_seconds, epic}` patches; optional fields may be omitted to create a key-only issue, omitted fields shall remain unchanged, null shall clear a local field, unknown fields and duplicate keys shall fail validation, and the validated batch shall persist atomically. `--dry` shall validate without writing issues.
- [ ] FUNC-228c: Local maximum estimates shall override positive cached Jira estimates; clearing the override shall reveal the cache. Jira refresh shall update only cache fields and shall preserve local title, estimate, and epic fields. Clearing all optional local fields shall retain the issue identity without changing worklogs or cache.
- [ ] FUNC-228d: Issues list shall support `--issue-prefix` at the exact project boundary and `--search` for case-insensitive issue-key, title, or epic substrings, including in date-selected scopes; list ordering shall use project prefix followed by the issue number. Table output shall show readable estimate, logged, remaining, and overrun durations, epic, and estimate source; JSON shall preserve exact seconds and cache provenance.
- [ ] FUNC-228e: Worklogs Scavenger shall collect historical evidence into an editable Markdown handoff with collection scope, retrieval gaps, stable item IDs, source links, and effort notes where supported. Worklogs Creator shall accept that handoff, current-chat work, or user-supplied notes. Creation requires work evidence, explicit time, a compatible CLI for the selected path, a validated exact payload, and explicit booking authorization. Ordinary placement defaults to `--fill --today` and historical placement to the bounded collection period, within authorized dates, free slots, and daily quota. Allocation shall honor explicit splits or use evidence of relative effort, including handoff effort notes, preserve normalized totals, and keep each fragment at or above the effective minimum. Jira inference is limited to bookings with exactly one placed record and an unambiguous key from Git evidence tied to the selected work. Honor explicit attribution and unassigned selection at any record count. Preserve known Codex source thread IDs on every corresponding fragment as local metadata, verify them in the dry run, and surface same-thread worklogs as possible repeats. Report actual saved records and their IDs.

- [ ] FUNC-228f: Successful active worklog insertion or key changes shall create a missing local issue in the same transaction only for a nonempty key, including batch, preset, restore, and pulled worklogs. Unassigned records, dry runs, and failed writes shall create no issue identities; local issue creation shall never create a remote issue.
- [ ] FUNC-228g: Epics shall be optional named local groups with at most one group per issue; they shall require no separate entity creation, remote lookup, or Jira hierarchy.
- [ ] FUNC-228h: Issue logged duration shall sum lifetime active local worklogs only, excluding trash and additional remote rows. A missing effective estimate shall produce unknown remaining duration; estimated issues shall expose `max(estimate - logged, 0)` remaining and `max(logged - estimate, 0)` overrun. Estimates shall remain informational and shall not restrict worklog creation.
- [ ] FUNC-228i: `workledger issues epics` shall group issues by local epic, include an ungrouped bucket when populated, support member `--issue-prefix` and case-insensitive group-name `--search`, and order named groups by name with ungrouped last. Group and list summaries shall sum per-issue known estimates, clamped remaining, and separate overruns, show estimated and unestimated issue counts, and identify unknown or partial remaining values without treating unestimated issues as zero estimates.
- [ ] FUNC-228j: Local issues shall record a creation timestamp when first introduced through explicit issue creation, worklog insertion or key changes, or metadata-cache insertion. Subsequent metadata edits, epic assignments, cache refreshes, worklog writes, and clearing optional fields shall preserve it. Explicit initialization shall provision missing catalogs and migrate catalogs that lack creation timestamps without losing metadata or worklogs; historical timestamps shall be approximated from the earliest surviving local metadata, active-worklog, local archived-worklog creation, or cache timestamp. Local trash may supply earlier creation evidence for known issues but shall not establish issue identities by itself. TUI details shall show creation in the configured local timezone; missing creation values shall remain unknown and sort last, with natural issue-key ties.
- [ ] FUNC-228k: `workledger issues pull` shall search all configured Jira Cloud and Data Center instances by default, support `--adapter` and `--instance` to narrow the scope, reject explicitly blank selectors, and require `--adapter` to disambiguate an instance name present in both families.
- [ ] FUNC-228l: Issue pull shall import only issues assigned to the authenticated user on their source instance, regardless of local or remote worklog history or issue status. It shall require exact project ownership by the source, report ambiguous ownership and skipped instances without ownership routes, and exclude configured `pull.exclude_issues` keys and reporting targets.
- [ ] FUNC-228m: Issue pull shall create missing catalog identities and update Jira cache entries whose title, original estimate, or source changed, preserving manual metadata, epic membership, issue creation time, and worklogs. All output modes shall list only issues with committed changes. Table and JSON shall report per-instance outcomes, and table issue rows shall identify sources as `adapter/instance`. Plain output shall emit only one changed issue key per line, with empty stdout for zero changes.

## Reconcile Planning
- [ ] FUNC-229: `workledger plan reconcile` shall create remote-sync plans.
- [ ] FUNC-230: `workledger plan push` and `workledger plan pull` shall prepare saved plans for the named direction. `plan reconcile` shall retain its compatibility syntax.
- [ ] FUNC-230a: `workledger plan reconcile` shall fail validation when both `--pull` and `--push` are supplied.
- [ ] FUNC-230b: Onboarding documentation and skills shall instruct operators to create, review, and apply a pull plan from every intended remote source for the complete first-push date window before creating a push plan, because push reconciliation may delete remote-only rows in that window.
- [ ] FUNC-231: `workledger plan reconcile` without `--adapter` or `--instance` shall target all configured reconcile-capable targets.
- [ ] FUNC-232: `workledger plan reconcile` shall require an explicit selected date window supplied by `--from` plus `--to` or by exactly one date-window shortcut selector.
- [ ] FUNC-233: `workledger plan reconcile` shall persist exactly one saved plan after command-level validation succeeds unless a reporting reconcile resolves only non-actionable scopes.
- [ ] FUNC-234: `workledger plan reconcile` shall return a no-plan result when a reporting reconcile finds only non-actionable scopes.
- [ ] FUNC-234a: A reporting no-plan result with at least one matched scope and zero actionable scopes shall report reason `exact_match`.
- [ ] FUNC-234b: Automatic multi-profile Jira push reconcile shall include exact-match reporting scopes in the saved merged plan when at least one selected adapter or profile creates a saved plan.
- [ ] FUNC-235: `workledger plan reconcile --pull --adapter=<family>` shall inspect remote worklogs only from the selected adapter family's configured routed `issue_prefixes` source scope.
- [ ] FUNC-235a: `workledger plan reconcile` shall accept repeated `--instance=<name>` as an adapter-instance allowlist, including the implicit Clockify instance `clockify` and configured Jira instances.
- [ ] FUNC-235b: explicit `--adapter` without `--instance` shall include the implicit Clockify instance when `clockify` is selected and all configured instances for each explicitly selected Jira adapter family.
- [ ] FUNC-235c: `workledger plan reconcile --adapter=<family> --instance=<name>` shall fail validation when an instance does not belong to one of the selected adapters.
- [ ] FUNC-235d: `workledger plan reconcile --instance=<name>` shall fail validation and require explicit `--adapter` when that instance name exists in both configured Jira families.
- [ ] FUNC-236: `workledger plan reconcile --pull --adapter=<family>` shall normalize remote observations into canonical candidate rows.
- [ ] FUNC-236a: Pull candidates shall round starts and durations to the nearest minute before saving and comparison; zero-duration results and rounded starts outside the selected window shall become invalid findings, and rounding-induced duplicates or overlaps shall block affected scopes. Remote observations, totals, and remote trash shall retain observed timing.
- [ ] FUNC-237: `workledger plan reconcile --pull --adapter=<family>` shall compare normalized observations with the current local canonical ledger.
- [ ] FUNC-238: `workledger plan reconcile --pull --adapter=<family>` shall produce a saved merge plan without mutating local canonical worklogs during reconcile.
- [ ] FUNC-238a: `workledger plan reconcile --pull` with multiple selected adapters or instances shall persist a saved `check_failed` plan instead of aborting when one selected adapter scope fails with a remote request error after command-level validation.
- [ ] FUNC-239: `workledger plan reconcile --push --adapter=<family>` shall load canonical local worklogs from SQLite for delivery planning.
- [ ] FUNC-240: `workledger plan reconcile --push --adapter=<family>` shall discover owned remote rows directly from the selected adapter scope and selected reconcile window, including issues or reporting targets that currently have no matching local rows.
- [ ] FUNC-241: Normal push planning shall plan remote cleanup or replacement when an owned remote scope has no matching local row-set in the selected window.
- [ ] FUNC-242: `workledger plan reconcile --route-profile=<name>` shall limit push planning to selected Jira targets that define the named route profile.
- [ ] FUNC-242a: `workledger plan reconcile --route-profile=<name>` shall fail validation unless every selected reconcile target is a Jira target.
- [ ] FUNC-243: `workledger plan reconcile` push planning shall include the configured `default` route profile for each selected Jira target when `--route-profile` is omitted.
- [ ] FUNC-243c: `workledger plan reconcile` push planning without `--route-profile` shall also include every non-default selected Jira route profile that uses `reporting_targets`.
- [ ] FUNC-243d: `workledger plan reconcile --route-profile=default` shall limit push planning to the `default` route profile only.
- [ ] FUNC-243e: `workledger plan reconcile` push planning without `--route-profile` shall fail clearly when the same source prefix is owned by more than one selected reporting-mode Jira route profile in the same adapter family.
- [ ] FUNC-243f: Automatic Jira push planning shall exclude exact configured reporting target issue keys from default-profile remote-owned discovery so reporting rows are not planned for cleanup as canonical local issue scopes.
- [ ] FUNC-243a: implicit all-target reconcile shall skip invalid configured targets when at least one valid target remains and shall surface those skipped targets in command output.
- [ ] FUNC-243b: implicit all-target reconcile shall fail validation when no valid reconcile target remains after filtering invalid configured targets, and the validation output shall include the per-target skip reasons.
- [ ] FUNC-244: `workledger plan reconcile --push --adapter=<family>` shall compute local-versus-remote diffs for selected scopes against resolved target adapter instances.
- [ ] FUNC-244a: human-readable `workledger plan reconcile` output shall include next-step commands for `plan show <plan-id>` and, when the saved plan contains one or more `ready` items, `plan apply <plan-id>`.
- [ ] FUNC-244b: human-readable `workledger plan reconcile` push output shall render a per-adapter summary breakdown for selected push targets, including adapter family, route profile when applicable, resolved target instances, scope count, actionable count, plan-created state, and reason when present; Jira targets shall use route-profile rows and Clockify shall use one non-profiled row.
- [ ] FUNC-244c: Saved-plan profile breakdown rows shall populate `reason`/`REASON` with a stable reason code when the profile has no actionable scopes or contains `check_failed` scopes; multiple reason codes shall render as `mixed`.

- [ ] FUNC-243g: Push planning shall exclude unassigned local rows before routing or payload construction for all adapters and report their count and duration as skipped local-only work without blocked items. Existing remote-owned cleanup discovery shall continue, including scopes with no assigned local rows. Overall local and Clockify comparison totals shall include unassigned time; Jira instance and profile comparisons shall retain prefix-based scoping.
- [ ] FUNC-243h: Push inspection JSON shall save exact source worklog IDs and revisions, including empty scopes and every source contributing to reporting targets. Before tag creation and delivery, and before mutation-capable retries, validate complete execution groups against current source membership and revisions. Missing snapshots or changed sources shall require fresh reconcile for that group while unrelated groups continue. Uncertain outcomes may be verified read-only and recorded succeeded when the saved remote outcome already exists; stale plans shall never resume writes. In-flight requests shall retain existing cancellation and uncertainty semantics without a SQLite write transaction spanning network calls. Pull planning and execution shall retain their current issue/window matching and saved-payload semantics.

## Plan Review
- [ ] FUNC-246: `workledger plan show` shall load a saved plan by requested plan ID when provided.
- [ ] FUNC-247: `workledger plan show` shall load the most recent saved plan when no plan ID is provided.
- [ ] FUNC-248: `workledger plan show` shall render the saved reconciliation report without new external requests.
- [ ] FUNC-249: `workledger plan show` shall render deterministic output suitable for operator review.
- [ ] FUNC-250: `workledger plan show` shall report the plan's immutable `planning_status`, derived `execution_state`, and `plan_status` per scope.
- [ ] FUNC-251: `workledger plan show` shall report `planned_action` per scope.
- [ ] FUNC-252: `workledger plan show` shall report comparison status per scope.
- [ ] FUNC-253: `workledger plan show` shall report target adapter family, route profile when present, target issue, saved reconcile time window, local row count, remote row count, saved change counts, and execution state per scope.
- [ ] FUNC-253b: Human plan review shall show scope counts and the concrete remote rows scheduled for deletion, including their times, duration, and description.
- [ ] FUNC-253c: When saved diff metrics are unavailable, human-readable `workledger plan show` output shall render `-` in `MATCH`, `CREATE`, and `DELETE` without any additional detail line.
- [ ] FUNC-253a: `workledger plan show` shall limit rendered scopes to saved plan items whose `plan_status` is `ready` by default; `workledger plan show --all` shall render all saved plan items regardless of status.

## Plan Listing
- [ ] FUNC-254: `workledger plan list` shall load saved-plan metadata from SQLite only.
- [ ] FUNC-255: `workledger plan list` shall render saved plans ordered by `created_at desc`, then stable plan ID.
- [ ] FUNC-256: `workledger plan list` shall include each plan's immutable `planning_status`, derived `execution_state`, and deterministic summary counts for total, actionable, open, and terminally succeeded items.
- [ ] FUNC-257: `workledger plan list` shall expose `plan_direction`, saved target adapter families, saved target instances, and saved reconcile time window.
- [ ] FUNC-258: `workledger plan list` shall support shared date-window selectors against saved plan `created_at` in the effective local timezone.

## Plan Apply
- [ ] FUNC-259: `workledger plan apply` shall load the requested plan ID when provided.
- [ ] FUNC-260: `workledger plan apply` shall require an explicit plan ID.
- [ ] FUNC-261: `workledger plan apply` shall build tasks only from `ready` items whose execution state is `not_attempted`.
- [ ] FUNC-262: `workledger plan apply` shall fail validation when the saved plan contains zero unapplied `ready` items.
- [ ] FUNC-263: `workledger plan apply` shall use the saved scope definition and saved payload snapshot for execution.
- [ ] FUNC-264: `workledger plan apply` shall execute according to the saved `plan_direction`.
- [ ] FUNC-265: `workledger plan apply` shall execute only one saved plan at a time.
- [ ] FUNC-266: `workledger plan apply` shall record delete and create outcomes separately when one saved push item requires both steps.
- [ ] FUNC-267: `workledger plan apply` and retry shall continue executing independent eligible scopes when an adapter, adapter preparation, or scope fails; Clockify preparation shall not gate Jira execution. Cancellation and failures that prevent safe execution-result persistence shall stop new scheduling and join in-flight workers.
- [ ] FUNC-267a: Adapter preparation failures shall save failed results for affected scopes without pending worklog mutations, expose their actual contextual errors, and remain eligible for failed retry; an uncertain retry shall retain uncertainty when preparation or reconciliation fails. Cancellation before a scope begins shall leave it unattempted.
- [ ] FUNC-268: `workledger plan apply` shall persist per-scope results independently.
- [ ] FUNC-268a: A saved plan shall set `applied_at` only after every actionable item has terminally succeeded.
- [ ] FUNC-268b: Apply and retry results shall retain completed results on cancellation or fatal failure, report applied, failed-or-uncertain, excluded, and selected-but-unattempted scope counts, and include each processed scope's adapter family, instance, effective execution state, message, and existing trash and warning details in `scope_results`; CLI table output shall expose failed and uncertain scope errors, and JSON shall include `unattempted_count`.
- [ ] FUNC-269: `workledger plan apply` for `plan_direction=pull` shall merge the saved normalized remote payload into canonical local SQLite state.
- [ ] FUNC-270: Push execution shall re-read its remote scope and refuse a deletion that was absent from or changed since the saved review. A create-only scope shall converge when all desired rows already exist, create only missing rows after a safe partial write, and refuse unrelated moves into the scope.
- [ ] FUNC-271: `workledger plan apply` for `plan_direction=push` shall apply apply-time remote cleanup only for remote rows inside the saved target scope that are unmatched by the saved payload before creating missing replacement worklogs.
- [ ] FUNC-271a: `workledger plan apply` for `plan_direction=pull` shall archive local active rows removed by the saved merge into `workledger trash`.
- [ ] FUNC-271b: `workledger plan apply` for `plan_direction=push` shall archive successfully deleted remote cleanup rows into `workledger trash`.
- [ ] FUNC-271c: human-readable `workledger plan apply` success output shall include the aggregate trash archive count for the execution summary.
- [ ] FUNC-271d: Cancelling `workledger plan apply` before a remote mutation starts shall leave unscheduled items unattempted.
- [ ] FUNC-271e: Cancelling an in-flight remote mutation whose outcome cannot be confirmed shall leave its saved plan items uncertain for explicit reconciliation.

## Plan Retry
- [ ] FUNC-272: `workledger plan retry` shall load the requested saved plan by ID.
- [ ] FUNC-273: `workledger plan retry` shall operate on saved plan items only.
- [ ] FUNC-274: `workledger plan retry` shall require an explicit retry scope such as `--only failed` or `--only uncertain`.
- [ ] FUNC-275: `workledger plan retry <id> --only failed` shall process `ready` items with `execution_state=failed`.
- [ ] FUNC-276: `workledger plan retry <id> --only uncertain` shall process `ready` items with `execution_state=uncertain`.
- [ ] FUNC-276a: `workledger plan retry` shall fail validation when the selected retry scope contains no matching `ready` items.
- [ ] FUNC-277: `workledger plan retry` shall reuse the same saved scope and the same saved payload.
- [ ] FUNC-278: `workledger plan retry` may re-list the current remote row set only when `plan_direction=push` and the planned action requires cleanup or safety checks.

## Adapter Pull
- [ ] FUNC-279: Clockify pull shall read Clockify worklogs for the configured operator and workspace only.
- [ ] FUNC-280: Clockify pull shall use only the configured Clockify workspace and user scope.
- [ ] FUNC-281: Clockify pull shall not infer source scope from issue-key routing.
- [ ] FUNC-282: Clockify pull shall treat entries without exactly one resolved exact issue-key tag such as `AAPP-123` as non-importable findings rather than actionable pull rows.
- [ ] FUNC-283: Jira Data Center pull shall import only worklogs authored by the authenticated Jira user.
- [ ] FUNC-284: Jira-family pull shall exclude configured reporting target issues from canonical local import on the owning adapter instance.
- [ ] FUNC-285: Pull plans shall merge into canonical local state without making remote systems authoritative.

## Adapter Push
- [ ] FUNC-286: Jira Cloud push shall participate in shared reconcile delivery to Jira Cloud targets.
- [ ] FUNC-287: Jira Data Center push shall participate in shared reconcile delivery to Jira Data Center targets.
- [ ] FUNC-288: Jira Data Center push shall compare and mutate only worklogs authored by the authenticated Jira user.
- [ ] FUNC-289: Clockify push shall target the single configured Clockify target.
- [ ] FUNC-290: Clockify push shall resolve a Clockify project from the local issue-key prefix using `clockify.project_mapping.issue_prefixes` when a prefix rule matches.
- [ ] FUNC-291: Clockify push shall use `clockify.project_mapping.default_project` when no prefix rule matches and a default project is configured.
- [ ] FUNC-292: Clockify push shall ensure an exact issue-key tag such as `AAPP-123` exists before creating a remote Clockify time entry.
- [ ] FUNC-293: Clockify push may create the missing exact issue-key tag when `clockify.project_mapping.create_issue_tag_if_missing=true`.
- [ ] FUNC-294: Reporting delivery shall deliver each canonical local worklog row as one remote reporting worklog row.
- [ ] FUNC-295: Reporting delivery shall support arbitrary operator-selected date windows.

## Progress Reporting
- [ ] FUNC-296: Remote batch commands shall share `--progress=auto|bar|plain|off` where progress reporting is supported.
- [ ] FUNC-297: `--progress=auto` shall be the default progress mode.
- [ ] FUNC-298: `--progress=auto` shall render an animated progress bar only when stderr is a TTY.
- [ ] FUNC-299: `--progress=bar` shall force interactive bar rendering when stderr is a TTY.
- [ ] FUNC-300: `--progress=bar` shall fall back to `plain` when stderr is not a TTY.
- [ ] FUNC-301: `--progress=plain` shall emit line-oriented progress summaries to stderr without cursor control.
- [ ] FUNC-302: `--progress=off` shall disable live progress output.

## Tombstone Commands
- [ ] FUNC-318: `workledger worklogs update <id> --issue <new-key>` shall mutate the active local worklog in place without persisting delete intent for the previous issue allocation.

## Trash Commands
- [ ] FUNC-318a: `workledger trash list` shall default to today.
- [ ] FUNC-318b: `workledger trash list` shall support `--issue` and `--issue-prefix` filters and date-window selectors.
- [ ] FUNC-318c: `workledger trash search <query>` shall search all archived dates unless narrowed by a date selector.
- [ ] FUNC-318d: `workledger trash search <query>` shall search trashed `description` values by partial, case-insensitive literal substring match.
- [ ] FUNC-318e: `workledger trash show <id>` shall load one archived trash row by trash archive ID.
- [ ] FUNC-318f: `workledger trash` records shall expose whether the archived row origin is `local` or `remote`.
- [ ] FUNC-318g: `trash list` and `trash search` shall accept `--scope local|remote`; omission shall include both storage scopes.
- [ ] FUNC-318h: `trash restore <id>` shall restore one local trash row under its original worklog ID and consume the trash row atomically.
- [ ] FUNC-318i: Filtered trash restore shall reuse the trash selectors and support a read-only preview. Restore shall select only local rows and reject ID mode combined with selectors.
- [ ] FUNC-318j: Trash restoration shall have no force or partial mode; any active-ID, duplicate, overlap, internal-batch, or confirmed-membership conflict shall reject the complete operation without consuming trash.
- [ ] FUNC-318k: Remote trash and local trash without `source_worklog_id` shall remain audit-only and non-restorable.
- [ ] FUNC-318l: Single permanent trash deletion shall require a terminal y/N confirmation or `--yes`. `--preview` shall list the matched entry without writing.
- [ ] FUNC-318m: Filtered `trash delete` shall reuse issue, issue-prefix, original-start date, and scope selectors and shall accept `--trashed-within <GoDuration>` over `trashed_at`.
- [ ] FUNC-318n: Filtered permanent trash deletion shall require at least one selector and a terminal y/N confirmation or `--yes`. `--preview` shall list the matched entries without writing.
- [ ] FUNC-318o: `workledger trash clear` shall show the local and remote blast radius and require `--confirm all-trash`. `--preview` shall list the matched entries without writing.
- [ ] FUNC-318p: Permanent trash deletion shall remove only local SQLite trash records and shall not mutate active worklogs, saved plans, or remote services.
- [ ] FUNC-318q: Permanent trash deletion and clear shall remain CLI-only.

## Activity History
- [ ] FUNC-319: Workledger shall persist diagnostic CLI and TUI activity in the configured local SQLite store with source, canonical operation, safe summary and attributes, lifecycle state, UTC timestamps, duration, optional exit code, and sanitized failure details.
- [ ] FUNC-319a: Activity history shall retain the newest 500 entries in deterministic `started_at desc`, then `id desc` order and shall remain diagnostic rather than an immutable audit log.
- [ ] FUNC-319b: CLI activity shall be best-effort and silent, shall never change stdout, stderr, or exit status, and shall be omitted when valid configuration and compatible SQLite storage are unavailable.
- [ ] FUNC-319c: CLI activity shall record mutation and explicit operational commands. Read commands, previews, help, version, and completion shall never write activity.
- [ ] FUNC-319d: CLI activity shall persist canonical command paths and allow-listed identifiers or selectors only and shall not persist raw argv, descriptions, search text, URLs, emails, paths, configuration values, input payloads, or credential-related values.
- [ ] FUNC-319e: CLI terminal activity states shall map exit `0` to `succeeded`, exit `6` to `partial`, exit `130` or `143` to `canceled`, and other non-zero exits to `failed`.
- [ ] FUNC-319f: `workledger activity list` shall support table and JSON output, default `--limit` to 50, accept limits from 1 through 500, and support optional `--source=cli|tui` and `--state=running|succeeded|failed|partial|canceled` filters.
- [ ] FUNC-319g: `workledger activity list` shall read the existing history without writing a record about the invocation.

## TUI
- [ ] FUNC-303naa: Worklogs shall provide an all-dates oldest-first Unassigned list alongside Day, Week, and Month. Day and Unassigned lists shall distinguish focus from marked records; Space shall toggle and advance, `v` and `V` shall select and unselect contiguous ranges with reversible shrinking, Ctrl+A shall mark all current matches, and Esc shall finish a range before clearing marks and then filters. Navigation shall include arrows, paging, Home, and End; search editing shall retain text-input behavior.
- [ ] FUNC-303nab: Marks shall follow worklog IDs across dates, filtering, views, refresh, and resize. Show total count and count outside the current view. Finish ranges when order or scope changes; prune only storage-confirmed unavailable IDs with feedback, never records merely absent from a loaded day. The marked batch shall include hidden selections.
- [ ] FUNC-303nac: Worklogs `b` shall open an assignment modal for the frozen marked batch, displaying selected count without enumerating worklogs. Accept a valid key with completion; Ctrl+K shall open the creation flow's Key, Description, and Title issue search modes, switched by Ctrl+T, displaying matching issues without history. Choosing an issue shall return to the assignment field before saving. Success shall clear submitted marks and refresh local data; cancel and failure shall retain selection and destination. External changes shall block stale application, saving shall block duplicate submissions, and errors and controls shall remain available in the supported viewport with and without color.

- [ ] FUNC-303: `workledger tui` shall open the optional alternate-screen interactive frontend only when stdin and stdout are terminals and shall reject positional arguments and explicit `--output` selection.
- [ ] FUNC-303a: The TUI shall expose six destinations labeled `1 Status`, `2 Worklogs`, `3 Plans`, `4 Presets`, `5 Issues`, and `6 Trash` in the destination rail; the action bar shall not repeat those destination shortcuts.
- [ ] FUNC-303b: Healthy startup shall open Worklogs for today while Status diagnostics load in the background; invalid configuration or unavailable or incompatible local storage shall open a diagnostics-only Status view.
- [ ] FUNC-303c: Status shall display structured config, storage, environment, routing, and adapter-connectivity results with category, target, state, message, failure kind, health counts, and last-check time.
- [ ] FUNC-303ca: Status shall expose `Status` and read-only `Config` subviews; Config shall show the same validated effective summary as `workledger config`, show validation issues when no valid summary is available, and refresh with the diagnostics snapshot.
- [ ] FUNC-303d: Worklogs shall expose Day, Week, and Month modes inside the existing Worklogs tab, default to Day, retain one selected local date across modes, and summarize its local Monday-through-Sunday week in Day and Week modes or its local calendar month in Month mode. Date navigation shall reach dates whose midnight is skipped and pass over dates that did not occur in the effective timezone.
- [ ] FUNC-303da: The daily Worklogs list shall persistently show the selected day's booked duration, remaining daily quota, and a current-state timeline above the worklog rows, including on empty days.
- [ ] FUNC-303db: The current-state and placement timelines shall use a chronological ruler above a continuous segmented bar divided internally into 15-minute cells aligned to local `:00`, `:15`, `:30`, and `:45` boundaries in Day, Week, Month, and placement previews. Only the selected-day timeline within Week browsing shall use 1-hour cells aligned to local `:00` boundaries when that day exceeds its daily quota; without overtime it shall retain 15-minute cells. Day, Month, and all Add, Edit, and Move previews, including those opened from Week, shall retain 15-minute cells regardless of overtime. Overtime shall begin where cumulative logged duration in chronological order reaches that quota, and shall mark subsequent booked or proposed portions, including a boundary inside a worklog. Starting early, working through lunch, or working after `day_end` shall contribute regular time until the quota is reached; unbooked gaps and lunch shall not consume quota. Concurrent worklogs shall contribute their individual durations, consistently with the daily booked total. Proposed placements shall reclassify later persisted work as necessary, and cancellation shall restore the persisted classification. The bar shall use one proportional grid across booked, selected, free, lunch, and proposed segments, including when actual work extends its bounds. The bar shall fill the entire available width without trailing unused columns. Equal-duration complete cells shall share one proportional scale, with unavoidable terminal rounding distributed across the grid so their widths differ by at most one column. Compact timelines shall retain their view's active time grid; dividers that cannot preserve the underlying state pattern may yield at character resolution. Partial cells shall retain actual interval times rather than round bookings or proposals to the cell resolution. Unoccupied gaps outside the configured workday shall appear free on the extended timeline. Internal rules shall retain the underlying occupied fill, leave the segment edges intact, and preserve visible state patterns when terminal resolution limits detail. The bar shall use solid regular booked time and warning-colored overtime with filled cell dividers, outlined free intervals, and full-height diagonal configured-lunch hatching enclosed in a thin border with its time range beneath the bar when space permits. Selection shall mark the complete worklog interval with a focus-colored range bracket in a dedicated annotation row between the ruler and the bar, with downward endcaps aligned to its first and last visible columns, while retaining its regular booked or overtime fill, dividers, and bottom edge. A selection occupying one column or too short to reach a sampled midpoint shall use a downward caret at its interval midpoint without widening or recoloring the occupied bar. With colors unavailable, the same bracket or caret shall identify selection while retaining the underlying booked and overtime patterns. The annotation row shall remain reserved when no worklog is selected. Selection shall never replace any bar cell, including its top and bottom edges, and its legend shall show the bracket and caret shapes. Timeline chrome shall yield before essential worklog details or placement controls when space is limited. Narrow lunch cells shall retain that hatch rather than substitute a boxed glyph; borders may share neighboring free edges, and internal dividers shall yield to the hatch when space is limited. Booked, selected, proposed, lunch, and free segments shall share the same visible bar height, with outlined sides aligned to their time-cell edges. Selection shall retain the same time scale and interval widths, update with the selected table row, and keep at least one visible cell for a non-zero worklog. The timeline shall extend through actual persisted or proposed time before `day_start` and after `day_end`, clip bookings to the selected local day, and distinguish quota-based overtime within a selected interval. The ruler shall show plain clock labels without added workday-boundary separators. Colors shall represent state rather than issue prefixes. Persisted bookings shall take precedence over overlapping lunch; the lunch legend and label shall disappear when no lunch cell remains visible.
- [ ] FUNC-303dbb: Day mode shall show the authoritative available windows and total free duration immediately beneath the visible worklog rows without stretching short lists to fill the viewport, including an explicit zero-free state, indicate additional windows when space is limited, and explain excluded configured lunch time. Up/down row selection shall update the complete timeline selection and adjacent inspector together.
- [ ] FUNC-303dbc: `/` shall focus a case-insensitive local filter over the loaded day's issue keys, available titles, and descriptions; Enter shall browse matching rows, Esc shall clear the filter and restore the earlier selection when available, and refresh shall retain a matching selection by ID. Filtering shall not change booked totals, timeline occupancy, availability, or Week-mode day deletion; no match shall disable selected-row mutations.
- [ ] FUNC-303dbd: Enter on a selected Day worklog shall open scrollable details containing full description, identifiers, and local lifecycle timestamps; closing shall retain the selected date and row.
- [ ] FUNC-303dbe: Enter shall expand Status diagnostics, effective configuration fields, presets, Day trash records, and saved plan scopes into scrollable full details. Scope details shall include every saved desired entry with its timestamp, duration, issue key, and description; closing shall preserve the underlying destination and selection.
- [ ] FUNC-303dc: Week mode shall show one row for each Monday-through-Sunday date with booked duration, worklog count, quota delta, and collision count. Weekend dates with an inherited quota shall render their quota delta as not applicable.
- [ ] FUNC-303dd: Week mode shall show the selected day's balance, current-state timeline, available windows, and worklog rows beside and beneath the weekly overview; `j`/`k` or up/down shall select a day without crossing the displayed week, `h`/`l` or left/right shall move by whole weeks, Enter shall open the selected date in Day mode, and `t` shall select today in its week.
- [ ] FUNC-303de: Week mode shall allow Add for the selected date, shall not expose Edit until the operator opens Day mode and selects a worklog, and shall use uppercase `D` to offer moving every active local worklog whose local start date is the selected date into local trash.
- [ ] FUNC-303dea: Week-mode selected-day deletion shall be a valid no-op on an empty day; otherwise it shall preview the exact worklog count and total duration, name the selected local date, explain conflict-free restoration, and require explicit confirmation.
- [ ] FUNC-303deb: Confirmed Week-mode selected-day deletion shall atomically delete exactly the previewed IDs and revisions and shall reject the operation without partial deletion when selected-day membership or any revision changed after confirmation opened.
- [ ] FUNC-303df: Worklogs modes shall render the same `Day`/`Week`/`Month` view selector beside or directly below their primary heading and use brackets as a non-color indication of the active mode; lowercase `d`, `w`, and `m` shall select Day, Week, and Month, while uppercase `D` shall initiate deletion only in Day or Week mode.
- [ ] FUNC-303dg: Month mode shall show a Monday-first, seven-column calendar with each in-month date's booked duration, explicit collision and temporal markers, and a non-color selected-date indication; adjacent-month padding cells shall be empty and unselectable. Its heading shall label the calendar-month total as local booked time without implying remote delivery or month completion.
- [ ] FUNC-303dh: Month mode shall separately count empty and non-empty below-quota past dates against each date’s effective quota without netting extra hours on other dates. Count weekdays and weekends with a saved quota. Mark today in progress and future dates pending. Explain the quota reporting rule in the Actions menu.
- [ ] FUNC-303di: Month-mode left/right and `h`/`l` shall select the previous or next date. Up/down and `k`/`j` shall move by whole weeks in the same weekday column. Both shall pass over skipped dates and stop at the displayed month boundary. Page Up/Page Down shall change calendar months and clamp the selected day number to the destination month's last date; left click shall select an in-month calendar cell, Enter shall open Day mode, and `t` shall select today in its month.
- [ ] FUNC-303dj: Month mode shall show selected-day booked time, temporal state or quota shortfall, collision warnings, and a short worklog preview beneath the calendar; the current-state timeline and its legend may collapse as space decreases. Add and add from preset shall use the selected date and the ordinary guarded worklog form; Edit and Delete shall require opening Day mode, and no whole-month mutation shall be exposed.
- [ ] FUNC-303e: Worklogs shall support single local worklog add, edit, and explicitly confirmed delete while preserving existing validation, collision, and optimistic-revision rules; the selected-worklog detail shall display its created and last-updated timestamps in the effective local timezone.
- [ ] FUNC-303ea: Day-mode selected-worklog detail shall display `Local issue total` as the all-time sum of durations for active local worklogs whose issue key exactly equals the selected worklog's issue key; trash and remote worklogs shall be excluded.
- [ ] FUNC-303eaa: Day-mode selected-worklog detail shall show an available local issue title and, for a positive effective maximum estimate, `Estimate used` as the all-time active local issue total divided by that estimate with one decimal percentage and logged/estimate durations; values above 100% shall remain uncapped and show the excess duration. Missing or non-positive estimates shall omit usage, and loading or failed totals shall never appear as zero or a completed metric. Estimates shall be informational and shall not block worklog creation; timestamps, identifiers, and description detail may collapse as the workspace shrinks to preserve issue metrics.
- [ ] FUNC-303eb: Worklogs Day mode shall expose uppercase `M` Move only for a loaded selected worklog; Move shall retain that worklog's ID and preview its original and proposed local time windows and the proposed interval on the day timeline. Up/down arrows shall step chronologically through deduplicated valid destinations immediately before or after each other booking, at the effective day start, and ending at the effective day end. The source shall be excluded from occupancy; the complete moved interval shall fit inside the effective workday on the source's local date, avoid reserved lunch and all other active bookings including intervals starting on another date, and preserve duration, issue, description, and creation time without splitting or shifting other rows.
- [ ] FUNC-303ec: Move shall initially retain the original start, require `Ctrl+S` to save a changed valid destination, use `Esc` to cancel without writing, and offer `r` to explicitly refresh the source and positions. Boundary navigation shall explain when no further valid position exists; unchanged or unavailable destinations and loading previews shall not submit. Saving shall prevent duplicate submissions and interaction changes until completion, preserve selection by ID after table reordering, and record the mutation as worklog-update activity. External changes shall invalidate the preview before saving; changed availability shall refresh positions without automatically saving, and stale or deleted sources shall block saving until explicitly refreshed or canceled. Move guidance shall appear only in the action bar.

- [ ] FUNC-303f: TUI Add shall expose `Fit`, `Fill`, and `Manual` placement modes, default to `Fill`, and apply automatic placement only to the currently selected local day.
- [ ] FUNC-303fa: TUI `Fit` shall preview and create one continuous worklog in the earliest valid free slot, while TUI `Fill` shall preview and atomically create one or more worklogs across the earliest valid free slots.
- [ ] FUNC-303fb: TUI automatic-placement previews shall require issue and duration, show the resulting local time windows before submission, ignore obsolete generations, and preserve the draft while recalculating after external changes.
- [ ] FUNC-303fba: TUI Add shall identify the selected day, show its booked duration and remaining daily quota, explain the selected placement mode, and visually separate direct-entry worklog details, user-controlled placement, and calculated output using persistent non-color structure, including one blank row between the final worklog field and Placement and one blank row between the calculated timeline and its legend when the legend is shown; at the minimum viewport its essential fields, validation, placement options and first exact proposed interval shall remain visible before secondary timeline chrome; `F2` shall expose every proposed interval and the complete description in scrollable details; its calculated timeline shall distinguish booked time, the proposed placement, lunch, and free time, and shall omit the `lunch` and `free` legend items when no matching cell is rendered. Save and cancel shortcuts shall appear only in the form action bar, while secondary placement explanation and calculated detail may collapse before the three group cues at the minimum supported viewport.
- [ ] FUNC-303fbaa: When a preview extends past the configured `day_end`, the TUI timeline shall extend through the latest preview end on the selected local day; its proposed regular and overtime portions shall follow the cumulative daily-quota rule, independently of the configured clock boundaries.
- [ ] FUNC-303fbb: A successful TUI automatic-placement preview shall show the number of worklogs to be created, the first resulting local time windows, and the projected daily total relative to the date’s effective quota.
- [ ] FUNC-303fbc: TUI Add and Edit shall asynchronously show the entered issue's available local title and effective maximum estimate without contacting remote adapters, including before duration is entered; secondary issue information may collapse when space is exhausted.
- [ ] FUNC-303fbd: TUI Add shall asynchronously query the local issue catalog by case-insensitive prefix for bounded Issue-field completion, order used keys by latest local entry before unused catalog keys, and let Tab accept the current completion without leaving the field; completion failure shall remain non-fatal and shall not contact remote adapters.
- [ ] FUNC-303fbe: After the operator leaves a non-empty Issue field, TUI Add shall asynchronously load a bounded list of distinct descriptions most recently used by that exact active local issue, expose case-insensitive prefix completion in the Description field, and require explicit Tab acceptance; description completion failure shall remain non-fatal and shall not contact remote adapters.
- [ ] FUNC-303fbf: An empty TUI Add Issue field shall offer the first key in the ordered local issue catalog and shall require explicit Tab acceptance before using it.
- [ ] FUNC-303fbg: TUI Add and Edit shall normalize unambiguous duration forms including whitespace-separated Go-duration components and `H:MM` before preview or submission, while leaving ambiguous or invalid values for ordinary validation.
- [ ] FUNC-303fbh: TUI Add and Edit shall open a local issue picker from the focused Issue field with `Ctrl+K`; it shall open in browse mode, use `/` to open case-insensitive issue-key prefix search and `Ctrl+T` to cycle prefix, worklog-description substring, and title substring search, allow paging through all matching keys, and show available titles beside keys and local last-entry dates or `Unused`. Title and description matching shall use the same Unicode lowercase mapping as local catalog search, treat substring input literally, and filter before pagination. Enter shall fill the draft without saving, and Esc shall close search before closing the picker without changing the draft.
- [ ] FUNC-303fbi: The TUI worklog form picker and Add Issue-field completion shall use the durable local issue catalog, including issues created through pulled worklogs, without deriving keys or descriptions from trash. Latest active-worklog `created_at` per key shall rank used keys, including when an older description matches; unused catalog keys shall follow by latest local update or cache refresh, with key-order ties. The separately scrollable side pane shall show available title and effective maximum estimate followed by all active worklog descriptions, each with local date and duration, preserving repeated descriptions and paging beyond the first batch.
- [ ] FUNC-303fc: TUI automatic-placement submission shall require the persisted placement to match the displayed preview; changed availability shall reject persistence and produce a refreshed preview.
- [ ] FUNC-303fd: TUI Add shall use `Ctrl+P` to cycle `Manual`, `Fit`, and `Fill`; automatic Add shall expose draft-local late-start eligibility and lunch toggles through `Ctrl+O` and `Ctrl+L` in the form action bar, label each shortcut with the action it would perform for the current state, recalculate the preview after each activation, initialize new drafts with starts at or after day end disabled and the effective lunch reserved, and describe recovery without referring to CLI flags.
- [ ] FUNC-303fe: TUI Manual Add shall expose issue, local start time in `HH:MM` form, duration, and single-line description fields without supplying a potentially conflicting start value; it shall compose the start timestamp from the selected local date and entered time before reusing existing timestamp, duplicate, and overlap validation. An empty Manual Start time shall offer the maximum local end time of active worklogs starting on the selected date, rounded up to the next representable minute when necessary, through explicit Tab acceptance without moving focus or overwriting typed input; it shall offer no value when no qualifying worklog exists, the resulting end crosses the selected local-day boundary, or its local minute is ambiguous. Once issue, start time, and duration are valid, Manual Add shall preview the proposed interval in the same calculated timeline, result, legend, and projected daily total used by automatic placement; an overlapping or duplicate proposal shall remain visible with an explicit non-color conflict distinction. TUI Edit shall retain its complete local date-time field. Detected duplicates or overlaps shall require a separate explicit force confirmation.
- [ ] FUNC-303ff: TUI Edit shall remain manual and shall not reposition a record through Fit or Fill.
- [ ] FUNC-303g: A stale edit shall preserve its draft, block submission, and offer confirmed reload; a stale delete shall reload the worklog view without forcing deletion.
- [ ] FUNC-303h: The TUI shall poll SQLite external-change state once per second, refresh idle worklog views while preserving selection by ID, and mark open editors stale without overwriting drafts.
- [ ] FUNC-303i: Status and worklog refreshes shall ignore late results from obsolete request generations.
- [ ] FUNC-303j: The TUI shall support numbered tab activation that immediately focuses the destination workspace, Tab/Shift+Tab panel focus cycling, Status `s`/`c` or left/right subview selection, `w` Week mode, Worklogs `m` Month mode, lowercase `d` Day mode, uppercase `D` mode-specific deletion, mode-aware arrow and Vim navigation, Month Page Up/Page Down navigation, `↑`/`↓` worklog-form field navigation alongside Tab/Shift+Tab, `t` today, Worklogs `a` blank add and uppercase `A` add from preset, Day-mode `e` edit and uppercase `M` move, `r` refresh, `?` searchable contextual Actions, `/` local Day filtering, Enter to open Day worklog details or the selected Week or Month date, `Esc` cancel, Add and Edit `Ctrl+K` issue search, `Ctrl+P` placement cycling, automatic-Add `Ctrl+O` late-start eligibility and `Ctrl+L` lunch toggles, `Ctrl+S` save, `F2` expanded draft or inspector details, `q` quit, and `Ctrl+C` interrupt; displayed key-to-action guidance shall appear only in the action bar and the shared Actions menu except for the six numbered destination labels in the rail, Placement shall stay outside ordinary form traversal, Enter shall advance single-line fields, and Enter on Description shall save through the same guarded path as `Ctrl+S`.
- [ ] FUNC-303j1: Worklog, preset, issue and reconciliation-plan editors shall preserve dirty drafts when Esc first opens a discard confirmation; canceling that confirmation shall retain entered values and focus, while confirming shall discard them. Untouched drafts shall close immediately. Worklog, preset and issue stale-save confirmations shall offer the same explicit reload flow, retain the draft when canceled or reloading fails, and reload the current record by stable identity when confirmed, including a renamed preset.
- [ ] FUNC-303j2: Worklog, preset and issue saves and assignment saves shall prevent repeated submission and ordinary interaction until completion; the footer and Actions shall expose only supported busy-state actions. Validation shall identify the first invalid field, retain the entered value, focus that field after submission, show a concise nearby correction, and make complete error text accessible in expanded details.
- [ ] FUNC-303j3: Empty data, an empty selected date and no matching results shall explain their condition and a useful next action without duplicating shortcut guidance outside the action bar. A failed Status check shall show unavailable results rather than zero successful checks or zero errors.
- [ ] FUNC-303j0: `?` shall open a searchable contextual Actions dialog from every view, editor, picker, confirmation, detail pane, search field, and running operation. Help shall preserve the underlying window, draft, input cursor, focus, selection, scroll, and confirmation, continue asynchronous results, and list only actions handled by that live context. Typing shall filter actions, arrows shall select, Enter shall dispatch the same guarded action as its keyboard shortcut, and Esc or `?` shall close help without changing the underlying state; Enter shall first close help and then dispatch to the current context. Actions requiring confirmation shall retain that confirmation. `/` shall consistently start Find in searchable lists and pickers; once a search input is focused, ordinary characters including `/` shall edit the query. `?` shall remain reserved for help; pasted question marks shall remain text where paste is supported.
- [ ] FUNC-303ja: A left mouse click shall activate any available Status, Worklogs, Trash, Presets, Plans, or Issues rail row and immediately focus its workspace; keyboard rail browsing shall retain rail focus until Enter or Space transfers focus to the selected destination workspace, and navigation clicks shall be ignored while a form, operation, or confirmation is open and while resize guidance is displayed.
- [ ] FUNC-303jb: Trash shall share the selected local date with Worklogs, default to Day mode and All scope, preserve its Day/Week and All/Local/Remote selections during the session, and use `s` to cycle scope.
- [ ] FUNC-303jc: Trash Day mode shall list archived rows for the selected original-start date and use uppercase `R` to restore the selected local row; selecting a remote row shall explain that it is audit-only, and selected-item detail shall describe restore eligibility without repeating the restore shortcut shown in the action bar.
- [ ] FUNC-303jd: Trash Week mode shall summarize local and remote trash by Monday-through-Sunday day and use uppercase `R` to atomically restore the exact confirmed local subset for the selected day while leaving remote rows untouched; selected-day detail shall describe atomic restoration without repeating the restore shortcut shown in the action bar.
- [ ] FUNC-303je: Trash restore confirmation shall show date, count, duration, reason or origin, original ID for a single row, and a reconciliation-drift warning for pull-origin trash.
- [ ] FUNC-303k: Terminals smaller than 100 columns by 28 rows shall show only resize guidance while retaining loaded application state.
- [ ] FUNC-303ka: The bordered action bar shall be the TUI's only bottom element and shall display transient guidance and validation notices on the same row as essential action controls without adding a separate persistent status strip; outcomes persisted as activity shall not be repeated in the action bar.
- [ ] FUNC-303l: Normal TUI quit shall exit 0, non-terminal invocation or command validation shall exit 2, explicit interruption shall exit 130, and unexpected runtime failure shall exit 1.
- [ ] FUNC-303m: The TUI action bar shall use one content row beneath its separator, prioritize contextual actions, and leave destination navigation in the rail and Actions menu.
- [ ] FUNC-303n: The Presets tab shall list recency-ordered presets, show selected-preset detail, and support add, edit, confirmed permanent delete, refresh, and keyboard row navigation. Its delete action shall say `Delete preset`, and confirmation shall state that the preset cannot be restored while existing worklogs remain unaffected.
- [ ] FUNC-303na: The Issues tab shall show lifetime active local issue budgets in a dominant list with a selected-issue inspector, optional title and epic, effective estimate source, readable lifetime logged and remaining durations in list rows, and separate overruns; missing estimates, partial totals, loading, empty, and failed states shall remain explicit without remote requests. The Issues list heading shall show the matching issue count without aggregate remaining-time, overrun, or unestimated counts; group budgets shall remain available in Epics and the issue inspector.
- [ ] FUNC-303nb: Issues `t` shall toggle Issues and Epics views; Epics shall show group budgets with estimate coverage and a distinct ungrouped bucket, and Enter shall drill into the selected group's members. `/` shall open Find; Issues shall expose separately labeled `Issues` (key, title, and epic substrings) and `Worklog text` (description substrings) modes through `Ctrl+T`, with independent query text retained while switching. Both modes shall return unique issue rows in the current sort and epic scope, preserving marks and selection when possible. Matching shall be literal and case-insensitive using the catalog's Unicode lowercase mapping; Worklog text shall search every active local worklog across all dates, independently of loaded preview pages, and exclude trash and additional remote rows. Worklog text queries shall run asynchronously with debouncing, discard obsolete results, and expose loading, empty, and failure states with retry through `r` after leaving search editing. Search shall not change lifetime budgets. Epics Find shall search group names. With no active range or marked batch, Esc shall clear search and then return a member list to its selected group, preserving view context and selection.
- [ ] FUNC-303nc: Issues `a` shall add a key with independently optional title, manual maximum estimate, and epic; `e` shall edit the selected issue's optional fields while keeping its key immutable. Forms for new issues shall omit blank optional fields; while editing, blank optional fields shall clear local values, clearing a title or estimate shall reveal its cached Jira value; editors shall populate only manual fields so saving unrelated edits cannot create overrides, `Ctrl+S` or Enter on the final Epic field shall save through shared validation, and Esc shall cancel without writing. New issues created within a group member view shall inherit that group. Add and edit shall wait for an available catalog.
- [ ] FUNC-303nd: Issues shall support keyboard row navigation and `r` refresh and shall expose full metadata in the list inspector without a separate issue-details view. Relevant local changes shall refresh budgets while preserving selection, and unavailable queries or validation failures shall expose an actionable retry or correction without displaying unavailable budgets as zero.
- [ ] FUNC-303ne: Issues `s` shall open a sort menu with natural issue key ascending, remaining descending, overrun descending, title A–Z, logged time descending, and creation time descending; Epics shall offer name A–Z, remaining descending, overrun descending, and logged time descending. Enter shall apply and Esc shall cancel. Issues shall default to newest local creation first, including group member views; Epics shall default to name A–Z. Each view shall retain its own choice for the session, show the active sort near the list heading, preserve selection by issue key or epic name across sorting and refresh, and retain the issue sort in epic member lists. Missing values for the selected sort shall sort last; logged time shall remain known regardless of estimate availability and unused issues shall have zero logged time. Ties shall use natural issue keys or case-insensitive epic names with deterministic case ties and ungrouped last among ties. Sorting shall not change totals or hide exhausted estimates.
- [ ] FUNC-303nf: Issues, epic members, and Epics shall support Page Up/Page Down jumps across one visible page with one item of overlap and Home/End selection of the first/last matching item, clamped without wrapping. Paging shall use the current filtered order and available viewport after headers, wrapped summaries, search, resize, and Activity; epic pages shall account for whole group row heights and advance at least one item when a group fills the viewport. The inspector shall follow the selected item. While editing search text, Home/End shall retain cursor behavior; details shall retain their independent scrolling behavior. These commands shall be discoverable in Actions and compact page and sort hints shall appear in the action bar.
- [ ] FUNC-303ng: Issues and epic member lists shall separate row focus from a marked batch: Space shall toggle the focused issue and advance, `v` shall start or finish a contiguous selection range in the current filtered sort order, `V` shall do the same for unselection, and Ctrl+A shall mark all matching issues. Range navigation shall use existing arrows, paging, and Home/End; shrinking a range shall restore prior marks outside it. Esc shall finish a range, then clear marks, then clear search or leave the group. Search editing shall retain text-input behavior. Marks shall follow issue keys across sorting, filtering, view changes, refresh, and resize; changing the ordered view or refreshing shall finish any range. The list shall show color-independent marks, total selection count, and a count outside the current view; unavailable selected keys shall be removed with feedback.
- [ ] FUNC-303nh: Issues `b` shall open a bulk epic picker for marked issues when the catalog is available, showing the frozen batch count, issue-key preview, and hidden selection count. Users shall choose a matching existing local epic, enter a new local name, or explicitly choose no epic to remove assignment; blank input shall never silently clear assignments. Enter shall atomically apply epic-only patches to the entire selected batch, including hidden selections, without changing titles, estimates, or worklogs. Success shall clear the submitted marks and refresh issue and epic totals; cancel, validation, or write failure shall retain the batch and focus, and failed writes shall retain the destination for retry. External changes shall block stale application until the picker is reopened. Saving shall prevent duplicate submissions, and the picker shall fit the supported viewport with scrolling destinations and discoverable shortcuts.
- [ ] FUNC-303nj: Issues and epic member lists shall provide Shift+R to fetch Jira summary and original estimate seconds for the frozen marked batch, including hidden issues, or the focused issue when no marks exist. Explicit keys shall include unused issues. Unique configured ownership shall select the original issue’s Jira Cloud or Data Center instance without reporting remapping; absent ownership may use one unrouted instance, while ambiguous ownership or no unique default shall fail that issue with a configuration error. Requests shall run asynchronously with progress and guarded submission. Each successful issue shall atomically cache title, nullable positive estimate, source, and refresh time, clear its submitted mark, and refresh local budgets while preserving focus and sort. Manual titles and estimates shall override cached values; epic assignments, creation timestamps, local updates, and worklogs shall be preserved. Absent or nonpositive Jira estimates shall clear cached estimates and remain unknown; failed requests shall retain prior cache values and remain selected for retry. Esc shall stop pending requests, preserve committed updates, and retain failed and unfinished keys as marked. The issue list inspector shall expose cached Jira values, source, refresh time, and active manual overrides. Ordinary catalog reads and lowercase r shall remain local.
- [ ] FUNC-303ni: Selecting an issue shall immediately load its worklog history in the existing right inspector alongside complete metadata, without requiring Enter and while retaining list focus. The inspector shall retain the full title, local creation time, effective estimate source, cached Jira title and estimate, adapter instance, refresh time, manual-override indicators, epic assignment including ungrouped state, and epic effort totals. History shall include every active local worklog across all dates, preserve repeated descriptions in latest-entry order, and show local start date/time, duration, and wrapped full description. Worklog text search shall visibly mark matching entries, including without color, and automatically reveal the first match, fetching additional pages when needed while retaining access to the complete history. Tab/Shift+Tab shall traverse the issue list, metadata, and history regions as part of panel focus traversal; metadata shall wrap full values and scroll independently using arrows or j/k, Page Up/Down, and Home/End; while history is focused, arrows or j/k shall scroll, Page Up/Down shall follow its visible height, Home/End shall reach the first/last content and fetch remaining pages, and Esc or left shall return focus to the issue list. `r` shall refresh metadata and history and retry failures; relevant local or external changes shall restart affected history. Late results for obsolete selections, queries, or refresh generations shall be discarded. Empty, loading, partial-page, and failed states shall be explicit, retaining loaded history on a page failure. The inspector shall fit the minimum supported viewport and Activity layout with persistent issue budgets and separate scrollable metadata and history regions, preserving visible worklog content without truncating metadata values. Esc or left from either inspector region shall return to the list. Focus changes and help shall preserve list filter, sort, selection, marked batch, and independent scroll positions.
- [ ] FUNC-303nk: In Issues and epic member lists with marked issues, `y` and the Actions menu shall copy every marked issue key to the local clipboard, including marks outside the current view. The clipboard shall contain one key per line in natural issue-key order, without a trailing newline. Copy shall preserve marks, the active range, filter, and cursor. The write shall have a deadline. Success shall show the copied and hidden counts when applicable, and failure shall explain the clipboard error and allow retry. The next navigation or selection action shall clear the notice and suppress feedback from a write still in progress.
- [ ] FUNC-303o: TUI preset add and edit shall expose name, issue, local start time, duration, and description and shall reuse local issue and issue-scoped description completion.
- [ ] FUNC-303p: In every Worklogs mode, lowercase `a` shall open the blank Add form directly and uppercase `A` shall open a preset picker in browse mode; `/` shall reveal and focus its prefix-search field, and picker shortcuts shall appear only in the action bar. Arrow, Page Up/Down, and Home/End navigation shall keep the selected preset visible before Enter chooses it, and show its position and total in the filtered list. When no presets exist, uppercase `A` shall leave Worklogs unchanged and explain that a preset can be created in the Presets tab.
- [ ] FUNC-303q: Selecting a preset shall open the ordinary editable Add form in Manual placement on the selected day with preset values prefilled.
- [ ] FUNC-303r: A stale or deleted source preset shall preserve the populated worklog draft, detach it from the preset, and require the operator to review and save again.
- [ ] FUNC-303s: Preset editors and deletes shall use optimistic revisions, and external changes shall refresh idle preset views while preserving stale drafts.
- [ ] FUNC-303t: The TUI shall persist foreground Status, Worklogs, Trash, and Presets refreshes and mutations as activity while excluding startup loads, navigation, polling, completion, previews, external reloads, drawer reads, and canceled confirmations.
- [ ] FUNC-303u: Lowercase `g` shall toggle a global seven-row Activity drawer beneath the workspace in the right panel and shall be discoverable through the Actions menu; the drawer shall show persisted CLI and TUI worklog and schedule mutations, local issue metadata or epic assignment batches, trash restores, preset mutations or applications, and plan reconcile, apply, or retry attempts in every lifecycle state while excluding reads, refreshes, setup and remote metadata refresh, and the CLI TUI launcher; those visible activity outcomes shall not be repeated in the action bar; Enter or `F2` on Activity shall expose the selected entry’s full summary, timestamps, state and error in scrollable details; when open, Tab shall include the drawer in panel focus, arrow or `j`/`k` keys shall select entries, Page Up/Page Down shall page, Home/End shall jump to the oldest/newest entry, `r` shall refresh it, and left click shall focus or select it.
- [ ] FUNC-303v: The Activity drawer shall be hidden by default, preserve selection by activity ID, follow new entries only while the newest entry is selected, and be temporarily suppressed while a form, picker, Actions, details, or confirmation overlay is open.
- [ ] FUNC-303w: Plans shall share the selected local date with Worklogs, default to Week view, and show the 100 most recent saved plans created during the selected local Monday-through-Sunday week; allow `d`/`w` to switch between the selected day and week, `h`/`l` to move by one day or week, and `t` to return to today; preserve selection by plan ID and let pending reviews finish across same-range list refreshes; reset selection to the newest available plan when the range changes; summarize visible unapplied, failed, and uncertain ready scopes in the rail; and open a saved local-only scope review without contacting remote adapters.
- [ ] FUNC-303x: TUI reconcile shall require an explicit Push or Pull direction, a selected Day, Week, or custom inclusive local-date window, and either all valid configured targets or one explicitly selected target; a single selected Jira push target shall allow automatic or explicit configured route-profile selection, and the TUI shall display the effective direction, window, target, and profile before confirmation. Plan-creation shortcuts shall appear only in the action bar.
- [ ] FUNC-303y: Confirmed TUI reconcile shall inspect remote state and save a reviewable plan without applying it, shall expose live phase and scope progress, and shall distinguish exact-match no-plan, partial, canceled, validation, and failure outcomes.
- [ ] FUNC-303z: Plan review shall default to actionable scopes whose planning status is `ready`, allow all scopes to be shown, order execution groups as not applied, failed, uncertain, then completed, and expose target, route profile, planned action, comparison state, execution state, reason, and matched/create/delete counts.
- [ ] FUNC-303z0: Plan scope review shall display saved local and remote row counts and durations at planning time, the projected destination labelled `Planned destination`, and saved desired entries when present. Failed or missing remote inspection shall be shown as unavailable; review shall not infer per-row matches or deletions from aggregate counts or contact remote adapters.
- [ ] FUNC-303z1: Plan scope review shall show `Last execution` for the selected scope with its effective execution state, latest saved attempt timestamp in the configured local timezone, and result or error message, or explicitly indicate no attempt. Full messages shall remain accessible through scrollable scope details. Stale pending attempts shall explain their unconfirmed outcome when effectively uncertain. Apply and retry shall show operation progress and reload saved execution details as scopes complete and on completion, cancellation, or failure, preserving selection by scope ID; scopes excluded from retry shall retain their saved results. Review shall read execution details locally without altering planning snapshots or presenting projected counts as actual execution results.
- [ ] FUNC-303za: TUI plan apply shall be exposed only while an unapplied `ready` scope exists and shall execute the complete eligible saved plan through the shared reconcile service only after confirmation names its direction, eligible scope count, create count, delete count, and whether local or remote worklogs may change. A partially selected shared push target shall count as verification only, and a change to the selection after confirmation opens shall require a new review.
- [ ] FUNC-303zb: TUI plan retry shall expose failed and uncertain retries as separate confirmed actions only while matching `ready` scopes exist, and uncertain retry copy shall explain that an earlier remote mutation may already have succeeded.
- [ ] FUNC-303zc: A running TUI reconcile, apply, or retry operation shall reject duplicate actions, remain cancellable with Esc or Ctrl+C, and refresh Plans, Worklogs, and Trash after completion as applicable.
- [ ] FUNC-303zd: Foreground TUI reconcile, plan apply, and plan retry operations shall be recorded as activity without persisting payloads, descriptions, URLs, configuration values, or credentials.
- [ ] FUNC-303ze: TUI apply and retry completion, failure, or cancellation shall open dismissible, scrollable result details with actual execution counts, per-adapter outcomes, full scope errors, and warnings, preserving partial results and selected-plan review across activity completion and plan reloads. Reconcile failures and saved partial inspection failures shall expose their actual errors in result details. Activity shall classify all-failed execution as failed and mixed completed execution as partial without repeating outcomes in the action bar.

## Out of Scope
- [ ] FUNC-304: TUI Totals, a standalone cross-date worklog results view or remote worklog search, multi-day automatic placement, batch shift, arbitrary filtered batch delete or restore beyond Week-mode selected-day operations, payload apply, recurring preset schedules, and preset import or export shall remain deferred.
