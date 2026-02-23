#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
NS="${NS:-hearth-smoke-$(date +%s)}"
FLOW_GATEWAY_NS="${FLOW_GATEWAY_NS:-hearth-system}"
FLOW_GATEWAY_SVC="${FLOW_GATEWAY_SVC:-hearth-flow-gateway}"
FLOW_GATEWAY_LOCAL_PORT="${FLOW_GATEWAY_LOCAL_PORT:-18091}"
TIMEOUT_SECONDS="${TIMEOUT_SECONDS:-300}"
CLEANUP="${CLEANUP:-0}"
KUBECONFIG_CTX="${KUBECONFIG_CTX:-}"

need_cmd() {
  command -v "$1" >/dev/null 2>&1 || { echo "missing command: $1" >&2; exit 1; }
}

need_cmd kubectl
need_cmd curl

k() {
  if [[ -n "${KUBECONFIG_CTX}" ]]; then
    kubectl --context "${KUBECONFIG_CTX}" "$@"
  else
    kubectl "$@"
  fi
}

if ! k cluster-info >/dev/null 2>&1; then
  echo "kubectl is not connected to a cluster" >&2
  exit 1
fi

k get ns "${FLOW_GATEWAY_NS}" >/dev/null
k get svc "${FLOW_GATEWAY_SVC}" -n "${FLOW_GATEWAY_NS}" >/dev/null

apply_with_retry() {
  local manifest_file="$1"
  local tries=0
  local max_tries=8
  local delay=4
  while true; do
    if k apply -f "${manifest_file}"; then
      return 0
    fi
    tries=$((tries + 1))
    if [[ "${tries}" -ge "${max_tries}" ]]; then
      echo "[smoke] apply failed after ${max_tries} attempts" >&2
      return 1
    fi
    echo "[smoke] apply attempt ${tries}/${max_tries} failed; retrying in ${delay}s"
    sleep "${delay}"
  done
}

echo "[smoke] creating namespace: ${NS}"
if k get namespace "${NS}" >/dev/null 2>&1; then
  echo "[smoke] namespace exists; deleting and waiting: ${NS}"
  k delete namespace "${NS}" --wait=false >/dev/null 2>&1 || true
  for _ in $(seq 1 120); do
    if ! k get namespace "${NS}" >/dev/null 2>&1; then
      break
    fi
    sleep 1
  done
fi
k create namespace "${NS}" >/dev/null

cleanup() {
  if [[ -n "${PF_PID:-}" ]]; then
    kill "${PF_PID}" >/dev/null 2>&1 || true
  fi
  if [[ -n "${MANIFEST_FILE:-}" && -f "${MANIFEST_FILE}" ]]; then
    rm -f "${MANIFEST_FILE}"
  fi
  if [[ "${CLEANUP}" == "1" ]]; then
    echo "[smoke] cleaning namespace: ${NS}"
    k delete namespace "${NS}" --wait=false >/dev/null 2>&1 || true
  else
    echo "[smoke] keeping namespace: ${NS}"
  fi
}
trap cleanup EXIT

MANIFEST_FILE="$(mktemp)"

cat <<YAML >"${MANIFEST_FILE}"
apiVersion: hearth.io/v1alpha1
kind: PolicySet
metadata:
  name: smoke-policy
  namespace: ${NS}
spec:
  requireIdentity: true
  denyPrivileged: true
  defaultDenyEgress: true
  allowedEgressCIDRs:
  - 10.0.0.0/8
  approvalRules:
  - toolName: smoke-tool
    requireHuman: true
  budgets:
    maxTokens: 25000
    maxCostCents: 2000
    maxDurationSeconds: 3600
---
apiVersion: hearth.io/v1alpha1
kind: Execution
metadata:
  name: support-agent
  namespace: ${NS}
spec:
  kind: Agent
  runtime: auto
  source:
    image: nginx:1.27
  identity:
    serviceAccountName: default
    scopes: ["tickets:read", "tickets:write"]
  policyRef: smoke-policy
  scaling:
    minReplicas: 1
    maxReplicas: 2
  exposure: private
---
apiVersion: hearth.io/v1alpha1
kind: Tool
metadata:
  name: smoke-tool
  namespace: ${NS}
spec:
  endpoint: https://httpbin.org/post
  risk: high
  quotaPerMinute: 120
  policyRef: smoke-policy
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
  name: smoke-flow
  namespace: ${NS}
spec:
  backend: local
  trigger:
    type: webhook
  policyRef: smoke-policy
  steps:
  - name: agent-ready
    type: Execution
    ref: support-agent
  - name: invoke-tool
    type: Tool
    ref: smoke-tool
    dependsOn: [agent-ready]
---
apiVersion: hearth.io/v1alpha1
kind: AgentSession
metadata:
  name: smoke-session
  namespace: ${NS}
spec:
  agentExecutionRef: support-agent
  policyRef: smoke-policy
  tools: ["smoke-tool"]
  prompt: "Run smoke e2e"
  maxTurns: 5
  maxTokens: 10000
  maxCostCents: 1000
  approveAll: false
YAML

apply_with_retry "${MANIFEST_FILE}"

echo "[smoke] waiting for agent execution to become Ready"
k wait --for=condition=Ready "execution/support-agent" -n "${NS}" --timeout=180s

# Wait for flow compilation
for _ in $(seq 1 60); do
  tg_name="$(k get flow smoke-flow -n "${NS}" -o jsonpath='{.status.compiledTaskGraph}' 2>/dev/null || true)"
  if [[ -n "${tg_name}" ]]; then
    break
  fi
  sleep 1
