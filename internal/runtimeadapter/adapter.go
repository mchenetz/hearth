package runtimeadapter

import (
	hearthv1alpha1 "github.com/mchenetz/hearth/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
)

type Adapter interface {
	Name() hearthv1alpha1.RuntimeType
	ApplyToPodSpec(spec *corev1.PodSpec)
}

type containerAdapter struct{}

type wasmAdapter struct{}

type microVMAdapter struct{}

func (a *containerAdapter) Name() hearthv1alpha1.RuntimeType { return hearthv1alpha1.RuntimeContainer }
func (a *wasmAdapter) Name() hearthv1alpha1.RuntimeType      { return hearthv1alpha1.RuntimeWasm }
func (a *microVMAdapter) Name() hearthv1alpha1.RuntimeType   { return hearthv1alpha1.RuntimeMicroVM }

func (a *containerAdapter) ApplyToPodSpec(spec *corev1.PodSpec) {
	spec.RuntimeClassName = nil
}

func (a *wasmAdapter) ApplyToPodSpec(spec *corev1.PodSpec) {
	name := "wasm"
	spec.RuntimeClassName = &name
	for i := range spec.Containers {
		spec.Containers[i].Ports = nil
	}
}

func (a *microVMAdapter) ApplyToPodSpec(spec *corev1.PodSpec) {
	name := "microvm"
	spec.RuntimeClassName = &name
}

func ForRuntime(rt hearthv1alpha1.RuntimeType) Adapter {
	switch rt {
	case hearthv1alpha1.RuntimeWasm:
		return &wasmAdapter{}
	case hearthv1alpha1.RuntimeMicroVM:
		return &microVMAdapter{}
	default:
		return &containerAdapter{}
	}
}
