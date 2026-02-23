# MicroVM Setup Guide for Hearth

This guide is a prescriptive, end-to-end setup for running microVM workloads with Hearth.

It covers:

1. Node/runtime prerequisites
2. Kubernetes RuntimeClass setup
3. Hearth RuntimeProfile setup
4. Policy and workload examples
5. Verification and troubleshooting

## 1. Target architecture

Use this baseline architecture:

- One Kubernetes cluster (or separate hardened cluster for stricter compliance)
- Dedicated node pool for microVM workloads
- microVM-capable runtime handler installed on those nodes
- `RuntimeClass` named `microvm`
- Hearth `RuntimeProfile` named `microvm`

Why this is the baseline:

- stronger isolation boundary for untrusted code/tool execution
- explicit blast-radius control via dedicated pools

## 2. Prerequisites

Required tools:

- `kubectl`
- cluster admin access
- container runtime access on worker nodes

Required Hearth components:

- Hearth installed (`kubectl apply -k /Users/mchenetz/git/hearth/config/default`)
- controller manager running in `hearth-system`

Check:

```bash
kubectl -n hearth-system get deploy hearth-controller-manager
kubectl -n hearth-system get deploy hearth-flow-gateway
kubectl -n hearth-system get deploy hearth-tool-gateway
```

## 3. Prepare microVM node pool

1. Create/select dedicated microVM nodes.
2. Label nodes:

```bash
kubectl label node <microvm-node-1> hearth.io/runtime=microvm
kubectl label node <microvm-node-2> hearth.io/runtime=microvm
```

3. Taint nodes (recommended):

```bash
kubectl taint node <microvm-node-1> hearth.io/runtime-microvm=true:NoSchedule
kubectl taint node <microvm-node-2> hearth.io/runtime-microvm=true:NoSchedule
```

## 4. Install microVM runtime handler on nodes

Install a microVM-capable runtime handler in containerd on microVM nodes.

Common patterns:

- Kata-based microVM runtime integration
- Firecracker-backed runtime integration

Required outcome:

- containerd exposes runtime handler name (for example `microvm`)
- pods with `runtimeClassName: microvm` can start on microVM nodes

After install, restart containerd and validate node health.

## 5. Optional: automate installation with NodeRuntime

If you want Hearth to manage installation rollout and readiness for microVM nodes, apply:

```yaml
apiVersion: hearth.io/v1alpha1
kind: NodeRuntime
metadata:
  name: microvm-kata
spec:
  runtime: microvm
  provider: kata
  runtimeClassName: microvm
  handler: microvm
  target:
    nodeSelector:
      hearth.io/runtime: microvm
  install:
    enabled: true
    namespace: hearth-system
    image: busybox:1.36
  rollout:
    maxUnavailable: "1"
  verify:
    enabled: false
```

Then wait:

```bash
kubectl apply -f noderuntime-microvm.yaml
kubectl wait --for=jsonpath='{.status.ready}'=true noderuntime/microvm-kata --timeout=600s
kubectl get noderuntime microvm-kata -o yaml
```

## 6. Create RuntimeClass

Apply:

```yaml
apiVersion: node.k8s.io/v1
kind: RuntimeClass
metadata:
  name: microvm
handler: microvm
```

Command:

```bash
kubectl apply -f runtimeclass-microvm.yaml
kubectl get runtimeclass microvm -o yaml
```

## 7. Create Hearth RuntimeProfile

Apply:

```yaml
apiVersion: hearth.io/v1alpha1
kind: RuntimeProfile
metadata:
  name: microvm
spec:
  runtime: microvm
  providerRef: microvm-kata
  runtimeClassName: microvm
  handler: microvm
  autoCreateRuntimeClass: true
  probe:
    enabled: true
    namespace: hearth-system
    image: busybox:1.36
    timeoutSeconds: 90
```

Command:

```bash
kubectl apply -f runtimeprofile-microvm.yaml
kubectl wait --for=jsonpath='{.status.ready}'=true runtimeprofile/microvm --timeout=240s
kubectl get runtimeprofile microvm -o yaml
```

If you are not using `NodeRuntime`, remove `providerRef`.

## 8. Create policy and namespace

Use stricter defaults for microVM workloads:

```yaml
apiVersion: v1
kind: Namespace
metadata:
  name: microvm-app
---
apiVersion: hearth.io/v1alpha1
kind: PolicySet
metadata:
  name: microvm-policy
  namespace: microvm-app
spec:
  requireIdentity: true
  denyPrivileged: true
  defaultDenyEgress: true
  allowedEgressCIDRs:
  - 10.0.0.0/8
  forceSandbox: microvm
  budgets:
    maxTokens: 20000
    maxCostCents: 2000
    maxDurationSeconds: 3600
```

