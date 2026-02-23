package webhook

import (
	"context"
	"encoding/json"
	"testing"

	hearthv1alpha1 "github.com/mchenetz/hearth/api/v1alpha1"
	admissionv1 "k8s.io/api/admission/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

func TestExecutionValidatorDeniesMissingIdentity(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = hearthv1alpha1.AddToScheme(scheme)

	validator := NewExecutionValidator(fake.NewClientBuilder().WithScheme(scheme).Build())
	decoder := admission.NewDecoder(scheme)
	if err := validator.InjectDecoder(decoder); err != nil {
		t.Fatalf("inject decoder: %v", err)
	}

	exec := hearthv1alpha1.Execution{
		ObjectMeta: metav1.ObjectMeta{Name: "x", Namespace: "default"},
		Spec: hearthv1alpha1.ExecutionSpec{
			Kind:   hearthv1alpha1.ExecutionKindService,
			Source: hearthv1alpha1.ExecutionSource{Image: "nginx:1.27"},
		},
	}
	raw, _ := json.Marshal(exec)
	resp := validator.Handle(context.Background(), admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{Object: runtime.RawExtension{Raw: raw}}})
	if resp.Allowed {
		t.Fatalf("expected request to be denied")
	}
}

func TestExecutionValidatorDeniesRuntimePolicyMismatch(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = hearthv1alpha1.AddToScheme(scheme)

	policy := &hearthv1alpha1.PolicySet{
		ObjectMeta: metav1.ObjectMeta{Name: "strict", Namespace: "default"},
		Spec:       hearthv1alpha1.PolicySetSpec{ForceSandbox: hearthv1alpha1.SandboxMicroVM},
	}
	validator := NewExecutionValidator(fake.NewClientBuilder().WithScheme(scheme).WithObjects(policy).Build())
	decoder := admission.NewDecoder(scheme)
	if err := validator.InjectDecoder(decoder); err != nil {
		t.Fatalf("inject decoder: %v", err)
	}

	exec := hearthv1alpha1.Execution{
		ObjectMeta: metav1.ObjectMeta{Name: "x", Namespace: "default"},
		Spec: hearthv1alpha1.ExecutionSpec{
			Kind:      hearthv1alpha1.ExecutionKindService,
			Runtime:   hearthv1alpha1.RuntimeContainer,
			PolicyRef: "strict",
			Source:    hearthv1alpha1.ExecutionSource{Image: "nginx:1.27"},
			Identity:  hearthv1alpha1.IdentitySpec{ServiceAccountName: "default"},
		},
	}
	raw, _ := json.Marshal(exec)
	resp := validator.Handle(context.Background(), admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{Object: runtime.RawExtension{Raw: raw}}})
	if resp.Allowed {
		t.Fatalf("expected runtime policy mismatch to be denied")
	}
}
