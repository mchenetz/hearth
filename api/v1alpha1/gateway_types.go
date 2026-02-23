package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

type GatewayRoute struct {
	Host string `json:"host"`
	Path string `json:"path,omitempty"`
	Port int32  `json:"port,omitempty"`
}

type GatewayTargetRef struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	Port int32  `json:"port,omitempty"`
}

type GatewaySpec struct {
	Exposure     ExposureType     `json:"exposure,omitempty"`
	Authn        string           `json:"authn,omitempty"`
	RateLimitRPS int32            `json:"rateLimitRPS,omitempty"`
	TargetRef    GatewayTargetRef `json:"targetRef"`
	Routes       []GatewayRoute   `json:"routes,omitempty"`
	PolicyRef    string           `json:"policyRef,omitempty"`
}

type GatewayStatus struct {
	ConditionedStatus  `json:",inline"`
	Address            string `json:"address,omitempty"`
	ObservedGeneration int64  `json:"observedGeneration,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=gateways,scope=Namespaced,shortName=hgw
// +kubebuilder:printcolumn:name="Address",type=string,JSONPath=`.status.address`
type Gateway struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   GatewaySpec   `json:"spec,omitempty"`
	Status GatewayStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type GatewayList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Gateway `json:"items"`
}
