# Runtime Integration Guide

This guide explains how to integrate and operate Hearth runtimes end-to-end:

- `container`
- `wasm`
- `microvm`

It is written as an implementation guide for platform engineers.

## 1. What Hearth handles vs what you must provide

Hearth automates runtime orchestration with two layers:

- `NodeRuntime` for node-level installation/bootstrap and verification
- `RuntimeProfile` for runtime-class contract and workload readiness gating

Hearth handles:

- Runtime intent in `Execution.spec.runtime`
- Runtime policy checks
- Runtime profile readiness gating
- RuntimeClass object management via `NodeRuntime` and/or `RuntimeProfile`
- Automatic default profile creation for `wasm`/`microvm` when needed

You must still provide:

- The actual node runtime handler implementation (for example, WASI/microVM runtime integration in containerd)
- Node-level runtime binaries and configuration
- Production node-pool strategy and isolation boundaries

Important: creating a `RuntimeClass` object alone does not install a runtime handler on nodes.

## 2. Runtime architecture in Hearth

Core components:

- `Execution` runtime selection: `/Users/mchenetz/git/hearth/api/v1alpha1/execution_types.go`
- Runtime adapters (pod runtimeClass assignment): `/Users/mchenetz/git/hearth/internal/runtimeadapter/adapter.go`
- Runtime profile API: `/Users/mchenetz/git/hearth/api/v1alpha1/runtimeprofile_types.go`
- Runtime profile controller: `/Users/mchenetz/git/hearth/controllers/runtimeprofile_controller.go`
- Node runtime API: `/Users/mchenetz/git/hearth/api/v1alpha1/noderuntime_types.go`
- Node runtime controller: `/Users/mchenetz/git/hearth/controllers/noderuntime_controller.go`
- Provider installer scripts: `/Users/mchenetz/git/hearth/internal/noderuntime/scripts.go`
- Runtime availability checks: `/Users/mchenetz/git/hearth/internal/runtimeprofile/availability.go`
- Execution reconcile gating: `/Users/mchenetz/git/hearth/controllers/execution_controller.go`

How it works:

1. You set `Execution.spec.runtime` (`container`, `wasm`, `microvm`, or `auto`).
2. Hearth resolves effective runtime (`auto` chooses by kind/policy).
3. If runtime is `wasm` or `microvm`, Hearth ensures a matching `RuntimeProfile` is ready.
4. Runtime adapter sets `pod.spec.runtimeClassName`.
5. Workload is reconciled only when runtime prerequisites are satisfied.

## 3. RuntimeProfile model

`RuntimeProfile` is cluster-scoped and represents one runtime integration contract.

Key fields:

- `spec.runtime`: runtime type (`container|wasm|microvm`)
- `spec.runtimeClassName`: RuntimeClass name to use/create
- `spec.handler`: RuntimeClass handler string
- `spec.autoCreateRuntimeClass`: if true, Hearth creates/maintains RuntimeClass
- `spec.probe`: optional runtime probe job config

Status fields:

- `status.ready`: readiness used by Execution gating
- `status.runtimeClassName`: resolved runtime class
- conditions (`RuntimeClassReady`, `ProbeReady`, `Ready`)

## 3.1 NodeRuntime model (automated node bootstrap)

`NodeRuntime` is cluster-scoped and reconciles:

- `RuntimeClass`
- installer `ConfigMap` + `DaemonSet` (for provider installs)
- optional verification `Job`

Key fields:

- `spec.runtime`: `wasm|microvm`
- `spec.provider`: `detectonly|runwasi|kata|custom`
- `spec.runtimeClassName` and `spec.handler`
- `spec.install`: installer image/namespace/env/command
- `spec.target`: nodeSelector/tolerations
- `spec.verify`: optional probe job

Status fields:

- `status.phase`: `Pending|Installing|Verifying|Ready|Failed`
- `status.ready`
- `status.nodesTotal`, `status.nodesReady`
- `status.runtimeClassName`

`RuntimeProfile.spec.providerRef` can reference a `NodeRuntime` and gates profile readiness on provider readiness.

## 4. Container runtime integration

Container is the baseline Kubernetes runtime.

### 4.1 Behavior

- No `RuntimeProfile` required for `container`.
- `RuntimeClassName` is not set by Hearth container adapter.

### 4.2 Example Execution

```yaml
apiVersion: hearth.io/v1alpha1
kind: Execution
metadata:
  name: api-service
  namespace: app
spec:
  kind: Service
  runtime: container
  source:
    image: nginx:1.27
  identity:
    serviceAccountName: default
  policyRef: app-policy
```

## 5. WASM runtime integration

Use when you have a WASI-compatible runtime handler installed on nodes and want lightweight isolation/density.

### 5.1 Create RuntimeProfile

