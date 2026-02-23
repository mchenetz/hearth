#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
KUBECONFIG_CTX="${KUBECONFIG_CTX:-}"
FLOW_GATEWAY_NS="${FLOW_GATEWAY_NS:-hearth-system}"
FLOW_GATEWAY_SVC="${FLOW_GATEWAY_SVC:-hearth-flow-gateway}"
FLOW_GATEWAY_LOCAL_PORT="${FLOW_GATEWAY_LOCAL_PORT:-18091}"

need_cmd() {
  command -v "$1" >/dev/null 2>&1 || { echo "missing command: $1" >&2; exit 1; }
}

need_cmd kubectl
need_cmd curl
need_cmd jq
need_cmd bash

k() {
  if [[ -n "${KUBECONFIG_CTX}" ]]; then
    kubectl --context "${KUBECONFIG_CTX}" "$@"
  else
    kubectl "$@"
  fi
}

echo "[conformance] validating required CRDs"
required_crds=(
  executions.hearth.io
  policysets.hearth.io
  tools.hearth.io
  taskgraphs.hearth.io
  taskgraphruns.hearth.io
  flows.hearth.io
  flowruns.hearth.io
  agentsessions.hearth.io
  approvalrequests.hearth.io
  toolcallaudits.hearth.io
  runtimeprofiles.hearth.io
  gateways.hearth.io
)
for crd in "${required_crds[@]}"; do
  k get crd "${crd}" >/dev/null
done

echo "[conformance] validating runtime profiles"
k get runtimeprofile wasm >/dev/null
k get runtimeprofile microvm >/dev/null
k wait --for=jsonpath='{.status.ready}'=true runtimeprofile/wasm --timeout=120s >/dev/null
k wait --for=jsonpath='{.status.ready}'=true runtimeprofile/microvm --timeout=120s >/dev/null

echo "[conformance] validating approval queue API"
k get ns "${FLOW_GATEWAY_NS}" >/dev/null
k get svc "${FLOW_GATEWAY_SVC}" -n "${FLOW_GATEWAY_NS}" >/dev/null
k port-forward -n "${FLOW_GATEWAY_NS}" "svc/${FLOW_GATEWAY_SVC}" "${FLOW_GATEWAY_LOCAL_PORT}:80" >/tmp/hearth-conformance-portforward.log 2>&1 &
PF_PID=$!
sleep 2
trap 'kill "${PF_PID}" >/dev/null 2>&1 || true' EXIT

queue_resp="$(curl -fsS "http://127.0.0.1:${FLOW_GATEWAY_LOCAL_PORT}/approvals/queue?namespace=default&limit=1&offset=0")"
echo "${queue_resp}" | jq -e '.items != null and .total != null and .limit != null and .offset != null' >/dev/null

echo "[conformance] running smoke e2e"
KUBECONFIG_CTX="${KUBECONFIG_CTX}" \
NS="hearth-conformance-$(date +%s)" \
CLEANUP=1 \
FLOW_GATEWAY_NS="${FLOW_GATEWAY_NS}" \
FLOW_GATEWAY_SVC="${FLOW_GATEWAY_SVC}" \
bash "${ROOT_DIR}/hack/smoke-e2e.sh"

echo "[conformance] success"
