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
)

type EventRecordReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=hearth.io,resources=eventrecords,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=hearth.io,resources=eventrecords/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=hearth.io,resources=taskgraphs;taskgraphruns;flows;flowruns,verbs=get;list;watch;create;update;patch
func (r *EventRecordReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	start := time.Now()
	ctx, span := otel.Tracer("hearth/event-controller").Start(ctx, "ReconcileEventRecord")
	defer span.End()
	var reconcileErr error
	defer func() { observability.ObserveReconcile("eventrecord", start, reconcileErr) }()

	var event hearthv1alpha1.EventRecord
	if err := r.Get(ctx, req.NamespacedName, &event); err != nil {
		reconcileErr = client.IgnoreNotFound(err)
		return ctrl.Result{}, reconcileErr
	}
	if event.Status.Consumed {
		return ctrl.Result{}, nil
	}

	var graphs hearthv1alpha1.TaskGraphList
	if err := r.List(ctx, &graphs, client.InNamespace(event.Namespace)); err != nil {
		reconcileErr = err
		return ctrl.Result{}, err
	}
	for _, tg := range graphs.Items {
		if tg.Spec.Trigger.Type != hearthv1alpha1.TriggerEvent || tg.Spec.Trigger.Event != event.Spec.Type {
			continue
		}
		run := hearthv1alpha1.TaskGraphRun{
			ObjectMeta: metav1.ObjectMeta{
				GenerateName: fmt.Sprintf("%s-event-", tg.Name),
				Namespace:    tg.Namespace,
				Labels:       map[string]string{"hearth.io/taskgraph": tg.Name, "hearth.io/event": event.Name},
			},
			Spec: hearthv1alpha1.TaskGraphRunSpec{TaskGraphRef: tg.Name, IdempotencyKey: event.Name},
		}
		_ = r.Create(ctx, &run)
	}
	var flows hearthv1alpha1.FlowList
	if err := r.List(ctx, &flows, client.InNamespace(event.Namespace)); err == nil {
		for _, flow := range flows.Items {
			if flow.Spec.Trigger.Type != hearthv1alpha1.TriggerEvent || flow.Spec.Trigger.Event != event.Spec.Type {
				continue
			}
			run := hearthv1alpha1.FlowRun{
				ObjectMeta: metav1.ObjectMeta{
					GenerateName: fmt.Sprintf("%s-event-", flow.Name),
					Namespace:    flow.Namespace,
					Labels:       map[string]string{"hearth.io/flow": flow.Name, "hearth.io/event": event.Name},
				},
				Spec: hearthv1alpha1.FlowRunSpec{FlowRef: flow.Name, IdempotencyKey: event.Name},
			}
			_ = r.Create(ctx, &run)
		}
	}
	setCondition(&event.Status.Conditions, "Ready", metav1.ConditionTrue, "Consumed", "event consumed by trigger controller", event.Generation)
	event.Status.Consumed = true
	event.Status.ObservedGeneration = event.Generation
	if err := r.Status().Update(ctx, &event); err != nil {
		reconcileErr = err
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

func (r *EventRecordReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&hearthv1alpha1.EventRecord{}).
		Complete(r)
}
