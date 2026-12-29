# Spec Delta

## MODIFIED Requirements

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
