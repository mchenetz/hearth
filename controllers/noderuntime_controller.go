package controllers

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"time"

	hearthv1alpha1 "github.com/mchenetz/hearth/api/v1alpha1"
	noderuntimescripts "github.com/mchenetz/hearth/internal/noderuntime"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	nodev1 "k8s.io/api/node/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

const nodeRuntimeFinalizer = "hearth.io/noderuntime-finalizer"

type NodeRuntimeReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=hearth.io,resources=noderuntimes,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=hearth.io,resources=noderuntimes/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=hearth.io,resources=noderuntimes/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=nodes;namespaces;configmaps,verbs=get;list;watch;create;update;patch
// +kubebuilder:rbac:groups=apps,resources=daemonsets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=node.k8s.io,resources=runtimeclasses,verbs=get;list;watch;create;update;patch
// +kubebuilder:rbac:groups=batch,resources=jobs,verbs=get;list;watch;create;update;patch;delete

func (r *NodeRuntimeReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var runtimeObj hearthv1alpha1.NodeRuntime
	if err := r.Get(ctx, req.NamespacedName, &runtimeObj); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	if runtimeObj.DeletionTimestamp.IsZero() {
		if !containsString(runtimeObj.Finalizers, nodeRuntimeFinalizer) {
			runtimeObj.Finalizers = append(runtimeObj.Finalizers, nodeRuntimeFinalizer)
			if err := r.Update(ctx, &runtimeObj); err != nil {
				return ctrl.Result{}, err
			}
		}
	} else {
		if containsString(runtimeObj.Finalizers, nodeRuntimeFinalizer) {
			runtimeObj.Finalizers = removeString(runtimeObj.Finalizers, nodeRuntimeFinalizer)
			if err := r.Update(ctx, &runtimeObj); err != nil {
				return ctrl.Result{}, err
			}
		}
		return ctrl.Result{}, nil
	}

	provider := runtimeObj.Spec.Provider
	if provider == "" {
		provider = defaultProvider(runtimeObj.Spec.Runtime)
	}
	runtimeClassName := runtimeObj.Spec.RuntimeClassName
	if runtimeClassName == "" {
		runtimeClassName = runtimeObj.Name
	}
	handler := runtimeObj.Spec.Handler
	if handler == "" {
		handler = defaultHandler(provider, runtimeClassName)
	}
	installNamespace := runtimeObj.Spec.Install.Namespace
	if installNamespace == "" {
		installNamespace = "hearth-system"
	}
	installerImage := runtimeObj.Spec.Install.Image
	if installerImage == "" {
		installerImage = "busybox:1.36"
	}
	maxUnavailable := runtimeObj.Spec.Rollout.MaxUnavailable
	if maxUnavailable == "" {
		maxUnavailable = "1"
	}
	installEnabled := true
	if !runtimeObj.Spec.Install.Enabled {
		installEnabled = false
	}

	runtimeObj.Status.ObservedGeneration = runtimeObj.Generation
	runtimeObj.Status.RuntimeClassName = runtimeClassName
	runtimeObj.Status.Ready = false
	runtimeObj.Status.Phase = hearthv1alpha1.NodeRuntimePhasePending

	var nodes corev1.NodeList
	if err := r.List(ctx, &nodes, client.MatchingLabels(runtimeObj.Spec.Target.NodeSelector)); err != nil {
		return ctrl.Result{}, err
	}
	runtimeObj.Status.NodesTotal = int32(len(nodes.Items))
	runtimeObj.Status.NodesReady = 0

	if runtimeObj.Status.NodesTotal == 0 {
		setCondition(&runtimeObj.Status.Conditions, "Ready", metav1.ConditionFalse, "NoTargetNodes", "no nodes match target selector", runtimeObj.Generation)
		setCondition(&runtimeObj.Status.Conditions, "InstallerReady", metav1.ConditionFalse, "NoTargetNodes", "no target nodes", runtimeObj.Generation)
		runtimeObj.Status.Phase = hearthv1alpha1.NodeRuntimePhaseFailed
		runtimeObj.Status.LastError = "no nodes match target selector"
		if err := r.Status().Update(ctx, &runtimeObj); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: 20 * time.Second}, nil
	}

	runtimeClass := &nodev1.RuntimeClass{ObjectMeta: metav1.ObjectMeta{Name: runtimeClassName}}
	if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, runtimeClass, func() error {
		runtimeClass.Handler = handler
		return controllerutil.SetControllerReference(&runtimeObj, runtimeClass, r.Scheme)
	}); err != nil {
		setCondition(&runtimeObj.Status.Conditions, "RuntimeClassReady", metav1.ConditionFalse, "ApplyFailed", err.Error(), runtimeObj.Generation)
		setCondition(&runtimeObj.Status.Conditions, "Ready", metav1.ConditionFalse, "RuntimeClassError", err.Error(), runtimeObj.Generation)
		runtimeObj.Status.Phase = hearthv1alpha1.NodeRuntimePhaseFailed
		runtimeObj.Status.LastError = err.Error()
		_ = r.Status().Update(ctx, &runtimeObj)
		return ctrl.Result{}, err
	}
	setCondition(&runtimeObj.Status.Conditions, "RuntimeClassReady", metav1.ConditionTrue, "Available", "runtime class is configured", runtimeObj.Generation)

	if installEnabled && provider != hearthv1alpha1.NodeRuntimeProviderDetectOnly {
		if err := r.ensureNamespace(ctx, installNamespace); err != nil {
			return ctrl.Result{}, err
		}

		dsName, err := r.reconcileInstaller(ctx, &runtimeObj, provider, runtimeClassName, handler, installNamespace, installerImage, maxUnavailable)
		if err != nil {
			setCondition(&runtimeObj.Status.Conditions, "InstallerReady", metav1.ConditionFalse, "ApplyFailed", err.Error(), runtimeObj.Generation)
			setCondition(&runtimeObj.Status.Conditions, "Ready", metav1.ConditionFalse, "InstallFailed", err.Error(), runtimeObj.Generation)
			runtimeObj.Status.Phase = hearthv1alpha1.NodeRuntimePhaseFailed
			runtimeObj.Status.LastError = err.Error()
			_ = r.Status().Update(ctx, &runtimeObj)
			return ctrl.Result{}, err
		}
		runtimeObj.Status.InstallerDaemonSet = dsName

		var ds appsv1.DaemonSet
		if err := r.Get(ctx, types.NamespacedName{Name: dsName, Namespace: installNamespace}, &ds); err != nil {
			return ctrl.Result{}, err
		}
		runtimeObj.Status.NodesReady = ds.Status.NumberReady
		if ds.Status.NumberReady < runtimeObj.Status.NodesTotal {
			setCondition(&runtimeObj.Status.Conditions, "InstallerReady", metav1.ConditionFalse, "Installing", "runtime installer rollout in progress", runtimeObj.Generation)
			setCondition(&runtimeObj.Status.Conditions, "Ready", metav1.ConditionFalse, "Installing", "runtime installation in progress", runtimeObj.Generation)
			runtimeObj.Status.Phase = hearthv1alpha1.NodeRuntimePhaseInstalling
			runtimeObj.Status.LastError = ""
			if err := r.Status().Update(ctx, &runtimeObj); err != nil {
				return ctrl.Result{}, err
			}
			return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
		}

		setCondition(&runtimeObj.Status.Conditions, "InstallerReady", metav1.ConditionTrue, "Installed", "runtime installer completed rollout", runtimeObj.Generation)
	} else {
		runtimeObj.Status.NodesReady = runtimeObj.Status.NodesTotal
		setCondition(&runtimeObj.Status.Conditions, "InstallerReady", metav1.ConditionTrue, "Skipped", "runtime installer disabled", runtimeObj.Generation)
	}

	verifyEnabled := runtimeObj.Spec.Verify.Enabled
	if verifyEnabled {
		if err := r.ensureNamespace(ctx, installNamespace); err != nil {
			return ctrl.Result{}, err
		}
		probeImage := runtimeObj.Spec.Verify.Image
		if probeImage == "" {
			probeImage = "busybox:1.36"
		}
		timeoutSeconds := runtimeObj.Spec.Verify.TimeoutSeconds
		if timeoutSeconds <= 0 {
			timeoutSeconds = 60
		}

		jobName := nodeRuntimeProbeJobName(runtimeObj.Name, runtimeObj.Generation)
		var job batchv1.Job
		jobKey := types.NamespacedName{Name: jobName, Namespace: installNamespace}
		if err := r.Get(ctx, jobKey, &job); err != nil {
			if !apierrors.IsNotFound(err) {
				return ctrl.Result{}, err
			}
			ttl := int32(300)
			backoff := int32(0)
			deadline := int64(timeoutSeconds)
			job = batchv1.Job{
				ObjectMeta: metav1.ObjectMeta{
					Name:      jobName,
					Namespace: installNamespace,
					Labels: map[string]string{
						"app.kubernetes.io/managed-by": "hearth",
						"hearth.io/node-runtime":       runtimeObj.Name,
					},
				},
				Spec: batchv1.JobSpec{
					TTLSecondsAfterFinished: &ttl,
					BackoffLimit:            &backoff,
					ActiveDeadlineSeconds:   &deadline,
					Template: corev1.PodTemplateSpec{
						ObjectMeta: metav1.ObjectMeta{
							Labels: map[string]string{"hearth.io/node-runtime-probe": runtimeObj.Name},
						},
						Spec: corev1.PodSpec{
							RestartPolicy:    corev1.RestartPolicyNever,
							RuntimeClassName: &runtimeClassName,
							Containers: []corev1.Container{{
								Name:            "probe",
								Image:           probeImage,
								ImagePullPolicy: corev1.PullIfNotPresent,
								Command:         []string{"sh", "-c", "echo noderuntime probe ok"},
							}},
						},
					},
				},
			}
			if err := controllerutil.SetControllerReference(&runtimeObj, &job, r.Scheme); err != nil {
				return ctrl.Result{}, err
			}
			if err := r.Create(ctx, &job); err != nil {
				return ctrl.Result{}, err
			}
			runtimeObj.Status.Phase = hearthv1alpha1.NodeRuntimePhaseVerifying
			setCondition(&runtimeObj.Status.Conditions, "VerifyReady", metav1.ConditionFalse, "Running", "runtime verification started", runtimeObj.Generation)
			setCondition(&runtimeObj.Status.Conditions, "Ready", metav1.ConditionFalse, "Verifying", "runtime verification in progress", runtimeObj.Generation)
			if err := r.Status().Update(ctx, &runtimeObj); err != nil {
				return ctrl.Result{}, err
			}
			return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
		}

		runtimeObj.Status.LastProbeTime = metav1.Now()
		if job.Status.Succeeded > 0 {
			setCondition(&runtimeObj.Status.Conditions, "VerifyReady", metav1.ConditionTrue, "Succeeded", "runtime verification completed", runtimeObj.Generation)
		} else if job.Status.Failed > 0 {
			setCondition(&runtimeObj.Status.Conditions, "VerifyReady", metav1.ConditionFalse, "Failed", "runtime verification failed", runtimeObj.Generation)
			setCondition(&runtimeObj.Status.Conditions, "Ready", metav1.ConditionFalse, "VerifyFailed", "runtime verification failed", runtimeObj.Generation)
			runtimeObj.Status.Phase = hearthv1alpha1.NodeRuntimePhaseFailed
			runtimeObj.Status.LastError = "runtime verification failed"
			if err := r.Status().Update(ctx, &runtimeObj); err != nil {
				return ctrl.Result{}, err
			}
			return ctrl.Result{RequeueAfter: 20 * time.Second}, nil
		} else {
			setCondition(&runtimeObj.Status.Conditions, "VerifyReady", metav1.ConditionFalse, "Running", "runtime verification in progress", runtimeObj.Generation)
			setCondition(&runtimeObj.Status.Conditions, "Ready", metav1.ConditionFalse, "Verifying", "runtime verification in progress", runtimeObj.Generation)
			runtimeObj.Status.Phase = hearthv1alpha1.NodeRuntimePhaseVerifying
			if err := r.Status().Update(ctx, &runtimeObj); err != nil {
				return ctrl.Result{}, err
			}
			return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
		}
	} else {
		setCondition(&runtimeObj.Status.Conditions, "VerifyReady", metav1.ConditionTrue, "Skipped", "runtime verification disabled", runtimeObj.Generation)
	}

	setCondition(&runtimeObj.Status.Conditions, "Ready", metav1.ConditionTrue, "RuntimeReady", "node runtime is ready", runtimeObj.Generation)
	runtimeObj.Status.Phase = hearthv1alpha1.NodeRuntimePhaseReady
	runtimeObj.Status.Ready = true
	runtimeObj.Status.LastError = ""
	if err := r.Status().Update(ctx, &runtimeObj); err != nil {
		return ctrl.Result{}, err
	}

	return ctrl.Result{}, nil
}

