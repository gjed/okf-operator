# Spec Delta

## MODIFIED Requirements

### Requirement: Diff hunks per page

For each page, `write` SHALL send the model the compare patches of that page's `source_paths` only, less the `whole_paths` of its version 2 entry, compared from the plan's `from`, or for a version 2 page with evidence `hunks` from the page's `base`, to `to`, with one compare call per distinct base. When the patch of any of those paths is missing or truncated, the page SHALL be dropped with reason `patch_unavailable` and no model call SHALL be made for it. On a page with `whole_paths`, a path whose patch is missing, truncated, empty or larger than the file SHALL be sent as a whole file instead. A file that cannot be sent whole SHALL keep a patch that is not missing, truncated or empty.

#### Scenario: Truncated patch

- **WHEN** the compare API returns no `patch` for one of a page's source paths
- **THEN** the page is reported as dropped with reason `patch_unavailable` and the model receives no request for it

#### Scenario: Pages with different bases

- **WHEN** a version 2 plan has two `hunks` pages with bases `A` and `B`
- **THEN** each page's prompt holds the patches of `A..to` or `B..to` respectively

#### Scenario: Pages with the same base

- **WHEN** a version 2 plan has a page with `whole_paths` and another `hunks` page, both with base `A`
- **THEN** `write` makes one compare call for `A..to`

#### Scenario: Missing patch on a page with whole paths

- **WHEN** a page has `source_paths: [src/a.go, src/b.go]` and `whole_paths: [src/b.go]`, and the compare API returns no `patch` for `src/a.go`
- **THEN** the prompt holds the content of both files at `to`

#### Scenario: Patch larger than the file on a page with whole paths

- **WHEN** a page has `source_paths: [src/a.go, src/b.go]` and `whole_paths: [src/b.go]`, and every line of `src/a.go` changed, so its patch is larger than its content at `to`
- **THEN** the prompt holds the content of both files at `to` and no patch

### Requirement: Reconcile plan validation

A version 1 plan with a `reconcile` object, a version 2 plan without one, or a version 2 plan whose `reconcile.pages` do not match its pages one to one, name an unknown reason or evidence, give a `hunks` entry no full commit SHA `base`, give a `files` entry a `base`, give `routed_paths` or `whole_paths` that are not sorted, unique and non-empty strings, or give `whole_paths` to an entry without evidence `hunks`, that name a path outside the page's `source_paths` or that cover all of them, SHALL be a runtime error before any GitHub or model call. An entry without `routed_paths` or `whole_paths` SHALL be accepted.

#### Scenario: Reconcile plan without page entries

- **WHEN** a version 2 plan has a page with no `reconcile.pages` entry
- **THEN** `write` exits 1 before any GitHub or model call

#### Scenario: Unsorted routed paths

- **WHEN** a version 2 entry has `routed_paths: [src/b.go, src/a.go]`
- **THEN** `write` exits 1 before any GitHub or model call

#### Scenario: Whole paths that cover the page

- **WHEN** a version 2 page has `source_paths: [src/a.go, src/b.go]` and its entry has `whole_paths: [src/a.go, src/b.go]`
- **THEN** `write` exits 1 before any GitHub or model call

### Requirement: Whole-file evidence

For each page with evidence `files` of a version 2 plan, `write` SHALL send the model the full content at `to` of each of the page's `source_paths`, inside the untrusted block, in place of patches. For a page with `whole_paths` it SHALL send those paths that way, next to the patches of the others, and the prompt SHALL say, outside the untrusted block, that a whole file may be one the page does not cover yet. The prompt of a page with one kind of evidence SHALL NOT hold that text. The budget, validation, provenance and working-tree requirements SHALL apply unchanged.

#### Scenario: Backfilled page from whole files

- **WHEN** a version 2 plan has a `create` page with evidence `files` and source path `docs/a.md`
- **THEN** the create prompt holds the content of `docs/a.md` at `to` inside the untrusted block and the created page has `source_sha` equal to `to`

#### Scenario: Widened page with a changed file

- **WHEN** a version 2 page has evidence `hunks`, `source_paths: [src/a.go, src/b.go]` and `whole_paths: [src/b.go]`, and the patch of `src/a.go` is smaller than the file
- **THEN** its prompt holds the patch of `src/a.go` and the content of `src/b.go` at `to`, and not the content of `src/a.go`

### Requirement: Whole files are never partial

When any source file that a page needs whole is missing at `to`, is not a regular file, is not valid UTF-8, contains a NUL byte or is larger than 64 KiB, the page SHALL be dropped with reason `file_unavailable` and no model call SHALL be made for it. A file SHALL never be sent in part.

#### Scenario: Source file too large

- **WHEN** one of a `files` page's source paths is 65 KiB at `to`
- **THEN** the page is reported as dropped with reason `file_unavailable` and the model receives no request for it

#### Scenario: No patch and too large

- **WHEN** a page has `whole_paths`, and another of its source paths has no patch and is 65 KiB at `to`
- **THEN** the page is reported as dropped with reason `file_unavailable` and the model receives no request for it
