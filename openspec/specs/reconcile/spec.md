# reconcile Specification

## Purpose

Defines the `reconcile` subcommand: for one source repo, it plans every routed knowledge page against the source tree at one commit, without calling a model, reports pages whose sources are gone, and prints a plan of version 2 that `write` and `propose` consume.

## Requirements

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

### Requirement: One onboarded source per run

`reconcile` SHALL reconcile exactly one source per run. A source that has no entry in the routing map and that the map's default does not cover SHALL exit 1 without a plan.

#### Scenario: Source not onboarded

- **WHEN** `reconcile` runs for a repo absent from the routing map, which has no default
- **THEN** it exits 1 and prints no plan

#### Scenario: Source covered by the default

- **WHEN** the default routes `docs/**` to `repos/{repo}.md` with a type, and `reconcile` runs for `acme/api`, which has no entry, no page and a file under `docs/`
- **THEN** the plan has `repos/api.md` with state `create`

### Requirement: Source state from the tree at the end commit

`reconcile` SHALL list the source repo's files at `to` with the recursive git trees API and route every blob path through the routing map. A truncated tree listing SHALL exit 1 without a plan. Page selection SHALL NOT depend on a compare file list, so a source with any number of changed files can be reconciled.

#### Scenario: Truncated tree

- **WHEN** the trees API reports the source tree at `to` as truncated
- **THEN** `reconcile` exits 1 with an error naming the truncated tree and prints no plan

### Requirement: Pages considered

`reconcile` SHALL consider every route target of the source and every `.md` page of the bundle whose provenance `source_repo` is the source. A route target whose frontmatter is malformed SHALL exit 1.

#### Scenario: Malformed route target

- **WHEN** a route target's frontmatter is not a YAML mapping
- **THEN** `reconcile` exits 1 naming the page

### Requirement: Backfill without a usable base

A routed page that does not exist SHALL be planned as `create` when its route has a `type`, otherwise as `missing`. An existing routed page without frontmatter, without `source_sha`, with another `source_repo`, or whose `source_sha` has diverged from `to` SHALL be planned as `update`. These pages SHALL have reason `backfill`, evidence `files` and as `source_paths` their routed paths at `to`.

#### Scenario: Backfill without cursor or pages

- **WHEN** the source has no cursor, the knowledge checkout has none of its pages, one route has `type: concept` and another has no `type`, and both match files at `to`
- **THEN** the plan has `initial: true`, the typed route's page with state `create` and the other with state `missing`, both with reason `backfill`, evidence `files` and the routed paths at `to`

### Requirement: Stale and renamed pages

An existing routed page whose `source_sha` is an ancestor of `to` and whose routed paths changed since SHALL be planned as `update` with evidence `hunks`, `base` its `source_sha`, and as `source_paths` the changed paths of `base..to`, new and previous names, that route to it. Its reason SHALL be `rename` when the compare reports a path of its provenance `source_paths` or `routed_paths` as the previous name of a renamed file, otherwise `stale`.

#### Scenario: Page behind the source

- **WHEN** a page's `source_sha` is an ancestor of `to` and a path routed to it changed since
- **THEN** the page is planned as `update` with reason `stale`, evidence `hunks`, `base` its `source_sha` and that path in `source_paths`

#### Scenario: Renamed source path

- **WHEN** a page's provenance lists `src/old.go`, which was renamed since its `source_sha` to `src/new.go`, both routed to the page
- **THEN** the page is planned with reason `rename` and `src/new.go` and `src/old.go` in `source_paths`

#### Scenario: Renamed path the last update did not touch

- **WHEN** a page records `source_paths: [src/a.go]` and `routed_paths: [src/a.go, src/b.go]`, and `src/b.go` was renamed since its `source_sha` to `src/c.go`, both routed to the page
- **THEN** the page is planned with reason `rename`

### Requirement: Oversized compare falls back to whole files

When the compare of a stale page's `base..to` lists 300 or more files, the page SHALL be planned with reason `stale`, evidence `files` and all its routed paths at `to`, and the run SHALL NOT fail.

#### Scenario: Base far behind

- **WHEN** a page's `source_sha` is an ancestor of `to` and the compare lists 300 files
- **THEN** the page is planned with evidence `files` and `reconcile` exits 0

### Requirement: No rollback

`reconcile` SHALL exit 1 without a plan when the cursor, or the `source_sha` of a page it considers, is a descendant of `to`, so it never moves the cursor or a page back to an older commit.

#### Scenario: End commit older than the cursor

- **WHEN** `--to` names an ancestor of the cursor
- **THEN** `reconcile` exits 1 and prints no plan

### Requirement: Current pages are left out