func (r *NodeRuntimeReconciler) reconcileInstaller(
	ctx context.Context,
	runtimeObj *hearthv1alpha1.NodeRuntime,
	provider hearthv1alpha1.NodeRuntimeProvider,
	runtimeClassName, handler, namespace, image, maxUnavailable string,
) (string, error) {
	dsName := nodeRuntimeInstallerDaemonSetName(runtimeObj.Name)
	cfgName := nodeRuntimeInstallerConfigMapName(runtimeObj.Name)
	labels := map[string]string{
		"app.kubernetes.io/managed-by": "hearth",
		"hearth.io/node-runtime":       runtimeObj.Name,
	}

	customCommand := provider == hearthv1alpha1.NodeRuntimeProviderCustom && len(runtimeObj.Spec.Install.Command) > 0
	if !customCommand {
		script := noderuntimescripts.InstallerScript(runtimeObj.Spec, runtimeClassName, handler)
		cfg := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: cfgName, Namespace: namespace}}
		if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, cfg, func() error {
			cfg.Labels = labels
			cfg.Data = map[string]string{"install.sh": script}
			return controllerutil.SetControllerReference(runtimeObj, cfg, r.Scheme)
		}); err != nil {
			return "", err
		}
	}

	ds := &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: dsName, Namespace: namespace}}
	if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, ds, func() error {
		ds.Labels = labels
		ds.Spec.Selector = &metav1.LabelSelector{
			MatchLabels: map[string]string{
				"hearth.io/node-runtime-installer": runtimeObj.Name,
			},
		}
		maxUnavailableValue := intstr.Parse(maxUnavailable)
		ds.Spec.UpdateStrategy = appsv1.DaemonSetUpdateStrategy{
			Type: appsv1.RollingUpdateDaemonSetStrategyType,
			RollingUpdate: &appsv1.RollingUpdateDaemonSet{
				MaxUnavailable: &maxUnavailableValue,
			},
		}
		ds.Spec.Template.ObjectMeta.Labels = map[string]string{
			"hearth.io/node-runtime-installer": runtimeObj.Name,
		}
		ds.Spec.Template.Spec.HostPID = true
		ds.Spec.Template.Spec.HostNetwork = true
		ds.Spec.Template.Spec.NodeSelector = runtimeObj.Spec.Target.NodeSelector
		ds.Spec.Template.Spec.Tolerations = runtimeObj.Spec.Target.Tolerations

		privileged := true
		allowPE := true
		runAsUser := int64(0)
		readOnlyRootFS := false
		container := corev1.Container{
			Name:            "installer",
			Image:           image,
			ImagePullPolicy: corev1.PullIfNotPresent,
			SecurityContext: &corev1.SecurityContext{
				Privileged:               &privileged,
				AllowPrivilegeEscalation: &allowPE,
				RunAsUser:                &runAsUser,
				ReadOnlyRootFilesystem:   &readOnlyRootFS,
			},
			Env: runtimeObj.Spec.Install.Env,
		}
		if customCommand {
			container.Command = runtimeObj.Spec.Install.Command
			container.Args = runtimeObj.Spec.Install.Args
		} else {
			container.Command = []string{"sh", "-c", "chmod +x /scripts/install.sh && /scripts/install.sh && sleep 3600"}
			container.VolumeMounts = []corev1.VolumeMount{
				{Name: "host-root", MountPath: "/host"},
				{Name: "scripts", MountPath: "/scripts"},
			}
		}
		ds.Spec.Template.Spec.Containers = []corev1.Container{container}

		volumes := []corev1.Volume{
			{
				Name: "host-root",
				VolumeSource: corev1.VolumeSource{
					HostPath: &corev1.HostPathVolumeSource{
						Path: "/",
						Type: func() *corev1.HostPathType {
							t := corev1.HostPathDirectory
							return &t
						}(),
					},
				},
			},
		}
		if !customCommand {
			volumes = append(volumes, corev1.Volume{
				Name: "scripts",
				VolumeSource: corev1.VolumeSource{
					ConfigMap: &corev1.ConfigMapVolumeSource{
						LocalObjectReference: corev1.LocalObjectReference{Name: cfgName},
						DefaultMode: func() *int32 {
							v := int32(0755)
							return &v
						}(),
					},
				},
			})
		}
		ds.Spec.Template.Spec.Volumes = volumes
		return controllerutil.SetControllerReference(runtimeObj, ds, r.Scheme)
	}); err != nil {
		return "", err
	}

	return dsName, nil
}