```yaml
apiVersion: hearth.io/v1alpha1
kind: RuntimeProfile
metadata:
  name: wasm
spec:
  runtime: wasm
  runtimeClassName: wasm
  handler: wasm
  autoCreateRuntimeClass: true
  probe:
    enabled: true
    namespace: hearth-system
    image: busybox:1.36
    timeoutSeconds: 60
```

### 5.2 Example WASM Execution

```yaml
apiVersion: hearth.io/v1alpha1
kind: Execution
metadata:
  name: wasm-fn
  namespace: app
spec:
  kind: Function
  runtime: wasm
  runtimeProfileRef: wasm
  source:
    wasmModule: oci://ghcr.io/example/org/my-module:latest
  identity:
    serviceAccountName: default
  policyRef: app-policy
```

Notes:

- If `runtimeProfileRef` is omitted, Hearth defaults to profile name `wasm`.
- With `probe.enabled: true`, readiness requires a successful probe job using that runtime class.

## 6. MicroVM runtime integration

Use for stronger isolation boundaries (for example untrusted code/tool execution).

### 6.1 Create RuntimeProfile

```yaml
apiVersion: hearth.io/v1alpha1
kind: RuntimeProfile
metadata:
  name: microvm
spec:
  runtime: microvm
  runtimeClassName: microvm
  handler: microvm
  autoCreateRuntimeClass: true
  probe:
    enabled: true
    namespace: hearth-system
    image: busybox:1.36
    timeoutSeconds: 90
```

### 6.2 Example microVM Agent Execution

```yaml
apiVersion: hearth.io/v1alpha1
kind: Execution
metadata:
  name: support-agent
  namespace: app
spec:
  kind: Agent
  runtime: microvm
  runtimeProfileRef: microvm
  source:
    image: nginx:1.27
  identity:
    serviceAccountName: default
  policyRef: app-policy
```

## 7. Auto-runtime path (`runtime: auto`)

Current default selection logic:

- `Function` -> `wasm`
- `Agent` -> `microvm`
- `Service` and `Job` -> `container`

If policy `forceSandbox` is set, policy wins.

When auto selects `wasm`/`microvm`, Hearth ensures the corresponding runtime profile is available before marking execution ready.

## 8. Installation and quick validation

### 8.1 Local kind E2E

`make kind-e2e` now provisions runtime profiles automatically:

- applies `runtimeprofile/wasm`
- applies `runtimeprofile/microvm`
- waits for `status.ready=true`

Script: `/Users/mchenetz/git/hearth/hack/kind-e2e.sh`

### 8.2 Check runtime profiles

```bash
kubectl get runtimeprofiles
kubectl get runtimeprofile wasm -o yaml
kubectl get runtimeprofile microvm -o yaml
```

### 8.3 Check runtime classes

```bash
kubectl get runtimeclass
kubectl get runtimeclass wasm -o yaml
kubectl get runtimeclass microvm -o yaml
```

### 8.4 Check workload runtime choice

```bash
kubectl get execution -n app wasm-fn -o jsonpath='{.status.runtimeChosen}{"\n"}'
kubectl get execution -n app support-agent -o jsonpath='{.status.runtimeChosen}{"\n"}'
```

## 9. Production integration checklist

1. Define node pools by runtime capability.
2. Install runtime handlers on target node pools.
3. Align `RuntimeProfile.spec.handler` with installed runtime handler names.
4. Enable probes in `RuntimeProfile` for runtime verification.
5. Add scheduling constraints (node labels/taints) in your platform policy if needed.
6. Gate high-risk workloads with policy and approvals.
7. Add alerting on `RuntimeProfile.status.ready=false`.

## 10. Suggested rollout strategy

1. Start with container-only workloads.
2. Add WASM runtime profile and run low-risk functions.
3. Add microVM runtime profile for agent/untrusted workloads.
4. Move selected executions from explicit runtime to `auto` + policy force rules.
5. Enable probe-based readiness and operational alerts.

## 11. Troubleshooting

### 11.1 Execution blocked with runtime unavailable

Symptoms:

- `Execution` condition reason `RuntimeUnavailable`

Checks:

```bash
kubectl get runtimeprofile <name> -o yaml
kubectl describe execution -n <ns> <name>
```

### 11.2 RuntimeProfile not ready

Checks:

```bash
kubectl get runtimeprofile <name> -o yaml
kubectl get jobs -n hearth-system -l hearth.io/runtime-profile=<name>
kubectl describe job -n hearth-system <probe-job>
```

### 11.3 RuntimeClass exists but pods fail to start

Likely cause:

- Runtime handler is not installed/configured on nodes.

Checks:

```bash
kubectl get runtimeclass <name> -o yaml
kubectl describe pod -n <ns> <pod-name>
```

Look for kubelet/container-runtime errors indicating unknown runtime handler.

## 12. Example manifests in this repository

- WASM RuntimeProfile sample:
  - `/Users/mchenetz/git/hearth/config/samples/hearth_v1alpha1_runtimeprofile_wasm.yaml`
