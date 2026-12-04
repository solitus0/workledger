# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project aims to follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.1.14] - 2026-12-04

### Added
- Daily schedule overrides for workday start, end, lunch, and quota. Use `worklogs schedule show` or `worklogs schedule set` with `--date YYYY-MM-DD`, or press `s` in TUI Worklogs Day, Week, or Month. Each field can inherit its default independently. See [daily schedules](docs/usage.md#override-a-daily-schedule).
- `--json`, `--plain`, and `--preview`, structured command help, generated man pages, and PowerShell completion.
- A config-free local ledger with platform and XDG paths, configuration provenance, and explicit live checks through `status check`.
- `worklogs fit`, `worklogs fill`, `plan push`, and `plan pull` as direct commands. `--offline` blocks tracker access, and `--timeout` sets a deadline for context-aware work.
- Named confirmation and exact deletion review for destructive pushes. A changed remote deletion set requires a new plan.
- Review tokens for safe retries of automatic placement and relative shift. Single-worklog deletion and batch issue metadata updates also support previews.

### Changed
- **Upgrade required.** Run `workledger init` to add daily schedule storage to an existing ledger while preserving its worklogs.
- **CLI migration.** Errors moved to stderr. Scripts should read the error envelope there and use `3` for auth or permission, `4` for missing resources, and `5` for conflicts or preconditions. Success JSON keeps its existing fields. Use `--version` for version and `-v` for verbosity.
- Permanent trash clearing now requires `--confirm all-trash`. Use `--preview` to see the affected records.
- Mixed adapter totals exit `6`. JSON mode suppresses progress so stderr has a single diagnostic on errors.
- Bare `status` and `init` are local. Use `status check` for tracker connectivity and provide Clockify IDs explicitly during setup.
- `worklogs context` reports each date’s effective schedule and quota. TUI Fit, Fill, and Move previews show the schedule and bookings used to calculate the proposed times. Week and Month report quota for weekends with a saved quota, including zero.
- Lists and date-filtered mutations honor exact local-date membership across midnight clock rollbacks. Split filters expose `filters.effective.date_spans` in JSON. Reconcile and totals suggest a continuous range when the selected dates are split.

### Fixed
- When a concurrent booking takes the last slot, the TUI refreshes the placement preview and keeps the draft. Local saves preserve pending refreshes from other processes.
- Saved-plan reviews refresh after external execution and stay selected across same-range reloads. Reconcile explains exact matches and no matching routes even when Activity is enabled.
- Worklog updates and shifts validate against the state inside their write transaction. Pull applies record the successful attempt in the same commit as the local merge and preserve source timestamps in trash.
- TUI keyboard input, paste, and Actions follow the active dialog.
- Jira Cloud errors in totals stay short and omit upstream HTML pages.

## [0.1.13] - 2026-11-22

### Added
- `worklogs add`, `worklogs update`, and `worklogs apply` accept arbitrary JSON metadata that stays local and survives moves, trash, and restore. Add and update accept inline JSON, a file, or stdin. `worklogs update --dry` previews the before and after values, and `--clear-metadata` unsets metadata.
- `worklogs list` can match a JSON scalar or array member using `--metadata-path` and `--metadata-value`. Use `--fields metadata` to show metadata in list and search results.
- `workledger issues pull` imports issues assigned to the authenticated user across configured Jira Cloud and Data Center instances, including issues without worklogs. It reports changed catalog entries and per-instance failures.
- `worklogs-scavenger` collects historical Codex work into an editable handoff with item IDs, source links, and evidence of relative effort.
- Press `y` in TUI Issues or epic member lists to copy marked issue keys in natural order, including hidden marks.

### Changed
- **Upgrade required.** Run `workledger init` to add metadata storage to an existing database while preserving its worklogs.
- `worklogs-creator` replaces `session-worklog-creator` and accepts current-chat work, pasted notes, and scavenger handoffs. It requires explicit booking authorization and infers Jira keys from relevant Git evidence only when placement produces one record. Known Codex thread IDs are stored as metadata and used to surface possible repeat bookings.
- Ctrl+K opens the TUI issue picker from the Issue field in Edit. Choosing an issue fills the draft for explicit save.

### Fixed
- TUI timelines show unbooked gaps between early or late bookings and configured work hours.
- `worklogs apply` checks conflicts inside the write transaction so concurrent submissions of the same payload cannot both book the same time with conflict checks enabled.

### Removed
- Removed the repository copies of the `no-backcompat-coding` and `specs-organizer` skills.

## [0.1.12] - 2026-11-04

### Added
- TUI draft-discard protection, shared stale-record reload, full draft and error details through F2, Activity details, and visible line positions in scrollable dialogs.
- `worklogs list --unassigned` lists keyless worklogs across all dates, oldest first, with optional date narrowing. It cannot be combined with issue, issue-prefix, or epic filters.
- `worklogs assign <id>... --issue <KEY> [--dry]` assigns an explicitly selected unassigned batch atomically. Missing, already assigned, stale, or conflicting entries reject the whole batch; conflicts identify worklog IDs and time windows for manual resolution.
- TUI Worklogs Unassigned view through `u`, with Space, `v`/`V`, and Ctrl+A selection in Day and Unassigned lists. Marks survive date, filter, view, refresh, and resize changes, with counts for hidden selections. `b` opens a count-only assignment dialog; Ctrl+K opens issue search and Ctrl+T cycles Key, Description, and Title before returning the chosen issue to the dialog for saving.
- TUI Issues Find now switches between issue metadata and all-dates worklog-description search through Ctrl+T, retaining independent queries and highlighting matching worklogs in the preview.
- TUI plan review now shows each scope's last saved execution state, local timestamp, and full result or error separately from its planned destination, updating as apply and retry progress.
- Scrollable TUI reconcile, apply, and retry result details with actual counts, per-adapter outcomes, scope errors, warnings, and partial results. CLI execution output now exposes failed and uncertain scope errors; JSON includes scope results and selected-but-unattempted counts.

### Changed
- Workledger now introduces itself as an agent-friendly CLI, with an optional TUI, across root help, package metadata, the README, and documentation.
- TUI Issues now occupies destination 5 and Trash destination 6, including numbered shortcuts and mouse navigation.
- TUI focus colors now match the finalized Ledger W brand. Editors, selectors, compact durations, human-readable sync states, action availability, validation and busy feedback follow shared presentation rules.
- Issue keys are optional in manual and automatic worklog creation, batch input, and presets. Empty `issue_key` remains an empty string in JSON and displays as `Unassigned` in terminal output. `worklogs update <id> --issue ""` and an empty TUI Issue field clear assignment without changing other worklogs.
- Key-only assignment and clearing preserve identity, timing, duration, and description, including worklogs shorter than a subsequently increased creation minimum. Unassigned work counts toward local totals, Clockify comparisons, daily quota, and occupied time; Jira comparisons retain their existing prefix scope.
- Push skips unassigned worklogs before routing for every adapter and reports their count and duration while retaining remote-owned cleanup discovery. Clearing a key cannot undo a remote request already in flight. Pull keeps its existing saved-payload replacement within issue/date scopes; overlapping unassigned entries can coexist with imported keyed entries.
- Saved push plans now capture exact source IDs and revisions, including empty and reporting scopes. Apply and mutation-capable retries reject changed groups before Clockify tag creation or delivery while allowing independent groups to continue. Uncertain outcomes may still be verified read-only and recorded as succeeded when the saved remote result already exists.
- **Upgrade required:** Run `workledger init` to update existing issue-catalog storage guards while retaining worklogs and metadata. Saved push plans without source snapshots require fresh reconciliation before remote mutation.
- TUI Issues now previews complete metadata and paged all-dates worklog history directly in the right inspector. Tab traverses the list and independently scrollable metadata and history regions; the separate issue-details overlay is removed.
- Session worklog creation now resolves attribution from explicit selection, session evidence, branch, then a clear local title match, and saves unresolved work unassigned without requesting a key. Explicit unassigned requests are honored; work-evidence and explicit-duration gates remain. Readiness now requires both catalog search and `--unassigned` support, with incompatible executables stopping cleanly.

### Fixed
- Adapter preparation and scope failures no longer prevent independent Jira or Clockify groups from executing. Completed results survive cancellation or fatal failure, failed preparation remains retryable, and partial remote mutations retain uncertain outcomes.
- Clockify requests now share workspace pacing and rate-limit cooldowns, honor `Retry-After`, use bounded cancellable retries and a 30-second timeout, and avoid replaying unconfirmed mutations after transport or server failures. Long throttling waits fail promptly with the actual error.
- Clockify pagination now stops on empty or final pages, including short pages when `Last-Page` is absent, avoiding redundant requests.
- `workledger status` no longer emits Clockify project-mapping warnings when Clockify is not configured.

- Preset-picker selection stays visible through arrow, page and edge navigation; permanent preset deletion is labeled explicitly.
- Minimum-size forms retain placement controls and exact proposed times, Activity retains selected-worklog details, custom plan dates follow the theme, and failed diagnostic checks show unavailable results.

## [0.1.11] - 2026-10-16

### Added
- `worklogs list --epic <NAME>` lists active local worklogs by exact local epic membership across all dates, with optional date and issue filters, JSON filter metadata, and epic-name completion.
- Shift+R in TUI Issues pulls Jira titles and original estimates for marked or focused issues, preserves manual overrides, reports progress, and retains failed or canceled issues for retry.
- Immutable local issue creation timestamps and Created at sorting, applied newest first by default in the TUI; `workledger init` backfills older catalogs from their earliest surviving local timestamps.
- Logged time in TUI issue rows and epic summaries, Logged sorting, and expanded issue details with paged, scrollable all-time local worklog history.
- TUI issue multi-selection through Space, visual range selection through `v`/`V`, and filtered select-all through Ctrl+A, with an atomic local epic assignment picker through `b`; Issues/Epics switching now uses `t`.
- TUI Worklogs Month view with a Monday-first calendar, local booked totals, past-weekday quota gaps, overlap warnings, keyboard and mouse date selection, and selected-day previews and worklog creation.
- Local issue-history picker in TUI Add through `Ctrl+K`, with paged issue-key prefix, worklog-description, and title search, unused decorated issues, and a scrollable description-history pane.
- TUI Day worklog moves through `M`, with original and proposed time previews, valid positions around other bookings and workday boundaries, lunch and overlap checks, and guarded saving through `Ctrl+S`.
- Local issue catalog through `workledger issues set` and atomic JSON patch batches through `issues apply`, with optional titles, maximum estimates, and named epic groups. Worklog writes create missing local issues automatically; Jira refresh preserves optional local metadata.
- Issues catalog filtering through `--issue-prefix`, `--search`, and `--epic`, plus `issues epics` budgets with estimate coverage, lifetime active logged totals, known remaining time, and separate overruns. Estimates remain informational and never limit worklog creation.
- Sixth TUI Issues destination with Issues and Epics views, group drilldown, local search, issue creation, and optional metadata editing.
- Issues and Epics sort menus with selection retained across sorting and refresh, plus viewport-aware Page Up/Page Down and Home/End navigation through filtered lists.
- Searchable contextual TUI Actions through `?`, dispatching the same guarded keyboard actions and confirmations.
- Case-insensitive local Day worklog filtering through `/` by issue key, title, or description, preserving day totals, timeline occupancy, and available windows.
- Scrollable TUI details for worklogs, diagnostics, effective configuration, presets, trash records, and saved plan scopes, including full descriptions and saved desired entries.

### Changed
- Session-worklog guidance now checks CLI capabilities, distinguishes activities from placement fragments, and documents weekday timestamps and command-specific JSON responses.
- Unified TUI Find on `/`, separated issue-picker search modes onto Ctrl+T, and made contextual `?` Actions available in every window without losing drafts or confirmations.
- TUI Issues list headings show only the matching issue count, keeping aggregate budgets in Epics and issue details.
- **Breaking:** New worklog and preset writes now use whole-minute timing. Starts and durations round to the nearest minute before validation; automatic placement uses inward-rounded free slots and whole-minute fragments. Shift deltas round to minutes and reject zero results. Existing rows are not converted automatically, and saved plans with second-precision payloads must be reconciled again before apply or retry.
- Pull reconcile now compares minute-normalized candidates while retaining observed remote timing in totals and trash; rounding-induced duplicates or overlaps block affected scopes.
- The TUI now uses a compact navigation rail, shared title/date header, adjacent inspectors, and a single-row action bar without repeated destination shortcuts. Day browsing and placement forms share a chronological segmented timeline with proportional interval widths, explicit lunch and overtime states, and available-window summaries. Selected intervals use a bracket or caret above the bar while retaining their booked or overtime fill.
- Saved plan scope review now shows local and remote counts and durations at planning time, projected destination totals, and saved desired entries without remote requests; unavailable remote inspection is explicitly marked.
- TUI Add and shell issue completion now include decorated and cached issues, rank used keys by their latest worklog creation time, and rank unused metadata keys afterward. An empty Add issue field offers the first catalog key for explicit acceptance.
- Session worklog creation now requires evidence of work performed, generates descriptive entries from that evidence, and defaults unknown exact starts to `--fill --today`; unresolved issue selection may use one clear local title match after explicit duration is provided.

### Fixed
- Timeline overtime now starts when cumulative logged time reaches the daily quota, including within a worklog, rather than at the configured workday end. Timelines retain 15-minute cells except for the selected-day preview in Week browsing, which uses hourly cells when over quota.
- Applying retained second-precision presets now saves minute-normalized worklogs without changing the preset duration or failing its recency update; explicit initialization refreshes the duration guard.
- Issue-picker title and description searches now match Unicode case variants while preserving literal substring matching and pagination.
- Initial issue-catalog creation now uses earlier local archived-worklog creation dates without adding trash-only issues.
- Jira Cloud and Data Center worklog creation now verifies returned start time and duration against the request, stops the affected scope on disagreement, and reports requested and actual timing without automatic mutation replay.
- Worklog context now slices occupancy at local calendar midnights across 23-hour and 25-hour daylight-saving dates, preventing omitted or double-counted time in daily and monthly totals.

## [0.1.10] - 2026-09-10

### Added
- Interactive `workledger tui` workflows for status, worklogs, plans, presets, and trash.
- Bounded diagnostic history through `workledger activity list` and the global TUI Activity drawer.
- Recent local-ledger cleanup through `workledger worklogs delete --created-within <duration>`, with auditable dry-run output and recoverable trash archival.
- Permanent filtered trash deletion and full-trash clearing through `workledger trash delete` and `workledger trash clear`, with mandatory preview or explicit confirmation.
- Reusable local worklog presets with full CLI and TUI management, selected-day application, editable overrides, dry-run and conflict handling, and local preset-name completion.
- Conflict-checked local trash restoration through `workledger trash restore` and a new TUI Trash tab with Day/Week and All/Local/Remote views.
- `--scope local|remote` filtering for trash list and search commands.

### Changed
- Onboarding guidance now requires creating, reviewing, and applying a pull plan from every intended remote source for the complete first-push date window before pushing, because push may delete remote-only worklogs.
- Saved-plan item execution now uses delivery attempts as its only persisted source of truth; `workledger init` migrates legacy terminal results and removes the duplicate item lifecycle columns in a clean schema cutover.
- The TUI Activity drawer now shows only meaningful worklog, trash, preset, and plan actions, while activity outcomes no longer appear in the action bar.
- TUI Worklogs now opens a blank worklog directly with `a` and reserves uppercase `A` for adding from a preset.
- TUI rail clicks and numbered tab shortcuts now focus the activated workspace immediately, while keyboard shortcut guidance is centralized in the action bar except for numbered destination labels in the rail.
- Local worklog deletion now atomically archives restorable source identity and revision metadata instead of permanently discarding the row.
- Preview-driven worklog updates and deletes now reject stale revisions; `workledger init` adds revisions to existing stores, and the TUI detects external ledger changes without overwriting open drafts.
- Explicitly canceled plan apply/retry, status checks, and issue-metadata refreshes now return exit code `130`. Plan execution stops scheduling new target groups, leaves unscheduled scopes unattempted, and marks unconfirmed in-flight mutations uncertain while preserving confirmed successes.

### Fixed
- Preset application now commits worklog creation and recency updates atomically and rejects stale TUI preset drafts without creating a worklog.
- Applied pull plans created by older binaries no longer reappear as unapplied after migration because their terminal item results are preserved as delivery attempts.
- `workledger init` now rebuilds explicit indexes when a single truncated final SQLite page affects indexes only, preserving table rows and verifying full database integrity; writability checks no longer open the database outside SQLite and risk releasing active POSIX locks.
- Worklogs Day and Week views now use consistent one-row spacing after the view selector, while selected worklogs use compact purple focus rails separated from the legend by one blank row without changing the timeline scale or repeating table details.

## [0.1.9] - 2026-09-02

### Added
- Bash, Zsh, and Fish completion script generation with local, read-only suggestions for command values, configured targets, issue keys, worklog IDs, and saved plan IDs.
- `--tomorrow` as a shared date-window selector for CLI workflows, resolving to the next day in the configured local timezone.
- Semantic weekday date values from `mon` through `sun` for local timestamps and explicit date ranges, resolving inside the current local Monday-through-Sunday week.
- `workledger worklogs add --overtime` for explicitly allowing automatic `--fit` and `--fill` placement to start at or after the configured workday end.

### Changed
- Automatic `worklogs add --fit` and `--fill` placement now skips slots starting at or after `day_end` unless `--overtime` is supplied, while still allowing an eligible worklog that starts earlier to extend past `day_end`.

## [0.1.8] - 2026-07-02

### Changed
- Diagnostics commands are now consolidated: `workledger config` replaces `config validate`, `config env`, and `config summary`, while `workledger status` replaces `workledger doctor`, runs config/storage/env/routing/connectivity diagnostics by default, and shows authenticated identity details on successful remote checks.
- `workledger worklogs add` automatic placement now uses explicit `--fit` and `--fill` modes instead of `--snap`; `--fit` creates one continuous worklog, `--fill` can allocate across gaps, and the session worklog creator skill now uses `--fit` for unknown exact starts.
- `workledger plan reconcile` now defaults to push, can target all configured reconcile-capable targets when no `--adapter` or `--instance` is supplied, includes non-default Jira reporting profiles automatically in bare push runs, surfaces per-profile breakdowns in reconcile output, and shows persisted route profiles in `plan show`.
- `workledger worklogs delete` now permanently removes active local worklogs, and push reconcile now discovers owned remote rows directly from the selected remote scope instead of relying on local tombstones for remote cleanup planning.

### Removed
- `workledger doctor` has been removed in favor of `workledger status`.
- `workledger tombstones` commands and tombstone-backed restore flows have been removed.

### Fixed
- `workledger plan reconcile --route-profile` now fails fast when no Jira target is selected, instead of falling through to unrelated adapters such as Clockify.
- Implicit all-target reconcile validation now includes the concrete skipped-target reasons when every configured target is invalid.
- Jira pull reconcile now filters remote worklogs to configured routed `issue_prefixes` instead of importing unrelated issues from the selected instance.
- Jira Cloud push/apply now preserves already-matched ADF worklogs instead of deleting and recreating them during replace flows.

## [0.1.7] - 2026-06-23

### Added
- `workledger trash` commands for listing, searching, and showing read-only archived worklogs removed during pull merges or remote cleanup.
- `workledger plan show` now displays saved diff metrics in compact table output, including `LOCAL`, `REMOTE`, `MATCH`, `CREATE`, and `DELETE` columns.

### Changed
- `workledger plan apply` push cleanup now archives actually deleted remote rows into trash before creating missing replacement worklogs.
- `workledger plan apply` pull merges now archive removed local active rows into trash in the same SQLite transaction as the merge.
- Human-readable `plan apply` success output now reports aggregate trash archive counts without per-scope trash detail lines.
- Ordinary commands no longer create or repair SQLite schema implicitly; schema bootstrap and repair stay scoped to `workledger init`.

### Fixed
- Missing or mismatched SQLite stores now fail with clear `sqlite_store_not_ready` or `sqlite_store_schema_mismatch` errors before feature SQL runs.

## [0.1.6] - 2026-06-01

### Added
- `workledger totals` now supports `--route-profile` for Jira Cloud and Jira Data Center totals, including reporting-profile totals scoped to configured reporting target issues.

### Fixed
- Plan windows in `workledger plan` output now render in the effective local timezone instead of UTC timestamps.
- Jira push-plan `remote_missing` reason detail is now clearer for remote-missing classifications.
- Date normalization for worklog filter functions now uses the current time consistently.
- Applied remote deletes now clear matching local tombstones so they are not retried on the next sync.

## [0.1.5] - 2026-05-29

### Added
- Updating an existing worklog's issue key now creates a tombstone so the old remote entry is removed on next sync.
- Top-level `workledger tombstones` commands for viewing and managing tombstoned entries.

### Changed
- `workledger plan show` now displays only ready items by default; pass `--all` to include non-ready entries.

### Fixed
- `--instance` flag now applies correctly in `workledger worklogs totals`.
- Full config fingerprint is now used when a single-adapter plan is inserted to prevent stale matches.
- Config error message for fingerprint mismatch is now user-friendly and actionable.
- Clockify adapter deletes tombstoned entries even when the entry's tags are missing.
- Jira adapter allows create and replace plans when foreign worklogs already exist for the window.
- Jira 404 responses during reconcile are now handled gracefully instead of hard-failing.
- Reconcile output example shows the full `plan inspect` command example when no actionable items are found.

## [0.1.4] - 2026-05-26

### Added
- `workledger worklogs` issue-prefix filtering for narrower list and apply operations.

### Changed
- Shared weekday window resolution across worklog date-window selectors to keep shortcut behavior consistent.

## [0.1.3] - 2026-05-25

### Added
- Weekday shortcut flags for worklog date-window selection.
- Worklog snap support for date-window and workday inputs.
- Configurable workday start and end times for worklog flows.

### Changed
- Worklog query output now uses a `WINDOW` header and clearer time formatting.
- Worklog query results are sorted in ascending `started_at` order.
- Session worklog creation contract and skill guidance were tightened for clarity and precision.

### Fixed
- Default daily lunch time now uses `12:00-12:45`.

## [0.1.2] - 2026-05-22

### Fixed
- Jira issue-prefix matching now requires a trailing dash to avoid ambiguous routing.

## [0.1.1] - 2026-05-22

### Added
- Shared local SQLite storage preflight for write-capable CLI commands.
- `workledger doctor` local storage diagnostics with coverage for writable and unwritable storage cases.
- `workledger worklogs add --dry` preview mode for validating and rendering one would-be local worklog without writing it.
- Accepted date formats and examples in CLI help output.
- Onboarding skill and setup-command guidance for first-time configuration.
- Session worklog creator skill for generating local worklogs from session context.

### Changed
- Local write failures now return friendly `local_storage_not_writable` errors with `sqlite_path`, `parent_dir`, and `operation`.
- Read-only command paths continue to skip storage preflight, and `worklogs apply --dry` remains read-only.
- Specs and agent guidance now treat `workledger doctor` as the canonical local storage diagnostic.
- Clockify reconcile applies now pre-resolve projects and tags once before entry creation.

### Fixed
- Clockify entry creation now uses jittered goroutines to reduce burst contention during apply operations.

## [0.1.0] - 2026-05-15

### Added
- Initial MVP CLI implementation for local worklog capture, planning, status, and reconcile workflows.
- Homebrew-oriented release bootstrapping and packaging setup.
