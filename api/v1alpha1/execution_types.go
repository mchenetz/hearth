package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

type ExecutionKind string

type RuntimeType string

const (
	ExecutionKindService  ExecutionKind = "Service"
	ExecutionKindJob      ExecutionKind = "Job"
	ExecutionKindFunction ExecutionKind = "Function"
	ExecutionKindAgent    ExecutionKind = "Agent"

	RuntimeAuto      RuntimeType = "auto"
	RuntimeContainer RuntimeType = "container"
	RuntimeWasm      RuntimeType = "wasm"
	RuntimeMicroVM   RuntimeType = "microvm"
)

type ExposureType string

const (
	ExposureInternal ExposureType = "internal"
	ExposurePrivate  ExposureType = "private"
	ExposurePublic   ExposureType = "public"
)

type ExecutionSource struct {
	// +kubebuilder:validation:MinLength=1
	Image       string `json:"image,omitempty"`
	WasmModule  string `json:"wasmModule,omitempty"`
	GitRepo     string `json:"gitRepo,omitempty"`
	ArtifactRef string `json:"artifactRef,omitempty"`
}

type IdentitySpec struct {
	// +kubebuilder:validation:MinLength=1
	ServiceAccountName string   `json:"serviceAccountName,omitempty"`
	Scopes             []string `json:"scopes,omitempty"`
}

type EgressRule struct {
	CIDR string `json:"cidr,omitempty"`
	Host string `json:"host,omitempty"`
}

type SecretRef struct {
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
	Key  string `json:"key,omitempty"`
}

type ExecutionSecurity struct {
	Privileged               bool  `json:"privileged,omitempty"`
	AllowPrivilegeEscalation bool  `json:"allowPrivilegeEscalation,omitempty"`
	ReadOnlyRootFilesystem   bool  `json:"readOnlyRootFilesystem,omitempty"`
	RunAsUser                int64 `json:"runAsUser,omitempty"`
}

type ExecutionSpec struct {
	// +kubebuilder:validation:Enum=Service;Job;Function;Agent
	Kind ExecutionKind `json:"kind"`
	// +kubebuilder:default=auto
	// +kubebuilder:validation:Enum=auto;container;wasm;microvm
	Runtime    RuntimeType          `json:"runtime,omitempty"`
	Source     ExecutionSource      `json:"source"`
	Entrypoint []string             `json:"entrypoint,omitempty"`
	Args       []string             `json:"args,omitempty"`
	Resources  ResourceRequirements `json:"resources,omitempty"`
	Scaling    ScaleConfig          `json:"scaling,omitempty"`
	// +kubebuilder:default=internal
	// +kubebuilder:validation:Enum=internal;private;public
	Exposure ExposureType `json:"exposure,omitempty"`
	Identity IdentitySpec `json:"identity"`
	// +kubebuilder:validation:MinLength=1
	PolicyRef string `json:"policyRef,omitempty"`
	// Runtime profile to use for non-container runtimes. Defaults to runtime name ("wasm" or "microvm").
	RuntimeProfileRef string            `json:"runtimeProfileRef,omitempty"`
	Egress            []EgressRule      `json:"egress,omitempty"`
	Secrets           []SecretRef       `json:"secrets,omitempty"`
	Schedule          string            `json:"schedule,omitempty"`
	Suspend           bool              `json:"suspend,omitempty"`
	Security          ExecutionSecurity `json:"security,omitempty"`
}

type ExecutionStatus struct {
	ConditionedStatus  `json:",inline"`
	Endpoints          []string    `json:"endpoints,omitempty"`
	Revision           string      `json:"revision,omitempty"`
	RuntimeChosen      RuntimeType `json:"runtimeChosen,omitempty"`
	ObservedGeneration int64       `json:"observedGeneration,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=executions,scope=Namespaced,shortName=exec
// +kubebuilder:printcolumn:name="Kind",type=string,JSONPath=`.spec.kind`
// +kubebuilder:printcolumn:name="Runtime",type=string,JSONPath=`.status.runtimeChosen`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type==\"Ready\")].status`
type Execution struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   ExecutionSpec   `json:"spec,omitempty"`
	Status ExecutionStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type ExecutionList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Execution `json:"items"`
}
