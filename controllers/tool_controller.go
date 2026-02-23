package controllers

import (
	context "context"
	"fmt"
	"net/http"
	"os"
	"time"

	hearthv1alpha1 "github.com/mchenetz/hearth/api/v1alpha1"
	"github.com/mchenetz/hearth/internal/observability"
	"go.opentelemetry.io/otel"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type ToolReconciler struct {
	client.Client
	Scheme         *runtime.Scheme
	HTTPClient     *http.Client
	ToolGatewayURL string
}

// +kubebuilder:rbac:groups=hearth.io,resources=tools,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=hearth.io,resources=tools/status,verbs=get;update;patch
func (r *ToolReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	started := time.Now()
	ctx, span := otel.Tracer("hearth/tool-controller").Start(ctx, "ReconcileTool")
	defer span.End()
	var reconcileErr error
	defer func() { observability.ObserveReconcile("tool", started, reconcileErr) }()

	var tool hearthv1alpha1.Tool
	if err := r.Get(ctx, req.NamespacedName, &tool); err != nil {
		reconcileErr = client.IgnoreNotFound(err)
		return ctrl.Result{}, reconcileErr
	}
	if r.HTTPClient == nil {
		r.HTTPClient = &http.Client{Timeout: 5 * time.Second}
	}
	if r.ToolGatewayURL == "" {
		r.ToolGatewayURL = os.Getenv("TOOL_GATEWAY_URL")
		if r.ToolGatewayURL == "" {
			r.ToolGatewayURL = "http://hearth-tool-gateway.hearth-system.svc.cluster.local"
		}
	}
	start := time.Now()
	target := fmt.Sprintf("%s/invoke/%s/%s", r.ToolGatewayURL, tool.Namespace, tool.Name)
	reqHealth, _ := http.NewRequestWithContext(ctx, http.MethodPost, target, nil)
	resp, err := r.HTTPClient.Do(reqHealth)
	if err != nil {
		tool.Status.Healthy = false
		tool.Status.LastError = err.Error()
		setCondition(&tool.Status.Conditions, "Ready", metav1.ConditionFalse, "EndpointError", err.Error(), tool.Generation)
	} else {
		_ = resp.Body.Close()
		tool.Status.Healthy = resp.StatusCode >= 200 && resp.StatusCode < 400
		if !tool.Status.Healthy {
			tool.Status.LastError = resp.Status
			setCondition(&tool.Status.Conditions, "Ready", metav1.ConditionFalse, "EndpointUnhealthy", resp.Status, tool.Generation)
		} else {
			tool.Status.LastError = ""
			setCondition(&tool.Status.Conditions, "Ready", metav1.ConditionTrue, "Healthy", "tool endpoint healthy", tool.Generation)
		}
	}
	tool.Status.ObservedGeneration = tool.Generation
	tool.Status.LatencyMillis = time.Since(start).Milliseconds()
	if err := r.Status().Update(ctx, &tool); err != nil {
		reconcileErr = err
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
}

func (r *ToolReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&hearthv1alpha1.Tool{}).
		Complete(r)
}