done
if [[ -z "${tg_name:-}" ]]; then
  echo "[smoke] flow did not compile to taskgraph" >&2
  exit 1
fi

echo "[smoke] compiled TaskGraph: ${tg_name}"

# Port-forward flow gateway
k port-forward -n "${FLOW_GATEWAY_NS}" "svc/${FLOW_GATEWAY_SVC}" "${FLOW_GATEWAY_LOCAL_PORT}:80" >/tmp/hearth-smoke-portforward.log 2>&1 &
PF_PID=$!
sleep 2
for _ in $(seq 1 30); do
  if curl -fsS "http://127.0.0.1:${FLOW_GATEWAY_LOCAL_PORT}/healthz" >/dev/null 2>&1; then
    break
  fi
  sleep 1
done

FLOW_TRIGGER_URL="http://127.0.0.1:${FLOW_GATEWAY_LOCAL_PORT}/trigger/webhook/${NS}/smoke-flow"
APPROVALS_URL="http://127.0.0.1:${FLOW_GATEWAY_LOCAL_PORT}/approvals?namespace=${NS}"
APPROVAL_API_BASE="http://127.0.0.1:${FLOW_GATEWAY_LOCAL_PORT}/approvals/${NS}"

echo "[smoke] triggering flow webhook: ${FLOW_TRIGGER_URL}"
FLOW_RUN_NAME="$(curl -fsS -X POST "${FLOW_TRIGGER_URL}")"
if [[ -z "${FLOW_RUN_NAME}" ]]; then
  echo "[smoke] flow trigger returned empty run name" >&2
  exit 1
fi

echo "[smoke] flow run name: ${FLOW_RUN_NAME}"

deadline=$(( $(date +%s) + TIMEOUT_SECONDS ))
APPROVAL_NAME=""
while [[ $(date +%s) -lt ${deadline} ]]; do
  APPROVAL_NAME="$(k get approvalrequests -n "${NS}" -o jsonpath='{.items[0].metadata.name}' 2>/dev/null || true)"
  if [[ -n "${APPROVAL_NAME}" ]]; then
    break
  fi
  sleep 2
done

if [[ -z "${APPROVAL_NAME}" ]]; then
  echo "[smoke] no ApprovalRequest created in time" >&2
  k get flowruns,taskgraphruns,approvalrequests -n "${NS}" || true
  exit 1
fi

echo "[smoke] first approval request created: ${APPROVAL_NAME}"
echo "[smoke] pending approvals from API:"
curl -fsS "${APPROVALS_URL}" || true
echo

approve_pending() {
  mapfile -t pending_approvals < <(
    k get approvalrequests -n "${NS}" \
      -o jsonpath='{range .items[?(@.status.state=="Pending")]}{.metadata.name}{"\n"}{end}' 2>/dev/null || true
  )

  if [[ ${#pending_approvals[@]} -eq 0 ]]; then
    return
  fi

  for approval in "${pending_approvals[@]}"; do
    [[ -z "${approval}" ]] && continue
    APPROVE_URL="${APPROVAL_API_BASE}/${approval}/approve"
    echo "[smoke] approving via API: ${APPROVE_URL}"
    curl -fsS -X POST "${APPROVE_URL}" -H "X-Approver: smoke-test" >/dev/null
  done
}

approve_pending

# Wait for flow run success/failure
while [[ $(date +%s) -lt ${deadline} ]]; do
  approve_pending
  phase="$(k get flowrun "${FLOW_RUN_NAME}" -n "${NS}" -o jsonpath='{.status.phase}' 2>/dev/null || true)"
  if [[ "${phase}" == "Succeeded" ]]; then
    echo "[smoke] flow run succeeded"
    break
  fi
  if [[ "${phase}" == "Failed" ]]; then
    echo "[smoke] flow run failed" >&2
    k get flowrun "${FLOW_RUN_NAME}" -n "${NS}" -o yaml
    exit 1
  fi
  sleep 2
done

final_phase="$(k get flowrun "${FLOW_RUN_NAME}" -n "${NS}" -o jsonpath='{.status.phase}' 2>/dev/null || true)"
if [[ "${final_phase}" != "Succeeded" ]]; then
  echo "[smoke] flow run did not reach Succeeded in time (phase=${final_phase})" >&2
  k get flowrun "${FLOW_RUN_NAME}" -n "${NS}" -o yaml || true
  exit 1
fi

# Agent session should exist and have a run reference
SESSION_RUN_REF="$(k get agentsession smoke-session -n "${NS}" -o jsonpath='{.status.runRef}' 2>/dev/null || true)"
if [[ -z "${SESSION_RUN_REF}" ]]; then
  echo "[smoke] agent session did not produce run reference" >&2
  k get agentsession smoke-session -n "${NS}" -o yaml || true
  exit 1
fi

echo "[smoke] agent session run ref: ${SESSION_RUN_REF}"

AUDIT_COUNT="$(k get toolcallaudits -n "${NS}" --no-headers 2>/dev/null | wc -l | tr -d ' ')"
if [[ "${AUDIT_COUNT}" == "0" ]]; then
  echo "[smoke] expected tool call audits but found none" >&2
  k get toolcallaudits -n "${NS}" -o yaml || true
  exit 1
fi

cat <<SUMMARY
[smoke] success
  namespace: ${NS}
  flow run: ${FLOW_RUN_NAME}
  approval: ${APPROVAL_NAME}
  agent session run: ${SESSION_RUN_REF}
  tool audits: ${AUDIT_COUNT}
SUMMARY
