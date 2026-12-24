# Spec Delta

## MODIFIED Requirements

### Requirement: Custom resources

`KnowledgeBase` SHALL name the knowledge repo, the writer and review App Secrets, the writer and reviewer model endpoints and names, optional model API key Secrets and the webhook Secret. `Source` SHALL name the source repo, a `KnowledgeBase` in its namespace, a requeue interval (default `1h`) and a reconcile interval (default `168h`, `0s` disables the schedule, not a reconcile that `plan` requires). Secrets SHALL be referenced by name only.

#### Scenario: Defaults

- **WHEN** a `Source` is created without intervals
- **THEN** it is requeued hourly and reconciled weekly

### Requirement: Source status

`Source` status SHALL carry a `Ready` condition, the last run time and mode, the last cursor seen, the last PR, the last error, the last successful reconcile time and the last reconcile attempt time. It SHALL carry a `Reconciled` condition that only a reconcile run changes: `False` with the failed stage as reason and the redacted error as message after a failed one, `True` after a successful one. A `plan` run that fails at the `plan` stage because only a reconcile can continue (the cursor diverged, or the range is incomplete; not a source HEAD behind the cursor) SHALL give `Ready` the reason `ReconcileRequired`. `Ready`'s transition time SHALL come from the controller clock. The controller SHALL never read the cursor from status.

#### Scenario: Successful run status

- **WHEN** a run of a `Source` succeeds and `propose` opened PR 12
- **THEN** its `Ready` condition is `True`, `lastPR.number` is 12, `lastCursor` is the commit `propose` moved the cursor to, and `lastError` is empty

#### Scenario: Failed run status

- **WHEN** a run fails in `write`
- **THEN** `Ready` is `False` with reason `WriteFailed`, `lastError` holds the redacted error, a Warning event is recorded, and the cursor on `kb-state` is unchanged

#### Scenario: Failed reconcile stays visible

- **WHEN** a reconcile run fails in `reconcile` and the following `plan` run succeeds
- **THEN** `Ready` is `True`, `Reconciled` is still `False` with reason `ReconcileFailed` and the error, `lastReconcileAttemptTime` is when the reconcile run finished and `lastReconcileTime` is unchanged

#### Scenario: Reconcile recovers

- **WHEN** a later reconcile run succeeds
- **THEN** `Reconciled` is `True` and `lastReconcileTime` is updated

#### Scenario: Plan requires a reconcile

- **WHEN** a `plan` run fails at `plan` because the cursor diverged or the range is incomplete
- **THEN** `Ready` is `False` with reason `ReconcileRequired` and the redacted error

#### Scenario: HEAD behind the cursor

- **WHEN** a `plan` run fails because the source HEAD is behind the cursor
- **THEN** `Ready` is `False` with reason `PlanFailed` and no reconcile run follows from it

#### Scenario: Diverged range in a repair

- **WHEN** the regeneration of a conflicting bot PR fails because its range diverged
- **THEN** `Ready` has reason `RepairFailed`

### Requirement: Level-triggered runs

A webhook SHALL only enqueue a `Source`. Every run SHALL plan from the `kb-state` cursor to the source HEAD, and every reconcile SHALL return a positive requeue no longer than the requeue interval and no longer than the time to the next scheduled reconcile, reconcile retry or recovery reconcile, with a minimum of one second for a recovery reconcile and for the pending retry of a due reconcile, unless the last reconcile failed and its attempt time is not recorded. A run of a `Source` whose `KnowledgeBase` is missing SHALL requeue after the requeue interval.

#### Scenario: Periodic requeue without webhook

- **WHEN** a `Source` with `requeueInterval: 1m` exists and no webhook arrives
- **THEN** the controller runs it again after about one minute

#### Scenario: Retry already due

- **WHEN** a failed reconcile's retry is due and a run of a `Source` with its `KnowledgeBase` ends without having run it
- **THEN** the requeue delay is one second

#### Scenario: Missing KnowledgeBase

