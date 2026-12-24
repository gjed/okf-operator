# Spec Delta

## MODIFIED Requirements

### Requirement: Custom resources

`KnowledgeBase` SHALL name the knowledge repo, the writer and review App Secrets, the writer and reviewer model endpoints and names, optional model API key Secrets and the webhook Secret. It MAY set `limits.maxPages` (default 10) and `limits.maxTokensPerPage` (default 16000), both at least 1: `write` SHALL get both and `review` the token limit. The controller SHALL apply the defaults itself to an object without them. `Source` SHALL name the source repo, a `KnowledgeBase` in its namespace, a requeue interval (default `1h`) and a reconcile interval (default `168h`, `0s` disables the schedule, not a reconcile that `plan` requires). Secrets SHALL be referenced by name only.

#### Scenario: Defaults

- **WHEN** a `Source` is created without intervals
- **THEN** it is requeued hourly and reconciled weekly

#### Scenario: Default limits

- **WHEN** a `KnowledgeBase` has no `limits`
- **THEN** `write` runs with 10 pages and 16000 tokens per page, and `review` with 16000 tokens per page

#### Scenario: Limits set

- **WHEN** a `KnowledgeBase` sets `limits.maxTokensPerPage: 24000`
- **THEN** `write` and `review` run with 24000 tokens per page

### Requirement: Source status

`Source` status SHALL carry a `Ready` condition, the last run time and mode, the last cursor seen, the last PR, the last error, the last successful reconcile time, the last reconcile attempt time and the dropped pages. It SHALL carry a `Reconciled` condition that only a reconcile run changes: `False` with the failed stage as reason and the redacted error as message after a failed one, `True` after a successful one. A `plan` run that fails at the `plan` stage because only a reconcile can continue (the cursor diverged, or the range is incomplete; not a source HEAD behind the cursor) SHALL give `Ready` the reason `ReconcileRequired`. `Ready`'s transition time SHALL come from the controller clock. The controller SHALL never read the cursor from status.

The dropped pages SHALL be a list of page path and drop reason, keyed by path, of every reason. A run SHALL record its drops once `propose` succeeded, even when a later stage fails, and SHALL leave the list as it is otherwise. A reconcile run whose `propose` succeeded SHALL replace the list with its drops; a `plan` run SHALL only add and update entries. The drops of a bot PR regeneration SHALL be added once the repair pushed, unless a reconcile of the same run replaces the list. The run's event SHALL name the pages the run dropped. Drops alone SHALL NOT make `Ready` `False`.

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

#### Scenario: Dropped page listed

- **WHEN** a run drops one page with `over_budget` and proposes the others
- **THEN** `Ready` is `True`, the cursor advances, and the dropped pages hold that path and reason

#### Scenario: Later plan run

- **WHEN** a later `plan` run does not drop a listed page
- **THEN** the entry stays

#### Scenario: Reconcile clears the list

- **WHEN** a reconcile run succeeds and drops nothing
- **THEN** the dropped pages are empty

#### Scenario: Failed propose

- **WHEN** a run drops a page and fails in `propose`
- **THEN** the dropped pages are unchanged

#### Scenario: Failed gate

- **WHEN** a run drops a page and fails in `gate`
- **THEN** the dropped pages hold it