func (r *NodeRuntimeReconciler) ensureNamespace(ctx context.Context, name string) error {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, ns, func() error {
		if ns.Labels == nil {
			ns.Labels = map[string]string{}
		}
		ns.Labels["app.kubernetes.io/managed-by"] = "hearth"
		return nil
	})
	return err
}

func (r *NodeRuntimeReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&hearthv1alpha1.NodeRuntime{}).
		Owns(&appsv1.DaemonSet{}).
		Owns(&batchv1.Job{}).
		Owns(&corev1.ConfigMap{}).
		Complete(r)
}

func defaultProvider(runtime hearthv1alpha1.RuntimeType) hearthv1alpha1.NodeRuntimeProvider {
	switch runtime {
	case hearthv1alpha1.RuntimeWasm:
		return hearthv1alpha1.NodeRuntimeProviderRunwasi
	case hearthv1alpha1.RuntimeMicroVM:
		return hearthv1alpha1.NodeRuntimeProviderKata
	default:
		return hearthv1alpha1.NodeRuntimeProviderDetectOnly
	}
}

func defaultHandler(provider hearthv1alpha1.NodeRuntimeProvider, fallback string) string {
	switch provider {
	case hearthv1alpha1.NodeRuntimeProviderRunwasi:
		return "wasmtime"
	case hearthv1alpha1.NodeRuntimeProviderKata:
		return "kata"
	default:
		return fallback
	}
}

func nodeRuntimeInstallerConfigMapName(name string) string {
	base := fmt.Sprintf("nr-installer-script-%s", name)
	if len(base) <= 63 {
		return base
	}
	sum := sha1.Sum([]byte(base))
	return fmt.Sprintf("nr-installer-script-%s", hex.EncodeToString(sum[:4]))
}

func nodeRuntimeInstallerDaemonSetName(name string) string {
	base := fmt.Sprintf("nr-installer-%s", name)
	if len(base) <= 63 {
		return base
	}
	sum := sha1.Sum([]byte(base))
	return fmt.Sprintf("nr-installer-%s", hex.EncodeToString(sum[:4]))
}

func nodeRuntimeProbeJobName(name string, generation int64) string {
	base := fmt.Sprintf("nr-probe-%s-%d", name, generation)
	if len(base) <= 63 {
		return base
	}
	sum := sha1.Sum([]byte(base))
	suffix := hex.EncodeToString(sum[:4])
	return fmt.Sprintf("nr-probe-%s-%d", suffix, generation)
}
