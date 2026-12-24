# Spec Delta

## ADDED Requirements

### Requirement: Spaced reconcile batches

Batches of one reconcile SHALL start at least 5 minutes after the previous one finished, and so SHALL a reconcile that a `plan` run asks for after the last reconcile run. No `plan` run SHALL come between them. A batch that fails SHALL clear the progress and follow the failed reconcile backoff; the retry starts at the source HEAD and the first page. A missing `KnowledgeBase` SHALL NOT clear it. Progress of another source or knowledge repo SHALL NOT be continued. A partial batch SHALL NOT be subject to the backoff of an earlier failure.

#### Scenario: Earlier failure

- **WHEN** `Reconciled` is `False` and a partial batch succeeds
- **THEN** the next batch runs when it is due

#### Scenario: Repos changed between batches

- **WHEN** the source repo or the knowledge repo of a `Source` changes after a partial batch
- **THEN** the next batch starts at the source HEAD and the first page, when it is due

#### Scenario: Reconcile asked for right after the last batch

- **WHEN** the `plan` run one second after the last batch is over `maxPages`
- **THEN** the first batch of the next reconcile starts 5 minutes after that last batch

#### Scenario: Failed batch

- **WHEN** a batch fails, for example because its commit no longer exists
- **THEN** the progress is cleared and the next run is a `plan`

#### Scenario: Status field pruned

- **WHEN** the installed `Source` CRD does not have the progress field
- **THEN** each reconcile run starts at the first page, where pages already pushed are current, and the cursor moves only with a run that leaves no page

## MODIFIED Requirements

### Requirement: Source status

`Source` status SHALL carry a `Ready` condition, the last run time and mode, the last cursor seen, the last PR, the last error, the last successful reconcile time, the last reconcile attempt time, the progress of a reconcile that runs in batches and the dropped pages. It SHALL carry a `Reconciled` condition that only a reconcile run changes: `False` with the failed stage as reason and the redacted error as message after a failed one, `True` after a successful one. A `plan` run that fails at the `plan` stage because only a reconcile can continue (the cursor diverged, or the range is incomplete; not a source HEAD behind the cursor), or at `write` because it has more `update` and `create` pages than `maxPages`, SHALL give `Ready` the reason `ReconcileRequired`. `Ready`'s transition time SHALL come from the controller clock. The controller SHALL never read the cursor from status.

The dropped pages SHALL be a list of page path and drop reason, keyed by path, of every reason. A run SHALL record its drops once `propose` succeeded, even when a later stage fails, and SHALL leave the list as it is otherwise. A reconcile run or batch whose `propose` succeeded SHALL replace, with its drops, the entries of the pages in the part of the path order it looked at; a `plan` run SHALL only add and update entries. The drops of a bot PR regeneration SHALL be added once the repair pushed, unless a reconcile of the same run looks at their page. The run's event SHALL name the pages the run dropped. Drops alone SHALL NOT make `Ready` `False`.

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

#### Scenario: Plan over the page limit

- **WHEN** a `plan` run affects more than `maxPages` pages
- **THEN** it fails at `write` with no model call and `Ready` has reason `ReconcileRequired`

#### Scenario: Repair over the page limit

- **WHEN** the regeneration of a conflicting bot PR has more than `maxPages` conflicting pages
- **THEN** `Ready` has reason `RepairFailed`

#### Scenario: Partial batch

- **WHEN** a reconcile batch succeeds and leaves 3 pages
- **THEN** `Ready` is `True` with a message that names 3 pages left, `Reconciled` and `lastReconcileTime` are unchanged and the progress holds the commit, the last path handled and 3

#### Scenario: Dropped pages over batches

- **WHEN** a later batch succeeds
- **THEN** the entries of pages before or after its part of the path order stay as they were

### Requirement: Level-triggered runs

A webhook SHALL only enqueue a `Source`. While a reconcile's progress is recorded, a run SHALL do nothing but requeue until the next batch is due, and SHALL requeue no later than then. The run after the last of several batches SHALL follow after one second. Every other run SHALL plan from the `kb-state` cursor to the source HEAD, and every reconcile SHALL return a positive requeue no longer than the requeue interval and no longer than the time to the next scheduled reconcile, reconcile retry or recovery reconcile, with a minimum of one second for a recovery reconcile and for the pending retry of a due reconcile, unless the last reconcile failed and its attempt time is not recorded. A run of a `Source` whose `KnowledgeBase` is missing SHALL requeue after the requeue interval.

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

#### Scenario: Webhook between batches

- **WHEN** a webhook or a restart queues a `Source` 2 minutes after a partial batch
- **THEN** nothing runs and the requeue delay is 3 minutes

#### Scenario: Commit merged between batches

- **WHEN** the source HEAD moves while the batches run
- **THEN** the run one second after the last batch is a `plan` that picks the commit up

### Requirement: Run order

A run SHALL repair the open bot PR, if any, then materialise the knowledge checkout from the GitHub tarball API at the head of the open bot PR as repaired, else of the default branch, load the routing map from the default branch, and call in order `plan.Build` (or `reconcile.Build` while a reconcile's progress is recorded, or when one is due by schedule or because `Ready` has reason `ReconcileRequired`), `write.Run` and `propose.Run`. A reconcile SHALL plan at most `maxPages` `update` and `create` pages a run. One that leaves pages SHALL record its commit and position, and the next run SHALL continue at that commit after that position.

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

#### Scenario: Reconcile over the page limit

- **WHEN** 5 pages are stale and `maxPages` is 2
- **THEN** three runs update them all with no manual step, and the cursor moves once, with the last

#### Scenario: Pages always dropped

- **WHEN** the first `maxPages` pages in path order are dropped on every run
- **THEN** the next batch starts after them
