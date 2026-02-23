# Hearth User Guide (Beginner-Friendly)

This guide explains Hearth from zero knowledge. It is written for people who are new to Kubernetes, CRDs, and workflow orchestration.

## 1. What is Hearth?

Hearth is a platform that runs your apps and automations on Kubernetes using a simpler API.

Instead of creating many Kubernetes objects by hand, you create Hearth objects like:

- `Execution`: run an app, batch job, function, or agent process.
- `TaskGraph`: define a multi-step workflow.
- `Tool`: register an external API/tool safely.
- `PolicySet`: apply security and runtime rules.
- `Gateway`: expose workloads with routing rules.
- `ApprovalRequest`: human approval step for sensitive actions.
- `EventRecord`: trigger workflows from events.
- `ToolCallAudit`: audit records for every tool invocation.

Hearth controllers convert these objects into underlying Kubernetes resources and keep them in sync.

## 2. Core concepts (plain language)

### `Execution`
Use this when you want to run code.

Examples:
- A web service (`kind: Service`)
- A one-time job (`kind: Job`)
- A serverless-like function (`kind: Function`)
- A long-running agent process (`kind: Agent`)

### `TaskGraph`
A workflow with multiple steps.

Each step can:
- call an `Execution`
- call a `Tool`
- pause for approval

### `Tool`
A managed connector to external systems (HTTP endpoint).

Hearth can enforce:
- allowed callers/scopes
- input/output schema validation
- quotas
- approval requirements
- audit logging

### `PolicySet`
Security and governance rules.

Examples:
- require workload identity
- deny privileged mode
- default deny egress
- restrict runtime type
- approval rules for tools
- max budget limits

### `Gateway`
Traffic entry/routing policy for workloads.

### `ApprovalRequest`
Created when a workflow/tool action needs human approval.

### `EventRecord`
Represents an event that can trigger workflows.

## 3. Architecture overview

Hearth runs multiple components:

- `hearth-controller-manager`: reconciles CRDs and enforces desired state
- `hearth-tool-gateway`: enforces tool authz/quota/schema/audit
- `hearth-flow-gateway`: webhook/event triggers and approval API
- webhooks: validate/mutate incoming resources

## 4. Prerequisites

You need:

1. A Kubernetes cluster.
2. `kubectl` installed and pointed at that cluster.
3. `cert-manager` installed (for webhook certificates).
4. Container images available for:
   - `ghcr.io/mchenetz/hearth-controller`
   - `ghcr.io/mchenetz/hearth-tool-gateway`
   - `ghcr.io/mchenetz/hearth-flow-gateway`

## 5. Install Hearth

From project root:

```bash
kubectl apply -k config/default
```

Verify pods:

```bash
kubectl get pods -n hearth-system
```

You should see deployments for controller manager, tool gateway, and flow gateway.

## 6. Quick start (first successful run)

Apply baseline samples:

```bash
kubectl apply -f config/samples/hearth_v1alpha1_policyset.yaml
kubectl apply -f config/samples/hearth_v1alpha1_execution.yaml
kubectl apply -f config/samples/hearth_v1alpha1_tool.yaml
kubectl apply -f config/samples/hearth_v1alpha1_taskgraph.yaml
kubectl apply -f config/samples/hearth_v1alpha1_gateway.yaml
```

Check resources:

```bash
kubectl get policysets,executions,tools,taskgraphs,gateways
```

Check status details:

```bash
kubectl get execution hello-service -o yaml
kubectl get taskgraph sample-graph -o yaml
```

## 7. Working with `Execution`

`Execution` has four workload kinds:

- `Service`
- `Job`
- `Function`
- `Agent`

Below is an implementation example for each type.

### 7.1 Workload Type: `Service`

Use this for always-on APIs and web apps.

```yaml
apiVersion: hearth.io/v1alpha1
kind: Execution
metadata:
  name: api-service
  namespace: default
spec:
  kind: Service
  runtime: auto
  source:
    image: nginx:1.27
  identity:
    serviceAccountName: default
  policyRef: default-policy
  scaling:
    minReplicas: 1
    maxReplicas: 3
    replicas: 1
  exposure: internal
```

Apply:

```bash
kubectl apply -f api-service.yaml
```

Verify:

```bash
kubectl get execution api-service
kubectl get deployment api-service
kubectl get service api-service
kubectl get hpa api-service
```

Hearth creates:
- Deployment
- Service
- HPA (when `maxReplicas > 0`)

### 7.2 Workload Type: `Job` (one-time)

Use this for a single batch run.

```yaml
apiVersion: hearth.io/v1alpha1
kind: Execution
metadata:
  name: one-time-report
  namespace: default
spec:
  kind: Job
  runtime: container
  source:
    image: alpine:3.21
  entrypoint: ["sh", "-c"]
  args: ["echo one-time report && sleep 2"]
  identity:
    serviceAccountName: default
  policyRef: default-policy
```

Apply:

```bash
kubectl apply -f one-time-report.yaml
```

Verify:

```bash
kubectl get execution one-time-report
kubectl get job one-time-report
kubectl logs job/one-time-report
```

