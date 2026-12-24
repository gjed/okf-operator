# Spec Delta

## MODIFIED Requirements

### Requirement: Optional routed paths

A generated page MAY carry a sixth provenance key, `routed_paths`: the sorted list of source files the page reflects at `source_sha`. A routed file that changed in a range the page was not shown SHALL stay out of the list until the page has been shown the whole file. A page without the key, or with a null value, SHALL be treated as having an unknown routed set.

#### Scenario: Page stamped before routed paths existed

- **WHEN** a page carries the five provenance keys and no `routed_paths`
- **THEN** it parses without error and its routed set is unknown

#### Scenario: Dropped change

- **WHEN** a run drops a page whose `src/a.go` changed and a later run updates it from `src/b.go`
- **THEN** the page's `routed_paths` does not hold `src/a.go` and the next `reconcile` plans the page with the whole file
