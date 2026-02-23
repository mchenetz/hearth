package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	hearthv1alpha1 "github.com/mchenetz/hearth/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func main() {
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = hearthv1alpha1.AddToScheme(scheme)
	cfg := ctrl.GetConfigOrDie()
	k8s, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("/trigger/webhook/", func(w http.ResponseWriter, r *http.Request) { handleWebhookTrigger(w, r, k8s) })
	mux.HandleFunc("/trigger/event/", func(w http.ResponseWriter, r *http.Request) { handleEventTrigger(w, r, k8s) })
	mux.HandleFunc("/approvals", func(w http.ResponseWriter, r *http.Request) { handleApprovals(w, r, k8s) })
	mux.HandleFunc("/approvals/queue", func(w http.ResponseWriter, r *http.Request) { handleApprovalQueue(w, r, k8s) })
	mux.HandleFunc("/approvals/", func(w http.ResponseWriter, r *http.Request) { handleApprovalAction(w, r, k8s) })

	addr := ":8091"
	if v := os.Getenv("FLOW_GATEWAY_BIND"); v != "" {
		addr = v
	}
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	log.Printf("flow gateway listening on %s", addr)
	log.Fatal(srv.ListenAndServe())
}

func handleWebhookTrigger(w http.ResponseWriter, r *http.Request, k8s client.Client) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/trigger/webhook/"), "/")
	if len(parts) != 2 {
		http.Error(w, "expected /trigger/webhook/{namespace}/{taskgraph}", http.StatusBadRequest)
		return
	}
	ns, name := parts[0], parts[1]
	var flow hearthv1alpha1.Flow
	if err := k8s.Get(r.Context(), types.NamespacedName{Namespace: ns, Name: name}, &flow); err == nil {
		if flow.Spec.Trigger.Type != hearthv1alpha1.TriggerWebhook {
			http.Error(w, "flow is not webhook-triggered", http.StatusBadRequest)
			return
		}
		if flow.Spec.Trigger.WebhookAuthRef != "" {
			var sec corev1.Secret
			if err := k8s.Get(r.Context(), types.NamespacedName{Namespace: ns, Name: flow.Spec.Trigger.WebhookAuthRef}, &sec); err != nil {
				http.Error(w, "webhook auth secret not found", http.StatusForbidden)
				return
			}
			expected := string(sec.Data["token"])
			if expected == "" || r.Header.Get("X-Hearth-Token") != expected {
				http.Error(w, "invalid webhook token", http.StatusUnauthorized)
				return
			}
		}
		run := hearthv1alpha1.FlowRun{
			ObjectMeta: metav1.ObjectMeta{GenerateName: fmt.Sprintf("%s-webhook-", flow.Name), Namespace: ns, Labels: map[string]string{"hearth.io/flow": flow.Name}},
			Spec:       hearthv1alpha1.FlowRunSpec{FlowRef: flow.Name, IdempotencyKey: fmt.Sprintf("webhook-%d", time.Now().UnixNano())},
		}
		if err := k8s.Create(r.Context(), &run); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(run.Name))
		return
	}

	var tg hearthv1alpha1.TaskGraph
	if err := k8s.Get(r.Context(), types.NamespacedName{Namespace: ns, Name: name}, &tg); err != nil {
		http.Error(w, "flow/taskgraph not found", http.StatusNotFound)
		return
	}
	if tg.Spec.Trigger.Type != hearthv1alpha1.TriggerWebhook {
		http.Error(w, "taskgraph is not webhook-triggered", http.StatusBadRequest)
		return
	}
	if tg.Spec.Trigger.WebhookAuthRef != "" {
		var sec corev1.Secret
		if err := k8s.Get(r.Context(), types.NamespacedName{Namespace: ns, Name: tg.Spec.Trigger.WebhookAuthRef}, &sec); err != nil {
			http.Error(w, "webhook auth secret not found", http.StatusForbidden)
			return
		}
		expected := string(sec.Data["token"])
		if expected == "" || r.Header.Get("X-Hearth-Token") != expected {
			http.Error(w, "invalid webhook token", http.StatusUnauthorized)
			return
		}
	}
	run := hearthv1alpha1.TaskGraphRun{
		ObjectMeta: metav1.ObjectMeta{GenerateName: fmt.Sprintf("%s-webhook-", tg.Name), Namespace: ns, Labels: map[string]string{"hearth.io/taskgraph": tg.Name}},
		Spec:       hearthv1alpha1.TaskGraphRunSpec{TaskGraphRef: tg.Name, IdempotencyKey: fmt.Sprintf("webhook-%d", time.Now().UnixNano())},
	}
	if err := k8s.Create(r.Context(), &run); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write([]byte(run.Name))
}