Hearth creates:
- Job

### 7.3 Workload Type: `Job` (scheduled as `CronJob`)

Use this for recurring schedules.

```yaml
apiVersion: hearth.io/v1alpha1
kind: Execution
metadata:
  name: nightly-report
  namespace: default
spec:
  kind: Job
  runtime: container
  source:
    image: alpine:3.21
  entrypoint: ["sh", "-c"]
  args: ["echo nightly report"]
  schedule: "0 2 * * *"
  identity:
    serviceAccountName: default
  policyRef: default-policy
```

Apply:

```bash
kubectl apply -f nightly-report.yaml
```

Verify:

```bash
kubectl get execution nightly-report
kubectl get cronjob nightly-report
```

Hearth creates:
- CronJob (because `schedule` is set)

### 7.4 Workload Type: `Function`

Use this for bursty or scale-to-zero style workloads.

```yaml
apiVersion: hearth.io/v1alpha1
kind: Execution
metadata:
  name: image-transform-fn
  namespace: default
spec:
  kind: Function
  runtime: auto
  source:
    image: ghcr.io/example/image-transform:latest
  identity:
    serviceAccountName: default
  policyRef: default-policy
  scaling:
    minReplicas: 0
    maxReplicas: 20
  exposure: internal
```

Apply:

```bash
kubectl apply -f image-transform-fn.yaml
```

Verify:

```bash
kubectl get execution image-transform-fn
kubectl get deployment image-transform-fn
kubectl get hpa image-transform-fn
```

Hearth creates:
- Deployment
- Service
- HPA

### 7.5 Workload Type: `Agent`

Use this for long-running agent/session processing.

```yaml
apiVersion: hearth.io/v1alpha1
kind: Execution
metadata:
  name: support-agent
  namespace: default
spec:
  kind: Agent
  runtime: auto
  source:
    image: ghcr.io/example/support-agent:latest
  identity:
    serviceAccountName: default
    scopes: ["tickets:read", "tickets:write"]
  policyRef: default-policy
  scaling:
    minReplicas: 1
    maxReplicas: 5
  exposure: private
```

Apply:

```bash
kubectl apply -f support-agent.yaml
```

Verify:

```bash
kubectl get execution support-agent
kubectl get deployment support-agent
kubectl get service support-agent
```

Hearth behavior:
- Runtime is selected by policy + `runtime: auto` (often microVM for agent workloads)
- Deployment path resources are reconciled

### 7.6 Source options (modular)

`Execution.spec.source` supports:
- `image`
- `wasmModule`
- `gitRepo`
- `artifactRef`

Example git source snippet:

```yaml
source:
  gitRepo: https://github.com/example/repo.git
entrypoint: ["python", "main.py"]
```

### 7.7 Secrets

Use `spec.secrets` to project secret keys as environment variables.

```yaml
secrets:
- name: my-api-secret
  key: token
```

## 8. Working with `PolicySet`

Example:

```yaml
apiVersion: hearth.io/v1alpha1
kind: PolicySet
metadata:
  name: default-policy
  namespace: default
spec:
  requireIdentity: true
  denyPrivileged: true
  defaultDenyEgress: true
  allowedEgressCIDRs:
  - 10.0.0.0/8
  allowedIngressFrom:
  - 10.0.0.0/8
  forceSandbox: container
  budgets:
    maxTokens: 10000
    maxCostCents: 500
    maxDurationSeconds: 1800
```

What Hearth compiles:
- egress and ingress `NetworkPolicy`
- compiled policy/budget config map
- policy reader role/binding

## 9. Working with `Tool`

Example:

```yaml
apiVersion: hearth.io/v1alpha1
kind: Tool
metadata:
  name: ticket-tool
  namespace: default
spec:
  endpoint: https://httpbin.org/post
  risk: high
  quotaPerMinute: 60
  policyRef: default-policy
  scopes:
  - tickets:write
  schema:
    input:
      type: object
      required: [step]
      properties:
        step:
          type: string
    output:
      type: object
```

Enforced by tool gateway:
- policy scope checks
- JSON schema validation (input/output)
- per-tool quotas
- approval requirement for high-risk or policy-required actions
- audit record generation (`ToolCallAudit`)

## 10. Workflows with `TaskGraph`

### 10.1 Local backend (default)

```yaml
apiVersion: hearth.io/v1alpha1
kind: TaskGraph
metadata:
  name: onboarding-flow
  namespace: default
spec:
  backend: local
  autoRun: true
  trigger:
    type: manual
  policyRef: default-policy
  steps:
  - name: deploy-check
    type: Execution
    ref: hello-service
  - name: call-ticket-tool
    type: Tool
    ref: ticket-tool
    dependsOn: [deploy-check]
    retryLimit: 2
    timeoutSeconds: 30
  - name: human-approval
    type: Approval
    dependsOn: [call-ticket-tool]
```

### 10.2 Argo backend

```yaml
spec:
  backend: argo
```

This delegates execution to Argo Workflow objects (if Argo is installed).

### 10.3 Trigger types

`TaskGraph.spec.trigger.type` supports:
- `manual`
- `cron`
- `webhook`
- `event`

