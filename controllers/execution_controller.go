package controllers

import (
	context "context"
	"fmt"
	"net/netip"
	"strconv"
	"time"

	hearthv1alpha1 "github.com/mchenetz/hearth/api/v1alpha1"
	"github.com/mchenetz/hearth/internal/observability"
	"github.com/mchenetz/hearth/internal/runtimeadapter"
	runtimeprofile "github.com/mchenetz/hearth/internal/runtimeprofile"
	"github.com/mchenetz/hearth/internal/source"
	"go.opentelemetry.io/otel"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"
)

const executionFinalizer = "hearth.io/execution-finalizer"

type ExecutionReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=hearth.io,resources=executions,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=hearth.io,resources=executions/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=hearth.io,resources=policysets,verbs=get;list;watch
// +kubebuilder:rbac:groups=hearth.io,resources=runtimeprofiles,verbs=get;list;watch;create;update;patch
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=batch,resources=jobs;cronjobs,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=services,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=autoscaling,resources=horizontalpodautoscalers,verbs=get;list;watch;create;update;patch;delete

func (r *ExecutionReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	start := time.Now()
	ctx, span := otel.Tracer("hearth/execution-controller").Start(ctx, "ReconcileExecution")
	defer span.End()
	logger := log.FromContext(ctx)
	var reconcileErr error
	defer func() { observability.ObserveReconcile("execution", start, reconcileErr) }()

	var exec hearthv1alpha1.Execution
	if err := r.Get(ctx, req.NamespacedName, &exec); err != nil {
		reconcileErr = client.IgnoreNotFound(err)
		return ctrl.Result{}, reconcileErr
	}

	if exec.DeletionTimestamp.IsZero() {
		if !containsString(exec.Finalizers, executionFinalizer) {
			exec.Finalizers = append(exec.Finalizers, executionFinalizer)
			if err := r.Update(ctx, &exec); err != nil {
				reconcileErr = err
				return ctrl.Result{}, err
			}
		}
	} else {
		if containsString(exec.Finalizers, executionFinalizer) {
			exec.Finalizers = removeString(exec.Finalizers, executionFinalizer)
			if err := r.Update(ctx, &exec); err != nil {
				reconcileErr = err
				return ctrl.Result{}, err
			}
		}
		return ctrl.Result{}, nil
	}

	policy, err := r.resolvePolicy(ctx, &exec)
	if err != nil {
		setCondition(&exec.Status.Conditions, "Ready", metav1.ConditionFalse, "PolicyError", err.Error(), exec.Generation)
		_ = r.Status().Update(ctx, &exec)
		reconcileErr = err
		return ctrl.Result{}, err
	}

	runtimeChoice, err := chooseRuntime(exec.Spec, policy)
	if err != nil {
		setCondition(&exec.Status.Conditions, "Ready", metav1.ConditionFalse, "RuntimeDenied", err.Error(), exec.Generation)
		_ = r.Status().Update(ctx, &exec)
		reconcileErr = err
		return ctrl.Result{}, err
	}
	if err := validatePolicyCompatibility(exec.Spec, policy); err != nil {
		setCondition(&exec.Status.Conditions, "Ready", metav1.ConditionFalse, "PolicyDenied", err.Error(), exec.Generation)
		_ = r.Status().Update(ctx, &exec)
		reconcileErr = err
		return ctrl.Result{}, err
	}
	if err := r.ensureRuntimeProfile(ctx, &exec, runtimeChoice); err != nil {
		setCondition(&exec.Status.Conditions, "Ready", metav1.ConditionFalse, "RuntimeUnavailable", err.Error(), exec.Generation)
		_ = r.Status().Update(ctx, &exec)
		return ctrl.Result{RequeueAfter: 10 * time.Second}, nil
	}

	switch exec.Spec.Kind {
	case hearthv1alpha1.ExecutionKindService, hearthv1alpha1.ExecutionKindFunction, hearthv1alpha1.ExecutionKindAgent:
		if err := r.reconcileDeploymentPath(ctx, &exec, runtimeChoice); err != nil {
			setCondition(&exec.Status.Conditions, "Ready", metav1.ConditionFalse, "RenderError", err.Error(), exec.Generation)
			_ = r.Status().Update(ctx, &exec)
			reconcileErr = err
			return ctrl.Result{}, err
		}
	case hearthv1alpha1.ExecutionKindJob:
		if err := r.reconcileJobPath(ctx, &exec, runtimeChoice); err != nil {
			setCondition(&exec.Status.Conditions, "Ready", metav1.ConditionFalse, "RenderError", err.Error(), exec.Generation)
			_ = r.Status().Update(ctx, &exec)
			reconcileErr = err
			return ctrl.Result{}, err
		}
	default:
		err := fmt.Errorf("unsupported execution kind %q", exec.Spec.Kind)
		setCondition(&exec.Status.Conditions, "Ready", metav1.ConditionFalse, "InvalidSpec", err.Error(), exec.Generation)
		_ = r.Status().Update(ctx, &exec)
		reconcileErr = err
		return ctrl.Result{}, nil
	}

	exec.Status.RuntimeChosen = runtimeChoice
	exec.Status.Revision = strconv.FormatInt(exec.Generation, 10)
	exec.Status.ObservedGeneration = exec.Generation
	if exec.Spec.Kind != hearthv1alpha1.ExecutionKindJob {
		exec.Status.Endpoints = []string{fmt.Sprintf("%s.%s.svc.cluster.local", exec.Name, exec.Namespace)}
	}
	setCondition(&exec.Status.Conditions, "PolicyApplied", metav1.ConditionTrue, "Reconciled", "policy compiled and applied", exec.Generation)
	setCondition(&exec.Status.Conditions, "Ready", metav1.ConditionTrue, "Reconciled", "execution resources ready", exec.Generation)

	if err := r.Status().Update(ctx, &exec); err != nil {
		logger.Error(err, "unable to update Execution status")
		reconcileErr = err
		return ctrl.Result{}, err
	}

	return ctrl.Result{}, nil
}

