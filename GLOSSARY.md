# Workledger

Workledger records work locally, helps place it within a workday, and prepares changes for review before synchronizing with Jira or Clockify.

## Language

### Worklogs

**Local ledger**\
Workledger’s authoritative record of local **worklogs**.

**Worklog**\
A record of work performed, with a start time, duration, description, and optional **issue key**. An active local worklog is part of the **local ledger** and contributes to **booked time**.

**Unassigned worklog**\
A **worklog** without an **issue key**. It counts toward **booked time** and stays local until assigned.

**Worklog assignment**\
The association between a **worklog** and a **local issue**. Changing or clearing an assignment preserves the worklog’s identity and timing.

**Worklog preset**\
A named template with a local start time, duration, description, and optional **issue key**. Applying it for a date creates an independent **worklog**.

**Trash**\
The archive of deleted **worklogs**. Eligible local entries can be restored to the **local ledger**, while entries deleted from a remote tracker are retained as evidence of the deletion.

### Daily planning

**Daily schedule**\
The workday start, workday end, reserved lunch interval if any, and **daily quota** that apply to a local calendar date.

**Date override**\
A saved value for one field of a **daily schedule** on a specific local calendar date. Each field can inherit its default independently.

**Booked time**\
The sum of active local **worklog** durations within the period being measured. On a given day, only the portion of each worklog within that date counts, and overlapping worklogs each contribute their duration.

**Daily quota**\
The target amount of **booked time** for a local calendar date. Bookings can continue after that target is met.

**Overtime**\
The portion of a date’s **booked time** beyond its **daily quota**. Work at any hour can contribute to it.

**Collision**\
An overlap in time between active local **worklogs**, regardless of **worklog assignment**.

**Free slot**\
A continuous interval available for placement under the applicable **daily schedule**, accounting for reserved lunch and existing **worklogs**.

**Fit**\
Automatic placement of the requested duration as one **worklog** in the earliest eligible **free slot** that can hold it.

**Fill**\
Automatic placement of the requested duration across eligible **free slots** in chronological order, creating one or more **worklogs** as needed.

### Issues and effort

**Issue key**\
An identifier in `<PROJECTKEY>-<NUMBER>` form that can associate a **worklog** with a **local issue** and guide tracker **routing**.

**Issue prefix**\
The project part of an **issue key**, such as `PROJ` in `PROJ-123`.

**Local issue**\
A work item known to Workledger by its **issue key**, with an optional title, **maximum estimate**, and **local epic**. A local issue can exist with no **worklogs**.

**Local epic**\
A named Workledger grouping of **local issues**. Each issue belongs to at most one local epic.\
_Avoid “Jira epic” for this term._

**Issue pull**\
An import into Workledger of Jira issues assigned to the connected Jira user, including issues without worklogs. It adds **local issues** and refreshes their Jira metadata.

**Maximum estimate**\
An optional effort budget for a **local issue**, supplied manually or inherited from Jira’s original estimate. A manual value takes precedence.

**Remaining time**\
The unused portion of a **maximum estimate** after subtracting the issue’s lifetime **booked time**, with a floor of zero. It is unknown when the issue has no estimate.

**Overrun**\
The portion of a **local issue**’s lifetime **booked time** above its **maximum estimate**.

### Tracker synchronization

**Adapter instance**\
A configured Jira site or the configured Clockify workspace and user that Workledger can compare with the **local ledger** or use for **reconcile**.

**Routing**\
The rules that resolve a local **issue key** to its remote destination. Jira routes through **route profiles**, while Clockify maps the **issue prefix** to a project.

**Route profile**\
A named set of Jira routing rules on an **adapter instance**. A profile either preserves source **issue keys** or maps their **issue prefixes** to **reporting targets**.

**Reporting target**\
A Jira issue designated to receive copies of **worklogs** from one or more source **issue prefixes**. Each copy retains its source **issue key** for attribution.

**Totals comparison**\
A comparison of the durations recorded locally and remotely for an **adapter instance**, by day and across a selected date window. Equal totals can include different **worklogs**.

**Reconcile**\
The comparison of the **local ledger** and remote worklogs for a selected date window in one direction, **pull** or **push**. It produces findings and may record proposed changes in a **saved plan**.

**Pull**\
The **reconcile** direction in which remote **worklogs** are candidates for merging into the **local ledger**.

**Push**\
The **reconcile** direction in which assigned local **worklogs** define the desired remote worklogs. Its proposed changes can include remote **cleanup**.

**Reconcile scope**\
The unit of comparison for one **adapter instance**, issue, and selected date window. Several source issues can contribute to one **reporting target** scope.

**Saved plan**\
A record of a **reconcile** run prepared for review and execution. It keeps the proposed changes and what was observed for each **reconcile scope**.

**Plan item**\
The part of a **saved plan** that records one **reconcile scope**, its planning result, and any proposed action.

**Cleanup**\
The removal of remote worklogs that have no matching desired worklog within a **push** scope.

**Planning status**\
The overall outcome recorded when preparing a **saved plan**. Each **plan item** has its own **plan status**.

**Plan status**\
The classification given to a **plan item** during **reconcile**, such as ready, blocked, or skipped.

**Execution state**\
The current outcome of carrying out a **saved plan** or **plan item**, based on its **delivery attempts**. An uncertain outcome means Workledger could not verify what took effect.

**Delivery attempt**\
A record of an attempt to apply or retry the proposed change for a **plan item**, including its outcome when known.
