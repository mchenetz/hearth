# WASM Setup Guide for Hearth

This guide is a prescriptive, end-to-end setup for running WASM workloads with Hearth.

It covers:

1. Node/runtime prerequisites
2. Kubernetes RuntimeClass setup
3. Hearth RuntimeProfile setup
4. Policy and workload examples
5. Verification and troubleshooting

## 1. Target architecture

Use this baseline architecture:

- One Kubernetes cluster
- Dedicated node pool for WASM workloads
- Runtime handler installed on WASM nodes (containerd + WASM shim)
- `RuntimeClass` named `wasm`
- Hearth `RuntimeProfile` named `wasm`

Why this is the baseline:

- clean scheduling boundaries
- predictable performance isolation
- easier troubleshooting

## 2. Prerequisites

Required tools:

- `kubectl`
- cluster admin access
- container runtime access on worker nodes (for handler installation)

Required Hearth components:

- Hearth installed (`kubectl apply -k /Users/mchenetz/git/hearth/config/default`)
- controller manager running in `hearth-system`

Check:

```bash
kubectl -n hearth-system get deploy hearth-controller-manager
kubectl -n hearth-system get deploy hearth-flow-gateway
kubectl -n hearth-system get deploy hearth-tool-gateway
```

## 3. Prepare WASM node pool

1. Create/select a dedicated node pool for WASM.
2. Label nodes:

```bash
kubectl label node <wasm-node-1> hearth.io/runtime=wasm
kubectl label node <wasm-node-2> hearth.io/runtime=wasm
```

3. (Recommended) Taint WASM nodes so only intended workloads schedule there:

```bash
kubectl taint node <wasm-node-1> hearth.io/runtime-wasm=true:NoSchedule
kubectl taint node <wasm-node-2> hearth.io/runtime-wasm=true:NoSchedule
```

## 4. Install WASM runtime handler on nodes

Install a WASM runtime handler in containerd on WASM nodes.

The exact package/binary depends on your chosen WASM runtime stack, but the output must be:

- containerd knows a runtime handler name (for example `wasm`)
- kubelet/containerd can launch pods with `runtimeClassName: wasm`

After installing on each WASM node, restart containerd and verify node readiness.

## 5. Optional: automate installation with NodeRuntime

If you want Hearth to manage installation rollout and readiness for WASM nodes, apply:

```yaml
apiVersion: hearth.io/v1alpha1
kind: NodeRuntime
metadata:
  name: wasm-runwasi
spec:
  runtime: wasm
  provider: runwasi
  runtimeClassName: wasm
  handler: wasm
  target:
    nodeSelector:
      hearth.io/runtime: wasm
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
kubectl apply -f noderuntime-wasm.yaml
kubectl wait --for=jsonpath='{.status.ready}'=true noderuntime/wasm-runwasi --timeout=600s
kubectl get noderuntime wasm-runwasi -o yaml
```

## 6. Create RuntimeClass

Apply:

```yaml
apiVersion: node.k8s.io/v1
kind: RuntimeClass
metadata:
  name: wasm
handler: wasm
```

Command:

```bash
kubectl apply -f runtimeclass-wasm.yaml
kubectl get runtimeclass wasm -o yaml
```

## 7. Create Hearth RuntimeProfile

Apply:

```yaml
apiVersion: hearth.io/v1alpha1
kind: RuntimeProfile
metadata:
  name: wasm
spec:
  runtime: wasm
  providerRef: wasm-runwasi
  runtimeClassName: wasm
  handler: wasm
  autoCreateRuntimeClass: true
  probe:
    enabled: true
    namespace: hearth-system
    image: busybox:1.36
    timeoutSeconds: 60
```

Command:

```bash
kubectl apply -f runtimeprofile-wasm.yaml
kubectl wait --for=jsonpath='{.status.ready}'=true runtimeprofile/wasm --timeout=180s
kubectl get runtimeprofile wasm -o yaml
```

