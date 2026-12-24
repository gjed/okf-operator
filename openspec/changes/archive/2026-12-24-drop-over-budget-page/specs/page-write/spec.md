# Spec Delta

## MODIFIED Requirements

### Requirement: Hard budget

Before the first model call, `write` SHALL check that the `update` and `create` pages do not exceed `--max-pages`, and SHALL exit 1 with no model call when they do. It SHALL drop with reason `over_budget` every page whose estimated first-attempt prompt plus its current page (template for a create) does not fit in `--max-tokens-per-page`, make no model call for it, log a warning with the page, its estimated tokens and the limit, and process the other pages. `--max-tokens-per-page` SHALL bound the total tokens of all attempts for one page; a retry that would exceed it SHALL NOT be made and the page SHALL be dropped with reason `validation_failed`.

#### Scenario: Budget exceeded

- **WHEN** the plan has 3 `update` pages and `--max-pages 2` is set
- **THEN** `write` exits 1, the error names the limit, and the model endpoint receives no request

#### Scenario: Creates count against the page budget

- **WHEN** the plan has 1 `update` page, 1 `create` page and `--max-pages 1` is set
- **THEN** `write` exits 1 and the model endpoint receives no request

#### Scenario: Page too large for the token budget

- **WHEN** one of two pages has an estimated prompt over `--max-tokens-per-page`
- **THEN** that page is reported as dropped with reason `over_budget` and zero attempts, its file is not modified, the other page is processed and `write` exits 0

#### Scenario: Every page over the token budget

- **WHEN** every page is over `--max-tokens-per-page`
- **THEN** `write` exits 0, makes no model call and reports every page as dropped with reason `over_budget`
