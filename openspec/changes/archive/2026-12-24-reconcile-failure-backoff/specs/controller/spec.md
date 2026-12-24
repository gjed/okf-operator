# Spec Delta

## MODIFIED Requirements

### Requirement: Source status

`Source` status SHALL carry a `Ready` condition, the last run time and mode, the last cursor seen, the last PR, the last error, the last successful reconcile time and the last reconcile attempt time. It SHALL carry a `Reconciled` condition that only a reconcile run changes: `False` with the failed stage as reason and the redacted error as message after a failed one, `True` after a successful one. The controller SHALL never read the cursor from status.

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

### Requirement: Level-triggered runs

A webhook SHALL only enqueue a `Source`. Every run SHALL plan from the `kb-state` cursor to the source HEAD, and every reconcile SHALL return a positive requeue no longer than the requeue interval and no longer than the time to the next scheduled reconcile or reconcile retry, with a minimum of one second for the pending retry of a due reconcile whose last attempt time is recorded. A run of a `Source` whose `KnowledgeBase` is missing SHALL requeue after the requeue interval.

#### Scenario: Periodic requeue without webhook

- **WHEN** a `Source` with `requeueInterval: 1m` exists and no webhook arrives
- **THEN** the controller runs it again after about one minute

#### Scenario: Retry already due

- **WHEN** a failed reconcile's retry is due and a run of a `Source` with its `KnowledgeBase` ends without having run it
- **THEN** the requeue delay is one second

#### Scenario: Missing KnowledgeBase

- **WHEN** a failed reconcile's retry is due and the `KnowledgeBase` of the `Source` is missing
- **THEN** the requeue delay is the requeue interval

### Requirement: Run order

A run SHALL repair the open bot PR, if any, then materialise the knowledge checkout from the GitHub tarball API at the head of the open bot PR as repaired, else of the default branch, load the routing map from the default branch, and call in order `plan.Build` (or `reconcile.Build` when a reconcile run is due), `write.Run` and `propose.Run`.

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

## ADDED Requirements

### Requirement: Failed reconcile backoff

After a failed reconcile run, at any stage, the next run of that `Source` SHALL be a `plan` run, and the reconcile SHALL be retried after a backoff derived from status: the time the reconcile was overdue when the attempt finished, at least the requeue interval and at most 24h. A reconcile interval of `0s` SHALL disable retries too.

#### Scenario: Plan follows a failed reconcile

- **WHEN** a due reconcile fails and the `Source` is run again, by webhook or requeue
- **THEN** that run is a `plan` run, even when the retry is already due

#### Scenario: Retry after the backoff

- **WHEN** a reconcile with `requeueInterval: 1h` fails for the first time
- **THEN** runs in the next hour are `plan` runs and the first run after it is a reconcile

#### Scenario: Backoff grows to the cap

- **WHEN** the reconcile keeps failing
- **THEN** the waits are 1h, 1h, 2h, 4h, 8h, 16h and then 24h each
