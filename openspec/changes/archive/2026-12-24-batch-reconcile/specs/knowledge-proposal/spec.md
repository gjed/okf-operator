# Spec Delta

## MODIFIED Requirements

### Requirement: Cursor advances last

`propose` SHALL advance the source cursor from `from` to `to` only after the branch update and the PR open or update succeed. A failed branch update or PR call SHALL exit 1 with the cursor unchanged. An initial version 1 plan SHALL write only the cursor and SHALL open no PR. A run whose report has no `changed`, `created` or `restamped` page SHALL make no commit and open or update no PR, and SHALL advance the cursor, unless its plan has pages left. A version 1 plan with `from` equal to `to` SHALL change nothing.

#### Scenario: Push fails

- **WHEN** the bot branch ref update fails
- **THEN** `propose` exits 1, no PR is opened and the cursor still holds `from`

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

### Requirement: Reconcile plans take the PR flow

A version 2 plan SHALL take the checkout checks, the commit and the PR open or update even when it is initial or its `from` equals `to`. Afterwards `propose` SHALL create the cursor with `to` when the plan is initial, move it from `from` to `to` when they differ, and leave it when they are equal, with the same compare-and-swap and only after the PR succeeded. A plan with `pages_left` SHALL instead check the cursor and leave it as it is, whether it is missing, behind or diverged. It SHALL NOT list source PRs for a version 2 plan.

#### Scenario: Backfill opens a PR before creating the cursor

- **WHEN** an initial version 2 plan's report has a `created` page
- **THEN** the bot PR is opened first and the cursor is created with `to` after it

#### Scenario: Diverged cursor re-anchored

- **WHEN** a version 2 plan's `from` is a diverged cursor and its report has a `changed` page
- **THEN** the cursor holds `to` only after the bot PR is opened or updated, and still holds `from` when the PR call fails

#### Scenario: Partial plan

- **WHEN** a plan with `pages_left` and a diverged cursor has a `changed` page
- **THEN** the bot PR is opened or updated and the cursor still holds `from`

### Requirement: Reconcile PR body section

The PR body section of a version 2 plan SHALL start with the range marker line, name the reconciled commit and the cursor state, list every page with its result, its reconcile reason and its drop reason, and list every deletion candidate with its `source_sha` and `source_paths`, stating that it was not deleted. For a plan with pages left it SHALL say where the cursor stays and how many pages are left, not that the cursor moved. The range marker line SHALL keep its format. `propose` SHALL log each deletion candidate at warn level and SHALL NOT commit, delete or move it.

#### Scenario: Reconcile section with a deletion candidate

- **WHEN** a version 2 plan with one changed page and one deletion candidate is proposed
- **THEN** the section lists the page with its reason and the candidate's path and source paths, and the candidate's file is not part of the commit

#### Scenario: Partial section

- **WHEN** a plan with 3 pages left is proposed
- **THEN** the section says the cursor stays at `from` and that 3 pages are left
