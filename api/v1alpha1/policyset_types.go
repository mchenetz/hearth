package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

type SandboxMode string

const (
	SandboxContainer SandboxMode = "container"
	SandboxWasm      SandboxMode = "wasm"
	SandboxMicroVM   SandboxMode = "microvm"
)

type ApprovalRule struct {
	// +kubebuilder:validation:MinLength=1
	ToolName     string `json:"toolName"`
	RequireHuman bool   `json:"requireHuman"`
	// +kubebuilder:validation:Enum=low;medium;high
	MaxRiskLevel RiskLevel `json:"maxRiskLevel,omitempty"`
}

type BudgetSpec struct {
	MaxTokens          int64 `json:"maxTokens,omitempty"`
	MaxCostCents       int64 `json:"maxCostCents,omitempty"`
	MaxDurationSeconds int64 `json:"maxDurationSeconds,omitempty"`
}

type PolicySetSpec struct {
	// +kubebuilder:default=true
	RequireIdentity   bool     `json:"requireIdentity,omitempty"`
	AllowedToolScopes []string `json:"allowedToolScopes,omitempty"`
	// +kubebuilder:default=true
	DefaultDenyEgress  bool           `json:"defaultDenyEgress,omitempty"`
	AllowedEgressCIDRs []string       `json:"allowedEgressCIDRs,omitempty"`
	AllowedIngressFrom []string       `json:"allowedIngressFrom,omitempty"`
	ApprovalRules      []ApprovalRule `json:"approvalRules,omitempty"`
	// +kubebuilder:validation:Enum=container;wasm;microvm
	ForceSandbox SandboxMode `json:"forceSandbox,omitempty"`
	// +kubebuilder:default=true
	DenyPrivileged bool       `json:"denyPrivileged,omitempty"`
	Budgets        BudgetSpec `json:"budgets,omitempty"`
}

type PolicySetStatus struct {
	ConditionedStatus  `json:",inline"`
	Compiled           bool  `json:"compiled,omitempty"`
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=policysets,scope=Namespaced,shortName=ps
// +kubebuilder:printcolumn:name="Compiled",type=boolean,JSONPath=`.status.compiled`
type PolicySet struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   PolicySetSpec   `json:"spec,omitempty"`
	Status PolicySetStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type PolicySetList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []PolicySet `json:"items"`
}
