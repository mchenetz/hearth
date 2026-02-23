package noderuntime

import (
	"fmt"

	hearthv1alpha1 "github.com/mchenetz/hearth/api/v1alpha1"
)

func InstallerScript(spec hearthv1alpha1.NodeRuntimeSpec, runtimeClassName, handler string) string {
	switch spec.Provider {
	case hearthv1alpha1.NodeRuntimeProviderRunwasi:
		return runwasiScript(runtimeClassName, handler)
	case hearthv1alpha1.NodeRuntimeProviderKata:
		return kataScript(runtimeClassName, handler)
	case hearthv1alpha1.NodeRuntimeProviderCustom:
		return customScript(spec)
	default:
		return "echo detect-only mode; sleep 2"
	}
}

func runwasiScript(runtimeClassName, handler string) string {
	return fmt.Sprintf(`set -euo pipefail
echo "[noderuntime] provider=runwasi runtime=%s handler=%s"
if [ ! -f /host/etc/containerd/config.toml ]; then
  echo "containerd config not found at /host/etc/containerd/config.toml"
  exit 1
fi
if ! grep -q 'containerd-wasm-shim' /host/etc/containerd/config.toml; then
cat <<'CFG' >> /host/etc/containerd/config.toml

[plugins."io.containerd.grpc.v1.cri".containerd.runtimes.%s]
  runtime_type = "io.containerd.%s.v1"

CFG
fi
if command -v nsenter >/dev/null 2>&1; then
  nsenter -t 1 -m -u -i -n -p -- sh -c 'systemctl restart containerd || service containerd restart || true'
fi
echo "[noderuntime] runwasi install complete"
`, runtimeClassName, handler, runtimeClassName, handler)
}

func kataScript(runtimeClassName, handler string) string {
	return fmt.Sprintf(`set -euo pipefail
echo "[noderuntime] provider=kata runtime=%s handler=%s"
if [ ! -f /host/etc/containerd/config.toml ]; then
  echo "containerd config not found at /host/etc/containerd/config.toml"
  exit 1
fi
if ! grep -q 'io.containerd.kata' /host/etc/containerd/config.toml; then
cat <<'CFG' >> /host/etc/containerd/config.toml

[plugins."io.containerd.grpc.v1.cri".containerd.runtimes.%s]
  runtime_type = "io.containerd.%s.v2"

CFG
fi
if command -v nsenter >/dev/null 2>&1; then
  nsenter -t 1 -m -u -i -n -p -- sh -c 'systemctl restart containerd || service containerd restart || true'
fi
echo "[noderuntime] kata install complete"
`, runtimeClassName, handler, runtimeClassName, handler)
}

func customScript(spec hearthv1alpha1.NodeRuntimeSpec) string {
	if len(spec.Install.Args) > 0 {
		return spec.Install.Args[0]
	}
	return "echo custom provider with no script; sleep 2"
}
