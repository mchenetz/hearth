package runtimeprofile

import (
	"context"
	"fmt"

	hearthv1alpha1 "github.com/mchenetz/hearth/api/v1alpha1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func RequiredFor(rt hearthv1alpha1.RuntimeType) bool {
	return rt == hearthv1alpha1.RuntimeWasm || rt == hearthv1alpha1.RuntimeMicroVM
}

func ProfileName(rt hearthv1alpha1.RuntimeType, ref string) string {
	if ref != "" {
		return ref
	}
	return string(rt)
}

func EnsureAvailable(ctx context.Context, c client.Client, rt hearthv1alpha1.RuntimeType, ref string) error {
	if !RequiredFor(rt) {
		return nil
	}

	name := ProfileName(rt, ref)
	var profile hearthv1alpha1.RuntimeProfile
	if err := c.Get(ctx, types.NamespacedName{Name: name}, &profile); err != nil {
		return fmt.Errorf("runtime profile %q for runtime %q not found: %w", name, rt, err)
	}
	if !profile.Status.Ready {
		return fmt.Errorf("runtime profile %q for runtime %q is not ready", name, rt)
	}
	if profile.Status.RuntimeClassName == "" {
		return fmt.Errorf("runtime profile %q has no runtimeClassName in status", name)
	}
	return nil
}