func (r *ExecutionReconciler) resolvePolicy(ctx context.Context, exec *hearthv1alpha1.Execution) (*hearthv1alpha1.PolicySet, error) {
	if exec.Spec.PolicyRef == "" {
		return nil, nil
	}
	var policy hearthv1alpha1.PolicySet
	if err := r.Get(ctx, types.NamespacedName{Namespace: exec.Namespace, Name: exec.Spec.PolicyRef}, &policy); err != nil {
		return nil, fmt.Errorf("policyRef %q not found: %w", exec.Spec.PolicyRef, err)
	}
	return &policy, nil
}

func chooseRuntime(spec hearthv1alpha1.ExecutionSpec, policy *hearthv1alpha1.PolicySet) (hearthv1alpha1.RuntimeType, error) {
	requested := spec.Runtime
	if requested == "" {
		requested = hearthv1alpha1.RuntimeAuto
	}
	chosen := requested
	if requested == hearthv1alpha1.RuntimeAuto {
		switch spec.Kind {
		case hearthv1alpha1.ExecutionKindFunction:
			chosen = hearthv1alpha1.RuntimeWasm
		case hearthv1alpha1.ExecutionKindAgent:
			chosen = hearthv1alpha1.RuntimeMicroVM
		default:
			chosen = hearthv1alpha1.RuntimeContainer
		}
	}
	if policy != nil && policy.Spec.ForceSandbox != "" {
		forced := hearthv1alpha1.RuntimeType(policy.Spec.ForceSandbox)
		if requested != hearthv1alpha1.RuntimeAuto && requested != forced {
			return "", fmt.Errorf("requested runtime %q violates policy forced sandbox %q", requested, forced)
		}
		chosen = forced
	}
	return chosen, nil
}

