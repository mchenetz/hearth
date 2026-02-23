package webhook

import (
	context "context"
	"encoding/json"
	"fmt"
	"net/http"

	hearthv1alpha1 "github.com/mchenetz/hearth/api/v1alpha1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlwebhook "sigs.k8s.io/controller-runtime/pkg/webhook"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

type ToolDefaulter struct{ decoder admission.Decoder }

type ToolValidator struct {
	decoder admission.Decoder
	client  client.Client
}

type TaskGraphValidator struct {
	decoder admission.Decoder
	client  client.Client
}

type GatewayValidator struct {
	decoder admission.Decoder
	client  client.Client
}

type FlowValidator struct {
	decoder admission.Decoder
	client  client.Client
}

type AgentSessionValidator struct {
	decoder admission.Decoder
	client  client.Client
}

func (h *ToolDefaulter) Handle(ctx context.Context, req admission.Request) admission.Response {
	obj := &hearthv1alpha1.Tool{}
	if err := decodeAdmissionObject(h.decoder, req, obj); err != nil {
		return admission.Errored(http.StatusBadRequest, err)
	}
	if obj.Spec.Risk == "" {
		obj.Spec.Risk = hearthv1alpha1.RiskLow
	}
	if obj.Spec.QuotaPerMinute == 0 {
		obj.Spec.QuotaPerMinute = 60
	}
	raw, err := json.Marshal(obj)
	if err != nil {
		return admission.Errored(http.StatusInternalServerError, err)
	}
	return admission.PatchResponseFromRaw(req.Object.Raw, raw)
}

func (h *ToolDefaulter) InjectDecoder(decoder admission.Decoder) error {
	h.decoder = decoder
	return nil
}

func (h *ToolValidator) Handle(ctx context.Context, req admission.Request) admission.Response {
	obj := &hearthv1alpha1.Tool{}
	if err := decodeAdmissionObject(h.decoder, req, obj); err != nil {
		return admission.Errored(http.StatusBadRequest, err)
	}
	if obj.Spec.Endpoint == "" {
		return admission.Denied("tool endpoint is required")
	}
	if obj.Spec.PolicyRef == "" {
		return admission.Denied("tool policyRef is required")
	}
	if obj.Spec.PolicyRef != "" {
		var ps hearthv1alpha1.PolicySet
		if err := h.client.Get(ctx, types.NamespacedName{Namespace: obj.Namespace, Name: obj.Spec.PolicyRef}, &ps); err != nil {
			return admission.Denied(fmt.Sprintf("policyRef not found: %v", err))
		}
	}
	if len(obj.Spec.Schema.Input.Raw) > 0 {
		var tmp any
		if err := json.Unmarshal(obj.Spec.Schema.Input.Raw, &tmp); err != nil {
			return admission.Denied("tool.input schema must be valid JSON")
		}
	}
	if len(obj.Spec.Schema.Output.Raw) > 0 {
		var tmp any
		if err := json.Unmarshal(obj.Spec.Schema.Output.Raw, &tmp); err != nil {
			return admission.Denied("tool.output schema must be valid JSON")
		}
	}
	return admission.Allowed("valid tool")
}

func (h *ToolValidator) InjectDecoder(decoder admission.Decoder) error {
	h.decoder = decoder
	return nil
}

func (h *TaskGraphValidator) Handle(ctx context.Context, req admission.Request) admission.Response {
	obj := &hearthv1alpha1.TaskGraph{}
	if err := decodeAdmissionObject(h.decoder, req, obj); err != nil {
		return admission.Errored(http.StatusBadRequest, err)
	}
	if len(obj.Spec.Steps) == 0 {
		return admission.Denied("taskgraph requires at least one step")
	}
	if obj.Spec.PolicyRef == "" {
		return admission.Denied("taskgraph policyRef is required")
	}
	if obj.Spec.PolicyRef != "" {
		var ps hearthv1alpha1.PolicySet
		if err := h.client.Get(ctx, types.NamespacedName{Namespace: obj.Namespace, Name: obj.Spec.PolicyRef}, &ps); err != nil {
			return admission.Denied(fmt.Sprintf("policyRef not found: %v", err))
		}
	}
	return admission.Allowed("valid taskgraph")
}

func (h *TaskGraphValidator) InjectDecoder(decoder admission.Decoder) error {
	h.decoder = decoder
	return nil
}

func (h *GatewayValidator) Handle(ctx context.Context, req admission.Request) admission.Response {
	obj := &hearthv1alpha1.Gateway{}
	if err := decodeAdmissionObject(h.decoder, req, obj); err != nil {
		return admission.Errored(http.StatusBadRequest, err)
	}
	if obj.Spec.TargetRef.Name == "" {
		return admission.Denied("gateway targetRef.name is required")
	}
	if len(obj.Spec.Routes) == 0 {
		return admission.Denied("gateway requires at least one route")
	}
	if obj.Spec.PolicyRef == "" {
		return admission.Denied("gateway policyRef is required")
	}
	if obj.Spec.PolicyRef != "" {
		var ps hearthv1alpha1.PolicySet
		if err := h.client.Get(ctx, types.NamespacedName{Namespace: obj.Namespace, Name: obj.Spec.PolicyRef}, &ps); err != nil {
			return admission.Denied(fmt.Sprintf("policyRef not found: %v", err))
		}
	}
	return admission.Allowed("valid gateway")
}

func (h *GatewayValidator) InjectDecoder(decoder admission.Decoder) error {
	h.decoder = decoder
	return nil
}

func (h *FlowValidator) Handle(ctx context.Context, req admission.Request) admission.Response {
	obj := &hearthv1alpha1.Flow{}
	if err := decodeAdmissionObject(h.decoder, req, obj); err != nil {
		return admission.Errored(http.StatusBadRequest, err)
	}
	if len(obj.Spec.Steps) == 0 {
		return admission.Denied("flow requires at least one step")
	}
	if obj.Spec.PolicyRef == "" {
		return admission.Denied("flow policyRef is required")
	}
	if obj.Spec.PolicyRef != "" {
		var ps hearthv1alpha1.PolicySet
		if err := h.client.Get(ctx, types.NamespacedName{Namespace: obj.Namespace, Name: obj.Spec.PolicyRef}, &ps); err != nil {
			return admission.Denied(fmt.Sprintf("policyRef not found: %v", err))
		}
	}
	return admission.Allowed("valid flow")
}

func (h *FlowValidator) InjectDecoder(decoder admission.Decoder) error {
	h.decoder = decoder
	return nil
}

func (h *AgentSessionValidator) Handle(ctx context.Context, req admission.Request) admission.Response {
	obj := &hearthv1alpha1.AgentSession{}
	if err := decodeAdmissionObject(h.decoder, req, obj); err != nil {
		return admission.Errored(http.StatusBadRequest, err)
	}
	if obj.Spec.AgentExecutionRef == "" {
		return admission.Denied("agentExecutionRef is required")
	}
	if obj.Spec.PolicyRef == "" {
		return admission.Denied("agent session policyRef is required")
	}
	var exec hearthv1alpha1.Execution
	if err := h.client.Get(ctx, types.NamespacedName{Namespace: obj.Namespace, Name: obj.Spec.AgentExecutionRef}, &exec); err != nil {
		return admission.Denied(fmt.Sprintf("agent execution not found: %v", err))
	}
	if exec.Spec.Kind != hearthv1alpha1.ExecutionKindAgent {
		return admission.Denied("agentExecutionRef must point to Execution kind Agent")
	}
	return admission.Allowed("valid agent session")
}

func (h *AgentSessionValidator) InjectDecoder(decoder admission.Decoder) error {
	h.decoder = decoder
	return nil
}

func RegisterPlatformWebhooks(server ctrlwebhook.Server, c client.Client) {
	server.Register("/mutate-hearth-io-v1alpha1-tool", &admission.Webhook{Handler: &ToolDefaulter{}})
	server.Register("/validate-hearth-io-v1alpha1-tool", &admission.Webhook{Handler: &ToolValidator{client: c}})
	server.Register("/validate-hearth-io-v1alpha1-taskgraph", &admission.Webhook{Handler: &TaskGraphValidator{client: c}})
	server.Register("/validate-hearth-io-v1alpha1-gateway", &admission.Webhook{Handler: &GatewayValidator{client: c}})
	server.Register("/validate-hearth-io-v1alpha1-flow", &admission.Webhook{Handler: &FlowValidator{client: c}})
	server.Register("/validate-hearth-io-v1alpha1-agentsession", &admission.Webhook{Handler: &AgentSessionValidator{client: c}})
}
