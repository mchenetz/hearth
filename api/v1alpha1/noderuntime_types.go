package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type NodeRuntimeProvider string

const (
	NodeRuntimeProviderDetectOnly NodeRuntimeProvider = "detectonly"
	NodeRuntimeProviderRunwasi    NodeRuntimeProvider = "runwasi"
	NodeRuntimeProviderKata       NodeRuntimeProvider = "kata"
	NodeRuntimeProviderCustom     NodeRuntimeProvider = "custom"
)

type NodeRuntimePhase string

const (
	NodeRuntimePhasePending    NodeRuntimePhase = "Pending"
	NodeRuntimePhaseInstalling NodeRuntimePhase = "Installing"
	NodeRuntimePhaseVerifying  NodeRuntimePhase = "Verifying"
	NodeRuntimePhaseReady      NodeRuntimePhase = "Ready"
	NodeRuntimePhaseFailed     NodeRuntimePhase = "Failed"
)

type NodeRuntimeTargetSpec struct {
	NodeSelector map[string]string   `json:"nodeSelector,omitempty"`
	Tolerations  []corev1.Toleration `json:"tolerations,omitempty"`
}

type NodeRuntimeInstallSpec struct {
	// +kubebuilder:default=true
	Enabled bool `json:"enabled,omitempty"`
	// Namespace where installer DaemonSet/ConfigMap is deployed.
	Namespace string `json:"namespace,omitempty"`
	// Installer image used for provider scripts.
	Image string `json:"image,omitempty"`
	// Optional custom command for provider=custom.
	Command []string `json:"command,omitempty"`
	// Optional custom args for provider=custom.
	Args []string `json:"args,omitempty"`
	// Environment variables passed to installer.
	Env []corev1.EnvVar `json:"env,omitempty"`
}

type NodeRuntimeRolloutSpec struct {
	MaxUnavailable string `json:"maxUnavailable,omitempty"`
}

type NodeRuntimeSpec struct {
	// +kubebuilder:validation:Enum=wasm;microvm
	Runtime RuntimeType `json:"runtime"`
	// +kubebuilder:validation:Enum=detectonly;runwasi;kata;custom
	Provider         NodeRuntimeProvider    `json:"provider,omitempty"`
	RuntimeClassName string                 `json:"runtimeClassName,omitempty"`
	Handler          string                 `json:"handler,omitempty"`
	Target           NodeRuntimeTargetSpec  `json:"target,omitempty"`
	Install          NodeRuntimeInstallSpec `json:"install,omitempty"`
	Rollout          NodeRuntimeRolloutSpec `json:"rollout,omitempty"`
	Verify           RuntimeProbeSpec       `json:"verify,omitempty"`
}

type NodeRuntimeStatus struct {
	ConditionedStatus  `json:",inline"`
	Phase              NodeRuntimePhase `json:"phase,omitempty"`
	Ready              bool             `json:"ready,omitempty"`
	RuntimeClassName   string           `json:"runtimeClassName,omitempty"`
	InstallerDaemonSet string           `json:"installerDaemonSet,omitempty"`
	NodesTotal         int32            `json:"nodesTotal,omitempty"`
	NodesReady         int32            `json:"nodesReady,omitempty"`
	LastProbeTime      metav1.Time      `json:"lastProbeTime,omitempty"`
	ObservedGeneration int64            `json:"observedGeneration,omitempty"`
	LastError          string           `json:"lastError,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=noderuntimes,scope=Cluster,shortName=nr
// +kubebuilder:printcolumn:name="Runtime",type=string,JSONPath=`.spec.runtime`
// +kubebuilder:printcolumn:name="Provider",type=string,JSONPath=`.spec.provider`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Ready",type=boolean,JSONPath=`.status.ready`
type NodeRuntime struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   NodeRuntimeSpec   `json:"spec,omitempty"`
	Status NodeRuntimeStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type NodeRuntimeList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []NodeRuntime `json:"items"`
}