A page whose `source_sha` equals `to`, or whose routed paths did not change since its `source_sha`, SHALL NOT be planned unless it is planned as `widened`. A page that `write` re-stamped at `to`, with the `routed_paths` of its plan entry, is such a page: it SHALL NOT be planned again. A caller in the controller that restricts the plan to named pages MAY ask for the current ones among them: each SHALL then be planned as an `update` with whole files as evidence. A page ahead of `to` SHALL still be left out, and without the restriction the request SHALL change nothing.

#### Scenario: Page already at the end commit

- **WHEN** a page's `source_sha` equals `to` and every path routed to it at `to` is in its `routed_paths`
- **THEN** the page is not planned

#### Scenario: Page re-stamped by write

- **WHEN** a page was planned `stale` or `widened`, the model answered `NO_CHANGE`, `write` re-stamped it, and `reconcile` runs again at the same `to`
- **THEN** the page is not planned

#### Scenario: Current page asked for

- **WHEN** the controller restricts the plan to a current page and a page ahead of `to`, and asks for current pages
- **THEN** the plan has the current page only, as an `update` with evidence `files` and all its routed paths

### Requirement: Deletion candidates

An existing page whose routes match no file at `to` and whose provenance `source_paths` and `routed_paths` are all absent at `to` SHALL be reported as a deletion candidate with its `path`, its `source_sha` and, as `source_paths`, the sorted union of both lists without duplicates. A page without `routed_paths` SHALL be judged by its `source_paths` alone. A candidate SHALL NOT be planned, and no command SHALL delete or move it.

#### Scenario: Routed paths gone

- **WHEN** every file routed to an existing page was deleted from the source
- **THEN** the page is listed under `reconcile.deletion_candidates`, is not a plan page, and stays in the checkout after `write` and `propose`

#### Scenario: A recorded path remains

- **WHEN** no route names a page that records `source_paths: [src/a.go]` and `routed_paths: [src/a.go, src/b.go]`, and only `src/b.go` exists at `to`
- **THEN** the page is not a deletion candidate

#### Scenario: Paths of a candidate

- **WHEN** no route names a page that records `source_paths: [src/a.go, src/d.go]` and `routed_paths: [src/a.go, src/c.go]`, and none of them exists at `to`
- **THEN** the page is a deletion candidate with `source_paths: [src/a.go, src/c.go, src/d.go]`

### Requirement: Plan version 2 output

`reconcile` SHALL print one JSON plan document with `version: 2` holding every key of plan version 1 and an object `reconcile` with `cursor` (`missing`, `head`, `ancestor` or `diverged`), `pages` and `deletion_candidates`. `from` SHALL be the cursor read from `kb-state`, empty when there is none, `initial` SHALL be true exactly when there is none, and `changed_paths`, `unrouted` and `excluded` SHALL be empty. A plan that leaves pages to a later batch SHALL count them in `reconcile.pages_left`; any other plan SHALL omit the key.

#### Scenario: Diverged cursor

- **WHEN** the cursor has diverged from `to`
- **THEN** the plan has `from` equal to the cursor, `initial: false` and `reconcile.cursor: "diverged"`

#### Scenario: Complete plan

- **WHEN** no page is left
- **THEN** the plan has no `pages_left` key and the same bytes as without a limit

### Requirement: Reconcile page entries

`reconcile.pages` SHALL hold one entry per plan page with its `path`, `reason` (`backfill`, `stale`, `rename` or `widened`), `evidence`, `base` (empty for evidence `files`), `whole_paths`, the source paths of an entry with evidence `hunks` that go as whole files, and `routed_paths`, the paths routed to the page at `to` less the new paths of a widened route that waits for a deletion. An entry whose source paths all go the same way SHALL omit `whole_paths`. All lists SHALL be sorted, and the same inputs SHALL produce byte-identical output.

#### Scenario: Repeated run

- **WHEN** `reconcile` runs twice with identical inputs
- **THEN** both stdout outputs are byte-identical

#### Scenario: Routed paths in an entry

- **WHEN** a stale page's route matches `src/a.go` and `src/b.go` at `to`, it records both and only `src/b.go` changed
- **THEN** its entry has `routed_paths: [src/a.go, src/b.go]` and the plan page has `source_paths: [src/b.go]`

#### Scenario: Entry with one kind of evidence

- **WHEN** a page is planned with reason `backfill`, `stale` or `rename`, or as `widened` with evidence `files`
- **THEN** its entry has no `whole_paths` key

### Requirement: Plan version 1 unchanged

`plan` SHALL keep printing version 1 documents without a `reconcile` key.

#### Scenario: Plan output unchanged

- **WHEN** `plan` runs on the inputs of its golden file
- **THEN** its output is byte-identical to the golden file

### Requirement: Reconcile telemetry

