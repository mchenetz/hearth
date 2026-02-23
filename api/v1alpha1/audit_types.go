package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

type ToolCallAuditSpec struct {
	ToolName      string `json:"toolName"`
	Namespace     string `json:"namespace,omitempty"`
	Caller        string `json:"caller,omitempty"`
	RunRef        string `json:"runRef,omitempty"`
	StepName      string `json:"stepName,omitempty"`
	RequestHash   string `json:"requestHash,omitempty"`
	ResponseCode  int32  `json:"responseCode,omitempty"`
	Decision      string `json:"decision,omitempty"`
	Reason        string `json:"reason,omitempty"`
	LatencyMillis int64  `json:"latencyMillis,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:path=toolcallaudits,scope=Namespaced,shortName=tca
// +kubebuilder:printcolumn:name="Tool",type=string,JSONPath=`.spec.toolName`
// +kubebuilder:printcolumn:name="Decision",type=string,JSONPath=`.spec.decision`
type ToolCallAudit struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec ToolCallAuditSpec `json:"spec,omitempty"`
}

// +kubebuilder:object:root=true
type ToolCallAuditList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ToolCallAudit `json:"items"`
}
