#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CLUSTER_NAME="${CLUSTER_NAME:-hearth-e2e}"
KIND_CONFIG="${KIND_CONFIG:-${ROOT_DIR}/config/kind/cluster.yaml}"
CERT_MANAGER_VERSION="${CERT_MANAGER_VERSION:-v1.18.2}"
RUN_SMOKE="${RUN_SMOKE:-1}"
SMOKE_CLEANUP="${SMOKE_CLEANUP:-1}"
PROVISION_RUNTIME_PROFILES="${PROVISION_RUNTIME_PROFILES:-1}"

need_cmd() {
  command -v "$1" >/dev/null 2>&1 || { echo "missing command: $1" >&2; exit 1; }
}

need_cmd kind
need_cmd kubectl
need_cmd docker
need_cmd make

if ! kind get clusters | grep -qx "${CLUSTER_NAME}"; then
  echo "[kind-e2e] creating kind cluster '${CLUSTER_NAME}'"
  kind create cluster --name "${CLUSTER_NAME}" --config "${KIND_CONFIG}"
else
  echo "[kind-e2e] kind cluster '${CLUSTER_NAME}' already exists"
fi

KCTX="kind-${CLUSTER_NAME}"

if ! kubectl --context "${KCTX}" get ns cert-manager >/dev/null 2>&1; then
  echo "[kind-e2e] installing cert-manager ${CERT_MANAGER_VERSION}"
  kubectl --context "${KCTX}" apply -f "https://github.com/cert-manager/cert-manager/releases/download/${CERT_MANAGER_VERSION}/cert-manager.yaml"
else
  echo "[kind-e2e] cert-manager namespace already present"
fi

kubectl --context "${KCTX}" wait --for=condition=Available deployment/cert-manager -n cert-manager --timeout=300s
kubectl --context "${KCTX}" wait --for=condition=Available deployment/cert-manager-webhook -n cert-manager --timeout=300s
kubectl --context "${KCTX}" wait --for=condition=Available deployment/cert-manager-cainjector -n cert-manager --timeout=300s

echo "[kind-e2e] building local images"
docker build -t hearth-controller:kind "${ROOT_DIR}"
docker build -t hearth-tool-gateway:kind -f "${ROOT_DIR}/cmd/tool-gateway/Dockerfile" "${ROOT_DIR}"
docker build -t hearth-flow-gateway:kind -f "${ROOT_DIR}/cmd/flow-gateway/Dockerfile" "${ROOT_DIR}"

echo "[kind-e2e] loading images into kind"
kind load docker-image hearth-controller:kind --name "${CLUSTER_NAME}"
kind load docker-image hearth-tool-gateway:kind --name "${CLUSTER_NAME}"
kind load docker-image hearth-flow-gateway:kind --name "${CLUSTER_NAME}"

echo "[kind-e2e] deploying Hearth via kind overlay"
kubectl --context "${KCTX}" apply -k "${ROOT_DIR}/config/kind/install"

# Force pods to pick up freshly loaded local :kind images.
kubectl --context "${KCTX}" -n hearth-system rollout restart deployment/hearth-controller-manager >/dev/null
kubectl --context "${KCTX}" -n hearth-system rollout restart deployment/hearth-tool-gateway >/dev/null
kubectl --context "${KCTX}" -n hearth-system rollout restart deployment/hearth-flow-gateway >/dev/null

kubectl --context "${KCTX}" wait --for=condition=Available deployment/hearth-controller-manager -n hearth-system --timeout=300s
kubectl --context "${KCTX}" wait --for=condition=Available deployment/hearth-tool-gateway -n hearth-system --timeout=300s
kubectl --context "${KCTX}" wait --for=condition=Available deployment/hearth-flow-gateway -n hearth-system --timeout=300s

# Ensure webhook service has active endpoints before creating CRs that hit admission.
for _ in $(seq 1 60); do
  webhook_eps="$(kubectl --context "${KCTX}" -n hearth-system get endpoints hearth-webhook-service -o jsonpath='{.subsets[0].addresses[0].ip}' 2>/dev/null || true)"
  if [[ -n "${webhook_eps}" ]]; then
    break
  fi
  sleep 2
done

if [[ "${PROVISION_RUNTIME_PROFILES}" == "1" ]]; then
  echo "[kind-e2e] provisioning default runtime profiles (wasm, microvm)"
  kubectl --context "${KCTX}" apply -f "${ROOT_DIR}/config/samples/hearth_v1alpha1_runtimeprofile_wasm.yaml"
  kubectl --context "${KCTX}" apply -f "${ROOT_DIR}/config/samples/hearth_v1alpha1_runtimeprofile_microvm.yaml"
  kubectl --context "${KCTX}" wait --for=jsonpath='{.status.ready}'=true runtimeprofile/wasm --timeout=120s
  kubectl --context "${KCTX}" wait --for=jsonpath='{.status.ready}'=true runtimeprofile/microvm --timeout=120s
fi

if [[ "${RUN_SMOKE}" == "1" ]]; then
  echo "[kind-e2e] running smoke test"
  KUBECONFIG_CTX="${KCTX}" \
  NS="hearth-smoke-$(date +%s)" \
  CLEANUP="${SMOKE_CLEANUP}" \
  FLOW_GATEWAY_NS="hearth-system" \
  FLOW_GATEWAY_SVC="hearth-flow-gateway" \
  bash "${ROOT_DIR}/hack/smoke-e2e.sh"
fi

echo "[kind-e2e] complete"
echo "[kind-e2e] context: ${KCTX}"
