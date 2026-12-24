# Spec Delta

## MODIFIED Requirements

### Requirement: Reconcile inputs

`reconcile` SHALL require `--source owner/name`, `--knowledge-repo owner/name` and `--knowledge-dir <path>`, the checkout `write` will use: the open bot PR's branch for the source, otherwise the default branch. It SHALL accept `--routing <file>` (default `<knowledge-dir>/.kb/routing.yaml`), `--to <sha>` (a full 40-character commit SHA, default the source default branch HEAD) and the GitHub App flags. The command SHALL plan every selected page. A caller in the controller MAY set a limit of `update` and `create` pages and a page path to start after; pages SHALL be taken in path order and `missing` pages SHALL NOT count.

#### Scenario: Missing source

- **WHEN** `reconcile` runs without `--source`
- **THEN** it exits 2 and the usage names the missing flag

#### Scenario: Page limit

- **WHEN** 5 pages are stale and the limit is 2
- **THEN** the plan has the first 2 in path order and `pages_left` is 3

#### Scenario: Start position

- **WHEN** the plan starts after the second of those pages
- **THEN** it has the next 2 and no deletion candidates

### Requirement: Plan version 2 output

`reconcile` SHALL print one JSON plan document with `version: 2` holding every key of plan version 1 and an object `reconcile` with `cursor` (`missing`, `head`, `ancestor` or `diverged`), `pages` and `deletion_candidates`. `from` SHALL be the cursor read from `kb-state`, empty when there is none, `initial` SHALL be true exactly when there is none, and `changed_paths`, `unrouted` and `excluded` SHALL be empty. A plan that leaves pages to a later batch SHALL count them in `reconcile.pages_left`; any other plan SHALL omit the key.

#### Scenario: Diverged cursor

- **WHEN** the cursor has diverged from `to`
- **THEN** the plan has `from` equal to the cursor, `initial: false` and `reconcile.cursor: "diverged"`

#### Scenario: Complete plan

- **WHEN** no page is left
- **THEN** the plan has no `pages_left` key and the same bytes as without a limit
