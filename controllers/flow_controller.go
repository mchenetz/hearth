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
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

type FlowReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=hearth.io,resources=flows,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=hearth.io,resources=flows/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=hearth.io,resources=taskgraphs,verbs=get;list;watch;create;update;patch;delete
func (r *FlowReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	start := time.Now()
	ctx, span := otel.Tracer("hearth/flow-controller").Start(ctx, "ReconcileFlow")
	defer span.End()
	var reconcileErr error
	defer func() { observability.ObserveReconcile("flow", start, reconcileErr) }()

	var flow hearthv1alpha1.Flow
	if err := r.Get(ctx, req.NamespacedName, &flow); err != nil {
		reconcileErr = client.IgnoreNotFound(err)
		return ctrl.Result{}, reconcileErr
	}

	tgName := fmt.Sprintf("flow-%s", flow.Name)
	tg := &hearthv1alpha1.TaskGraph{ObjectMeta: metav1.ObjectMeta{Name: tgName, Namespace: flow.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, tg, func() error {
		tg.Spec.Trigger = flow.Spec.Trigger
		tg.Spec.AutoRun = flow.Spec.AutoRun
		tg.Spec.PolicyRef = flow.Spec.PolicyRef
		tg.Spec.Backend = flow.Spec.Backend
		tg.Spec.Steps = flow.Spec.Steps
		return controllerutil.SetControllerReference(&flow, tg, r.Scheme)
	})
	if err != nil {
		reconcileErr = err
		return ctrl.Result{}, err
	}

	flow.Status.CompiledTaskGraph = tg.Name
	flow.Status.LastRunName = tg.Status.LastRunName
	flow.Status.LastTriggerTime = tg.Status.LastTriggerTime
	flow.Status.Runs = tg.Status.Runs
	flow.Status.ObservedGeneration = flow.Generation
	setCondition(&flow.Status.Conditions, "Ready", metav1.ConditionTrue, "Reconciled", "flow compiled to taskgraph", flow.Generation)
	if err := r.Status().Update(ctx, &flow); err != nil {
		reconcileErr = err
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

func (r *FlowReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&hearthv1alpha1.Flow{}).
		Owns(&hearthv1alpha1.TaskGraph{}).
		Complete(r)
}
