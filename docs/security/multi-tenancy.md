# Hearth Multi-Tenancy and Security Model

## Tenant boundary

- Primary boundary: Kubernetes namespace.
- All `Execution`, `TaskGraph`, `TaskGraphRun`, `Tool`, and `PolicySet` resources are namespace-scoped.
- `policyRef` and all runtime lookups are resolved in the same namespace as the caller resource.

## Identity and access

- Every `Execution` must specify `spec.identity.serviceAccountName`.
- Admission denies requests that omit required identity.
- RBAC for controller and gateway is centralized via `hearth-manager-role` and namespace service account.

## Network controls

- `PolicySet.spec.defaultDenyEgress` compiles to a namespace `NetworkPolicy` deny baseline.
- `allowedEgressCIDRs` are explicit allowlist exceptions.
- `Execution.spec.egress` is validated against policy allowlists.

## Runtime isolation tiers

- `container`: default service tier.
- `wasm`: plugin/fast-start tier.
- `microvm`: stronger isolation tier for untrusted agent/tool execution.
- `PolicySet.spec.forceSandbox` can enforce a required runtime tier.

## Privilege controls

- `PolicySet.spec.denyPrivileged=true` blocks privileged executions.
- Admission and reconcile checks both enforce this rule.

## Tool-plane controls

- Tool invocations are routed through `hearth-tool-gateway`.
- Approval rules (`PolicySet.spec.approvalRules`) can require human approval per tool.
- `TaskGraphRun` enters `Paused` phase for approval-required steps.

## Recommended production controls

- Use cert-manager for webhook cert rotation and CA injection.
- Apply Pod Security Admission at `restricted` baseline.
- Use per-tenant namespaces and dedicated service accounts.
- Add external policy engines (OPA/Gatekeeper/Kyverno) for organization-wide controls.
