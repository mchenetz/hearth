package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

type EventRecordSpec struct {
	Type    string `json:"type"`
	Source  string `json:"source,omitempty"`
	Payload string `json:"payload,omitempty"`
}

type EventRecordStatus struct {
	ConditionedStatus  `json:",inline"`
	Consumed           bool  `json:"consumed,omitempty"`
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=eventrecords,scope=Namespaced,shortName=evt
// +kubebuilder:printcolumn:name="Type",type=string,JSONPath=`.spec.type`
// +kubebuilder:printcolumn:name="Consumed",type=boolean,JSONPath=`.status.consumed`
type EventRecord struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   EventRecordSpec   `json:"spec,omitempty"`
	Status EventRecordStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type EventRecordList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []EventRecord `json:"items"`
}