func (r *ExecutionReconciler) reconcileDeploymentPath(ctx context.Context, exec *hearthv1alpha1.Execution, runtimeChoice hearthv1alpha1.RuntimeType) error {
	labels := map[string]string{
		"app.kubernetes.io/name":       exec.Name,
		"app.kubernetes.io/managed-by": "hearth",
		"hearth.io/execution":          exec.Name,
	}

	replicas := exec.Spec.Scaling.Replicas
	if replicas == 0 {
		replicas = 1
	}
	if exec.Spec.Kind == hearthv1alpha1.ExecutionKindFunction && exec.Spec.Scaling.MinReplicas == 0 {
		replicas = 0
	}

	adapter := runtimeadapter.ForRuntime(runtimeChoice)
	privEsc := exec.Spec.Security.AllowPrivilegeEscalation
	readOnlyRootFS := exec.Spec.Security.ReadOnlyRootFilesystem
	if !readOnlyRootFS {
		readOnlyRootFS = true
	}
	nonRoot := true
	user := exec.Spec.Security.RunAsUser
	if user == 0 {
		user = 1000
	}
	privileged := exec.Spec.Security.Privileged
	resolvedSource, err := source.Resolve(exec.Spec)
	if err != nil {
		return err
	}

	dep := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: exec.Name, Namespace: exec.Namespace}}
	_, err = controllerutil.CreateOrUpdate(ctx, r.Client, dep, func() error {
		dep.Labels = labels
		dep.Spec.Selector = &metav1.LabelSelector{MatchLabels: labels}
		dep.Spec.Replicas = &replicas
		dep.Spec.Template.ObjectMeta.Labels = labels
		dep.Spec.Template.Spec.ServiceAccountName = exec.Spec.Identity.ServiceAccountName
		dep.Spec.Template.Spec.InitContainers = resolvedSource.InitContainers
		dep.Spec.Template.Spec.Volumes = append([]corev1.Volume{}, resolvedSource.Volumes...)
		dep.Spec.Template.Spec.Containers = []corev1.Container{{
			Name:            "main",
			Image:           resolvedSource.Image,
			Command:         resolvedSource.Command,
			Args:            resolvedSource.Args,
			ImagePullPolicy: corev1.PullIfNotPresent,
			SecurityContext: &corev1.SecurityContext{
				AllowPrivilegeEscalation: &privEsc,
				Privileged:               &privileged,
				ReadOnlyRootFilesystem:   &readOnlyRootFS,
				RunAsNonRoot:             &nonRoot,
				RunAsUser:                &user,
			},
		}}
		for _, sec := range exec.Spec.Secrets {
			envName := sanitizeEnvName(sec.Name, sec.Key)
			if sec.Key != "" {
				dep.Spec.Template.Spec.Containers[0].Env = append(dep.Spec.Template.Spec.Containers[0].Env, corev1.EnvVar{
					Name: envName,
					ValueFrom: &corev1.EnvVarSource{
						SecretKeyRef: &corev1.SecretKeySelector{
							LocalObjectReference: corev1.LocalObjectReference{Name: sec.Name},
							Key:                  sec.Key,
						},
					},
				})
			}
		}
		if len(resolvedSource.Volumes) > 0 {
			dep.Spec.Template.Spec.Containers[0].VolumeMounts = append(dep.Spec.Template.Spec.Containers[0].VolumeMounts, corev1.VolumeMount{
				Name:      "workspace",
				MountPath: "/workspace",
			})
		}
		adapter.ApplyToPodSpec(&dep.Spec.Template.Spec)
		if err := controllerutil.SetControllerReference(exec, dep, r.Scheme); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}

	svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: exec.Name, Namespace: exec.Namespace}}
	_, err = controllerutil.CreateOrUpdate(ctx, r.Client, svc, func() error {
		svc.Labels = labels
		svc.Spec.Selector = labels
		svc.Spec.Ports = []corev1.ServicePort{{
			Name: "http",
			Port: 80,
			TargetPort: func() intstr.IntOrString {
				return intstr.IntOrString{Type: intstr.Int, IntVal: 8080}
			}(),
		}}
		if exec.Spec.Exposure == hearthv1alpha1.ExposurePublic {
			svc.Spec.Type = corev1.ServiceTypeLoadBalancer
		} else {
			svc.Spec.Type = corev1.ServiceTypeClusterIP
		}
		if err := controllerutil.SetControllerReference(exec, svc, r.Scheme); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}

	if exec.Spec.Scaling.MaxReplicas > 0 {
		minReplicas := exec.Spec.Scaling.MinReplicas
		hpa := &autoscalingv2.HorizontalPodAutoscaler{ObjectMeta: metav1.ObjectMeta{Name: exec.Name, Namespace: exec.Namespace}}
		_, err = controllerutil.CreateOrUpdate(ctx, r.Client, hpa, func() error {
			hpa.Spec.ScaleTargetRef = autoscalingv2.CrossVersionObjectReference{
				APIVersion: "apps/v1",
				Kind:       "Deployment",
				Name:       exec.Name,
			}
			hpa.Spec.MinReplicas = &minReplicas
			hpa.Spec.MaxReplicas = exec.Spec.Scaling.MaxReplicas
			hpa.Spec.Metrics = []autoscalingv2.MetricSpec{{
				Type: autoscalingv2.ResourceMetricSourceType,
				Resource: &autoscalingv2.ResourceMetricSource{
					Name: corev1.ResourceCPU,
					Target: autoscalingv2.MetricTarget{
						Type:               autoscalingv2.UtilizationMetricType,
						AverageUtilization: func() *int32 { v := int32(70); return &v }(),
					},
				},
			}}
			if err := controllerutil.SetControllerReference(exec, hpa, r.Scheme); err != nil {
				return err
			}
			return nil
		})
		if err != nil {
			return err
		}
	}

	return nil
}