#### Cron example

```yaml
trigger:
  type: cron
  schedule: "*/5 * * * *"
```

#### Webhook trigger flow

Create TaskGraph with `type: webhook`, then call flow gateway:

```bash
curl -X POST http://<flow-gateway>/trigger/webhook/default/webhook-graph
```

If `webhookAuthRef` is set, include:

```bash
-H "X-Hearth-Token: <token>"
```

#### Event trigger flow

```bash
curl -X POST http://<flow-gateway>/trigger/event/default/order.created \
  -d '{"orderId":"123"}'
```

This creates an `EventRecord`; the event controller starts matching TaskGraphs.

## 11. Human approvals

When a workflow/tool step needs approval, Hearth creates `ApprovalRequest`.

List pending approvals:

```bash
curl "http://<flow-gateway>/approvals?namespace=default"
```

Approve:

```bash
curl -X POST "http://<flow-gateway>/approvals/default/<approval-name>/approve" \
  -H "X-Approver: alice@example.com"
```

Reject:

```bash
curl -X POST "http://<flow-gateway>/approvals/default/<approval-name>/reject" \
  -H "X-Approver: alice@example.com"
```

## 12. Gateway usage

Example:

```yaml
apiVersion: hearth.io/v1alpha1
kind: Gateway
metadata:
  name: hello-gateway
  namespace: default
spec:
  exposure: public
  authn: oauth2
  rateLimitRPS: 50
  targetRef:
    kind: Service
    name: hello-service
    port: 80
  routes:
  - host: hello.example.com
    path: /
```

Controller creates:
- Service proxy
- Ingress rules

## 13. Auditing and observability

### 13.1 Tool audit trail

Query audits:

```bash
kubectl get toolcallaudits
kubectl get toolcallaudits -o yaml
```

Each record includes:
- tool name
- caller/run/step
- decision (allow/deny/pending)
- reason
- response code
- latency
- request hash

### 13.2 Runtime status

Useful commands:

```bash
kubectl get executions
kubectl get taskgraphruns
kubectl get approvalrequests
kubectl describe taskgraphrun <name>
```

## 14. End-to-end scenario

Goal: Run a service, call a high-risk tool, require approval, and complete the flow.

1. Create `PolicySet` with approval rules.
2. Create `Execution` for service.
3. Create high-risk `Tool`.
4. Create `TaskGraph` with tool step.
5. Trigger flow.
6. Observe `ApprovalRequest` created.
7. Approve request.
8. Verify `TaskGraphRun` becomes `Succeeded`.
9. Inspect `ToolCallAudit` for full trail.

## 15. Troubleshooting

### Admission denied

Check webhook error from `kubectl apply` and inspect policy references:

```bash
kubectl get policyset <name> -o yaml
```

### Workflow stuck in `Paused`

Check approvals:

```bash
kubectl get approvalrequests
```

### Tool calls denied

Check:
- `tool.spec.policyRef`
- tool scopes vs policy allowed scopes
- quotas
- schema validation errors
- required approvals

### Cron not firing

Verify TaskGraph schedule format and controller logs.

### Argo backend not progressing

Ensure Argo CRDs/controller are installed and `workflows.argoproj.io` is available.

## 16. Safe rollout strategy

1. Start with `local` backend.
2. Use low-risk tools first.
3. Enable high-risk tools with approval required.
4. Add cron/webhook/event triggers gradually.
5. Move selected flows to `argo` backend after validation.

## 17. One-command smoke test

You can run a full integration smoke test that creates:
- `PolicySet`
- `Execution(kind=Agent)`
- `Tool`
- `Flow`
- `AgentSession`
- webhook trigger
- approval workflow
- audit verification

Command:

```bash
make smoke-e2e
```

Common options:

```bash
NS=hearth-smoke CLEANUP=1 make smoke-e2e
FLOW_GATEWAY_NS=hearth-system FLOW_GATEWAY_SVC=hearth-flow-gateway make smoke-e2e
```

## 18. File map (where things live)

- APIs: `/Users/mchenetz/git/hearth/api/v1alpha1`
- Controllers: `/Users/mchenetz/git/hearth/controllers`
- Tool gateway: `/Users/mchenetz/git/hearth/cmd/tool-gateway`
- Flow gateway: `/Users/mchenetz/git/hearth/cmd/flow-gateway`
- Tool-plane policy modules: `/Users/mchenetz/git/hearth/internal/toolplane`
- Source resolvers: `/Users/mchenetz/git/hearth/internal/source`
- Runtime adapters: `/Users/mchenetz/git/hearth/internal/runtimeadapter`
- Manifests: `/Users/mchenetz/git/hearth/config`
- Helm chart: `/Users/mchenetz/git/hearth/charts/hearth`

## 19. Glossary

- CRD: Custom Resource Definition (custom Kubernetes object type).
- Reconcile: Controller loop that moves actual state toward desired state.
- Admission webhook: Gate that validates/mutates resources before storage.
- RuntimeClass: Kubernetes runtime profile (container/wasm/microvm mapping).
- Idempotency key: Prevents duplicate processing of same trigger.
