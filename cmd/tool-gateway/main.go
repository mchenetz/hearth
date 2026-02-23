package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	hearthv1alpha1 "github.com/mchenetz/hearth/api/v1alpha1"
	"github.com/mchenetz/hearth/internal/toolplane"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type Server struct {
	Client    client.Client
	Quota     toolplane.QuotaStore
	Approvals toolplane.ApprovalProvider
	Auditor   toolplane.Auditor
	mu        sync.Mutex
	runUsage  map[string]usage
}

type usage struct {
	Tokens    int64
	CostCents int64
}

var (
	toolGatewayRequests = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "hearth_tool_gateway_requests_total",
			Help: "Total tool gateway requests by decision and tool.",
		},
		[]string{"decision", "namespace", "tool"},
	)
	toolGatewayLatency = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "hearth_tool_gateway_request_duration_seconds",
			Help:    "Tool gateway request duration by tool.",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"namespace", "tool"},
	)
)

func init() {
	prometheus.MustRegister(toolGatewayRequests, toolGatewayLatency)
}

func main() {
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		log.Fatal(err)
	}
	if err := hearthv1alpha1.AddToScheme(scheme); err != nil {
		log.Fatal(err)
	}

	cfg := ctrl.GetConfigOrDie()
	k8sClient, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		log.Fatal(err)
	}

	srv := &Server{
		Client:    k8sClient,
		Approvals: &toolplane.K8sApprovalProvider{Client: k8sClient},
		Auditor:   &toolplane.K8sAuditor{Client: k8sClient},
		runUsage:  map[string]usage{},
	}
	if strings.EqualFold(os.Getenv("TOOL_GATEWAY_QUOTA_BACKEND"), "k8s") {
		ns := os.Getenv("TOOL_GATEWAY_NAMESPACE")
		if ns == "" {
			ns = "hearth-system"
		}
		name := os.Getenv("TOOL_GATEWAY_QUOTA_CONFIGMAP")
		if name == "" {
			name = "hearth-tool-quota"
		}
		srv.Quota = &toolplane.K8sQuotaStore{
			Client:    k8sClient,
			Namespace: ns,
			Name:      name,
		}
	} else {
		srv.Quota = toolplane.NewMemoryQuotaStore()
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.Handle("/metrics", promhttp.Handler())
	mux.HandleFunc("/invoke/", srv.handleInvoke)

	addr := ":8090"
	if v := os.Getenv("TOOL_GATEWAY_BIND"); v != "" {
		addr = v
	}
	log.Printf("starting tool gateway on %s", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatal(err)
	}
}

