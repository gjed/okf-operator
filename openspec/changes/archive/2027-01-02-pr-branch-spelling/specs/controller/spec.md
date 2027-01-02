# Spec Delta

## MODIFIED Requirements

### Requirement: Run order

A run SHALL first load the routing map from the default branch. It SHALL then record declined ranges, repair the open bot PR, if any, materialise the knowledge checkout from the GitHub tarball API at the head of the open bot PR as repaired, else of the default branch, and call in order `plan.Build` (or `reconcile.Build` while a reconcile's progress is recorded, or when one is due by schedule, because `Ready` has reason `ReconcileRequired` or because of a raised token limit), `write.Run` and `propose.Run`. A raised token limit SHALL make a reconcile due, whatever the reconcile interval, `0s` included, while a dropped page, whatever its reason, has a recorded limit lower than the current `limits.maxTokensPerPage`, default included. An entry without a recorded limit SHALL NOT make one due. A reconcile SHALL plan at most `maxPages` `update` and `create` pages a run. One that leaves pages SHALL record its commit and position, and the next run SHALL continue at that commit after that position.

The bot branch, the cursor and the file of declined ranges SHALL have the source repo's name as its entry in `sources` of the routing map spells it, whatever capitalisation the `Source` has.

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

#### Scenario: Ticked rebuild box

- **WHEN** the rebuild box of the open bot PR is ticked, whatever its merge state
- **THEN** the controller does not call update-branch, pushes the two-parent commit that rebuilds the PR, and the checkout and `propose`'s knowledge base are that commit

#### Scenario: Source spelled differently from the routing map

- **WHEN** the routing map has an entry for `acme/api`, a bot PR from `okf/acme/api` is open and the `Source` has `spec.repository: Acme/API`
- **THEN** the run finds that PR, repairs it if needed and adds its commit to it

#### Scenario: Declined PR of a Source spelled differently

- **WHEN** that bot PR was closed without merging
- **THEN** the next run records its ranges in `declined/acme/api`

#### Scenario: Routing map does not load

- **WHEN** the routing map of the default branch does not parse and a bot PR is open from the branch named after the `Source`'s spelling of the repo
- **THEN** the run dismisses the review App's approvals of every commit but that PR's head, writes nothing else to GitHub and fails at the stage `routing`