func handleEventTrigger(w http.ResponseWriter, r *http.Request, k8s client.Client) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/trigger/event/"), "/")
	if len(parts) != 2 {
		http.Error(w, "expected /trigger/event/{namespace}/{eventType}", http.StatusBadRequest)
		return
	}
	ns, eventType := parts[0], parts[1]
	payload, _ := io.ReadAll(r.Body)
	evt := hearthv1alpha1.EventRecord{
		ObjectMeta: metav1.ObjectMeta{GenerateName: "event-", Namespace: ns},
		Spec:       hearthv1alpha1.EventRecordSpec{Type: eventType, Source: "flow-gateway", Payload: string(payload)},
	}
	if err := k8s.Create(r.Context(), &evt); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write([]byte(evt.Name))
}

func handleApprovals(w http.ResponseWriter, r *http.Request, k8s client.Client) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	ns := r.URL.Query().Get("namespace")
	if ns == "" {
		ns = "default"
	}
	var list hearthv1alpha1.ApprovalRequestList
	if err := k8s.List(r.Context(), &list, client.InNamespace(ns)); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	pending := make([]hearthv1alpha1.ApprovalRequest, 0)
	for _, item := range list.Items {
		if item.Status.State == hearthv1alpha1.ApprovalPending || item.Status.State == "" {
			pending = append(pending, item)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(pending)
}

func handleApprovalQueue(w http.ResponseWriter, r *http.Request, k8s client.Client) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	ns := r.URL.Query().Get("namespace")
	if ns == "" {
		ns = "default"
	}
	var list hearthv1alpha1.ApprovalRequestList
	if err := k8s.List(r.Context(), &list, client.InNamespace(ns)); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	stateFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("state")))
	toolFilter := strings.TrimSpace(r.URL.Query().Get("tool"))
	runFilter := strings.TrimSpace(r.URL.Query().Get("runRef"))
	sortBy := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("sort")))
	if sortBy == "" {
		sortBy = "created_desc"
	}
	limit := 50
	if v := strings.TrimSpace(r.URL.Query().Get("limit")); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 && parsed <= 500 {
			limit = parsed
		}
	}
	offset := 0
	if v := strings.TrimSpace(r.URL.Query().Get("offset")); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed >= 0 {
			offset = parsed
		}
	}
	filtered := make([]hearthv1alpha1.ApprovalRequest, 0, len(list.Items))
	for _, item := range list.Items {
		state := item.Status.State
		if state == "" {
			state = hearthv1alpha1.ApprovalPending
		}
		if stateFilter != "" && stateFilter != "all" && strings.ToLower(string(state)) != stateFilter {
			continue
		}
		if toolFilter != "" && item.Spec.ToolName != toolFilter {
			continue
		}
		if runFilter != "" && item.Spec.RunRef != runFilter {
			continue
		}
		filtered = append(filtered, item)
	}
	sort.Slice(filtered, func(i, j int) bool {
		left := filtered[i].CreationTimestamp.Time
		right := filtered[j].CreationTimestamp.Time
		switch sortBy {
		case "created_asc":
			return left.Before(right)
		default:
			return left.After(right)
		}
	})
	total := len(filtered)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	page := filtered[offset:end]
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"items":  page,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
}

func handleApprovalAction(w http.ResponseWriter, r *http.Request, k8s client.Client) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/approvals/"), "/")
	if len(parts) != 3 {
		http.Error(w, "expected /approvals/{namespace}/{name}/{approve|reject}", http.StatusBadRequest)
		return
	}
	ns, name, action := parts[0], parts[1], parts[2]
	var ar hearthv1alpha1.ApprovalRequest
	if err := k8s.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: name}, &ar); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if action == "approve" {
		ar.Status.State = hearthv1alpha1.ApprovalApproved
	} else if action == "reject" {
		ar.Status.State = hearthv1alpha1.ApprovalRejected
	} else {
		http.Error(w, "action must be approve or reject", http.StatusBadRequest)
		return
	}
	now := metav1.Now()
	ar.Status.ReviewedAt = &now
	ar.Status.Approver = r.Header.Get("X-Approver")
	ar.Status.Comment = r.URL.Query().Get("comment")
	if err := k8s.Status().Update(context.Background(), &ar); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_, _ = w.Write([]byte(string(ar.Status.State)))
}
