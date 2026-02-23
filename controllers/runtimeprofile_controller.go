package controllers

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"time"

	hearthv1alpha1 "github.com/mchenetz/hearth/api/v1alpha1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	nodev1 "k8s.io/api/node/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

const runtimeProfileFinalizer = "hearth.io/runtimeprofile-finalizer"

type RuntimeProfileReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=hearth.io,resources=runtimeprofiles,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=hearth.io,resources=runtimeprofiles/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=hearth.io,resources=runtimeprofiles/finalizers,verbs=update
// +kubebuilder:rbac:groups=node.k8s.io,resources=runtimeclasses,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=batch,resources=jobs,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get

func (r *RuntimeProfileReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var profile hearthv1alpha1.RuntimeProfile
	if err := r.Get(ctx, req.NamespacedName, &profile); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	if profile.DeletionTimestamp.IsZero() {
		if !containsString(profile.Finalizers, runtimeProfileFinalizer) {
			profile.Finalizers = append(profile.Finalizers, runtimeProfileFinalizer)
			if err := r.Update(ctx, &profile); err != nil {
				return ctrl.Result{}, err
			}
		}
	} else {
		if containsString(profile.Finalizers, runtimeProfileFinalizer) {
			profile.Finalizers = removeString(profile.Finalizers, runtimeProfileFinalizer)
			if err := r.Update(ctx, &profile); err != nil {
				return ctrl.Result{}, err
			}
		}
		return ctrl.Result{}, nil
	}

	runtimeClassName := profile.Spec.RuntimeClassName
	if runtimeClassName == "" {
		runtimeClassName = profile.Name
	}
	handler := profile.Spec.Handler
	if handler == "" {
		handler = runtimeClassName
	}
	if profile.Spec.ProviderRef != "" {
		var provider hearthv1alpha1.NodeRuntime
		if err := r.Get(ctx, types.NamespacedName{Name: profile.Spec.ProviderRef}, &provider); err != nil {
			setCondition(&profile.Status.Conditions, "ProviderReady", metav1.ConditionFalse, "Missing", err.Error(), profile.Generation)
			setCondition(&profile.Status.Conditions, "Ready", metav1.ConditionFalse, "ProviderMissing", err.Error(), profile.Generation)
			profile.Status.Ready = false
			profile.Status.RuntimeClassName = runtimeClassName
			profile.Status.ObservedGeneration = profile.Generation
			_ = r.Status().Update(ctx, &profile)
			return ctrl.Result{RequeueAfter: 10 * time.Second}, nil
		}
		if !provider.Status.Ready {
			msg := fmt.Sprintf("providerRef %q is not ready", profile.Spec.ProviderRef)
			setCondition(&profile.Status.Conditions, "ProviderReady", metav1.ConditionFalse, "NotReady", msg, profile.Generation)
			setCondition(&profile.Status.Conditions, "Ready", metav1.ConditionFalse, "ProviderNotReady", msg, profile.Generation)
			profile.Status.Ready = false
			profile.Status.RuntimeClassName = runtimeClassName
			profile.Status.ObservedGeneration = profile.Generation
			_ = r.Status().Update(ctx, &profile)
			return ctrl.Result{RequeueAfter: 10 * time.Second}, nil
		}
		setCondition(&profile.Status.Conditions, "ProviderReady", metav1.ConditionTrue, "Available", "node runtime provider ready", profile.Generation)
	} else {
		setCondition(&profile.Status.Conditions, "ProviderReady", metav1.ConditionTrue, "Skipped", "providerRef not configured", profile.Generation)
	}
	autoCreate := true
	if !profile.Spec.AutoCreateRuntimeClass {
		autoCreate = false
	}

	if autoCreate {
		rc := &nodev1.RuntimeClass{ObjectMeta: metav1.ObjectMeta{Name: runtimeClassName}}
		if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, rc, func() error {
			rc.Handler = handler
			return controllerutil.SetControllerReference(&profile, rc, r.Scheme)
		}); err != nil {
			setCondition(&profile.Status.Conditions, "RuntimeClassReady", metav1.ConditionFalse, "ApplyFailed", err.Error(), profile.Generation)
			setCondition(&profile.Status.Conditions, "Ready", metav1.ConditionFalse, "RuntimeClassError", err.Error(), profile.Generation)
			profile.Status.Ready = false
			profile.Status.RuntimeClassName = runtimeClassName
			profile.Status.ObservedGeneration = profile.Generation
			_ = r.Status().Update(ctx, &profile)
			return ctrl.Result{}, err
		}
	} else {
		var rc nodev1.RuntimeClass
		if err := r.Get(ctx, types.NamespacedName{Name: runtimeClassName}, &rc); err != nil {
			setCondition(&profile.Status.Conditions, "RuntimeClassReady", metav1.ConditionFalse, "Missing", err.Error(), profile.Generation)
			setCondition(&profile.Status.Conditions, "Ready", metav1.ConditionFalse, "RuntimeClassMissing", err.Error(), profile.Generation)
			profile.Status.Ready = false
			profile.Status.RuntimeClassName = runtimeClassName
			profile.Status.ObservedGeneration = profile.Generation
			_ = r.Status().Update(ctx, &profile)
			return ctrl.Result{RequeueAfter: 10 * time.Second}, nil
		}
	}

	probeEnabled := profile.Spec.Probe.Enabled
	probeNamespace := profile.Spec.Probe.Namespace
	if probeNamespace == "" {
		probeNamespace = "hearth-system"
	}
	probeImage := profile.Spec.Probe.Image
	if probeImage == "" {
		probeImage = "busybox:1.36"
	}
	probeTimeout := profile.Spec.Probe.TimeoutSeconds
	if probeTimeout <= 0 {
		probeTimeout = 60
	}

	if !probeEnabled {
		setCondition(&profile.Status.Conditions, "RuntimeClassReady", metav1.ConditionTrue, "Available", "runtime class is available", profile.Generation)
		setCondition(&profile.Status.Conditions, "ProbeReady", metav1.ConditionTrue, "Skipped", "runtime probe disabled", profile.Generation)
		setCondition(&profile.Status.Conditions, "Ready", metav1.ConditionTrue, "RuntimeReady", "runtime profile ready", profile.Generation)
		profile.Status.RuntimeClassName = runtimeClassName
		profile.Status.Ready = true
		profile.Status.ObservedGeneration = profile.Generation
		if err := r.Status().Update(ctx, &profile); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, nil
	}

	var ns corev1.Namespace
	if err := r.Get(ctx, types.NamespacedName{Name: probeNamespace}, &ns); err != nil {
		setCondition(&profile.Status.Conditions, "ProbeReady", metav1.ConditionFalse, "NamespaceMissing", err.Error(), profile.Generation)
		setCondition(&profile.Status.Conditions, "Ready", metav1.ConditionFalse, "ProbeBlocked", err.Error(), profile.Generation)
		profile.Status.RuntimeClassName = runtimeClassName
		profile.Status.Ready = false
		profile.Status.ObservedGeneration = profile.Generation
		_ = r.Status().Update(ctx, &profile)
		return ctrl.Result{RequeueAfter: 15 * time.Second}, nil
	}

	jobName := runtimeProbeJobName(profile.Name, profile.Generation)
	jobKey := types.NamespacedName{Name: jobName, Namespace: probeNamespace}
	var job batchv1.Job
	if err := r.Get(ctx, jobKey, &job); err != nil {
		if !apierrors.IsNotFound(err) {
			return ctrl.Result{}, err
		}
		ttlAfterFinished := int32(300)
		backoffLimit := int32(0)
		activeDeadline := int64(probeTimeout)
		job = batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:      jobName,
				Namespace: probeNamespace,
				Labels: map[string]string{
					"app.kubernetes.io/managed-by": "hearth",
					"hearth.io/runtime-profile":    profile.Name,
				},
			},
			Spec: batchv1.JobSpec{
				TTLSecondsAfterFinished: &ttlAfterFinished,
				BackoffLimit:            &backoffLimit,
				ActiveDeadlineSeconds:   &activeDeadline,
				Template: corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{
						Labels: map[string]string{
							"hearth.io/runtime-profile-probe": profile.Name,
						},
					},
					Spec: corev1.PodSpec{
						RestartPolicy:    corev1.RestartPolicyNever,
						RuntimeClassName: &runtimeClassName,
						Containers: []corev1.Container{{
							Name:            "probe",
							Image:           probeImage,
							ImagePullPolicy: corev1.PullIfNotPresent,
							Command:         []string{"sh", "-c", "echo runtime probe ok"},
						}},
					},
				},
			},
		}
		if err := r.Create(ctx, &job); err != nil {
			setCondition(&profile.Status.Conditions, "ProbeReady", metav1.ConditionFalse, "CreateFailed", err.Error(), profile.Generation)
			setCondition(&profile.Status.Conditions, "Ready", metav1.ConditionFalse, "ProbeBlocked", err.Error(), profile.Generation)
			profile.Status.RuntimeClassName = runtimeClassName
			profile.Status.Ready = false
			profile.Status.ObservedGeneration = profile.Generation
			_ = r.Status().Update(ctx, &profile)
			return ctrl.Result{}, err
		}
		setCondition(&profile.Status.Conditions, "ProbeReady", metav1.ConditionFalse, "Running", "runtime probe started", profile.Generation)
		setCondition(&profile.Status.Conditions, "Ready", metav1.ConditionFalse, "ProbeRunning", "runtime probe in progress", profile.Generation)
		profile.Status.RuntimeClassName = runtimeClassName
		profile.Status.Ready = false
		profile.Status.ObservedGeneration = profile.Generation
		profile.Status.LastProbeTime = metav1.Now()
		if err := r.Status().Update(ctx, &profile); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
	}

	profile.Status.RuntimeClassName = runtimeClassName
	profile.Status.ObservedGeneration = profile.Generation
	profile.Status.LastProbeTime = metav1.Now()

	switch {
	case job.Status.Succeeded > 0:
		setCondition(&profile.Status.Conditions, "RuntimeClassReady", metav1.ConditionTrue, "Available", "runtime class is available", profile.Generation)
		setCondition(&profile.Status.Conditions, "ProbeReady", metav1.ConditionTrue, "Succeeded", "runtime probe completed successfully", profile.Generation)
		setCondition(&profile.Status.Conditions, "Ready", metav1.ConditionTrue, "RuntimeReady", "runtime profile ready", profile.Generation)
		profile.Status.Ready = true
		if err := r.Status().Update(ctx, &profile); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, nil
	case job.Status.Failed > 0:
		setCondition(&profile.Status.Conditions, "ProbeReady", metav1.ConditionFalse, "Failed", "runtime probe failed", profile.Generation)
		setCondition(&profile.Status.Conditions, "Ready", metav1.ConditionFalse, "ProbeFailed", "runtime profile probe failed", profile.Generation)
		profile.Status.Ready = false
		if err := r.Status().Update(ctx, &profile); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: 20 * time.Second}, nil
	default:
		if !job.CreationTimestamp.IsZero() && time.Since(job.CreationTimestamp.Time) > time.Duration(probeTimeout+10)*time.Second {
			setCondition(&profile.Status.Conditions, "ProbeReady", metav1.ConditionFalse, "Timeout", "runtime probe timed out", profile.Generation)
			setCondition(&profile.Status.Conditions, "Ready", metav1.ConditionFalse, "ProbeTimeout", "runtime profile probe timed out", profile.Generation)
			profile.Status.Ready = false
			if err := r.Status().Update(ctx, &profile); err != nil {
				return ctrl.Result{}, err
			}
			return ctrl.Result{RequeueAfter: 20 * time.Second}, nil
		}
		setCondition(&profile.Status.Conditions, "ProbeReady", metav1.ConditionFalse, "Running", "runtime probe in progress", profile.Generation)
		setCondition(&profile.Status.Conditions, "Ready", metav1.ConditionFalse, "ProbeRunning", "runtime probe in progress", profile.Generation)
		profile.Status.Ready = false
		if err := r.Status().Update(ctx, &profile); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
	}
}

func (r *RuntimeProfileReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&hearthv1alpha1.RuntimeProfile{}).
		Complete(r)
}

func runtimeProbeJobName(profileName string, generation int64) string {
	base := fmt.Sprintf("runtime-probe-%s-%d", profileName, generation)
	if len(base) <= 63 {
		return base
	}
	sum := sha1.Sum([]byte(base))
	suffix := hex.EncodeToString(sum[:4])
	return fmt.Sprintf("runtime-probe-%s-%d", suffix, generation)
}
