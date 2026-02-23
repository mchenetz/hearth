package controllers

import (
	context "context"
	"time"

	hearthv1alpha1 "github.com/mchenetz/hearth/api/v1alpha1"
	"github.com/mchenetz/hearth/internal/observability"
	"go.opentelemetry.io/otel"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type ApprovalRequestReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=hearth.io,resources=approvalrequests,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=hearth.io,resources=approvalrequests/status,verbs=get;update;patch
func (r *ApprovalRequestReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	start := time.Now()
	ctx, span := otel.Tracer("hearth/approval-controller").Start(ctx, "ReconcileApprovalRequest")
	defer span.End()
	var reconcileErr error
	defer func() { observability.ObserveReconcile("approvalrequest", start, reconcileErr) }()

	var ar hearthv1alpha1.ApprovalRequest
	if err := r.Get(ctx, req.NamespacedName, &ar); err != nil {
		reconcileErr = client.IgnoreNotFound(err)
		return ctrl.Result{}, reconcileErr
	}
	if ar.Status.State == "" {
		ar.Status.State = hearthv1alpha1.ApprovalPending
		setCondition(&ar.Status.Conditions, "Ready", metav1.ConditionFalse, "Pending", "awaiting approval", ar.Generation)
	}
	if ar.Status.State == hearthv1alpha1.ApprovalApproved {
		setCondition(&ar.Status.Conditions, "Ready", metav1.ConditionTrue, "Approved", "approval granted", ar.Generation)
	}
	if ar.Status.State == hearthv1alpha1.ApprovalRejected {
		setCondition(&ar.Status.Conditions, "Ready", metav1.ConditionFalse, "Rejected", "approval rejected", ar.Generation)
	}
	ar.Status.ObservedGeneration = ar.Generation
	if err := r.Status().Update(ctx, &ar); err != nil {
		reconcileErr = err
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

func (r *ApprovalRequestReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&hearthv1alpha1.ApprovalRequest{}).
		Complete(r)
}
