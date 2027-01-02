# github-access Specification

## Purpose

Defines how `okf-operator` authenticates to GitHub, so that it runs locally with a personal token and in production as a GitHub App with short-lived, minimally scoped credentials.

## Requirements

### Requirement: Credential sources

The CLI SHALL authenticate with a GitHub App when `--app-id` (or `OKF_GITHUB_APP_ID`) and `--app-private-key-file` (or `OKF_GITHUB_APP_PRIVATE_KEY_FILE`) are set. Otherwise it SHALL use `GITHUB_TOKEN`. With neither set, commands that call GitHub SHALL exit 2 and name both options.

#### Scenario: Token fallback

- **WHEN** no App settings are present and `GITHUB_TOKEN` is set
- **THEN** GitHub calls use that token

#### Scenario: No credentials

- **WHEN** neither App settings nor `GITHUB_TOKEN` are present
- **THEN** `plan` exits 2 and the error names both credential options

### Requirement: Short-lived installation tokens

In App mode, the CLI SHALL mint an installation token for each repository owner and permission set it accesses at run time and SHALL NOT persist it. Installation tokens SHALL be requested with only the repositories and permissions the command needs. Only the repo listing of the controller's discovery SHALL use a token for a whole installation; that token SHALL carry read-only `metadata` and nothing else, and SHALL be asked for explicitly: a request without repositories SHALL fail.

#### Scenario: Plan permissions

- **WHEN** `plan` runs in App mode
- **THEN** it requests read-only `contents` (and `metadata`) for the source repo and for the knowledge repo, and nothing else

#### Scenario: Write permissions

- **WHEN** `write` runs in App mode
- **THEN** it requests read-only `contents`, `metadata` and `pull_requests` for the source repo only, and no token for the knowledge repo

#### Scenario: Propose permissions

- **WHEN** `propose` runs in App mode
- **THEN** it requests one token for the knowledge repo only, with `contents` and `pull_requests` write and `metadata` read, and one token for the source repo only, with `contents`, `pull_requests` and `metadata` read, even when both repos have the same owner

#### Scenario: Gate permissions

- **WHEN** `gate` runs in App mode
- **THEN** it requests one token for the knowledge repo with read-only `contents`, `metadata` and `pull_requests`, and one token for the plan's source repo with read-only `contents` and `metadata`, and nothing else

#### Scenario: Review permissions

- **WHEN** `review` runs in App mode
- **THEN** it requests one token for the knowledge repo with read-only `contents`, `metadata` and `pull_requests`, and one token for the plan's source repo with read-only `contents` and `metadata`, and nothing else

#### Scenario: Approve permissions

- **WHEN** `approve` runs with the review App
- **THEN** it requests one token for the knowledge repo only, with `pull_requests` write and `contents` and `metadata` read, signed with the review App's key

#### Scenario: Discovery permissions

- **WHEN** the controller lists the repos of an installation
- **THEN** it requests one token for the whole installation with read-only `metadata` and nothing else

#### Scenario: No repositories named

- **WHEN** any other access names no repository of the owner
- **THEN** no token is requested and the access fails

### Requirement: Private key never logged

The App private keys, including the review App's, and any token SHALL never appear in logs, span attributes or error messages, at any log level.

#### Scenario: Debug logging

- **WHEN** `plan` runs in App mode with `--log-level debug`
- **THEN** no log line or span attribute contains the key material or a token value

#### Scenario: Review App debug logging

- **WHEN** `approve` runs with the review App and `--log-level debug`
- **THEN** no log line or span attribute contains the review App's key material or token

### Requirement: Controller credentials from Secrets

The controller SHALL read each App's ID and private key from a Kubernetes Secret with the keys `app-id` and `private-key`, SHALL keep the key in memory only, and SHALL mint installation tokens with the same per-stage permissions as the CLI. Discovery SHALL use the writer App, with the installation token for the listing and a token with read-only `contents`, `metadata` and `pull_requests` for the knowledge repo. It SHALL read the review App Secret only for the review, approve and dismissal steps, and SHALL resolve each App's bot login from `GET /app`.

#### Scenario: Write path

- **WHEN** a run is in its checkout, plan, write or propose stage
- **THEN** the review App Secret has not been read

#### Scenario: Missing Secret

- **WHEN** the writer App Secret does not exist
- **THEN** the run fails at stage `credentials` and no GitHub call is made

#### Scenario: Discovery

- **WHEN** a discovery run finds matching repos
- **THEN** no token with a permission on their contents has been requested and the review App Secret has not been read

### Requirement: Complete installation listing

The controller SHALL find the App installation of the owner as an organization, and as a user when that answers 404. A listing SHALL count as complete only when every page was read and the number of distinct repos equals the `total_count` of the answers. Anything else SHALL be an error.

#### Scenario: User account

- **WHEN** the owner is a user with the App installed
- **THEN** the repos of the user's installation are listed

#### Scenario: App not installed

- **WHEN** neither the organization nor the user lookup finds an installation
- **THEN** the listing fails with an error that names the owner

#### Scenario: Count does not fit

- **WHEN** GitHub answers fewer distinct repos than `total_count`
- **THEN** the listing fails
