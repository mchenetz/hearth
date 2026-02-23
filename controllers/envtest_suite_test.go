package controllers

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"
	"time"

	hearthv1alpha1 "github.com/mchenetz/hearth/api/v1alpha1"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
)

var (
	testEnv   *envtest.Environment
	k8sClient client.Client
	testCtx   context.Context
	cancel    context.CancelFunc
)

func TestMain(m *testing.M) {
	testCtx, cancel = context.WithCancel(context.Background())
	defer cancel()

	scheme := k8sruntime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = hearthv1alpha1.AddToScheme(scheme)

	_, thisFile, _, _ := goruntime.Caller(0)
	root := filepath.Clean(filepath.Join(filepath.Dir(thisFile), ".."))
	crdPath := filepath.Join(root, "config", "crd", "bases")
	testEnv = &envtest.Environment{CRDDirectoryPaths: []string{crdPath}}

	cfg, err := testEnv.Start()
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping envtest start: %v\n", err)
		os.Exit(0)
	}
	defer func() {
		_ = testEnv.Stop()
	}()

	cl, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to create envtest client: %v\n", err)
		os.Exit(1)
	}
	k8sClient = cl

	mgr, err := ctrl.NewManager(cfg, ctrl.Options{Scheme: scheme, Metrics: metricsserver.Options{BindAddress: "0"}, HealthProbeBindAddress: "0"})
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to create manager: %v\n", err)
		os.Exit(1)
	}
	if err := (&PolicySetReconciler{Client: mgr.GetClient(), Scheme: mgr.GetScheme()}).SetupWithManager(mgr); err != nil {
		fmt.Fprintf(os.Stderr, "failed to setup policyset reconciler: %v\n", err)
		os.Exit(1)
	}
	if err := (&ExecutionReconciler{Client: mgr.GetClient(), Scheme: mgr.GetScheme()}).SetupWithManager(mgr); err != nil {
		fmt.Fprintf(os.Stderr, "failed to setup execution reconciler: %v\n", err)
		os.Exit(1)
	}
	go func() {
		_ = mgr.Start(testCtx)
	}()
	time.Sleep(500 * time.Millisecond)

	os.Exit(m.Run())
}

func TestPolicySetCreatesNetworkPolicy(t *testing.T) {
	g := NewWithT(t)
	ctx := context.Background()
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "envtest-policy"}}
	g.Expect(k8sClient.Create(ctx, ns)).To(Succeed())

	ps := &hearthv1alpha1.PolicySet{
		ObjectMeta: metav1.ObjectMeta{Name: "ps1", Namespace: ns.Name},
		Spec: hearthv1alpha1.PolicySetSpec{
			DefaultDenyEgress:  true,
			AllowedEgressCIDRs: []string{"10.0.0.0/8"},
		},
	}
	g.Expect(k8sClient.Create(ctx, ps)).To(Succeed())

	np := &networkingv1.NetworkPolicy{}
	g.Eventually(func() error {
		return k8sClient.Get(ctx, types.NamespacedName{Name: "ps1-egress", Namespace: ns.Name}, np)
	}, 10*time.Second, 250*time.Millisecond).Should(Succeed())
	g.Expect(np.Spec.PolicyTypes).To(ContainElement(networkingv1.PolicyTypeEgress))
}

func TestExecutionPolicyDeniesPrivileged(t *testing.T) {
	g := NewWithT(t)
	ctx := context.Background()
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "envtest-exec-deny"}}
	g.Expect(k8sClient.Create(ctx, ns)).To(Succeed())

	ps := &hearthv1alpha1.PolicySet{
		ObjectMeta: metav1.ObjectMeta{Name: "strict", Namespace: ns.Name},
		Spec: hearthv1alpha1.PolicySetSpec{
			DenyPrivileged: true,
		},
	}
	g.Expect(k8sClient.Create(ctx, ps)).To(Succeed())

	exec := &hearthv1alpha1.Execution{
		ObjectMeta: metav1.ObjectMeta{Name: "bad-exec", Namespace: ns.Name},
		Spec: hearthv1alpha1.ExecutionSpec{
			Kind:      hearthv1alpha1.ExecutionKindService,
			Runtime:   hearthv1alpha1.RuntimeContainer,
			PolicyRef: "strict",
			Source: hearthv1alpha1.ExecutionSource{
				Image: "nginx:1.27",
			},
			Identity: hearthv1alpha1.IdentitySpec{ServiceAccountName: "default"},
			Security: hearthv1alpha1.ExecutionSecurity{Privileged: true},
		},
	}
	g.Expect(k8sClient.Create(ctx, exec)).To(Succeed())

	g.Eventually(func() string {
		var current hearthv1alpha1.Execution
		if err := k8sClient.Get(ctx, types.NamespacedName{Name: exec.Name, Namespace: exec.Namespace}, &current); err != nil {
			return ""
		}
		for _, c := range current.Status.Conditions {
			if c.Type == "Ready" {
				return string(c.Reason)
			}
		}
		return ""
	}, 10*time.Second, 250*time.Millisecond).Should(Equal("PolicyDenied"))
}
