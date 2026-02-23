package toolplane

import (
	bytes "bytes"
	context "context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	hearthv1alpha1 "github.com/mchenetz/hearth/api/v1alpha1"
	jsonschema "github.com/santhosh-tekuri/jsonschema/v5"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type QuotaStore interface {
	Allow(key string, limit int64, now time.Time) bool
}

type ApprovalProvider interface {
	IsApproved(ctx context.Context, namespace, runRef, stepName, toolName string) (bool, error)
	Request(ctx context.Context, namespace, runRef, stepName, toolName, policyRef, reason string) error
}

type Auditor interface {
	Write(ctx context.Context, audit hearthv1alpha1.ToolCallAudit) error
}

type MemoryQuotaStore struct {
	window map[string]quotaWindow
}

type K8sQuotaStore struct {
	Client    client.Client
	Namespace string
	Name      string
}

type quotaWindow struct {
	Minute int64
	Count  int64
}

func NewMemoryQuotaStore() *MemoryQuotaStore {
	return &MemoryQuotaStore{window: map[string]quotaWindow{}}
}

func (m *MemoryQuotaStore) Allow(key string, limit int64, now time.Time) bool {
	if limit <= 0 {
		return true
	}
	minute := now.Unix() / 60
	w := m.window[key]
	if w.Minute != minute {
		w.Minute = minute
		w.Count = 0
	}
	if w.Count >= limit {
		m.window[key] = w
		return false
	}
	w.Count++
	m.window[key] = w
	return true
}

func (k *K8sQuotaStore) Allow(key string, limit int64, now time.Time) bool {
	if limit <= 0 {
		return true
	}
	if k.Client == nil || k.Namespace == "" || k.Name == "" {
		return false
	}
	cmKey := types.NamespacedName{Namespace: k.Namespace, Name: k.Name}
	minute := now.Unix() / 60
	storageKey := fmt.Sprintf("%d|%s", minute, key)
	ctx := context.Background()

	for i := 0; i < 5; i++ {
		var cm corev1.ConfigMap
		if err := k.Client.Get(ctx, cmKey, &cm); err != nil {
			cm = corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Name: k.Name, Namespace: k.Namespace},
				Data:       map[string]string{},
			}
			if createErr := k.Client.Create(ctx, &cm); createErr != nil {
				continue
			}
		}
		if cm.Data == nil {
			cm.Data = map[string]string{}
		}
		current := int64(0)
		if raw, ok := cm.Data[storageKey]; ok {
			if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil {
				current = parsed
			}
		}
		if current >= limit {
			return false
		}
		cm.Data[storageKey] = strconv.FormatInt(current+1, 10)
		if err := k.Client.Update(ctx, &cm); err == nil {
			return true
		}
	}
	return false
}

type K8sApprovalProvider struct {
	Client client.Client
}

func (p *K8sApprovalProvider) IsApproved(ctx context.Context, namespace, runRef, stepName, toolName string) (bool, error) {
	var list hearthv1alpha1.ApprovalRequestList
	if err := p.Client.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return false, err
	}
	for _, item := range list.Items {
		if item.Spec.RunRef == runRef && item.Spec.StepName == stepName && item.Spec.ToolName == toolName {
			return item.Status.State == hearthv1alpha1.ApprovalApproved, nil
		}
	}
	return false, nil
}

func (p *K8sApprovalProvider) Request(ctx context.Context, namespace, runRef, stepName, toolName, policyRef, reason string) error {
	var list hearthv1alpha1.ApprovalRequestList
	if err := p.Client.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return err
	}
	for _, item := range list.Items {
		if item.Spec.RunRef == runRef && item.Spec.StepName == stepName && item.Spec.ToolName == toolName {
			return nil
		}
	}
	ar := hearthv1alpha1.ApprovalRequest{
		ObjectMeta: metav1.ObjectMeta{GenerateName: "approval-", Namespace: namespace},
		Spec:       hearthv1alpha1.ApprovalRequestSpec{RunRef: runRef, StepName: stepName, ToolName: toolName, PolicyRef: policyRef, Reason: reason},
	}
	return p.Client.Create(ctx, &ar)
}

type K8sAuditor struct {
	Client client.Client
}

func (a *K8sAuditor) Write(ctx context.Context, audit hearthv1alpha1.ToolCallAudit) error {
	if audit.Name == "" {
		audit.Name = fmt.Sprintf("audit-%d", time.Now().UnixNano())
	}
	return a.Client.Create(ctx, &audit)
}

func ValidateInputSchema(schemaRaw, payload []byte) error {
	if len(schemaRaw) == 0 {
		return nil
	}
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource("schema.json", bytes.NewReader(schemaRaw)); err != nil {
		return err
	}
	schema, err := compiler.Compile("schema.json")
	if err != nil {
		return err
	}
	var doc any
	if err := json.Unmarshal(payload, &doc); err != nil {
		return err
	}
	return schema.Validate(doc)
}

func HashBody(body []byte) string {
	h := sha256.Sum256(body)
	return hex.EncodeToString(h[:])
}

func EnforcePolicy(ctx context.Context, c client.Client, tool *hearthv1alpha1.Tool, namespace string, callerScopes []string) (*hearthv1alpha1.PolicySet, error) {
	if tool.Spec.PolicyRef == "" {
		return nil, nil
	}
	var ps hearthv1alpha1.PolicySet
	if err := c.Get(ctx, types.NamespacedName{Namespace: namespace, Name: tool.Spec.PolicyRef}, &ps); err != nil {
		return nil, err
	}
	if len(ps.Spec.AllowedToolScopes) > 0 {
		allowed := map[string]struct{}{}
		for _, s := range ps.Spec.AllowedToolScopes {
			allowed[s] = struct{}{}
		}
		for _, s := range callerScopes {
			if _, ok := allowed[s]; !ok {
				return nil, fmt.Errorf("scope %q is not allowed for tool", s)
			}
		}
	}
	return &ps, nil
}
