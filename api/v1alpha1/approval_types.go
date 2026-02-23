package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

type ApprovalStatus string

const (
	ApprovalPending  ApprovalStatus = "Pending"
	ApprovalApproved ApprovalStatus = "Approved"
	ApprovalRejected ApprovalStatus = "Rejected"
)

type ApprovalRequestSpec struct {
	RunRef      string `json:"runRef"`
	StepName    string `json:"stepName"`
	ToolName    string `json:"toolName,omitempty"`
	RequestedBy string `json:"requestedBy,omitempty"`
	Reason      string `json:"reason,omitempty"`
	PolicyRef   string `json:"policyRef,omitempty"`
}

type ApprovalRequestStatus struct {
	ConditionedStatus  `json:",inline"`
	State              ApprovalStatus `json:"state,omitempty"`
	Approver           string         `json:"approver,omitempty"`
	Comment            string         `json:"comment,omitempty"`
	ReviewedAt         *metav1.Time   `json:"reviewedAt,omitempty"`
	ObservedGeneration int64          `json:"observedGeneration,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=approvalrequests,scope=Namespaced,shortName=ar
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.state`
type ApprovalRequest struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   ApprovalRequestSpec   `json:"spec,omitempty"`
	Status ApprovalRequestStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type ApprovalRequestList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ApprovalRequest `json:"items"`
}
