# Spec Delta

## MODIFIED Requirements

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
