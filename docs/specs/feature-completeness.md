# Hearth Feature Completeness Matrix

This matrix tracks the implementation status of the core platform capabilities.

## Legend

- `Implemented`: available and tested in current codebase
- `Implemented (backend-dependent)`: control-plane implemented; requires external runtime/backend installation
- `Partial`: present but not fully at original design depth

## Core platform

| Capability | Status | Primary implementation |
|---|---|---|
| Intent-first workload API (`Execution`) | Implemented | `controllers/execution_controller.go` |
| Runtime selection (`container|wasm|microvm|auto`) | Implemented | `controllers/execution_controller.go` |
| Runtime profile automation | Implemented (backend-dependent) | `controllers/runtimeprofile_controller.go` |
| Source resolution (`image|wasmModule|artifactRef|gitRepo`) | Implemented | `internal/source/resolver.go` |
| Secrets projection into workloads | Implemented | `controllers/execution_controller.go` |

## Orchestration

| Capability | Status | Primary implementation |
|---|---|---|
| `TaskGraph` + `TaskGraphRun` local backend | Implemented | `controllers/taskgraph_controller.go`, `controllers/taskgraphrun_controller.go` |
| `Flow` + `FlowRun` compilation/execution | Implemented | `controllers/flow_controller.go`, `controllers/flowrun_controller.go` |
| Trigger model (`manual|cron|webhook|event`) | Implemented | `controllers/taskgraph_controller.go`, `controllers/eventrecord_controller.go`, `cmd/flow-gateway/main.go` |
| Human approval pause/resume | Implemented | `controllers/taskgraphrun_controller.go`, `controllers/approvalrequest_controller.go`, `cmd/flow-gateway/main.go` |
| Compensation step execution | Implemented | `controllers/taskgraphrun_controller.go` |
| Argo backend delegation | Partial | `controllers/taskgraphrun_controller.go` |

## Tool plane

| Capability | Status | Primary implementation |
|---|---|---|
| Tool registration and health | Implemented | `controllers/tool_controller.go` |
| Input/output schema enforcement | Implemented | `internal/toolplane/policy.go`, `cmd/tool-gateway/main.go` |
| Policy + scope enforcement | Implemented | `internal/toolplane/policy.go`, `cmd/tool-gateway/main.go` |
| Quota enforcement | Implemented | `internal/toolplane/policy.go`, `cmd/tool-gateway/main.go` |
| Durable quota backend option | Implemented | `internal/toolplane/policy.go` |
| Tool call audit records | Implemented | `cmd/tool-gateway/main.go` |

## Security and policy

| Capability | Status | Primary implementation |
|---|---|---|
| Admission validation (Execution/Tool/TaskGraph/Flow/Gateway/AgentSession) | Implemented | `internal/webhook/*.go` |
| Policy compilation to RBAC/NetworkPolicy/config | Implemented | `controllers/policyset_controller.go` |
| Runtime enforcement against policy | Implemented | `controllers/execution_controller.go`, `internal/webhook/execution_webhook.go` |

## Networking and gateway

| Capability | Status | Primary implementation |
|---|---|---|
| Gateway CRD reconciliation to Service + Ingress | Implemented | `controllers/gateway_controller.go` |
| Optional Gateway API resource reconciliation | Implemented (cluster-feature dependent) | `controllers/gateway_controller.go` |

## Observability

| Capability | Status | Primary implementation |
|---|---|---|
| Controller reconcile metrics | Implemented | `internal/observability/observability.go` |
| OTel trace provider setup | Implemented | `internal/observability/observability.go` |
| Tool gateway request metrics | Implemented | `cmd/tool-gateway/main.go` |
| End-to-end lineage via run/audit references | Implemented | `controllers/*`, `cmd/tool-gateway/main.go` |

## Conformance and E2E

| Capability | Status | Primary implementation |
|---|---|---|
| Unit/integration tests (`go test ./...`) | Implemented | `controllers/*_test.go`, `internal/webhook/*_test.go` |
| Kind full install + smoke E2E | Implemented | `hack/kind-e2e.sh`, `hack/smoke-e2e.sh` |
| Spec conformance runner | Implemented | `hack/spec-conformance.sh` |

## Notes

- Runtime backends (`wasm`, `microvm`) require corresponding node runtime handlers to be installed/configured. Hearth automates RuntimeProfile/RuntimeClass orchestration and readiness gating.
- Argo backend is integrated and functional, but still less feature-complete than the local backend for advanced semantics.

