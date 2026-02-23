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

type FlowRunReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=hearth.io,resources=flowruns,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=hearth.io,resources=flowruns/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=hearth.io,resources=flows;taskgraphruns,verbs=get;list;watch;create;update;patch;delete
func (r *FlowRunReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	start := time.Now()
	ctx, span := otel.Tracer("hearth/flowrun-controller").Start(ctx, "ReconcileFlowRun")
	defer span.End()
	var reconcileErr error
	defer func() { observability.ObserveReconcile("flowrun", start, reconcileErr) }()

	var fr hearthv1alpha1.FlowRun
	if err := r.Get(ctx, req.NamespacedName, &fr); err != nil {
		reconcileErr = client.IgnoreNotFound(err)
		return ctrl.Result{}, reconcileErr
	}

	var flow hearthv1alpha1.Flow
	if err := r.Get(ctx, types.NamespacedName{Namespace: fr.Namespace, Name: fr.Spec.FlowRef}, &flow); err != nil {
		setCondition(&fr.Status.Conditions, "Ready", metav1.ConditionFalse, "FlowMissing", err.Error(), fr.Generation)
		fr.Status.Phase = hearthv1alpha1.RunPhaseFailed
		_ = r.Status().Update(ctx, &fr)
		return ctrl.Result{}, nil
	}

	tgrName := fmt.Sprintf("flowrun-%s", fr.Name)
	tgr := &hearthv1alpha1.TaskGraphRun{ObjectMeta: metav1.ObjectMeta{Name: tgrName, Namespace: fr.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, tgr, func() error {
		tgr.Spec.TaskGraphRef = fmt.Sprintf("flow-%s", flow.Name)
		tgr.Spec.ApproveAll = fr.Spec.ApproveAll
		tgr.Spec.IdempotencyKey = fr.Spec.IdempotencyKey
		return controllerutil.SetControllerReference(&fr, tgr, r.Scheme)
	})
	if err != nil {
		reconcileErr = err
		return ctrl.Result{}, err
	}

	fr.Status.CompiledRun = tgr.Name
	fr.Status.Phase = tgr.Status.Phase
	fr.Status.StepStates = tgr.Status.StepStates
	fr.Status.Artifacts = tgr.Status.Artifacts
	fr.Status.TraceID = tgr.Status.TraceID
	fr.Status.StartedAt = tgr.Status.StartedAt
	fr.Status.FinishedAt = tgr.Status.FinishedAt
	fr.Status.LastCheckpointAt = tgr.Status.LastCheckpointAt
	fr.Status.ObservedGeneration = fr.Generation
	if tgr.Status.Phase == hearthv1alpha1.RunPhaseSucceeded {
		setCondition(&fr.Status.Conditions, "Ready", metav1.ConditionTrue, "Completed", "flow run completed", fr.Generation)
	} else {
		setCondition(&fr.Status.Conditions, "Ready", metav1.ConditionFalse, "Running", "flow run in progress", fr.Generation)
	}
	if err := r.Status().Update(ctx, &fr); err != nil {
		reconcileErr = err
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: 2 * time.Second}, nil
}

func (r *FlowRunReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&hearthv1alpha1.FlowRun{}).
		Owns(&hearthv1alpha1.TaskGraphRun{}).
		Complete(r)
}
