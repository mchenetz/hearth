package controllers

import (
	context "context"
	"encoding/json"
	"fmt"
	"time"

	hearthv1alpha1 "github.com/mchenetz/hearth/api/v1alpha1"
	"github.com/mchenetz/hearth/internal/observability"
	"go.opentelemetry.io/otel"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

type PolicySetReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=hearth.io,resources=policysets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=hearth.io,resources=policysets/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=networking.k8s.io,resources=networkpolicies,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=roles;rolebindings,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=configmaps,verbs=get;list;watch;create;update;patch;delete

func (r *PolicySetReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	start := time.Now()
	ctx, span := otel.Tracer("hearth/policyset-controller").Start(ctx, "ReconcilePolicySet")
	defer span.End()
	var reconcileErr error
	defer func() { observability.ObserveReconcile("policyset", start, reconcileErr) }()

	var ps hearthv1alpha1.PolicySet
	if err := r.Get(ctx, req.NamespacedName, &ps); err != nil {
		reconcileErr = client.IgnoreNotFound(err)
		return ctrl.Result{}, reconcileErr
	}

	if ps.Spec.DefaultDenyEgress {
		if err := r.reconcileDefaultDenyEgress(ctx, &ps); err != nil {
			setCondition(&ps.Status.Conditions, "Ready", metav1.ConditionFalse, "CompileFailed", err.Error(), ps.Generation)
			_ = r.Status().Update(ctx, &ps)
			reconcileErr = err
			return ctrl.Result{}, err
		}
	}
	if err := r.reconcileIngressPolicy(ctx, &ps); err != nil {
		setCondition(&ps.Status.Conditions, "Ready", metav1.ConditionFalse, "CompileFailed", err.Error(), ps.Generation)
		_ = r.Status().Update(ctx, &ps)
		reconcileErr = err
		return ctrl.Result{}, err
	}
	if err := r.reconcileRuntimeBudgetConfig(ctx, &ps); err != nil {
		setCondition(&ps.Status.Conditions, "Ready", metav1.ConditionFalse, "CompileFailed", err.Error(), ps.Generation)
		_ = r.Status().Update(ctx, &ps)
		reconcileErr = err
		return ctrl.Result{}, err
	}
	if err := r.reconcilePolicyReaderRole(ctx, &ps); err != nil {
		setCondition(&ps.Status.Conditions, "Ready", metav1.ConditionFalse, "CompileFailed", err.Error(), ps.Generation)
		_ = r.Status().Update(ctx, &ps)
		reconcileErr = err
		return ctrl.Result{}, err
	}

	ps.Status.Compiled = true
	ps.Status.ObservedGeneration = ps.Generation
	setCondition(&ps.Status.Conditions, "Ready", metav1.ConditionTrue, "Compiled", "policy resources compiled", ps.Generation)
	if err := r.Status().Update(ctx, &ps); err != nil {
		reconcileErr = err
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

func (r *PolicySetReconciler) reconcileDefaultDenyEgress(ctx context.Context, ps *hearthv1alpha1.PolicySet) error {
	np := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("%s-egress", ps.Name), Namespace: ps.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, np, func() error {
		np.Spec.PodSelector = metav1.LabelSelector{}
		np.Spec.PolicyTypes = []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}
		np.Spec.Egress = []networkingv1.NetworkPolicyEgressRule{}
		for _, cidr := range ps.Spec.AllowedEgressCIDRs {
			np.Spec.Egress = append(np.Spec.Egress, networkingv1.NetworkPolicyEgressRule{
				To: []networkingv1.NetworkPolicyPeer{{
					IPBlock: &networkingv1.IPBlock{CIDR: cidr},
				}},
			})
		}
		return controllerutil.SetControllerReference(ps, np, r.Scheme)
	})
	return err
}

func (r *PolicySetReconciler) reconcilePolicyReaderRole(ctx context.Context, ps *hearthv1alpha1.PolicySet) error {
	role := &rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("%s-reader", ps.Name), Namespace: ps.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, role, func() error {
		role.Rules = []rbacv1.PolicyRule{{
			APIGroups: []string{"hearth.io"},
			Resources: []string{"policysets"},
			Verbs:     []string{"get", "list", "watch"},
		}}
		return controllerutil.SetControllerReference(ps, role, r.Scheme)
	})
	if err != nil {
		return err
	}

	rb := &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("%s-reader", ps.Name), Namespace: ps.Namespace}}
	_, err = controllerutil.CreateOrUpdate(ctx, r.Client, rb, func() error {
		rb.RoleRef = rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "Role", Name: role.Name}
		rb.Subjects = []rbacv1.Subject{{
			Kind:      rbacv1.ServiceAccountKind,
			Name:      "default",
			Namespace: ps.Namespace,
		}}
		return controllerutil.SetControllerReference(ps, rb, r.Scheme)
	})
	return err
}

func (r *PolicySetReconciler) reconcileIngressPolicy(ctx context.Context, ps *hearthv1alpha1.PolicySet) error {
	np := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("%s-ingress", ps.Name), Namespace: ps.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, np, func() error {
		np.Spec.PodSelector = metav1.LabelSelector{}
		np.Spec.PolicyTypes = []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}
		np.Spec.Ingress = []networkingv1.NetworkPolicyIngressRule{}
		for _, cidr := range ps.Spec.AllowedIngressFrom {
			np.Spec.Ingress = append(np.Spec.Ingress, networkingv1.NetworkPolicyIngressRule{
				From: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: cidr}}},
			})
		}
		return controllerutil.SetControllerReference(ps, np, r.Scheme)
	})
	return err
}

func (r *PolicySetReconciler) reconcileRuntimeBudgetConfig(ctx context.Context, ps *hearthv1alpha1.PolicySet) error {
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("%s-compiled", ps.Name), Namespace: ps.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, cm, func() error {
		payload, marshalErr := json.Marshal(ps.Spec)
		if marshalErr != nil {
			return marshalErr
		}
		cm.Data = map[string]string{
			"policy.json":        string(payload),
			"sandbox":            string(ps.Spec.ForceSandbox),
			"denyPrivileged":     fmt.Sprintf("%t", ps.Spec.DenyPrivileged),
			"maxTokens":          fmt.Sprintf("%d", ps.Spec.Budgets.MaxTokens),
			"maxCostCents":       fmt.Sprintf("%d", ps.Spec.Budgets.MaxCostCents),
			"maxDurationSeconds": fmt.Sprintf("%d", ps.Spec.Budgets.MaxDurationSeconds),
		}
		return controllerutil.SetControllerReference(ps, cm, r.Scheme)
	})
	return err
}

func (r *PolicySetReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&hearthv1alpha1.PolicySet{}).
		Owns(&networkingv1.NetworkPolicy{}).
		Owns(&corev1.ConfigMap{}).
		Owns(&rbacv1.Role{}).
		Owns(&rbacv1.RoleBinding{}).
		Complete(r)
}

var _ = corev1.NamespaceDefault
