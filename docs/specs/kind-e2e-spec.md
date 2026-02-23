# Kind End-to-End Test Spec for Hearth

## Goal

Provide a deterministic local Kubernetes environment (Kind) that can validate Hearth end-to-end behavior, including:

- CRD installation and webhook admission
- controller reconciliation for all core APIs
- tool and flow gateways
- policy enforcement and approval workflow
- audit record generation

## Scope

This spec validates:

1. Platform install
2. Runtime readiness
3. Full workflow path (`PolicySet + Execution(Agent) + Tool + Flow + AgentSession`)
4. Human approval path
5. Tool call audits

This spec does not validate external managed services (cloud load balancers, external identity providers).

## Cluster topology

- Kind cluster name: `hearth-e2e`
- Nodes:
  - 1 control-plane
  - 2 workers
- Kubernetes API:
  - `127.0.0.1:6443`

See `/Users/mchenetz/git/hearth/config/kind/cluster.yaml`.

## Image strategy

Use local images built from the current workspace and loaded into Kind:

- `hearth-controller:kind`
- `hearth-tool-gateway:kind`
- `hearth-flow-gateway:kind`

Kind install overlay rewrites image references:

- `/Users/mchenetz/git/hearth/config/kind/install/kustomization.yaml`

## Prerequisites

- Docker
- Kind
- kubectl
- make
- Internet access (for cert-manager install manifest)

## Execution plan

### Step 1: Create/Reuse Kind cluster

Use cluster config:

- `/Users/mchenetz/git/hearth/config/kind/cluster.yaml`

### Step 2: Install cert-manager

Install cert-manager and wait for deployments:

- `cert-manager`
- `cert-manager-webhook`
- `cert-manager-cainjector`

### Step 3: Build and load images

Build local images and load them into Kind nodes.

### Step 4: Deploy Hearth

Apply Kind install overlay:

- `/Users/mchenetz/git/hearth/config/kind/install/kustomization.yaml`

Wait for deployments in `hearth-system`:

- `hearth-controller-manager`
- `hearth-tool-gateway`
- `hearth-flow-gateway`

Provision default runtime profiles and wait for readiness:

- `runtimeprofile/wasm`
- `runtimeprofile/microvm`

### Step 5: Run smoke flow

Run smoke script:

- `/Users/mchenetz/git/hearth/hack/smoke-e2e.sh`

Expected flow:

1. Create `PolicySet`, `Execution(kind=Agent)`, `Tool`, `Flow`, `AgentSession`
2. Trigger flow via webhook
3. Observe `ApprovalRequest`
4. Approve via flow-gateway API
5. Verify `FlowRun` succeeds
6. Verify `ToolCallAudit` exists

## Success criteria

All must pass:

1. Controllers/gateways available in `hearth-system`
2. `FlowRun` reaches `Succeeded`
3. At least one `ApprovalRequest` is created and approved
4. At least one `ToolCallAudit` exists
5. Script exits with code 0

## Failure criteria

Fail if any of these happen:

- webhook admission blocks valid smoke resources
- no approval object created for gated tool step
- run does not complete within timeout
- no audit records produced

## One-command execution

```bash
bash /Users/mchenetz/git/hearth/hack/kind-e2e.sh
```

Optional flags:

- `CLUSTER_NAME` (default `hearth-e2e`)
- `CERT_MANAGER_VERSION` (default `v1.18.2`)
- `RUN_SMOKE=0|1` (default `1`)
- `SMOKE_CLEANUP=0|1` (default `1`)
- `PROVISION_RUNTIME_PROFILES=0|1` (default `1`)

Example:

```bash
CLUSTER_NAME=hearth-e2e RUN_SMOKE=1 SMOKE_CLEANUP=1 bash /Users/mchenetz/git/hearth/hack/kind-e2e.sh
```

## Artifacts

- Kind cluster config: `/Users/mchenetz/git/hearth/config/kind/cluster.yaml`
- Kind install overlay: `/Users/mchenetz/git/hearth/config/kind/install/kustomization.yaml`
- Kind E2E runner: `/Users/mchenetz/git/hearth/hack/kind-e2e.sh`
- Smoke runner: `/Users/mchenetz/git/hearth/hack/smoke-e2e.sh`
