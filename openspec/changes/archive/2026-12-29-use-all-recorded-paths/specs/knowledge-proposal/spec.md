# Spec Delta

## MODIFIED Requirements

### Requirement: Reconcile PR body section

The PR body section of a version 2 plan SHALL start with the range marker line, name the reconciled commit and the cursor state, list every page with its result, its reconcile reason and its drop reason, and list the deletion candidates, within "Deletion candidate limits", each with its `source_sha` and `source_paths`, stating that they were not deleted. For a plan with pages left it SHALL say where the cursor stays and how many pages are left, not that the cursor moved. The range marker line SHALL keep its format. `propose` SHALL log each deletion candidate at warn level and SHALL NOT commit, delete or move it.

#### Scenario: Reconcile section with a deletion candidate

- **WHEN** a version 2 plan with one changed page and one deletion candidate is proposed
- **THEN** the section lists the page with its reason and the candidate's path and source paths, and the candidate's file is not part of the commit

#### Scenario: Partial section

- **WHEN** a plan with 3 pages left is proposed
- **THEN** the section says the cursor stays at `from` and that 3 pages are left

## ADDED Requirements

### Requirement: Deletion candidate limits

The PR body section of a version 2 plan SHALL list at most 20 source paths per deletion candidate and at most 32,768 bytes of candidates, in the order of the plan. It SHALL say how many paths and how many candidates it leaves out.

#### Scenario: Candidate with many paths

- **WHEN** a deletion candidate has 1,500 `source_paths`
- **THEN** the section lists the first 20 and says that 1,480 more exist

#### Scenario: Many candidates

- **WHEN** the lines of 100 deletion candidates are longer than 32,768 bytes
- **THEN** the section lists the first ones that fit and says how many more there are