- **WHEN** a failed reconcile's retry is due and the `KnowledgeBase` of the `Source` is missing
- **THEN** the requeue delay is the requeue interval

#### Scenario: Recovery is next

- **WHEN** a run ends with `Ready` reason `ReconcileRequired` and no reconcile was attempted since `Ready` turned `False`
- **THEN** the requeue delay is one second

#### Scenario: Missing KnowledgeBase during recovery

- **WHEN** a recovery reconcile is pending and the `KnowledgeBase` of the `Source` is missing
- **THEN** the requeue delay is the requeue interval

#### Scenario: Attempt time dropped during recovery

- **WHEN** a recovery reconcile failed, its attempt time was not stored, and the following `plan` run requires a reconcile again
- **THEN** the requeue delay is the requeue interval

### Requirement: Run order

A run SHALL repair the open bot PR, if any, then materialise the knowledge checkout from the GitHub tarball API at the head of the open bot PR as repaired, else of the default branch, load the routing map from the default branch, and call in order `plan.Build` (or `reconcile.Build` when a reconcile run is due, by schedule or because `Ready` has reason `ReconcileRequired`), `write.Run` and `propose.Run`.

#### Scenario: Open bot PR

- **WHEN** a clean bot PR for the source is open
- **THEN** the checkout is its head and `propose` gets that head as the knowledge base

#### Scenario: Behind bot PR

- **WHEN** the bot PR is `behind`
- **THEN** the controller updates the branch, and the checkout and `propose`'s knowledge base are the new head

#### Scenario: Conflicting bot PR

- **WHEN** the bot PR is `dirty`
- **THEN** the controller pushes the two-parent commit that regenerates the conflicting pages, and the checkout and `propose`'s knowledge base are that commit

#### Scenario: Weekly reconcile

- **WHEN** a `Source`'s reconcile interval has passed since its last reconcile
- **THEN** the run calls `reconcile.Build`, not `plan.Build`, records `lastReconcileTime`, and stops after `propose`

#### Scenario: Force-pushed source

- **WHEN** a `plan` run finds the cursor diverged and the `Source` is run again
- **THEN** that run is a reconcile before `reconcileInterval` has passed, the cursor is re-anchored, `lastReconcileTime` is set and the run after it is a `plan`

### Requirement: Failed reconcile backoff

After a failed reconcile run, at any stage, the next run of that `Source` SHALL be a `plan` run, and the reconcile SHALL be retried after a backoff derived from status: the time the reconcile was overdue when the attempt finished, at least the requeue interval and at most 24h. A reconcile interval of `0s` SHALL disable these retries too.

While `Ready` has reason `ReconcileRequired`, a reconcile SHALL run at once if none was attempted since `Ready` turned `False`, else after a backoff counted the same way from that time, whatever the reconcile interval, `0s` included. A webhook meanwhile SHALL run `plan`.

#### Scenario: Plan follows a failed reconcile

- **WHEN** a due reconcile fails and the `Source` is run again, by webhook or requeue
- **THEN** that run is a `plan` run, even when the retry is already due

#### Scenario: Retry after the backoff

- **WHEN** a reconcile with `requeueInterval: 1h` fails for the first time
- **THEN** runs in the next hour are `plan` runs and the first run after it is a reconcile

#### Scenario: Backoff grows to the cap

- **WHEN** the reconcile keeps failing
- **THEN** the waits are 1h, 1h, 2h, 4h, 8h, 16h and then 24h each

#### Scenario: Recovery keeps failing

- **WHEN** every recovery reconcile fails
- **THEN** each is followed by a `plan` run and the waits between them grow as for a scheduled reconcile, up to 24h

#### Scenario: Reconcile disabled

- **WHEN** a `plan` run of a `Source` with `reconcileInterval: 0s` finds the cursor diverged
- **THEN** a reconcile run follows

#### Scenario: Restart

- **WHEN** the controller restarts while a recovery reconcile is pending
- **THEN** it runs when it would have run without the restart