func (r *ExecutionReconciler) reconcileJobPath(ctx context.Context, exec *hearthv1alpha1.Execution, runtimeChoice hearthv1alpha1.RuntimeType) error {
	adapter := runtimeadapter.ForRuntime(runtimeChoice)
	resolvedSource, err := source.Resolve(exec.Spec)
	if err != nil {
		return err
	}
	if exec.Spec.Schedule != "" {
		cj := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: exec.Name, Namespace: exec.Namespace}}
		_, err = controllerutil.CreateOrUpdate(ctx, r.Client, cj, func() error {
			cj.Spec.Schedule = exec.Spec.Schedule
			cj.Spec.Suspend = &exec.Spec.Suspend
			cj.Spec.JobTemplate.Spec.Template.Spec.RestartPolicy = corev1.RestartPolicyNever
			cj.Spec.JobTemplate.Spec.Template.Spec.ServiceAccountName = exec.Spec.Identity.ServiceAccountName
			cj.Spec.JobTemplate.Spec.Template.Spec.InitContainers = resolvedSource.InitContainers
			cj.Spec.JobTemplate.Spec.Template.Spec.Volumes = append([]corev1.Volume{}, resolvedSource.Volumes...)
			cj.Spec.JobTemplate.Spec.Template.Spec.Containers = []corev1.Container{{
				Name:    "main",
				Image:   resolvedSource.Image,
				Command: resolvedSource.Command,
				Args:    resolvedSource.Args,
			}}
			for _, sec := range exec.Spec.Secrets {
				envName := sanitizeEnvName(sec.Name, sec.Key)
				if sec.Key != "" {
					cj.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Env = append(cj.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Env, corev1.EnvVar{
						Name: envName,
						ValueFrom: &corev1.EnvVarSource{
							SecretKeyRef: &corev1.SecretKeySelector{
								LocalObjectReference: corev1.LocalObjectReference{Name: sec.Name},
								Key:                  sec.Key,
							},
						},
					})
				}
			}
			if len(resolvedSource.Volumes) > 0 {
				cj.Spec.JobTemplate.Spec.Template.Spec.Containers[0].VolumeMounts = append(cj.Spec.JobTemplate.Spec.Template.Spec.Containers[0].VolumeMounts, corev1.VolumeMount{
					Name:      "workspace",
					MountPath: "/workspace",
				})
			}
			adapter.ApplyToPodSpec(&cj.Spec.JobTemplate.Spec.Template.Spec)
			if err := controllerutil.SetControllerReference(exec, cj, r.Scheme); err != nil {
				return err
			}
			return nil
		})
		return err
	}

	job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: exec.Name, Namespace: exec.Namespace}}
	_, err = controllerutil.CreateOrUpdate(ctx, r.Client, job, func() error {
		job.Spec.Template.Spec.RestartPolicy = corev1.RestartPolicyNever
		job.Spec.Suspend = &exec.Spec.Suspend
		job.Spec.Template.Spec.ServiceAccountName = exec.Spec.Identity.ServiceAccountName
		job.Spec.Template.Spec.InitContainers = resolvedSource.InitContainers
		job.Spec.Template.Spec.Volumes = append([]corev1.Volume{}, resolvedSource.Volumes...)
		job.Spec.Template.Spec.Containers = []corev1.Container{{
			Name:    "main",
			Image:   resolvedSource.Image,
			Command: resolvedSource.Command,
			Args:    resolvedSource.Args,
		}}
		for _, sec := range exec.Spec.Secrets {
			envName := sanitizeEnvName(sec.Name, sec.Key)
			if sec.Key != "" {
				job.Spec.Template.Spec.Containers[0].Env = append(job.Spec.Template.Spec.Containers[0].Env, corev1.EnvVar{
					Name: envName,
					ValueFrom: &corev1.EnvVarSource{
						SecretKeyRef: &corev1.SecretKeySelector{
							LocalObjectReference: corev1.LocalObjectReference{Name: sec.Name},
							Key:                  sec.Key,
						},
					},
				})
			}
		}
		if len(resolvedSource.Volumes) > 0 {
			job.Spec.Template.Spec.Containers[0].VolumeMounts = append(job.Spec.Template.Spec.Containers[0].VolumeMounts, corev1.VolumeMount{
				Name:      "workspace",
				MountPath: "/workspace",
			})
		}
		adapter.ApplyToPodSpec(&job.Spec.Template.Spec)
		if err := controllerutil.SetControllerReference(exec, job, r.Scheme); err != nil {
			return err
		}
		return nil
	})
	return err
}

