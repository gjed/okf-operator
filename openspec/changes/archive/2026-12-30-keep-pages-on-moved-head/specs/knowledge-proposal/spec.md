# Knowledge proposal

## MODIFIED Requirements

### Requirement: Checkout at the expected head

For a plan that is not initial, the parent of the new commit SHALL be the target: the open bot PR's head, or the default branch head when no bot PR is open. When `--knowledge-base` is not the target, `propose` SHALL compare the trees of the two commits. It SHALL go on when every page of the plan, whatever its state and result, and every path under `.kb/` has the same entry (mode and blob) in both trees or is absent from both. Otherwise it SHALL exit 1 before any GitHub write, naming the branch and head to check out. The rule SHALL be the same whatever moved the target, and SHALL also apply to a report with nothing to commit, before the cursor moves. The checkout SHALL be verified against the tree of `--knowledge-base` in every case.

#### Scenario: Checkout behind the bot branch

- **WHEN** a bot PR that changed a page of the plan is open and `--knowledge-base` is the default branch head
- **THEN** `propose` exits 1 naming `okf/acme/api` and its head, and makes no GitHub write

#### Scenario: Unrelated merge

- **WHEN** no bot PR is open and the default branch moved off `--knowledge-base` by a change to a page outside the plan
- **THEN** the new commit's parent is the new default branch head, its tree holds that change, and the cursor holds `to`

#### Scenario: Page of the plan changed

- **WHEN** the default branch moved and a page of the plan was changed, removed or, for a page the plan creates, added, also when the report marks the page `unchanged`
- **THEN** `propose` exits 1 naming the default branch and its head, makes no GitHub write and the cursor holds `from`

#### Scenario: Configuration changed

- **WHEN** the target has a file under `.kb/` changed, added or removed
- **THEN** `propose` exits 1 and makes no GitHub write

#### Scenario: Own bot PR merged

- **WHEN** `--knowledge-base` is the head of the source's bot PR, that PR was merged and the default branch has the same pages of the plan and the same `.kb/`
- **THEN** the pages are committed on the default branch head and a new PR is opened

#### Scenario: Head of the open PR moved

- **WHEN** the open bot PR's head moved off `--knowledge-base` by a change to a page outside the plan
- **THEN** the branch fast-forwards to a commit on the new head and the PR is updated

### Requirement: Cursor advances last

`propose` SHALL advance the source cursor from `from` to `to` only after the branch update and the PR open or update succeed. A failed branch update or PR call SHALL exit 1 with the cursor unchanged, and so SHALL a PR that GitHub returns as no longer open when its body is updated: the commit may have missed the merge. `propose` SHALL then put that PR's earlier body back, so the range is not recorded as declined, and a failure to do so SHALL only be logged. An initial version 1 plan SHALL write only the cursor and SHALL open no PR. A run whose report has no `changed`, `created` or `restamped` page SHALL make no commit and open or update no PR, and SHALL advance the cursor, unless its plan has pages left. A version 1 plan with `from` equal to `to` SHALL change nothing.

#### Scenario: Push fails

- **WHEN** the bot branch ref update fails
- **THEN** `propose` exits 1, no PR is opened and the cursor still holds `from`

#### Scenario: PR merged before its update

- **WHEN** the bot PR is open when `propose` looks for it and merged before its body is updated
- **THEN** `propose` exits 1, the cursor still holds `from`, and the next run on the default branch resets the bot branch and opens a new PR

#### Scenario: PR closed without merging before its update

- **WHEN** the bot PR is open when `propose` looks for it and closed without merging before its body is updated
- **THEN** `propose` exits 1, the cursor still holds `from`, and the PR's body has no marker for the range of this run

#### Scenario: Branch moved before the push

- **WHEN** GitHub refuses the fast-forward of the bot branch with 422
- **THEN** `propose` exits 1 and the cursor still holds `from`

#### Scenario: Initial plan

- **WHEN** a version 1 plan has `initial: true`
- **THEN** `propose` writes the cursor with `to`, opens no PR and makes no knowledge commit, and the result action is `none`

#### Scenario: Initial plan while a bot PR is open

- **WHEN** a version 1 plan has `initial: true`, a bot PR for the source is open and `--knowledge-base` is not its head
- **THEN** `propose` writes the cursor and reads neither the knowledge branches nor the checkout

#### Scenario: Nothing changed

- **WHEN** every report page is `unchanged` or `dropped`
- **THEN** no PR is opened or updated and the cursor holds `to`

#### Scenario: Only a restamped page

- **WHEN** a version 2 plan's report has one `restamped` page and every other page `unchanged`
- **THEN** a commit is made, the bot PR is opened or updated, and the cursor holds `to` only after that succeeded

#### Scenario: Partial plan with nothing changed

- **WHEN** a plan with `pages_left` has no `changed`, `created` or `restamped` page
- **THEN** the cursor is checked and not written
