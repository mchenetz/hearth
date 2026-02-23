package controllers

import (
	context "context"
	"fmt"
	"time"

	hearthv1alpha1 "github.com/mchenetz/hearth/api/v1alpha1"
	"github.com/mchenetz/hearth/internal/observability"
	"go.opentelemetry.io/otel"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

type AgentSessionReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=hearth.io,resources=agentsessions,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=hearth.io,resources=agentsessions/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=hearth.io,resources=executions;flowruns;toolcallaudits,verbs=get;list;watch;create;update;patch;delete
func (r *AgentSessionReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	start := time.Now()
	ctx, span := otel.Tracer("hearth/agentsession-controller").Start(ctx, "ReconcileAgentSession")
	defer span.End()
	var reconcileErr error
	defer func() { observability.ObserveReconcile("agentsession", start, reconcileErr) }()

	var sess hearthv1alpha1.AgentSession
	if err := r.Get(ctx, req.NamespacedName, &sess); err != nil {
		reconcileErr = client.IgnoreNotFound(err)
		return ctrl.Result{}, reconcileErr
	}

	var exec hearthv1alpha1.Execution
	if err := r.Get(ctx, types.NamespacedName{Namespace: sess.Namespace, Name: sess.Spec.AgentExecutionRef}, &exec); err != nil {
		sess.Status.Phase = hearthv1alpha1.AgentSessionFailed
		sess.Status.LastError = err.Error()
		setCondition(&sess.Status.Conditions, "Ready", metav1.ConditionFalse, "AgentMissing", err.Error(), sess.Generation)
		_ = r.Status().Update(ctx, &sess)
		return ctrl.Result{}, nil
	}
	if exec.Spec.Kind != hearthv1alpha1.ExecutionKindAgent {
		sess.Status.Phase = hearthv1alpha1.AgentSessionFailed
		sess.Status.LastError = "referenced execution is not kind Agent"
		setCondition(&sess.Status.Conditions, "Ready", metav1.ConditionFalse, "InvalidAgent", sess.Status.LastError, sess.Generation)
		_ = r.Status().Update(ctx, &sess)
		return ctrl.Result{}, nil
	}

	if sess.Status.RunRef == "" {
		flowName := fmt.Sprintf("agentsession-%s", sess.Name)
		flow := &hearthv1alpha1.Flow{ObjectMeta: metav1.ObjectMeta{Name: flowName, Namespace: sess.Namespace}}
		steps := []hearthv1alpha1.TaskGraphStep{{
			Name: "agent-execution",
			Type: hearthv1alpha1.StepTypeExecution,
			Ref:  sess.Spec.AgentExecutionRef,
		}}
		for i, tool := range sess.Spec.Tools {
			stepName := fmt.Sprintf("tool-%d", i+1)
			deps := []string{"agent-execution"}
			if i > 0 {
				deps = []string{fmt.Sprintf("tool-%d", i)}
			}
			steps = append(steps, hearthv1alpha1.TaskGraphStep{
				Name:      stepName,
				Type:      hearthv1alpha1.StepTypeTool,
				Ref:       tool,
				DependsOn: deps,
			})
		}
		_, err := controllerutil.CreateOrUpdate(ctx, r.Client, flow, func() error {
			flow.Spec.PolicyRef = sess.Spec.PolicyRef
			flow.Spec.Backend = "local"
			flow.Spec.Steps = steps
			flow.Spec.Trigger = hearthv1alpha1.TaskGraphTrigger{Type: hearthv1alpha1.TriggerManual}
			return controllerutil.SetControllerReference(&sess, flow, r.Scheme)
		})
		if err != nil {
			reconcileErr = err
			return ctrl.Result{}, err
		}

		flowRunName := fmt.Sprintf("agentsession-%s", sess.Name)
		fr := &hearthv1alpha1.FlowRun{ObjectMeta: metav1.ObjectMeta{Name: flowRunName, Namespace: sess.Namespace}}
		_, err = controllerutil.CreateOrUpdate(ctx, r.Client, fr, func() error {
			fr.Spec.FlowRef = flowName
			fr.Spec.ApproveAll = sess.Spec.ApproveAll
			fr.Spec.IdempotencyKey = fmt.Sprintf("agentsession-%s", sess.Name)
			return controllerutil.SetControllerReference(&sess, fr, r.Scheme)
		})
		if err != nil {
			reconcileErr = err
			return ctrl.Result{}, err
		}
		sess.Status.RunRef = fr.Name
		sess.Status.Phase = hearthv1alpha1.AgentSessionRunning
		setCondition(&sess.Status.Conditions, "Ready", metav1.ConditionFalse, "Running", "agent session started", sess.Generation)
	}

	var audits hearthv1alpha1.ToolCallAuditList
	if err := r.List(ctx, &audits, client.InNamespace(sess.Namespace)); err == nil {
		var tokens int64
		var cost int64
		for _, item := range audits.Items {
			if item.Spec.RunRef != sess.Status.RunRef {
				continue
			}
			if item.Spec.LatencyMillis > 0 {
				tokens += item.Spec.LatencyMillis / 2
				cost += item.Spec.LatencyMillis / 20
			}
		}
		sess.Status.TokensUsed = tokens
		sess.Status.CostCentsUsed = cost
		if (sess.Spec.MaxTokens > 0 && tokens > sess.Spec.MaxTokens) || (sess.Spec.MaxCostCents > 0 && cost > sess.Spec.MaxCostCents) {
			sess.Status.Phase = hearthv1alpha1.AgentSessionFailed
			sess.Status.LastError = "session budget exceeded"
			setCondition(&sess.Status.Conditions, "Ready", metav1.ConditionFalse, "BudgetExceeded", sess.Status.LastError, sess.Generation)
		}
	}

	if sess.Status.Phase == "" {
		sess.Status.Phase = hearthv1alpha1.AgentSessionPending
	}
	if sess.Status.Phase == hearthv1alpha1.AgentSessionRunning {
		setCondition(&sess.Status.Conditions, "Ready", metav1.ConditionFalse, "Running", "agent session running", sess.Generation)
	}
	sess.Status.ObservedGeneration = sess.Generation
	if err := r.Status().Update(ctx, &sess); err != nil {
		reconcileErr = err
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
}

func (r *AgentSessionReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&hearthv1alpha1.AgentSession{}).
		Owns(&hearthv1alpha1.Flow{}).
		Owns(&hearthv1alpha1.FlowRun{}).
		Complete(r)
}
