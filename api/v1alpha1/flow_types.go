package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

type FlowSpec struct {
	Trigger   TaskGraphTrigger `json:"trigger,omitempty"`
	AutoRun   bool             `json:"autoRun,omitempty"`
	PolicyRef string           `json:"policyRef,omitempty"`
	Backend   string           `json:"backend,omitempty"`
	Steps     []TaskGraphStep  `json:"steps"`
}

type FlowStatus struct {
	ConditionedStatus  `json:",inline"`
	LastRunName        string       `json:"lastRunName,omitempty"`
	LastTriggerTime    *metav1.Time `json:"lastTriggerTime,omitempty"`
	Runs               int64        `json:"runs,omitempty"`
	ObservedGeneration int64        `json:"observedGeneration,omitempty"`
	CompiledTaskGraph  string       `json:"compiledTaskGraph,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=flows,scope=Namespaced,shortName=flow
// +kubebuilder:printcolumn:name="Runs",type=integer,JSONPath=`.status.runs`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type==\"Ready\")].status`
type Flow struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   FlowSpec   `json:"spec,omitempty"`
	Status FlowStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type FlowList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Flow `json:"items"`
}

type FlowRunSpec struct {
	FlowRef        string `json:"flowRef"`
	ApproveAll     bool   `json:"approveAll,omitempty"`
	IdempotencyKey string `json:"idempotencyKey,omitempty"`
}

type FlowRunStatus struct {
	ConditionedStatus  `json:",inline"`
	Phase              RunPhase     `json:"phase,omitempty"`
	StepStates         []StepState  `json:"stepStates,omitempty"`
	Artifacts          []string     `json:"artifacts,omitempty"`
	TraceID            string       `json:"traceID,omitempty"`
	StartedAt          *metav1.Time `json:"startedAt,omitempty"`
	FinishedAt         *metav1.Time `json:"finishedAt,omitempty"`
	LastCheckpointAt   *metav1.Time `json:"lastCheckpointAt,omitempty"`
	ObservedGeneration int64        `json:"observedGeneration,omitempty"`
	CompiledRun        string       `json:"compiledRun,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=flowruns,scope=Namespaced,shortName=flowrun
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
type FlowRun struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   FlowRunSpec   `json:"spec,omitempty"`
	Status FlowRunStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type FlowRunList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []FlowRun `json:"items"`
}
