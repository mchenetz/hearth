package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

type RuntimeProbeSpec struct {
	Enabled   bool   `json:"enabled,omitempty"`
	Namespace string `json:"namespace,omitempty"`
	Image     string `json:"image,omitempty"`
	// +kubebuilder:default=60
	TimeoutSeconds int32 `json:"timeoutSeconds,omitempty"`
}

type RuntimeProfileSpec struct {
	// +kubebuilder:validation:Enum=container;wasm;microvm
	Runtime RuntimeType `json:"runtime"`
	// RuntimeClass name to create/use. Defaults to metadata.name.
	RuntimeClassName string `json:"runtimeClassName,omitempty"`
	// Runtime handler to set on RuntimeClass. Defaults to RuntimeClassName.
	Handler string `json:"handler,omitempty"`
	// +kubebuilder:default=true
	AutoCreateRuntimeClass bool `json:"autoCreateRuntimeClass,omitempty"`
	// Optional reference to NodeRuntime provider object that must be Ready.
	ProviderRef string           `json:"providerRef,omitempty"`
	Probe       RuntimeProbeSpec `json:"probe,omitempty"`
}

type RuntimeProfileStatus struct {
	ConditionedStatus  `json:",inline"`
	Ready              bool        `json:"ready,omitempty"`
	RuntimeClassName   string      `json:"runtimeClassName,omitempty"`
	LastProbeTime      metav1.Time `json:"lastProbeTime,omitempty"`
	ObservedGeneration int64       `json:"observedGeneration,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=runtimeprofiles,scope=Cluster,shortName=rp
// +kubebuilder:printcolumn:name="Runtime",type=string,JSONPath=`.spec.runtime`
// +kubebuilder:printcolumn:name="RuntimeClass",type=string,JSONPath=`.status.runtimeClassName`
// +kubebuilder:printcolumn:name="Ready",type=boolean,JSONPath=`.status.ready`
type RuntimeProfile struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   RuntimeProfileSpec   `json:"spec,omitempty"`
	Status RuntimeProfileStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type RuntimeProfileList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []RuntimeProfile `json:"items"`
}
