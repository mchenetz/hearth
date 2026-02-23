package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

type AgentSessionPhase string

const (
	AgentSessionPending   AgentSessionPhase = "Pending"
	AgentSessionRunning   AgentSessionPhase = "Running"
	AgentSessionPaused    AgentSessionPhase = "Paused"
	AgentSessionCompleted AgentSessionPhase = "Completed"
	AgentSessionFailed    AgentSessionPhase = "Failed"
)

type AgentSessionSpec struct {
	AgentExecutionRef string   `json:"agentExecutionRef"`
	PolicyRef         string   `json:"policyRef,omitempty"`
	Tools             []string `json:"tools,omitempty"`
	Prompt            string   `json:"prompt,omitempty"`
	MaxTurns          int32    `json:"maxTurns,omitempty"`
	MaxTokens         int64    `json:"maxTokens,omitempty"`
	MaxCostCents      int64    `json:"maxCostCents,omitempty"`
	ApproveAll        bool     `json:"approveAll,omitempty"`
}

type AgentSessionStatus struct {
	ConditionedStatus  `json:",inline"`
	Phase              AgentSessionPhase `json:"phase,omitempty"`
	RunRef             string            `json:"runRef,omitempty"`
	TurnsUsed          int32             `json:"turnsUsed,omitempty"`
	TokensUsed         int64             `json:"tokensUsed,omitempty"`
	CostCentsUsed      int64             `json:"costCentsUsed,omitempty"`
	LastError          string            `json:"lastError,omitempty"`
	ObservedGeneration int64             `json:"observedGeneration,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=agentsessions,scope=Namespaced,shortName=asess
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Run",type=string,JSONPath=`.status.runRef`
type AgentSession struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   AgentSessionSpec   `json:"spec,omitempty"`
	Status AgentSessionStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type AgentSessionList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []AgentSession `json:"items"`
}
