# Spec Delta

## MODIFIED Requirements

### Requirement: Source status

`Source` status SHALL carry a `Ready` condition, the last run time and mode, the last cursor seen, the last PR, the last error, the last successful reconcile time, the last reconcile attempt time, the progress of a reconcile that runs in batches and the dropped pages. It SHALL carry a `Reconciled` condition that only a reconcile run changes: `False` with the failed stage as reason and the redacted error as message after a failed one, `True` after a successful one. A `plan` run that fails at the `plan` stage because only a reconcile can continue (the cursor diverged, or the range is incomplete; not a source HEAD behind the cursor), or at `write` because it has more `update` and `create` pages than `maxPages`, SHALL give `Ready` the reason `ReconcileRequired`. `Ready`'s transition time SHALL come from the controller clock. The controller SHALL never read the cursor from status.

The dropped pages SHALL be a list of page path and drop reason, keyed by path, of every reason. An entry with the reason `over_budget` SHALL also hold the token limit the page was over, whether `write` or a bot PR regeneration dropped it, and SHALL keep it while no run replaces the entry. An entry that a `plan` run or a regeneration replaces, whatever the new reason, SHALL keep the lowest limit recorded for the page; only the result of a reconcile that looked at the page SHALL replace that limit. A run SHALL record its drops once `propose` succeeded, even when a later stage fails, and SHALL leave the list as it is otherwise. A reconcile run or batch whose `propose` succeeded SHALL replace, with its drops, the entries of the pages in the part of the path order it looked at; a `plan` run SHALL only add and update entries. The drops of a bot PR regeneration, and the pages it left out over the page limit with the reason `over_page_limit`, SHALL be added once the repair pushed, unless a reconcile of the same run looks at their page. The run's event SHALL name the pages the run dropped. Drops alone SHALL NOT make `Ready` `False`.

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

- **WHEN** the range of a conflicting bot PR diverged
- **THEN** the pages are regenerated from their provenance and the run does not fail for it

#### Scenario: Failed repair

- **WHEN** the regeneration of a conflicting bot PR fails
- **THEN** `Ready` has reason `RepairFailed`, not `ReconcileRequired`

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
- **THEN** the first `maxPages` pages in path order are regenerated and the dropped pages hold the others with the reason `over_page_limit`

#### Scenario: Partial batch

- **WHEN** a reconcile batch succeeds and leaves 3 pages
- **THEN** `Ready` is `True` with a message that names 3 pages left, `Reconciled` and `lastReconcileTime` are unchanged and the progress holds the commit, the last path handled and 3

#### Scenario: Dropped pages over batches

- **WHEN** a later batch succeeds
- **THEN** the entries of pages before or after its part of the path order stay as they were

#### Scenario: Limit recorded

- **WHEN** a `plan` run, a reconcile run or a bot PR regeneration drops a page with `over_budget` under a limit of 16000
- **THEN** its entry holds 16000, also after the limit changes and a run does not touch the page

#### Scenario: Page over the page limit

- **WHEN** a regeneration leaves a page out with `over_page_limit` and its entry has no recorded limit
- **THEN** its entry holds no token limit

#### Scenario: Page dropped again for another reason

- **WHEN** a page dropped over 16000 is dropped again by a `plan` run with `validation_failed`, or left out by a regeneration with `over_page_limit`
- **THEN** its entry holds the new reason and 16000

#### Scenario: Page dropped again over a higher limit

- **WHEN** a page dropped over 16000 is dropped again by a `plan` run over 24000
- **THEN** its entry holds 16000

#### Scenario: Reconcile replaces the limit

- **WHEN** a reconcile that looked at such a page drops it again
- **THEN** its entry holds the reason of that drop and, only for `over_budget`, the current limit

### Requirement: Run order

A run SHALL repair the open bot PR, if any, then materialise the knowledge checkout from the GitHub tarball API at the head of the open bot PR as repaired, else of the default branch, load the routing map from the default branch, and call in order `plan.Build` (or `reconcile.Build` while a reconcile's progress is recorded, or when one is due by schedule, because `Ready` has reason `ReconcileRequired` or because of a raised token limit), `write.Run` and `propose.Run`. A raised token limit SHALL make a reconcile due, whatever the reconcile interval, `0s` included, while a dropped page, whatever its reason, has a recorded limit lower than the current `limits.maxTokensPerPage`, default included. An entry without a recorded limit SHALL NOT make one due. A reconcile SHALL plan at most `maxPages` `update` and `create` pages a run. One that leaves pages SHALL record its commit and position, and the next run SHALL continue at that commit after that position.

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

#### Scenario: Raised token limit

- **WHEN** a page was dropped with `over_budget` under 16000 and the limit is now 24000
- **THEN** the next run is a reconcile before `reconcileInterval` has passed; it writes the page, removes the entry and sets `lastReconcileTime`

#### Scenario: Raised token limit without a schedule

- **WHEN** the same happens to a `Source` with `reconcileInterval: 0s`
- **THEN** the next run is a reconcile

#### Scenario: Page still over the raised limit

- **WHEN** that reconcile drops the page again
- **THEN** the entry holds the new limit and the page waits for the schedule

#### Scenario: Unchanged or lowered token limit

- **WHEN** the current limit is equal to or lower than the recorded one
- **THEN** the page is not retried before the schedule

#### Scenario: Limit not recorded

- **WHEN** an `over_budget` entry has no limit, because an older release wrote it or an older CRD removed it
- **THEN** it makes no reconcile due

#### Scenario: Raised token limit after another drop

- **WHEN** a page dropped over 16000 was dropped again by a `plan` run or a regeneration, and the limit is now 24000
- **THEN** a reconcile is due, whatever the reason of the last drop

#### Scenario: Never over the token limit

- **WHEN** a page was only ever dropped for reasons other than `over_budget` and the token limit is raised
- **THEN** it makes no reconcile due
