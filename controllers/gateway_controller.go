package controllers

import (
	context "context"
	"fmt"
	"os"
	"time"

	hearthv1alpha1 "github.com/mchenetz/hearth/api/v1alpha1"
	"github.com/mchenetz/hearth/internal/observability"
	"go.opentelemetry.io/otel"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

type GatewayReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=hearth.io,resources=gateways,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=hearth.io,resources=gateways/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=core,resources=services,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=networking.k8s.io,resources=ingresses,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=gateway.networking.k8s.io,resources=gateways;httproutes,verbs=get;list;watch;create;update;patch;delete
func (r *GatewayReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	start := time.Now()
	ctx, span := otel.Tracer("hearth/gateway-controller").Start(ctx, "ReconcileGateway")
	defer span.End()
	var reconcileErr error
	defer func() { observability.ObserveReconcile("gateway", start, reconcileErr) }()

	var gw hearthv1alpha1.Gateway
	if err := r.Get(ctx, req.NamespacedName, &gw); err != nil {
		reconcileErr = client.IgnoreNotFound(err)
		return ctrl.Result{}, reconcileErr
	}

	targetPort := gw.Spec.TargetRef.Port
	if targetPort == 0 {
		targetPort = 80
	}
	proxySvc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: gw.Name, Namespace: gw.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, proxySvc, func() error {
		proxySvc.Spec.Selector = map[string]string{"app.kubernetes.io/name": gw.Spec.TargetRef.Name}
		proxySvc.Spec.Ports = []corev1.ServicePort{{
			Name:       "http",
			Port:       80,
			TargetPort: intstr.FromInt32(targetPort),
		}}
		if gw.Spec.Exposure == hearthv1alpha1.ExposurePublic {
			proxySvc.Spec.Type = corev1.ServiceTypeLoadBalancer
		} else {
			proxySvc.Spec.Type = corev1.ServiceTypeClusterIP
		}
		return controllerutil.SetControllerReference(&gw, proxySvc, r.Scheme)
	})
	if err != nil {
		reconcileErr = err
		return ctrl.Result{}, err
	}

	if os.Getenv("HEARTH_GATEWAY_API") == "1" {
		if err := r.reconcileGatewayAPIResources(ctx, &gw); err != nil {
			reconcileErr = err
			return ctrl.Result{}, err
		}
	}

	ing := &networkingv1.Ingress{ObjectMeta: metav1.ObjectMeta{Name: gw.Name, Namespace: gw.Namespace}}
	_, err = controllerutil.CreateOrUpdate(ctx, r.Client, ing, func() error {
		ing.Spec.Rules = []networkingv1.IngressRule{}
		for _, route := range gw.Spec.Routes {
			path := route.Path
			if path == "" {
				path = "/"
			}
			ing.Spec.Rules = append(ing.Spec.Rules, networkingv1.IngressRule{
				Host: route.Host,
				IngressRuleValue: networkingv1.IngressRuleValue{
					HTTP: &networkingv1.HTTPIngressRuleValue{Paths: []networkingv1.HTTPIngressPath{{
						Path:     path,
						PathType: func() *networkingv1.PathType { v := networkingv1.PathTypePrefix; return &v }(),
						Backend: networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{
							Name: gw.Name,
							Port: networkingv1.ServiceBackendPort{Number: 80},
						}},
					}}},
				},
			})
		}
		if ing.Annotations == nil {
			ing.Annotations = map[string]string{}
		}
		if gw.Spec.Authn != "" {
			ing.Annotations["hearth.io/authn"] = gw.Spec.Authn
		}
		if gw.Spec.RateLimitRPS > 0 {
			ing.Annotations["hearth.io/rate-limit-rps"] = fmt.Sprintf("%d", gw.Spec.RateLimitRPS)
		}
		return controllerutil.SetControllerReference(&gw, ing, r.Scheme)
	})
	if err != nil {
		reconcileErr = err
		return ctrl.Result{}, err
	}

	gw.Status.ObservedGeneration = gw.Generation
	gw.Status.Address = fmt.Sprintf("%s.%s.svc.cluster.local", gw.Name, gw.Namespace)
	setCondition(&gw.Status.Conditions, "Ready", metav1.ConditionTrue, "Reconciled", "gateway resources ready", gw.Generation)
	if err := r.Status().Update(ctx, &gw); err != nil {
		reconcileErr = err
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

func (r *GatewayReconciler) reconcileGatewayAPIResources(ctx context.Context, gw *hearthv1alpha1.Gateway) error {
	gatewayClass := os.Getenv("HEARTH_GATEWAY_CLASS")
	if gatewayClass == "" {
		gatewayClass = "hearth"
	}
	listenerHostname := ""
	if len(gw.Spec.Routes) > 0 {
		listenerHostname = gw.Spec.Routes[0].Host
	}

	gwObj := &unstructured.Unstructured{}
	gwObj.SetGroupVersionKind(schema.GroupVersionKind{
		Group:   "gateway.networking.k8s.io",
		Version: "v1",
		Kind:    "Gateway",
	})
	gwObj.SetName(gw.Name)
	gwObj.SetNamespace(gw.Namespace)
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, gwObj, func() error {
		listener := map[string]interface{}{
			"name":     "http",
			"protocol": "HTTP",
			"port":     int64(80),
			"allowedRoutes": map[string]interface{}{
				"namespaces": map[string]interface{}{
					"from": "Same",
				},
			},
		}
		if listenerHostname != "" {
			listener["hostname"] = listenerHostname
		}
		if err := unstructured.SetNestedField(gwObj.Object, gatewayClass, "spec", "gatewayClassName"); err != nil {
			return err
		}
		if err := unstructured.SetNestedSlice(gwObj.Object, []interface{}{listener}, "spec", "listeners"); err != nil {
			return err
		}
		return controllerutil.SetControllerReference(gw, gwObj, r.Scheme)
	})
	if err != nil {
		return err
	}

	routeObj := &unstructured.Unstructured{}
	routeObj.SetGroupVersionKind(schema.GroupVersionKind{
		Group:   "gateway.networking.k8s.io",
		Version: "v1",
		Kind:    "HTTPRoute",
	})
	routeObj.SetName(gw.Name)
	routeObj.SetNamespace(gw.Namespace)
	_, err = controllerutil.CreateOrUpdate(ctx, r.Client, routeObj, func() error {
		parentRefs := []interface{}{
			map[string]interface{}{"name": gw.Name},
		}
		if err := unstructured.SetNestedSlice(routeObj.Object, parentRefs, "spec", "parentRefs"); err != nil {
			return err
		}

		rules := make([]interface{}, 0, len(gw.Spec.Routes))
		for _, rt := range gw.Spec.Routes {
			path := rt.Path
			if path == "" {
				path = "/"
			}
			match := map[string]interface{}{
				"path": map[string]interface{}{
					"type":  "PathPrefix",
					"value": path,
				},
			}
			if rt.Host != "" {
				if err := unstructured.SetNestedStringSlice(routeObj.Object, []string{rt.Host}, "spec", "hostnames"); err != nil {
					return err
				}
			}
			rule := map[string]interface{}{
				"matches": []interface{}{match},
				"backendRefs": []interface{}{
					map[string]interface{}{
						"name": gw.Name,
						"port": int64(80),
					},
				},
			}
			rules = append(rules, rule)
		}
		if len(rules) == 0 {
			rules = append(rules, map[string]interface{}{
				"matches": []interface{}{
					map[string]interface{}{
						"path": map[string]interface{}{"type": "PathPrefix", "value": "/"},
					},
				},
				"backendRefs": []interface{}{
					map[string]interface{}{"name": gw.Name, "port": int64(80)},
				},
			})
		}
		if err := unstructured.SetNestedSlice(routeObj.Object, rules, "spec", "rules"); err != nil {
			return err
		}
		return controllerutil.SetControllerReference(gw, routeObj, r.Scheme)
	})
	return err
}

func (r *GatewayReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&hearthv1alpha1.Gateway{}).
		Owns(&corev1.Service{}).
		Owns(&networkingv1.Ingress{}).
		Owns(&appsv1.Deployment{}).
		Complete(r)
}
