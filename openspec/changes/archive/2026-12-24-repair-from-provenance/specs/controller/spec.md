# controller spec delta

## MODIFIED Requirements

### Requirement: Source status

`Source` status SHALL carry a `Ready` condition, the last run time and mode, the last cursor seen, the last PR, the last error, the last successful reconcile time, the last reconcile attempt time, the progress of a reconcile that runs in batches and the dropped pages. It SHALL carry a `Reconciled` condition that only a reconcile run changes: `False` with the failed stage as reason and the redacted error as message after a failed one, `True` after a successful one. A `plan` run that fails at the `plan` stage because only a reconcile can continue (the cursor diverged, or the range is incomplete; not a source HEAD behind the cursor), or at `write` because it has more `update` and `create` pages than `maxPages`, SHALL give `Ready` the reason `ReconcileRequired`. `Ready`'s transition time SHALL come from the controller clock. The controller SHALL never read the cursor from status.

The dropped pages SHALL be a list of page path and drop reason, keyed by path, of every reason. A run SHALL record its drops once `propose` succeeded, even when a later stage fails, and SHALL leave the list as it is otherwise. A reconcile run or batch whose `propose` succeeded SHALL replace, with its drops, the entries of the pages in the part of the path order it looked at; a `plan` run SHALL only add and update entries. The drops of a bot PR regeneration, and the pages it left out over the page limit with the reason `over_page_limit`, SHALL be added once the repair pushed, unless a reconcile of the same run looks at their page. The run's event SHALL name the pages the run dropped. Drops alone SHALL NOT make `Ready` `False`.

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

### Requirement: Bot PR repair

A run SHALL read the merge state of the open bot PR before the checkout and repair the PR when it is `behind` (update-branch) or `dirty` (regeneration of the conflicting pages). The repair SHALL use the writer App's knowledge-repo token. It SHALL fail the run, with the stage `checkout` for the merge-state read and update-branch and the stage `repair` for a regeneration, when it cannot complete. A regeneration of more than `maxPages` pages SHALL NOT send more than `maxPages` to the model.

#### Scenario: Update-branch fails

- **WHEN** update-branch answers 422
- **THEN** the run fails at the stage `checkout` and nothing else is written

#### Scenario: Regeneration refused

- **WHEN** the repair refuses a PR whose body records no source range
- **THEN** the run fails at the stage `repair` and the cursor is unchanged

### Requirement: Repaired head is reviewed and approved again

When a run's repair moved the bot PR head, by update-branch or by the regeneration commit over the PR's range or without a conflicting page, and `propose` pushes nothing, the controller SHALL run the gate, review and approval on the repaired head as it does after a push, with the plan remembered for the head, instead of only gating it again. The review SHALL cover the plan of the PR's whole range. When `propose` pushes new commits the run SHALL review and approve once. A run that regenerated pages from their provenance SHALL NOT gate, review or approve the head, whether or not `propose` pushes, so the PR goes to a human.

#### Scenario: Behind PR updated, nothing new to propose

- **WHEN** the run updates the branch of a bot PR whose plan is remembered and `propose` pushes nothing
- **THEN** every page of the plan is reviewed once, the gate passes with the review and the review App approves the new head

#### Scenario: Conflicting PR regenerated, nothing new to propose

- **WHEN** the run regenerates the conflicting page of a PR whose range covers two pages and `propose` pushes nothing
- **THEN** both pages are reviewed against the plan of the whole range and the review App approves the regeneration commit

#### Scenario: Repaired head fails the gate

- **WHEN** the gate without a review fails on the repaired head and the review App approved that head
- **THEN** that approval is dismissed and no reviewer model call is made

#### Scenario: Repair and new commits

- **WHEN** the run's repair moved the head and `propose` pushes new commits
- **THEN** the pushed head is reviewed and approved once

#### Scenario: Regenerated from provenance

- **WHEN** a run regenerates the conflicting pages from their provenance and a plan is remembered for the old head
- **THEN** the approvals of the old head are dismissed and the new head is neither gated, reviewed nor approved

### Requirement: Other heads are not reviewed again

A run that moved no head and pushes nothing SHALL only gate the head again, without a review, when the controller holds the plan behind it. A reconcile PR SHALL NOT be reviewed or approved, repaired or not. A repaired head whose plan the controller does not hold, or whose pages were regenerated from their provenance, SHALL NOT be gated, reviewed or approved.

#### Scenario: No repair and no new commits

- **WHEN** a run repairs nothing, pushes nothing and the plan behind the head is remembered
- **THEN** the head is gated without a review, no review call is made and nothing is approved

#### Scenario: Reconcile PR

- **WHEN** a run updates the branch of a reconcile PR
- **THEN** nothing is gated, reviewed or approved

#### Scenario: Plan lost on restart

- **WHEN** the controller restarted after the PR head was pushed and a run updates its branch
- **THEN** the head is not gated, reviewed or approved
