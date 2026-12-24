# Spec Delta

## MODIFIED Requirements

### Requirement: Routed paths carried forward

For any other page, `write` SHALL stamp as `routed_paths` the union of the current page's `routed_paths` and the page's `source_paths`, minus each path the plan's `changed_paths` report as `removed` and each `previous_path` of a `renamed` entry. A current page without `routed_paths` SHALL be stamped without it, and a created page SHALL record its `source_paths` minus those paths.

For an existing page of a version 1 plan, a `source_path` that the current `routed_paths` does not hold SHALL be added only when `changed_paths` report it as `added`, or as `renamed` from a path the current set holds. When such a page's recorded `source_repo` is the plan's source and its `source_sha` differs from the plan's `from`, `write` SHALL compare `source_sha...from` and treat every file that comparison lists, new and previous names, as not held by the current set. A comparison that diverged or lists 300 or more files SHALL treat every file as not held. A `source_sha` ahead of `from` SHALL leave the set as it is. Any other comparison error SHALL fail the run before a model call. `write` SHALL make at most one compare call per distinct `source_sha`, and none for a page without `routed_paths`.

#### Scenario: Version 1 update of a page with routed paths

- **WHEN** a page records `routed_paths: [src/a.go, src/old.go]` and a version 1 plan renames `src/old.go` to `src/new.go`, with `source_paths: [src/new.go, src/old.go]`
- **THEN** the written page has `routed_paths: [src/a.go, src/new.go]`

#### Scenario: Version 1 update of a page without routed paths

- **WHEN** a page without `routed_paths` is changed from a version 1 plan
- **THEN** the written page has no `routed_paths`

#### Scenario: Version 1 create

- **WHEN** a version 1 plan creates a page from `source_paths: [docs/a.md]`
- **THEN** the created page has `routed_paths: [docs/a.md]`

#### Scenario: Update after a dropped range

- **WHEN** a page records `routed_paths: [src/a.go, src/b.go]` at `source_sha` S0, `src/a.go` changed in `S0..S1` and a version 1 plan `S1..S2` changes `src/b.go`
- **THEN** the written page has `source_sha` S2 and `routed_paths: [src/b.go]`

#### Scenario: Left-out file changes again

- **WHEN** a page records `routed_paths: [src/b.go]` and a version 1 plan has `src/a.go` as `modified` in its `source_paths`
- **THEN** the written page's `routed_paths` does not hold `src/a.go`

#### Scenario: Added file

- **WHEN** a version 1 plan has `src/c.go` as `added` in the page's `source_paths`
- **THEN** the written page's `routed_paths` holds `src/c.go`
