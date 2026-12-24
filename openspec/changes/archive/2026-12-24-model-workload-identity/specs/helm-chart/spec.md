# helm-chart spec delta

## ADDED Requirements

### Requirement: Optional workload identity

The chart SHALL have a value `workloadIdentity.enabled`, `false` by default. When `true` it SHALL render a Role and RoleBinding in the release namespace that grant `create` on `serviceaccounts/token` limited by `resourceNames` to the controller's own ServiceAccount, and set `OKF_POD_NAMESPACE` and `OKF_SERVICE_ACCOUNT` from the downward API. When `false` the chart SHALL render neither.

#### Scenario: Disabled

- **WHEN** the chart is installed with default values
- **THEN** the ServiceAccount cannot request ServiceAccount tokens and the container has neither variable

#### Scenario: Enabled with an existing ServiceAccount

- **WHEN** `workloadIdentity.enabled` is `true`, `serviceAccount.create` is `false` and `serviceAccount.name` is `runner`
- **THEN** the Role lists only `runner` and binds it to `runner`