If you are not using `NodeRuntime`, remove `providerRef`.

## 8. Create policy and namespace

```yaml
apiVersion: v1
kind: Namespace
metadata:
  name: wasm-app
---
apiVersion: hearth.io/v1alpha1
kind: PolicySet
metadata:
  name: wasm-policy
  namespace: wasm-app
spec:
  requireIdentity: true
  denyPrivileged: true
  defaultDenyEgress: true
  allowedEgressCIDRs:
  - 10.0.0.0/8
```

Apply:

```bash
kubectl apply -f wasm-namespace-policy.yaml
```

## 9. Deploy a WASM Execution

```yaml
apiVersion: hearth.io/v1alpha1
kind: Execution
metadata:
  name: wasm-fn
  namespace: wasm-app
spec:
  kind: Function
  runtime: wasm
  runtimeProfileRef: wasm
  source:
    wasmModule: oci://ghcr.io/example-org/example-wasm-module:latest
  identity:
    serviceAccountName: default
  policyRef: wasm-policy
  scaling:
    minReplicas: 0
    maxReplicas: 10
  exposure: internal
```

Apply and verify:

```bash
kubectl apply -f wasm-execution.yaml
kubectl wait -n wasm-app --for=condition=Ready execution/wasm-fn --timeout=180s
kubectl get execution -n wasm-app wasm-fn -o jsonpath='{.status.runtimeChosen}{"\n"}'
kubectl get deploy -n wasm-app wasm-fn -o jsonpath='{.spec.template.spec.runtimeClassName}{"\n"}'
```

Expected:

- `runtimeChosen` is `wasm`
- deployment pod template has `runtimeClassName: wasm`

## 10. Optional flow integration example

```yaml
apiVersion: hearth.io/v1alpha1
kind: Flow
metadata:
  name: wasm-flow
  namespace: wasm-app
spec:
  backend: local
  trigger:
    type: webhook
  policyRef: wasm-policy
  steps:
  - name: run-wasm
    type: Execution
    ref: wasm-fn
```

Apply and trigger:

```bash
kubectl apply -f wasm-flow.yaml
kubectl -n hearth-system port-forward svc/hearth-flow-gateway 18091:80
curl -X POST http://127.0.0.1:18091/trigger/webhook/wasm-app/wasm-flow
```

## 11. Operational checks

Check runtime health:

```bash
kubectl get runtimeprofile wasm -o jsonpath='{.status.ready}{"\n"}'
kubectl get jobs -n hearth-system -l hearth.io/runtime-profile=wasm
```

Check workload placement:

```bash
kubectl get pods -n wasm-app -o wide
kubectl describe pod -n wasm-app <pod-name>
```

## 12. Troubleshooting

### RuntimeProfile not ready

- Check probe job:

```bash
kubectl get jobs -n hearth-system -l hearth.io/runtime-profile=wasm
kubectl logs -n hearth-system job/<probe-job-name>
```

### Execution stuck with RuntimeUnavailable

- Check profile status:

```bash
kubectl describe runtimeprofile wasm
kubectl describe execution -n wasm-app wasm-fn
```

### Pods fail with runtime handler errors

- Handler is not installed/configured correctly on nodes.
- Verify containerd/kubelet runtime handler mapping for `wasm`.

## 13. Production hardening

1. Keep WASM nodes dedicated.
2. Keep probe enabled in RuntimeProfile.
3. Alert on `RuntimeProfile.ready=false`.
4. Enforce policy with admission (already wired in Hearth).
5. Keep `defaultDenyEgress` and explicit allowlists.

## 13. End-to-end validation checklist

- `RuntimeClass/wasm` exists.
- `RuntimeProfile/wasm` is ready.
- `Execution` reaches Ready.
- `Execution.status.runtimeChosen=wasm`.
- Pod template `runtimeClassName=wasm`.
- Flow trigger path succeeds (if used).
