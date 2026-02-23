package controllers

import (
	context "context"
	"fmt"
	"strconv"
	"time"

	hearthv1alpha1 "github.com/mchenetz/hearth/api/v1alpha1"
	"github.com/mchenetz/hearth/internal/observability"
	cronlib "github.com/robfig/cron/v3"
	"go.opentelemetry.io/otel"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type TaskGraphReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=hearth.io,resources=taskgraphs,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=hearth.io,resources=taskgraphs/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=hearth.io,resources=taskgraphruns,verbs=get;list;watch;create;update;patch;delete
func (r *TaskGraphReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	start := time.Now()
	ctx, span := otel.Tracer("hearth/taskgraph-controller").Start(ctx, "ReconcileTaskGraph")
	defer span.End()
	var reconcileErr error
	defer func() { observability.ObserveReconcile("taskgraph", start, reconcileErr) }()

	var tg hearthv1alpha1.TaskGraph
	if err := r.Get(ctx, req.NamespacedName, &tg); err != nil {
		reconcileErr = client.IgnoreNotFound(err)
		return ctrl.Result{}, reconcileErr
	}

	if tg.Spec.AutoRun {
		created, err := r.maybeCreateRun(ctx, &tg, fmt.Sprintf("%s-%s", tg.Name, strconv.FormatInt(tg.Generation, 10)))
		if err != nil {
			reconcileErr = err
			return ctrl.Result{}, err
		}
		if created {
			now := metav1.Now()
			tg.Status.LastTriggerTime = &now
		}
	}
	if tg.Spec.Trigger.Type == hearthv1alpha1.TriggerCron && tg.Spec.Trigger.Schedule != "" {
		parser := cronlib.NewParser(cronlib.Minute | cronlib.Hour | cronlib.Dom | cronlib.Month | cronlib.Dow)
		sched, err := parser.Parse(tg.Spec.Trigger.Schedule)
		if err != nil {
			setCondition(&tg.Status.Conditions, "Ready", metav1.ConditionFalse, "InvalidSchedule", err.Error(), tg.Generation)
			if statusErr := r.Status().Update(ctx, &tg); statusErr != nil {
				reconcileErr = statusErr
				return ctrl.Result{}, statusErr
			}
			return ctrl.Result{RequeueAfter: 1 * time.Minute}, nil
		}
		base := time.Now().Add(-1 * time.Minute)
		if tg.Status.LastTriggerTime != nil {
			base = tg.Status.LastTriggerTime.Time
		}
		next := sched.Next(base)
		if !next.After(time.Now()) {
			idempotencyKey := fmt.Sprintf("%s-cron-%d", tg.Name, next.Unix())
			created, err := r.maybeCreateRun(ctx, &tg, idempotencyKey)
			if err != nil {
				reconcileErr = err
				return ctrl.Result{}, err
			}
			if created {
				now := metav1.Now()
				tg.Status.LastTriggerTime = &now
			}
		}
		requeue := time.Until(sched.Next(time.Now()))
		if requeue < 15*time.Second {
			requeue = 15 * time.Second
		}
		tg.Status.ObservedGeneration = tg.Generation
		setCondition(&tg.Status.Conditions, "Ready", metav1.ConditionTrue, "Reconciled", "taskgraph reconciled", tg.Generation)
		if err := r.Status().Update(ctx, &tg); err != nil {
			reconcileErr = err
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: requeue}, nil
	}

	tg.Status.ObservedGeneration = tg.Generation
	setCondition(&tg.Status.Conditions, "Ready", metav1.ConditionTrue, "Reconciled", "taskgraph reconciled", tg.Generation)
	if err := r.Status().Update(ctx, &tg); err != nil {
		reconcileErr = err
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

func (r *TaskGraphReconciler) maybeCreateRun(ctx context.Context, tg *hearthv1alpha1.TaskGraph, idempotencyKey string) (bool, error) {
	var runs hearthv1alpha1.TaskGraphRunList
	if err := r.List(ctx, &runs, client.InNamespace(tg.Namespace), client.MatchingLabels{"hearth.io/taskgraph": tg.Name}); err != nil {
		return false, err
	}
	for _, run := range runs.Items {
		if run.Status.Phase == hearthv1alpha1.RunPhasePending || run.Status.Phase == hearthv1alpha1.RunPhaseRunning || run.Status.Phase == hearthv1alpha1.RunPhasePaused {
			return false, nil
		}
		if run.Spec.IdempotencyKey == idempotencyKey {
			return false, nil
		}
	}
	run := hearthv1alpha1.TaskGraphRun{
		ObjectMeta: metav1.ObjectMeta{
			GenerateName: fmt.Sprintf("%s-", tg.Name),
			Namespace:    tg.Namespace,
			Labels:       map[string]string{"hearth.io/taskgraph": tg.Name},
		},
		Spec: hearthv1alpha1.TaskGraphRunSpec{
			TaskGraphRef:   tg.Name,
			IdempotencyKey: idempotencyKey,
		},
	}
	if err := r.Create(ctx, &run); err != nil {
		return false, err
	}
	tg.Status.LastRunName = run.Name
	tg.Status.Runs++
	return true, nil
}

func (r *TaskGraphReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&hearthv1alpha1.TaskGraph{}).
		Complete(r)
}
