package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

type RiskLevel string

const (
	RiskLow    RiskLevel = "low"
	RiskMedium RiskLevel = "medium"
	RiskHigh   RiskLevel = "high"
)

type ToolSchema struct {
	Input  runtime.RawExtension `json:"input,omitempty"`
	Output runtime.RawExtension `json:"output,omitempty"`
}

type ToolSpec struct {
	// +kubebuilder:validation:Pattern=`^https?://`
	Endpoint string     `json:"endpoint"`
	Schema   ToolSchema `json:"schema,omitempty"`
	Scopes   []string   `json:"scopes,omitempty"`
	// +kubebuilder:default=low
	// +kubebuilder:validation:Enum=low;medium;high
	Risk           RiskLevel `json:"risk,omitempty"`
	PolicyRef      string    `json:"policyRef,omitempty"`
	Authn          string    `json:"authn,omitempty"`
	QuotaPerMinute int64     `json:"quotaPerMinute,omitempty"`
}

type ToolStatus struct {
	ConditionedStatus  `json:",inline"`
	Healthy            bool   `json:"healthy,omitempty"`
	LatencyMillis      int64  `json:"latencyMillis,omitempty"`
	LastError          string `json:"lastError,omitempty"`
	Version            string `json:"version,omitempty"`
	ObservedGeneration int64  `json:"observedGeneration,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=tools,scope=Namespaced,shortName=tool
// +kubebuilder:printcolumn:name="Healthy",type=boolean,JSONPath=`.status.healthy`
type Tool struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   ToolSpec   `json:"spec,omitempty"`
	Status ToolStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type ToolList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Tool `json:"items"`
}
