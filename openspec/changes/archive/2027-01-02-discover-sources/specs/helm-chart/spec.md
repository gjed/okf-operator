# Spec Delta

## MODIFIED Requirements

### Requirement: Least-privilege RBAC

The chart SHALL grant the ServiceAccount, cluster-wide, `get`, `list` and `watch` on `knowledgebases` and `sources` of `okf.dev`, `get`, `update` and `patch` on `sources/status` and `knowledgebases/status`, and `create` and `patch` on events. It SHALL grant leases in the release namespace through a Role. It SHALL NOT use wildcard verbs, resources or API groups, nor grant any write on the CRDs other than these two and the one of "Optional discovery permission".

#### Scenario: CRD access

- **WHEN** the chart is installed
- **THEN** the ServiceAccount can `get` `sources` and `update` `sources/status`, and cannot `create`, `update` or `delete` `sources` or `delete` `knowledgebases`

### Requirement: Chart CI

A `chart` workflow SHALL run on pull requests that touch `deploy/**` or the workflow, and SHALL run `helm lint`, render the chart with default values and with Ingress and NetworkPolicy enabled and with discovery enabled, and check the CRD copy and that only the last render grants `create` or `delete` on `sources`.

#### Scenario: Broken template

- **WHEN** a pull request breaks a chart template
- **THEN** the `chart` workflow fails

#### Scenario: Discovery permission by default

- **WHEN** a pull request makes the default render grant `create` on `sources`
- **THEN** the `chart` workflow fails

## ADDED Requirements

### Requirement: Optional discovery permission

The chart SHALL have a value `discovery.enabled`, `false` by default. When it is `true`, the ClusterRole SHALL also grant `create` and `delete` on `sources`, and nothing else SHALL change.

#### Scenario: Enabled

- **WHEN** the chart is rendered with `discovery.enabled=true`
- **THEN** the ServiceAccount can `create` and `delete` `sources`, and cannot `update` them