func (s *Server) handleInvoke(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/invoke/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		http.Error(w, "expected path /invoke/{namespace}/{tool}", http.StatusBadRequest)
		return
	}
	ns, toolName := parts[0], parts[1]
	runRef := r.Header.Get("X-Hearth-Run")
	step := r.Header.Get("X-Hearth-Step")
	caller := r.Header.Get("X-Hearth-Caller")
	callerScopes := splitCSV(r.Header.Get("X-Hearth-Scopes"))

	audit := hearthv1alpha1.ToolCallAudit{ObjectMeta: metav1.ObjectMeta{GenerateName: "audit-", Namespace: ns}, Spec: hearthv1alpha1.ToolCallAuditSpec{
		ToolName: toolName, Namespace: ns, Caller: caller, RunRef: runRef, StepName: step,
	}}
	defer func() {
		audit.Spec.LatencyMillis = time.Since(start).Milliseconds()
		toolGatewayLatency.WithLabelValues(ns, toolName).Observe(time.Since(start).Seconds())
		decision := audit.Spec.Decision
		if decision == "" {
			decision = "error"
		}
		toolGatewayRequests.WithLabelValues(decision, ns, toolName).Inc()
		_ = s.Auditor.Write(context.Background(), audit)
	}()

	var tool hearthv1alpha1.Tool
	if err := s.Client.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: toolName}, &tool); err != nil {
		audit.Spec.Decision = "deny"
		audit.Spec.Reason = err.Error()
		http.Error(w, "tool not found", http.StatusNotFound)
		return
	}
	if tool.Spec.Endpoint == "" {
		audit.Spec.Decision = "deny"
		audit.Spec.Reason = "tool endpoint empty"
		http.Error(w, "tool endpoint is empty", http.StatusBadRequest)
		return
	}
	ps, err := toolplane.EnforcePolicy(r.Context(), s.Client, &tool, ns, callerScopes)
	if err != nil {
		audit.Spec.Decision = "deny"
		audit.Spec.Reason = err.Error()
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		audit.Spec.Decision = "deny"
		audit.Spec.Reason = err.Error()
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	defer r.Body.Close()
	audit.Spec.RequestHash = toolplane.HashBody(body)
	if ps != nil && runRef != "" {
		estimatedTokens := int64(len(body) / 4)
		if estimatedTokens < 1 {
			estimatedTokens = 1
		}
		estimatedCost := estimatedTokens / 100
		if estimatedCost < 1 {
			estimatedCost = 1
		}
		if !s.consumeRunBudget(runRef, estimatedTokens, estimatedCost, ps.Spec.Budgets.MaxTokens, ps.Spec.Budgets.MaxCostCents) {
			audit.Spec.Decision = "deny"
			audit.Spec.Reason = "budget exceeded"
			http.Error(w, "budget exceeded", http.StatusPaymentRequired)
			return
		}
	}

	if err := toolplane.ValidateInputSchema(tool.Spec.Schema.Input.Raw, body); err != nil {
		audit.Spec.Decision = "deny"
		audit.Spec.Reason = fmt.Sprintf("input schema validation failed: %v", err)
		http.Error(w, audit.Spec.Reason, http.StatusBadRequest)
		return
	}

	quotaKey := fmt.Sprintf("%s/%s/%s", ns, toolName, caller)
	if !s.Quota.Allow(quotaKey, tool.Spec.QuotaPerMinute, time.Now()) {
		audit.Spec.Decision = "deny"
		audit.Spec.Reason = "quota exceeded"
		http.Error(w, "quota exceeded", http.StatusTooManyRequests)
		return
	}

	requiresApproval := tool.Spec.Risk == hearthv1alpha1.RiskHigh
	if requiresApproval {
		approved, err := s.Approvals.IsApproved(r.Context(), ns, runRef, step, toolName)
		if err != nil {
			audit.Spec.Decision = "deny"
			audit.Spec.Reason = err.Error()
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if !approved {
			_ = s.Approvals.Request(r.Context(), ns, runRef, step, toolName, tool.Spec.PolicyRef, "risk=high")
			audit.Spec.Decision = "pending"
			audit.Spec.Reason = "approval required"
			http.Error(w, "approval required", http.StatusAccepted)
			return
		}
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, tool.Spec.Endpoint, bytes.NewBuffer(body))
	if err != nil {
		audit.Spec.Decision = "deny"
		audit.Spec.Reason = err.Error()
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	hc := &http.Client{Timeout: 15 * time.Second}
	resp, err := hc.Do(req)
	if err != nil {
		audit.Spec.Decision = "deny"
		audit.Spec.Reason = err.Error()
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if err := toolplane.ValidateInputSchema(tool.Spec.Schema.Output.Raw, respBody); err != nil {
		audit.Spec.Decision = "deny"
		audit.Spec.Reason = fmt.Sprintf("output schema validation failed: %v", err)
		http.Error(w, audit.Spec.Reason, http.StatusBadGateway)
		return
	}
	for k, vals := range resp.Header {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(respBody)
	audit.Spec.Decision = "allow"
	audit.Spec.ResponseCode = int32(resp.StatusCode)
}

func splitCSV(v string) []string {
	if v == "" {
		return nil
	}
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (s *Server) consumeRunBudget(runRef string, addTokens, addCost, maxTokens, maxCost int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.runUsage[runRef]
	nextTokens := u.Tokens + addTokens
	nextCost := u.CostCents + addCost
	if maxTokens > 0 && nextTokens > maxTokens {
		return false
	}
	if maxCost > 0 && nextCost > maxCost {
		return false
	}
	u.Tokens = nextTokens
	u.CostCents = nextCost
	s.runUsage[runRef] = u
	return true
}
