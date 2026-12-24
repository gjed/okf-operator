# Spec Delta

## MODIFIED Requirements

### Requirement: Reconcile page entries

`reconcile.pages` SHALL hold one entry per plan page with its `path`, `reason` (`backfill`, `stale`, `rename` or `widened`), `evidence`, `base` (empty for evidence `files`) and `routed_paths`, the paths routed to the page at `to` less the new paths of a widened route that waits for a deletion. All lists SHALL be sorted, and the same inputs SHALL produce byte-identical output.

#### Scenario: Repeated run

- **WHEN** `reconcile` runs twice with identical inputs
- **THEN** both stdout outputs are byte-identical

#### Scenario: Routed paths in an entry

- **WHEN** a stale page's route matches `src/a.go` and `src/b.go` at `to`, it records both and only `src/b.go` changed
- **THEN** its entry has `routed_paths: [src/a.go, src/b.go]` and the plan page has `source_paths: [src/b.go]`

### Requirement: Widened routes

A new path is a path routed to a page at `to` that is absent from its `routed_paths` and that the comparison `source_sha...to` reports neither as `added` nor as `renamed` from a path in `routed_paths`. An existing routed page with a recorded `routed_paths`, a `source_sha` that equals `to` or is an ancestor of it, and a new path SHALL be planned as `update` with reason `widened`, evidence `files` and no `base`. Its `source_paths` SHALL be the new paths plus the paths routed to it at `to` that changed since `source_sha`.

#### Scenario: Route widened to an unchanged file

- **WHEN** a page records `routed_paths: [src/a.go]`, its route now also matches `src/b.go`, and only `src/a.go` changed since its `source_sha`
- **THEN** the page is planned with reason `widened`, evidence `files` and `source_paths: [src/a.go, src/b.go]`

#### Scenario: Route widened at the end commit

- **WHEN** a page's `source_sha` equals `to`, it records `routed_paths: [src/a.go]` and its route now also matches `src/b.go`
- **THEN** the page is planned with reason `widened`, evidence `files` and `source_paths: [src/b.go]`

#### Scenario: New file added under the route

- **WHEN** a page records `routed_paths: [src/a.go]` and `src/b.go`, routed to it, was added since its `source_sha`
- **THEN** the page is planned with reason `stale`, evidence `hunks` and `src/b.go` in `source_paths`

#### Scenario: Left-out file modified since source_sha

- **WHEN** a page records `routed_paths: [src/b.go]` and `src/a.go`, routed to it, was modified since its `source_sha`
- **THEN** the page is planned with reason `widened`, evidence `files` and `src/a.go` in `source_paths`

### Requirement: Widened routes wait for deletions

Reason `widened` SHALL take precedence over `stale` and `rename`, except when a path routed to the page was removed or renamed away since `source_sha`. The page SHALL then be planned as `stale` or `rename` with evidence `hunks`, and its entry's `routed_paths` SHALL omit the new paths, so a later run plans them as `widened`.

#### Scenario: Reflected file removed while the route widened

- **WHEN** a page records `routed_paths: [src/a.go, src/c.go]`, `src/c.go` was removed since its `source_sha`, and its route now also matches the unchanged `src/b.go`
- **THEN** the page is planned with reason `stale`, evidence `hunks` and `source_paths: [src/c.go]`, and its entry has `routed_paths: [src/a.go]`