func (r *ExecutionReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&hearthv1alpha1.Execution{}).
		Owns(&appsv1.Deployment{}).
		Owns(&corev1.Service{}).
		Owns(&autoscalingv2.HorizontalPodAutoscaler{}).
		Owns(&batchv1.Job{}).
		Owns(&batchv1.CronJob{}).
		Complete(r)
}

func (r *ExecutionReconciler) ensureRuntimeProfile(ctx context.Context, exec *hearthv1alpha1.Execution, runtimeChoice hearthv1alpha1.RuntimeType) error {
	if !runtimeprofile.RequiredFor(runtimeChoice) {
		return nil
	}

	profileName := runtimeprofile.ProfileName(runtimeChoice, exec.Spec.RuntimeProfileRef)
	var profile hearthv1alpha1.RuntimeProfile
	if err := r.Get(ctx, types.NamespacedName{Name: profileName}, &profile); err != nil {
		if client.IgnoreNotFound(err) != nil {
			return err
		}
		profile = hearthv1alpha1.RuntimeProfile{
			ObjectMeta: metav1.ObjectMeta{Name: profileName},
			Spec: hearthv1alpha1.RuntimeProfileSpec{
				Runtime:                runtimeChoice,
				RuntimeClassName:       profileName,
				Handler:                profileName,
				AutoCreateRuntimeClass: true,
				Probe: hearthv1alpha1.RuntimeProbeSpec{
					Enabled: false,
				},
			},
		}
		if createErr := r.Create(ctx, &profile); createErr != nil {
			return fmt.Errorf("failed to auto-create runtime profile %q: %w", profileName, createErr)
		}
		return fmt.Errorf("runtime profile %q was auto-created; waiting until it becomes ready", profileName)
	}

	return runtimeprofile.EnsureAvailable(ctx, r.Client, runtimeChoice, profileName)
}

func validatePolicyCompatibility(spec hearthv1alpha1.ExecutionSpec, policy *hearthv1alpha1.PolicySet) error {
	if policy == nil {
		return nil
	}
	if policy.Spec.DenyPrivileged && spec.Security.Privileged {
		return fmt.Errorf("privileged mode is denied by policy")
	}
	if len(policy.Spec.AllowedToolScopes) > 0 && len(spec.Identity.Scopes) > 0 {
		allowed := make(map[string]struct{}, len(policy.Spec.AllowedToolScopes))
		for _, s := range policy.Spec.AllowedToolScopes {
			allowed[s] = struct{}{}
		}
		for _, scope := range spec.Identity.Scopes {
			if _, ok := allowed[scope]; !ok {
				return fmt.Errorf("identity scope %q is not allowed by policy", scope)
			}
		}
	}
	if policy.Spec.DefaultDenyEgress && len(spec.Egress) > 0 {
		for _, r := range spec.Egress {
			if r.CIDR == "" {
				continue
			}
			if !cidrAllowed(r.CIDR, policy.Spec.AllowedEgressCIDRs) {
				return fmt.Errorf("egress cidr %q is not allowed by policy", r.CIDR)
			}
		}
	}
	return nil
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

func sanitizeEnvName(secretName, key string) string {
	name := fmt.Sprintf("SECRET_%s_%s", secretName, key)
	out := make([]rune, 0, len(name))
	for _, ch := range name {
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') {
			if ch >= 'a' && ch <= 'z' {
				ch = ch - 32
			}
			out = append(out, ch)
			continue
		}
		out = append(out, '_')
	}
	return string(out)
}
