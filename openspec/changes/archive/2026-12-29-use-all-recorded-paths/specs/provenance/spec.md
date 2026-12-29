# Spec Delta

## MODIFIED Requirements

### Requirement: Provenance fields

A generated page SHALL carry five top-level frontmatter keys: `source_repo` (`owner/name`), `source_sha` (the full 40-character commit SHA the page reflects, the plan's `to`), `source_paths` (sorted list of the source paths of the page's last update, not of every source the page reflects), `updated_at` (RFC 3339 UTC timestamp) and `generated_by` (`okf-operator/<version>/<model>`).

#### Scenario: Stamped page

- **WHEN** `write` changes a page for source `acme/api` at `to` SHA `abc...` from path `api/handler.go` with model `m1` on binary version `1.2.3`
- **THEN** the page frontmatter has `source_repo: acme/api`, that `source_sha`, `source_paths: [api/handler.go]`, an `updated_at` in UTC and `generated_by: okf-operator/1.2.3/m1`
