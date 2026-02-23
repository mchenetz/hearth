package webhook

import (
	context "context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"

	hearthv1alpha1 "github.com/mchenetz/hearth/api/v1alpha1"
	runtimeprofile "github.com/mchenetz/hearth/internal/runtimeprofile"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlwebhook "sigs.k8s.io/controller-runtime/pkg/webhook"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

type ExecutionDefaulter struct {
	decoder admission.Decoder
}

func (h *ExecutionDefaulter) Handle(ctx context.Context, req admission.Request) admission.Response {
	exec := &hearthv1alpha1.Execution{}
	if err := decodeAdmissionObject(h.decoder, req, exec); err != nil {
		return admission.Errored(http.StatusBadRequest, err)
	}

	if exec.Spec.Runtime == "" {
		exec.Spec.Runtime = hearthv1alpha1.RuntimeAuto
	}
	if exec.Spec.Exposure == "" {
		exec.Spec.Exposure = hearthv1alpha1.ExposureInternal
	}
	if exec.Spec.Scaling.Replicas == 0 && exec.Spec.Kind == hearthv1alpha1.ExecutionKindService {
		exec.Spec.Scaling.Replicas = 1
	}
	if exec.Spec.Kind == hearthv1alpha1.ExecutionKindFunction && exec.Spec.Scaling.MaxReplicas == 0 {
		exec.Spec.Scaling.MaxReplicas = 10
	}
	if exec.Spec.Security.RunAsUser == 0 {
		exec.Spec.Security.RunAsUser = 1000
	}
	exec.Spec.Security.ReadOnlyRootFilesystem = true
	exec.Spec.Security.AllowPrivilegeEscalation = false

	marshaled, err := json.Marshal(exec)
	if err != nil {
		return admission.Errored(http.StatusInternalServerError, err)
	}
	return admission.PatchResponseFromRaw(req.Object.Raw, marshaled)
}

func (h *ExecutionDefaulter) InjectDecoder(decoder admission.Decoder) error {
	h.decoder = decoder
	return nil
}

type ExecutionValidator struct {
	decoder admission.Decoder
	client  client.Client
}

func NewExecutionValidator(c client.Client) *ExecutionValidator {
	return &ExecutionValidator{client: c}
}

func (h *ExecutionValidator) Handle(ctx context.Context, req admission.Request) admission.Response {
	exec := &hearthv1alpha1.Execution{}
	if err := decodeAdmissionObject(h.decoder, req, exec); err != nil {
		return admission.Errored(http.StatusBadRequest, err)
	}

	if exec.Spec.Identity.ServiceAccountName == "" {
		return admission.Denied("identity.serviceAccountName is required")
	}
	if exec.Spec.Source.Image == "" && exec.Spec.Source.WasmModule == "" && exec.Spec.Source.ArtifactRef == "" && exec.Spec.Source.GitRepo == "" {
		return admission.Denied("one source is required: source.image, source.wasmModule, source.artifactRef, or source.gitRepo")
	}
	var selectedPolicy *hearthv1alpha1.PolicySet
	if exec.Spec.PolicyRef != "" {
		var policy hearthv1alpha1.PolicySet
		if err := h.client.Get(ctx, types.NamespacedName{Namespace: exec.Namespace, Name: exec.Spec.PolicyRef}, &policy); err != nil {
			return admission.Denied(fmt.Sprintf("policyRef not found: %v", err))
		}
		selectedPolicy = &policy
		if policy.Spec.RequireIdentity && exec.Spec.Identity.ServiceAccountName == "" {
			return admission.Denied("policy requires identity.serviceAccountName")
		}
		if policy.Spec.ForceSandbox != "" && exec.Spec.Runtime != "" && exec.Spec.Runtime != hearthv1alpha1.RuntimeAuto {
			if string(exec.Spec.Runtime) != string(policy.Spec.ForceSandbox) {
				return admission.Denied(fmt.Sprintf("runtime %q violates policy forced sandbox %q", exec.Spec.Runtime, policy.Spec.ForceSandbox))
			}
		}
		if policy.Spec.DenyPrivileged && exec.Spec.Security.Privileged {
			return admission.Denied("privileged mode denied by policy")
		}
		if len(policy.Spec.AllowedToolScopes) > 0 {
			allowed := map[string]struct{}{}
			for _, scope := range policy.Spec.AllowedToolScopes {
				allowed[scope] = struct{}{}
			}
			for _, scope := range exec.Spec.Identity.Scopes {
				if _, ok := allowed[scope]; !ok {
					return admission.Denied(fmt.Sprintf("identity scope %q is not allowed by policy", scope))
				}
			}
		}
		if policy.Spec.DefaultDenyEgress {
			for _, er := range exec.Spec.Egress {
				if er.CIDR == "" {
					continue
				}
				if !cidrAllowed(er.CIDR, policy.Spec.AllowedEgressCIDRs) {
					return admission.Denied(fmt.Sprintf("egress cidr %q is not allowed by policy", er.CIDR))
				}
			}
		}
	}
	runtimeChoice := chooseRuntimeForAdmission(exec.Spec, selectedPolicy)
	if runtimeprofile.RequiredFor(runtimeChoice) && exec.Spec.RuntimeProfileRef != "" {
		if err := runtimeprofile.EnsureAvailable(ctx, h.client, runtimeChoice, exec.Spec.RuntimeProfileRef); err != nil {
			return admission.Denied(err.Error())
		}
	}

	return admission.Allowed("valid execution")
}

func (h *ExecutionValidator) InjectDecoder(decoder admission.Decoder) error {
	h.decoder = decoder
	return nil
}

func RegisterExecutionWebhooks(server ctrlwebhook.Server, c client.Client) {
	server.Register("/mutate-hearth-io-v1alpha1-execution", &admission.Webhook{Handler: &ExecutionDefaulter{}})
	server.Register("/validate-hearth-io-v1alpha1-execution", &admission.Webhook{Handler: NewExecutionValidator(c)})
}

func cidrAllowed(requested string, allowed []string) bool {
	reqPrefix, err := netip.ParsePrefix(requested)
	if err != nil {
		return false
	}
	if len(allowed) == 0 {
		return false
	}
	for _, a := range allowed {
		allowPrefix, err := netip.ParsePrefix(a)
		if err != nil {
			continue
		}
		if allowPrefix.Contains(reqPrefix.Addr()) {
			return true
		}
	}
	return false
}

func chooseRuntimeForAdmission(spec hearthv1alpha1.ExecutionSpec, policy *hearthv1alpha1.PolicySet) hearthv1alpha1.RuntimeType {
	requested := spec.Runtime
	if requested == "" || requested == hearthv1alpha1.RuntimeAuto {
		switch spec.Kind {
		case hearthv1alpha1.ExecutionKindFunction:
			requested = hearthv1alpha1.RuntimeWasm
		case hearthv1alpha1.ExecutionKindAgent:
			requested = hearthv1alpha1.RuntimeMicroVM
		default:
			requested = hearthv1alpha1.RuntimeContainer
		}
	}
	if policy != nil && policy.Spec.ForceSandbox != "" {
		requested = hearthv1alpha1.RuntimeType(policy.Spec.ForceSandbox)
	}
	return requested
}

func decodeAdmissionObject(decoder admission.Decoder, req admission.Request, out runtime.Object) error {
	if decoder != nil {
		if err := decoder.Decode(req, out); err == nil {
			return nil
		}
	}
	return json.Unmarshal(req.Object.Raw, out)
}
