package controllers

import (
	bytes "bytes"
	context "context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	hearthv1alpha1 "github.com/mchenetz/hearth/api/v1alpha1"
	"github.com/mchenetz/hearth/internal/observability"
	"go.opentelemetry.io/otel"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type TaskGraphRunReconciler struct {
	client.Client
	Scheme         *runtime.Scheme
	HTTPClient     *http.Client
	ToolGatewayURL string
}

var errApprovalRequired = errors.New("approval required")

// +kubebuilder:rbac:groups=hearth.io,resources=taskgraphruns,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=hearth.io,resources=taskgraphruns/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=hearth.io,resources=taskgraphs;executions;tools,verbs=get;list;watch
// +kubebuilder:rbac:groups=argoproj.io,resources=workflows,verbs=get;list;watch;create;update;patch;delete
func (r *TaskGraphRunReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	start := time.Now()
	ctx, span := otel.Tracer("hearth/taskgraphrun-controller").Start(ctx, "ReconcileTaskGraphRun")
	defer span.End()
	var reconcileErr error
	defer func() { observability.ObserveReconcile("taskgraphrun", start, reconcileErr) }()

	var run hearthv1alpha1.TaskGraphRun
	if err := r.Get(ctx, req.NamespacedName, &run); err != nil {
		reconcileErr = client.IgnoreNotFound(err)
		return ctrl.Result{}, reconcileErr
	}

	var tg hearthv1alpha1.TaskGraph
	if err := r.Get(ctx, types.NamespacedName{Namespace: run.Namespace, Name: run.Spec.TaskGraphRef}, &tg); err != nil {
		setCondition(&run.Status.Conditions, "Ready", metav1.ConditionFalse, "TaskGraphMissing", err.Error(), run.Generation)
		run.Status.Phase = hearthv1alpha1.RunPhaseFailed
		_ = r.Status().Update(ctx, &run)
		reconcileErr = err
		return ctrl.Result{}, nil
	}
	if r.HTTPClient == nil {
		r.HTTPClient = &http.Client{Timeout: 10 * time.Second}
	}
	if r.ToolGatewayURL == "" {
		r.ToolGatewayURL = os.Getenv("TOOL_GATEWAY_URL")
		if r.ToolGatewayURL == "" {
			r.ToolGatewayURL = "http://hearth-tool-gateway.hearth-system.svc.cluster.local"
		}
	}
	if tg.Spec.Backend == "argo" {
		return r.reconcileArgoWorkflowBackend(ctx, &run, &tg)
	}
	if tg.Spec.PolicyRef != "" {
		var ps hearthv1alpha1.PolicySet
		if err := r.Get(ctx, types.NamespacedName{Namespace: run.Namespace, Name: tg.Spec.PolicyRef}, &ps); err == nil {
			if ps.Spec.Budgets.MaxDurationSeconds > 0 && run.Status.StartedAt != nil {
				if time.Since(run.Status.StartedAt.Time) > time.Duration(ps.Spec.Budgets.MaxDurationSeconds)*time.Second {
					run.Status.Phase = hearthv1alpha1.RunPhaseFailed
					setCondition(&run.Status.Conditions, "Ready", metav1.ConditionFalse, "BudgetExceeded", "run exceeded maxDurationSeconds", run.Generation)
					_ = r.Status().Update(ctx, &run)
					return ctrl.Result{}, nil
				}
			}
		}
	}

	if run.Status.Phase == "" {
		now := metav1.Now()
		run.Status.StartedAt = &now
		run.Status.Phase = hearthv1alpha1.RunPhaseRunning
		run.Status.TraceID = fmt.Sprintf("run-%s-%d", run.Name, now.UnixNano())
	}
	states := map[string]*hearthv1alpha1.StepState{}
	for i := range run.Status.StepStates {
		states[run.Status.StepStates[i].Name] = &run.Status.StepStates[i]
	}

	progress := false
	for _, step := range tg.Spec.Steps {
		state, ok := states[step.Name]
		if !ok {
			now := metav1.Now()
			run.Status.StepStates = append(run.Status.StepStates, hearthv1alpha1.StepState{Name: step.Name, Phase: hearthv1alpha1.RunPhasePending, StartedAt: &now})
			states[step.Name] = &run.Status.StepStates[len(run.Status.StepStates)-1]
			state = states[step.Name]
		}
		if state.Phase == hearthv1alpha1.RunPhaseSucceeded {
			continue
		}
		if state.Phase == hearthv1alpha1.RunPhaseFailed {
			continue
		}

		ready := true
		for _, dep := range step.DependsOn {
			depState, depFound := states[dep]
			if !depFound || depState.Phase != hearthv1alpha1.RunPhaseSucceeded {
				ready = false
				break
			}
		}
		if !ready {
			continue
		}

		state.Phase = hearthv1alpha1.RunPhaseRunning
		if state.StartedAt == nil {
			now := metav1.Now()
			state.StartedAt = &now
		}
		if step.TimeoutSeconds > 0 && state.StartedAt != nil {
			timeout := time.Duration(step.TimeoutSeconds) * time.Second
			if time.Since(state.StartedAt.Time) > timeout {
				now := metav1.Now()
				state.FinishedAt = &now
				state.Phase = hearthv1alpha1.RunPhaseFailed
				state.Message = fmt.Sprintf("step timed out after %ds", step.TimeoutSeconds)
				r.maybeRunCompensation(ctx, run, tg, step)
				run.Status.Phase = hearthv1alpha1.RunPhaseFailed
				setCondition(&run.Status.Conditions, "Ready", metav1.ConditionFalse, "StepTimeout", state.Message, run.Generation)
				_ = r.Status().Update(ctx, &run)
				return ctrl.Result{}, nil
			}
		}
		state.Attempts++
		err := r.executeStep(ctx, run, tg, step, run.Spec.ApproveAll)
		if err != nil {
			state.Message = err.Error()
			if errors.Is(err, errApprovalRequired) {
				state.Phase = hearthv1alpha1.RunPhasePaused
				run.Status.Phase = hearthv1alpha1.RunPhasePaused
				setCondition(&run.Status.Conditions, "Ready", metav1.ConditionFalse, "Paused", "waiting for approval", run.Generation)
				if updateErr := r.Status().Update(ctx, &run); updateErr != nil {
					reconcileErr = updateErr
					return ctrl.Result{}, updateErr
				}
				return ctrl.Result{RequeueAfter: 10 * time.Second}, nil
			}
			if state.Attempts <= step.RetryLimit {
				state.Phase = hearthv1alpha1.RunPhasePending
				progress = true
				continue
			}
			state.Phase = hearthv1alpha1.RunPhaseFailed
			now := metav1.Now()
			state.FinishedAt = &now
			r.maybeRunCompensation(ctx, run, tg, step)
			run.Status.Phase = hearthv1alpha1.RunPhaseFailed
			setCondition(&run.Status.Conditions, "Ready", metav1.ConditionFalse, "StepFailed", err.Error(), run.Generation)
			_ = r.Status().Update(ctx, &run)
			return ctrl.Result{}, nil
		}

		now := metav1.Now()
		state.Phase = hearthv1alpha1.RunPhaseSucceeded
		state.FinishedAt = &now
		state.Message = "ok"
		run.Status.Artifacts = append(run.Status.Artifacts, fmt.Sprintf("step://%s/%s", run.Name, step.Name))
		progress = true
	}

	allSucceeded := true
	for i := range run.Status.StepStates {
		if run.Status.StepStates[i].Phase != hearthv1alpha1.RunPhaseSucceeded {
			allSucceeded = false
		}
	}
	if allSucceeded && len(tg.Spec.Steps) > 0 {
		now := metav1.Now()
		run.Status.FinishedAt = &now
		run.Status.Phase = hearthv1alpha1.RunPhaseSucceeded
		setCondition(&run.Status.Conditions, "Ready", metav1.ConditionTrue, "Completed", "run completed", run.Generation)
	} else if run.Status.Phase != hearthv1alpha1.RunPhaseFailed && run.Status.Phase != hearthv1alpha1.RunPhasePaused {
		run.Status.Phase = hearthv1alpha1.RunPhaseRunning
		setCondition(&run.Status.Conditions, "Ready", metav1.ConditionFalse, "Running", "run in progress", run.Generation)
	}
	checkpoint := metav1.Now()
	run.Status.LastCheckpointAt = &checkpoint
	run.Status.ObservedGeneration = run.Generation

	if err := r.Status().Update(ctx, &run); err != nil {
		reconcileErr = err
		return ctrl.Result{}, err
	}
	if progress {
		return ctrl.Result{RequeueAfter: 1 * time.Second}, nil
	}
	return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
}

func (r *TaskGraphRunReconciler) reconcileArgoWorkflowBackend(ctx context.Context, run *hearthv1alpha1.TaskGraphRun, tg *hearthv1alpha1.TaskGraph) (ctrl.Result, error) {
	workflowName := fmt.Sprintf("%s-%s", tg.Name, run.Name)
	wf := &unstructured.Unstructured{}
	wf.SetAPIVersion("argoproj.io/v1alpha1")
	wf.SetKind("Workflow")
	err := r.Get(ctx, types.NamespacedName{Namespace: run.Namespace, Name: workflowName}, wf)
	if err != nil {
		tasks := make([]interface{}, 0, len(tg.Spec.Steps))
		templates := []interface{}{
			map[string]interface{}{
				"name": "main",
				"dag":  map[string]interface{}{"tasks": tasks},
			},
			map[string]interface{}{
				"name": "check-execution",
				"inputs": map[string]interface{}{
					"parameters": []interface{}{
						map[string]interface{}{"name": "step_ref"},
					},
				},
				"container": map[string]interface{}{
					"image":   "curlimages/curl:8.7.1",
					"command": []interface{}{"sh", "-c"},
					"args": []interface{}{
						`set -e; for i in $(seq 1 30); do code=$(curl -s -o /dev/null -w "%{http_code}" "http://{{inputs.parameters.step_ref}}.{{workflow.namespace}}.svc.cluster.local" || true); if [ "$code" != "000" ]; then exit 0; fi; sleep 2; done; echo "execution not reachable"; exit 1`,
					},
				},
			},
			map[string]interface{}{
				"name": "invoke-tool",
				"inputs": map[string]interface{}{
					"parameters": []interface{}{
						map[string]interface{}{"name": "step_name"},
						map[string]interface{}{"name": "step_ref"},
					},
				},
				"container": map[string]interface{}{
					"image":   "curlimages/curl:8.7.1",
					"command": []interface{}{"sh", "-c"},
					"args": []interface{}{
						fmt.Sprintf(
							`set -e; payload='{"step":"{{inputs.parameters.step_name}}"}'; curl -sS -X POST -H 'Content-Type: application/json' -H 'X-Hearth-Run: %s' -H 'X-Hearth-Step: {{inputs.parameters.step_name}}' -H 'X-Hearth-Caller: %s' --data "$payload" "%s/invoke/{{workflow.namespace}}/{{inputs.parameters.step_ref}}" >/dev/null`,
							run.Name,
							tg.Name,
							strings.TrimSuffix(r.ToolGatewayURL, "/"),
						),
					},
				},
			},
			map[string]interface{}{
				"name":    "approval-step",
				"suspend": map[string]interface{}{},
			},
		}
		for _, step := range tg.Spec.Steps {
			task := map[string]interface{}{"name": step.Name}
			switch step.Type {
			case hearthv1alpha1.StepTypeExecution:
				task["template"] = "check-execution"
				task["arguments"] = map[string]interface{}{
					"parameters": []interface{}{
						map[string]interface{}{"name": "step_ref", "value": step.Ref},
					},
				}
			case hearthv1alpha1.StepTypeTool:
				task["template"] = "invoke-tool"
				task["arguments"] = map[string]interface{}{
					"parameters": []interface{}{
						map[string]interface{}{"name": "step_name", "value": step.Name},
						map[string]interface{}{"name": "step_ref", "value": step.Ref},
					},
				}
			case hearthv1alpha1.StepTypeApproval:
				task["template"] = "approval-step"
			default:
				task["template"] = "approval-step"
			}
			if len(step.DependsOn) > 0 {
				task["dependencies"] = step.DependsOn
			}
			tasks = append(tasks, task)
		}
		templates[0] = map[string]interface{}{
			"name": "main",
			"dag":  map[string]interface{}{"tasks": tasks},
		}
		wf = &unstructured.Unstructured{
			Object: map[string]interface{}{
				"apiVersion": "argoproj.io/v1alpha1",
				"kind":       "Workflow",
				"metadata": map[string]interface{}{
					"name":      workflowName,
					"namespace": run.Namespace,
					"labels": map[string]interface{}{
						"hearth.io/taskgraph": run.Spec.TaskGraphRef,
						"hearth.io/run":       run.Name,
					},
				},
				"spec": map[string]interface{}{
					"entrypoint": "main",
					"templates":  templates,
				},
			},
		}
		if createErr := r.Create(ctx, wf); createErr != nil {
			setCondition(&run.Status.Conditions, "Ready", metav1.ConditionFalse, "BackendError", createErr.Error(), run.Generation)
			run.Status.Phase = hearthv1alpha1.RunPhaseFailed
			_ = r.Status().Update(ctx, run)
			return ctrl.Result{}, nil
		}
		run.Status.Phase = hearthv1alpha1.RunPhaseRunning
		setCondition(&run.Status.Conditions, "Ready", metav1.ConditionFalse, "BackendRunning", "delegated to argo workflow backend", run.Generation)
		_ = r.Status().Update(ctx, run)
		return ctrl.Result{RequeueAfter: 3 * time.Second}, nil
	}
	phase, _, _ := unstructured.NestedString(wf.Object, "status", "phase")
	switch phase {
	case "Succeeded":
		run.Status.Phase = hearthv1alpha1.RunPhaseSucceeded
		now := metav1.Now()
		run.Status.FinishedAt = &now
		setCondition(&run.Status.Conditions, "Ready", metav1.ConditionTrue, "Completed", "argo workflow succeeded", run.Generation)
	case "Failed", "Error":
		run.Status.Phase = hearthv1alpha1.RunPhaseFailed
		setCondition(&run.Status.Conditions, "Ready", metav1.ConditionFalse, "BackendFailed", "argo workflow failed", run.Generation)
	default:
		run.Status.Phase = hearthv1alpha1.RunPhaseRunning
		setCondition(&run.Status.Conditions, "Ready", metav1.ConditionFalse, "BackendRunning", "argo workflow running", run.Generation)
	}
	run.Status.ObservedGeneration = run.Generation
	if err := r.Status().Update(ctx, run); err != nil {
		return ctrl.Result{}, err
	}
	if run.Status.Phase == hearthv1alpha1.RunPhaseRunning {
		return ctrl.Result{RequeueAfter: 3 * time.Second}, nil
	}
	return ctrl.Result{}, nil
}

func (r *TaskGraphRunReconciler) executeStep(ctx context.Context, run hearthv1alpha1.TaskGraphRun, tg hearthv1alpha1.TaskGraph, step hearthv1alpha1.TaskGraphStep, approveAll bool) error {
	namespace := run.Namespace
	policyRef := tg.Spec.PolicyRef
	switch step.Type {
	case hearthv1alpha1.StepTypeApproval:
		if !approveAll {
			if err := r.ensureApprovalRequest(ctx, namespace, run.Name, step.Name, "", policyRef); err != nil {
				return err
			}
			approved, err := r.isApprovalApproved(ctx, namespace, run.Name, step.Name, "")
			if err != nil {
				return err
			}
			if !approved {
				return errApprovalRequired
			}
		}
		return nil
	case hearthv1alpha1.StepTypeExecution:
		var exec hearthv1alpha1.Execution
		if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: step.Ref}, &exec); err != nil {
			return fmt.Errorf("execution %q not found: %w", step.Ref, err)
		}
		for _, c := range exec.Status.Conditions {
			if c.Type == "Ready" && c.Status == metav1.ConditionTrue {
				return nil
			}
		}
		return fmt.Errorf("execution %q not ready", step.Ref)
	case hearthv1alpha1.StepTypeTool:
		var tool hearthv1alpha1.Tool
		if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: step.Ref}, &tool); err != nil {
			return fmt.Errorf("tool %q not found: %w", step.Ref, err)
		}
		if policyRef != "" {
			var policy hearthv1alpha1.PolicySet
			if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: policyRef}, &policy); err != nil {
				return fmt.Errorf("policy %q not found: %w", policyRef, err)
			}
			for _, rule := range policy.Spec.ApprovalRules {
				if rule.ToolName == tool.Name && rule.RequireHuman && !approveAll {
					if err := r.ensureApprovalRequest(ctx, namespace, run.Name, step.Name, tool.Name, policyRef); err != nil {
						return err
					}
					approved, err := r.isApprovalApproved(ctx, namespace, run.Name, step.Name, tool.Name)
					if err != nil {
						return err
					}
					if !approved {
						return errApprovalRequired
					}
				}
			}
		}
		payload, _ := json.Marshal(map[string]string{"step": step.Name})
		target := fmt.Sprintf("%s/invoke/%s/%s", r.ToolGatewayURL, namespace, tool.Name)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewBuffer(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Hearth-Tool-Endpoint", tool.Spec.Endpoint)
		req.Header.Set("X-Hearth-Run", run.Name)
		req.Header.Set("X-Hearth-Step", step.Name)
		req.Header.Set("X-Hearth-Caller", tg.Name)
		req.Header.Set("X-Hearth-Scopes", strings.Join(tool.Spec.Scopes, ","))
		resp, err := r.HTTPClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("tool %q call failed with status %s", step.Ref, resp.Status)
		}
		return nil
	default:
		return fmt.Errorf("unsupported step type %q", step.Type)
	}
}