Apply:

```bash
kubectl apply -f microvm-namespace-policy.yaml
```

## 9. Deploy a microVM Agent Execution

```yaml
apiVersion: hearth.io/v1alpha1
kind: Execution
metadata:
  name: support-agent
  namespace: microvm-app
spec:
  kind: Agent
  runtime: microvm
  runtimeProfileRef: microvm
  source:
    image: nginx:1.27
  identity:
    serviceAccountName: default
    scopes: ["tickets:read", "tickets:write"]
  policyRef: microvm-policy
  scaling:
    minReplicas: 1
    maxReplicas: 2
  exposure: private
```

Apply and verify:

```bash
kubectl apply -f microvm-execution.yaml
kubectl wait -n microvm-app --for=condition=Ready execution/support-agent --timeout=240s
kubectl get execution -n microvm-app support-agent -o jsonpath='{.status.runtimeChosen}{"\n"}'
kubectl get deploy -n microvm-app support-agent -o jsonpath='{.spec.template.spec.runtimeClassName}{"\n"}'
```

Expected:

- `runtimeChosen` is `microvm`
- deployment pod template has `runtimeClassName: microvm`

## 10. Add tool + flow + approval (full path)

```yaml
apiVersion: hearth.io/v1alpha1
kind: Tool
metadata:
  name: ticket-tool
  namespace: microvm-app
spec:
  endpoint: https://httpbin.org/post
  risk: high
  quotaPerMinute: 60
  policyRef: microvm-policy
  scopes: ["tickets:write"]
  schema:
    input:
      type: object
      required: [step]
      properties:
        step:
          type: string
    output:
      type: object
---
apiVersion: hearth.io/v1alpha1
kind: Flow
metadata:
  name: agent-flow
  namespace: microvm-app
spec:
  backend: local
  trigger:
    type: webhook
  policyRef: microvm-policy
  steps:
  - name: agent-ready
    type: Execution
    ref: support-agent
  - name: invoke-tool
    type: Tool
    ref: ticket-tool
    dependsOn: [agent-ready]
```

Apply and trigger:

```bash
kubectl apply -f microvm-tool-flow.yaml
kubectl -n hearth-system port-forward svc/hearth-flow-gateway 18091:80
RUN_NAME=$(curl -s -X POST http://127.0.0.1:18091/trigger/webhook/microvm-app/agent-flow)
echo "$RUN_NAME"
```

Approve pending request:

```bash
kubectl get approvalrequests -n microvm-app
APPROVAL=$(kubectl get approvalrequests -n microvm-app -o jsonpath='{.items[0].metadata.name}')
curl -X POST "http://127.0.0.1:18091/approvals/microvm-app/${APPROVAL}/approve"
```

Validate completion:

```bash
kubectl get flowruns -n microvm-app
kubectl get toolcallaudits -n microvm-app
```

## 10. Operational checks

Runtime and policy health:

```bash
kubectl get runtimeprofile microvm -o yaml
kubectl get policyset -n microvm-app microvm-policy -o yaml
```

Workload placement and runtime class:

```bash
kubectl get pods -n microvm-app -o wide
kubectl describe pod -n microvm-app <pod-name>
```

## 11. Troubleshooting

### RuntimeProfile not ready

```bash
kubectl get jobs -n hearth-system -l hearth.io/runtime-profile=microvm
kubectl logs -n hearth-system job/<probe-job-name>
```

### Execution RuntimeUnavailable

```bash
kubectl describe execution -n microvm-app support-agent
kubectl describe runtimeprofile microvm
```

### Runtime handler not recognized

- Check containerd runtime handler config on microVM nodes.
- Ensure `RuntimeClass.handler` exactly matches installed handler name.

### Flow stuck paused

```bash
kubectl get approvalrequests -n microvm-app
kubectl get flowruns -n microvm-app -o yaml
```

## 12. Production hardening

1. Keep microVM workloads on dedicated nodes/pools.
2. Keep strict network defaults (`defaultDenyEgress`).
3. Require policyRef on all tool/flow/agent objects.
4. Keep RuntimeProfile probe enabled.
5. Alert on:
   - `RuntimeProfile.ready=false`
   - repeated approval backlog
   - quota denials and budget exceeded events

## 13. End-to-end validation checklist

- `RuntimeClass/microvm` exists.
- `RuntimeProfile/microvm` is ready.
- `Execution(kind=Agent)` reaches Ready and picks microVM.
- Flow webhook trigger creates run.
- Approval request is created and processed.
- FlowRun succeeds.
- ToolCallAudit entries exist.
