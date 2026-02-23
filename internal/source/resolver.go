package source

import (
	"fmt"

	hearthv1alpha1 "github.com/mchenetz/hearth/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
)

type ResolvedSource struct {
	Image          string
	Command        []string
	Args           []string
	InitContainers []corev1.Container
	Volumes        []corev1.Volume
}

type Resolver interface {
	CanResolve(spec hearthv1alpha1.ExecutionSpec) bool
	Resolve(spec hearthv1alpha1.ExecutionSpec) (ResolvedSource, error)
}

type imageResolver struct{}
type wasmResolver struct{}
type artifactResolver struct{}
type gitResolver struct{}

func (r *imageResolver) CanResolve(spec hearthv1alpha1.ExecutionSpec) bool {
	return spec.Source.Image != ""
}
func (r *imageResolver) Resolve(spec hearthv1alpha1.ExecutionSpec) (ResolvedSource, error) {
	return ResolvedSource{Image: spec.Source.Image, Command: spec.Entrypoint, Args: spec.Args}, nil
}

func (r *wasmResolver) CanResolve(spec hearthv1alpha1.ExecutionSpec) bool {
	return spec.Source.WasmModule != ""
}
func (r *wasmResolver) Resolve(spec hearthv1alpha1.ExecutionSpec) (ResolvedSource, error) {
	return ResolvedSource{
		Image:   "ghcr.io/mchenetz/hearth-wasm-runner:latest",
		Command: []string{"/wasm-runner"},
		Args:    []string{"--module", spec.Source.WasmModule},
	}, nil
}

func (r *artifactResolver) CanResolve(spec hearthv1alpha1.ExecutionSpec) bool {
	return spec.Source.ArtifactRef != ""
}
func (r *artifactResolver) Resolve(spec hearthv1alpha1.ExecutionSpec) (ResolvedSource, error) {
	return ResolvedSource{Image: spec.Source.ArtifactRef, Command: spec.Entrypoint, Args: spec.Args}, nil
}

func (r *gitResolver) CanResolve(spec hearthv1alpha1.ExecutionSpec) bool {
	return spec.Source.GitRepo != ""
}
func (r *gitResolver) Resolve(spec hearthv1alpha1.ExecutionSpec) (ResolvedSource, error) {
	if len(spec.Entrypoint) == 0 {
		return ResolvedSource{}, fmt.Errorf("entrypoint is required for git source")
	}
	volName := "workspace"
	return ResolvedSource{
		Image:   "ghcr.io/mchenetz/hearth-git-runner:latest",
		Command: spec.Entrypoint,
		Args:    spec.Args,
		Volumes: []corev1.Volume{{Name: volName, VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}},
		InitContainers: []corev1.Container{{
			Name:         "source-fetch",
			Image:        "alpine/git:2.47.2",
			Command:      []string{"/bin/sh", "-c", fmt.Sprintf("git clone %q /workspace", spec.Source.GitRepo)},
			VolumeMounts: []corev1.VolumeMount{{Name: volName, MountPath: "/workspace"}},
		}},
	}, nil
}

func Resolve(spec hearthv1alpha1.ExecutionSpec) (ResolvedSource, error) {
	resolvers := []Resolver{&imageResolver{}, &wasmResolver{}, &artifactResolver{}, &gitResolver{}}
	for _, r := range resolvers {
		if r.CanResolve(spec) {
			return r.Resolve(spec)
		}
	}
	return ResolvedSource{}, fmt.Errorf("no valid source configured: require image, wasmModule, artifactRef, or gitRepo")
}
