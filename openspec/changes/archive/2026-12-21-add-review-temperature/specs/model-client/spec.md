# Spec Delta

## ADDED Requirements

### Requirement: Optional reviewer temperature

`review` SHALL send `temperature` to the reviewer endpoint only when `--review-temperature` or `OKF_REVIEW_TEMPERATURE` is set; the flag wins. The value SHALL be a number of at least 0, otherwise `review` exits 2 naming `--review-temperature`. `write` SHALL NOT send `temperature`.

#### Scenario: Unset

- **WHEN** `review` runs without a reviewer temperature
- **THEN** the request body has no `temperature` key

#### Scenario: Set to zero

- **WHEN** `review` runs with `--review-temperature 0`
- **THEN** the request body has `"temperature": 0`

#### Scenario: Flag over environment

- **WHEN** `OKF_REVIEW_TEMPERATURE=0.5` and `--review-temperature 0.2`
- **THEN** the request body has `"temperature": 0.2`

#### Scenario: Invalid value

- **WHEN** `review` runs with `--review-temperature warm`
- **THEN** it exits 2 and the error names `--review-temperature`