- microVM RuntimeProfile sample:
  - `/Users/mchenetz/git/hearth/config/samples/hearth_v1alpha1_runtimeprofile_microvm.yaml`

## 13. Recommended environment layouts

### 13.1 Dev layout (single cluster, low ops overhead)

- Node pools:
  - `general` (container workloads)
  - `sandbox` (WASM + microVM runtime handlers installed)
- Runtime classes:
  - `wasm` -> handler `wasm`
  - `microvm` -> handler `microvm`
- Runtime profiles:
  - `wasm`, `microvm` with probe disabled for faster iteration

### 13.2 Staging layout (production-like behavior)

- Node pools:
  - `general`
  - `wasm-pool` (WASM handler only)
  - `microvm-pool` (microVM handler only)
- Runtime classes map to matching handlers.
- Runtime profiles enable probes (`probe.enabled: true`).
- Policy routes:
  - `Function` to WASM
  - `Agent` and untrusted execution to microVM

### 13.3 Production layout (strict isolation)

- Dedicated autoscaling pools:
  - `container-pool`
  - `wasm-pool`
  - `microvm-pool`
- Optional separate microVM cluster for strict compliance boundaries.
- Distinct IAM/service-account boundaries per pool.
- RuntimeProfile probe enabled and alerting on `status.ready=false`.

## 14. How components “talk” to each other

This is the runtime and workflow communication path:

1. You apply `PolicySet`, `RuntimeProfile`, and `Execution`.
2. `RuntimeProfile` controller ensures `RuntimeClass` exists and runtime profile is `Ready`.
3. `Execution` controller reconciles workload objects and sets `runtimeClassName`.
4. `Flow` compiles into `TaskGraph`.
5. `flow-gateway` creates `FlowRun`/`TaskGraphRun` when triggered.
6. `TaskGraphRun` controller executes steps:
   - `Execution` step: checks referenced execution readiness.
   - `Tool` step: calls `tool-gateway`.
   - `Approval` step: pauses until approved.
7. `tool-gateway` enforces schema/policy/quota/approval and writes `ToolCallAudit`.
8. `ApprovalRequest` status changes unblock paused runs.

Control-plane services:

- Webhooks: `hearth-webhook-service` (admission)
- Flow API: `hearth-flow-gateway`
- Tool API: `hearth-tool-gateway`
- Manager/controllers: `hearth-controller-manager`

## 15. Bring-up instructions (end-to-end)

### 15.1 Fast path (local end-to-end)

```bash
make kind-e2e
```

This brings up cluster + cert-manager + Hearth + runtime profiles + smoke run.

### 15.2 Existing cluster bring-up

1. Install Hearth:

```bash
kubectl apply -k /Users/mchenetz/git/hearth/config/default
```

2. Wait for core control plane:

```bash
kubectl -n hearth-system wait --for=condition=Available deployment/hearth-controller-manager --timeout=300s
kubectl -n hearth-system wait --for=condition=Available deployment/hearth-flow-gateway --timeout=300s
kubectl -n hearth-system wait --for=condition=Available deployment/hearth-tool-gateway --timeout=300s
```

3. Apply runtime profiles:

```bash
kubectl apply -f /Users/mchenetz/git/hearth/config/samples/hearth_v1alpha1_runtimeprofile_wasm.yaml
kubectl apply -f /Users/mchenetz/git/hearth/config/samples/hearth_v1alpha1_runtimeprofile_microvm.yaml
```

4. Wait for runtime readiness:

```bash
kubectl wait --for=jsonpath='{.status.ready}'=true runtimeprofile/wasm --timeout=120s
kubectl wait --for=jsonpath='{.status.ready}'=true runtimeprofile/microvm --timeout=120s
```

5. Run conformance:

```bash
make spec-conformance
```

### 15.3 Bring up app resources

1. Create namespace.
2. Apply `PolicySet`.
3. Apply `Execution` (container/wasm/microvm or `auto`).
4. Apply `Tool`.
5. Apply `Flow` and/or `AgentSession`.
6. Trigger flow via flow-gateway.
7. Approve pending approvals.
8. Validate `FlowRun` and `ToolCallAudit`.

## 16. Scheduling and pool wiring guidance

Recommended node labels/taints:

- Label nodes:
  - `hearth.io/runtime=container`
  - `hearth.io/runtime=wasm`
  - `hearth.io/runtime=microvm`
- Taint sandbox pools:
  - `hearth.io/runtime-sandbox=true:NoSchedule`

Recommended platform behavior:

- Apply tolerations/node selectors for WASM and microVM workloads through platform defaults or policy-driven mutation.
- Keep container workloads on general pools unless explicitly sandboxed.

## 17. Important operational notes

- RuntimeClass/RuntimeProfile orchestration does not install node runtime handlers by itself.
- If probes are disabled, readiness means control-plane objects are valid, not that node runtime execution was validated.
- For production, keep probes enabled and alert on failures/timeouts.