func (r *TaskGraphRunReconciler) ensureApprovalRequest(ctx context.Context, namespace, runRef, stepName, toolName, policyRef string) error {
	var list hearthv1alpha1.ApprovalRequestList
	if err := r.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return err
	}
	for _, item := range list.Items {
		if item.Spec.RunRef == runRef && item.Spec.StepName == stepName && item.Spec.ToolName == toolName {
			return nil
		}
	}
	ar := hearthv1alpha1.ApprovalRequest{
		ObjectMeta: metav1.ObjectMeta{GenerateName: "approval-", Namespace: namespace},
		Spec: hearthv1alpha1.ApprovalRequestSpec{
			RunRef:    runRef,
			StepName:  stepName,
			ToolName:  toolName,
			PolicyRef: policyRef,
			Reason:    "manual approval required",
		},
	}
	return r.Create(ctx, &ar)
}

func (r *TaskGraphRunReconciler) isApprovalApproved(ctx context.Context, namespace, runRef, stepName, toolName string) (bool, error) {
	var list hearthv1alpha1.ApprovalRequestList
	if err := r.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return false, err
	}
	for _, item := range list.Items {
		if item.Spec.RunRef == runRef && item.Spec.StepName == stepName && item.Spec.ToolName == toolName {
			return item.Status.State == hearthv1alpha1.ApprovalApproved, nil
		}
	}
	return false, nil
}

func (r *TaskGraphRunReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&hearthv1alpha1.TaskGraphRun{}).
		Complete(r)
}

func (r *TaskGraphRunReconciler) maybeRunCompensation(ctx context.Context, run hearthv1alpha1.TaskGraphRun, tg hearthv1alpha1.TaskGraph, failedStep hearthv1alpha1.TaskGraphStep) {
	if failedStep.CompensationRef == "" {
		return
	}
	var compensation *hearthv1alpha1.TaskGraphStep
	for i := range tg.Spec.Steps {
		if tg.Spec.Steps[i].Name == failedStep.CompensationRef {
			compensation = &tg.Spec.Steps[i]
			break
		}
	}
	if compensation == nil {
		return
	}
	_ = r.executeStep(ctx, run, tg, *compensation, true)
}