Each `reconcile` run SHALL annotate the dispatcher's `reconcile` span with the source repo, bundle, `from`, `to`, the cursor state and the counts of planned pages per reason, `widened` included, and of deletion candidates. It SHALL add the counters `okf.reconcile.pages` (attribute `okf.reconcile.reason`), `okf.reconcile.deletion_candidates` and `okf.reconcile.re_anchors` (1 when the cursor diverged), labelled by source repo and bundle.

#### Scenario: Span and counters

- **WHEN** a reconcile run plans one `stale` page and one deletion candidate for a diverged cursor with in-memory exporters installed
- **THEN** the `reconcile` span carries those counts and the counters record 1 stale page, 1 deletion candidate and 1 re-anchor

#### Scenario: Widened page counted

- **WHEN** a reconcile run plans one `widened` page with in-memory exporters installed
- **THEN** the span has `okf.reconcile.pages.widened` 1 and `okf.reconcile.pages` records 1 with `okf.reconcile.reason` `widened`

### Requirement: Widened routes

A new path is a path routed to a page at `to` that is absent from its `routed_paths` and that the comparison `source_sha...to` reports neither as `added` nor as `renamed` from a path in `routed_paths`. An existing routed page with a recorded `routed_paths`, a `source_sha` that equals `to` or is an ancestor of it, and a new path SHALL be planned as `update` with reason `widened`. Its `source_paths` SHALL be the new paths plus the paths routed to it at `to` that changed since `source_sha`. When one of them is not a new path, the page SHALL have evidence `hunks`, `base` its `source_sha` and as `whole_paths` its new paths, also those that changed since `source_sha`. Otherwise it SHALL have evidence `files` and no `base`. The log line of a planned page SHALL give the number of its `whole_paths` when it has any.

#### Scenario: Route widened to an unchanged file

- **WHEN** a page records `routed_paths: [src/a.go]`, its route now also matches `src/b.go`, and only `src/a.go` changed since its `source_sha`
- **THEN** the page is planned with reason `widened`, evidence `hunks`, `base` its `source_sha`, `source_paths: [src/a.go, src/b.go]` and `whole_paths: [src/b.go]`

#### Scenario: Route widened at the end commit

- **WHEN** a page's `source_sha` equals `to`, it records `routed_paths: [src/a.go]` and its route now also matches `src/b.go`
- **THEN** the page is planned with reason `widened`, evidence `files` and `source_paths: [src/b.go]`

#### Scenario: New file added under the route

- **WHEN** a page records `routed_paths: [src/a.go]` and `src/b.go`, routed to it, was added since its `source_sha`
- **THEN** the page is planned with reason `stale`, evidence `hunks` and `src/b.go` in `source_paths`

#### Scenario: Left-out file modified since source_sha

- **WHEN** a page records `routed_paths: [src/b.go]` and `src/a.go`, routed to it, was modified since its `source_sha`
- **THEN** the page is planned with reason `widened`, evidence `files` and `src/a.go` in `source_paths`

#### Scenario: Left-out file modified next to a reflected one

- **WHEN** a page records `routed_paths: [src/b.go]`, and `src/a.go` and `src/b.go`, both routed to it, were modified since its `source_sha`
- **THEN** the page is planned with reason `widened`, evidence `hunks` and `whole_paths: [src/a.go]`

#### Scenario: File added next to a new path

- **WHEN** a page records `routed_paths: [src/a.go]`, its route now also matches the unchanged `src/b.go`, and `src/c.go`, routed to it, was added since its `source_sha`
- **THEN** the page is planned with reason `widened`, evidence `hunks`, `source_paths: [src/b.go, src/c.go]` and `whole_paths: [src/b.go]`

### Requirement: Widened routes wait for deletions

Reason `widened` SHALL take precedence over `stale` and `rename`, except when a path routed to the page was removed or renamed away since `source_sha`. The page SHALL then be planned as `stale` or `rename` with evidence `hunks`, and its entry's `routed_paths` SHALL omit the new paths, so a later run plans them as `widened`.

#### Scenario: Reflected file removed while the route widened

- **WHEN** a page records `routed_paths: [src/a.go, src/c.go]`, `src/c.go` was removed since its `source_sha`, and its route now also matches the unchanged `src/b.go`
- **THEN** the page is planned with reason `stale`, evidence `hunks` and `source_paths: [src/c.go]`, and its entry has `routed_paths: [src/a.go]`

### Requirement: Pages without routed paths

A page without `routed_paths` SHALL have an unknown routed set: `reconcile` SHALL NOT plan it as `widened` and SHALL plan it as it did before routed paths existed.

#### Scenario: Page stamped before routed paths existed

- **WHEN** a page has no `routed_paths`, its `source_sha` equals `to` and its route now matches more files than its `source_paths`
- **THEN** the page is not planned
