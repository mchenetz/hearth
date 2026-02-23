package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

type ConditionedStatus struct {
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

type ResourceRequirements struct {
	CPU    string `json:"cpu,omitempty"`
	Memory string `json:"memory,omitempty"`
}

type ScaleConfig struct {
	MinReplicas int32 `json:"minReplicas,omitempty"`
	MaxReplicas int32 `json:"maxReplicas,omitempty"`
	Replicas    int32 `json:"replicas,omitempty"`
}
