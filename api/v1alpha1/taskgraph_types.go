package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

type TriggerType string

const (
	TriggerManual  TriggerType = "manual"
	TriggerCron    TriggerType = "cron"
	TriggerWebhook TriggerType = "webhook"
	TriggerEvent   TriggerType = "event"
)

type StepType string

const (
	StepTypeExecution StepType = "Execution"
	StepTypeTool      StepType = "Tool"
	StepTypeApproval  StepType = "Approval"
)

type TaskGraphTrigger struct {
	// +kubebuilder:default=manual
	// +kubebuilder:validation:Enum=manual;cron;webhook;event
	Type           TriggerType `json:"type,omitempty"`
	Schedule       string      `json:"schedule,omitempty"`
	Event          string      `json:"event,omitempty"`
	WebhookAuthRef string      `json:"webhookAuthRef,omitempty"`
}

type TaskGraphStep struct {
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
	// +kubebuilder:validation:Enum=Execution;Tool;Approval
	Type            StepType `json:"type"`
	Ref             string   `json:"ref,omitempty"`
	DependsOn       []string `json:"dependsOn,omitempty"`
	RetryLimit      int32    `json:"retryLimit,omitempty"`
	TimeoutSeconds  int64    `json:"timeoutSeconds,omitempty"`
	CompensationRef string   `json:"compensationRef,omitempty"`
}

type TaskGraphSpec struct {
	Trigger   TaskGraphTrigger `json:"trigger,omitempty"`
	AutoRun   bool             `json:"autoRun,omitempty"`
	PolicyRef string           `json:"policyRef,omitempty"`
	// +kubebuilder:default=local
	// +kubebuilder:validation:Enum=local;argo
	Backend string `json:"backend,omitempty"`
	// +kubebuilder:validation:MinItems=1
	Steps []TaskGraphStep `json:"steps"`
}

type TaskGraphStatus struct {
	ConditionedStatus  `json:",inline"`
	LastRunName        string       `json:"lastRunName,omitempty"`
	LastTriggerTime    *metav1.Time `json:"lastTriggerTime,omitempty"`
	Runs               int64        `json:"runs,omitempty"`
	ObservedGeneration int64        `json:"observedGeneration,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=taskgraphs,scope=Namespaced,shortName=tg
// +kubebuilder:printcolumn:name="Runs",type=integer,JSONPath=`.status.runs`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type==\"Ready\")].status`
type TaskGraph struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   TaskGraphSpec   `json:"spec,omitempty"`
	Status TaskGraphStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type TaskGraphList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []TaskGraph `json:"items"`
}

type RunPhase string

const (
	RunPhasePending   RunPhase = "Pending"
	RunPhaseRunning   RunPhase = "Running"
	RunPhaseSucceeded RunPhase = "Succeeded"
	RunPhaseFailed    RunPhase = "Failed"
	RunPhasePaused    RunPhase = "Paused"
)

type StepState struct {
	Name       string       `json:"name"`
	Phase      RunPhase     `json:"phase"`
	Attempts   int32        `json:"attempts,omitempty"`
	StartedAt  *metav1.Time `json:"startedAt,omitempty"`
	FinishedAt *metav1.Time `json:"finishedAt,omitempty"`
	Message    string       `json:"message,omitempty"`
}

type TaskGraphRunSpec struct {
	// +kubebuilder:validation:MinLength=1
	TaskGraphRef   string `json:"taskGraphRef"`
	ApproveAll     bool   `json:"approveAll,omitempty"`
	IdempotencyKey string `json:"idempotencyKey,omitempty"`
}

type TaskGraphRunStatus struct {
	ConditionedStatus  `json:",inline"`
	Phase              RunPhase     `json:"phase,omitempty"`
	StepStates         []StepState  `json:"stepStates,omitempty"`
	Artifacts          []string     `json:"artifacts,omitempty"`
	TraceID            string       `json:"traceID,omitempty"`
	StartedAt          *metav1.Time `json:"startedAt,omitempty"`
	FinishedAt         *metav1.Time `json:"finishedAt,omitempty"`
	LastCheckpointAt   *metav1.Time `json:"lastCheckpointAt,omitempty"`
	ObservedGeneration int64        `json:"observedGeneration,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=taskgraphruns,scope=Namespaced,shortName=tgr
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
type TaskGraphRun struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   TaskGraphRunSpec   `json:"spec,omitempty"`
	Status TaskGraphRunStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type TaskGraphRunList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []TaskGraphRun `json:"items"`
}
