package controllers

import (
	"testing"

	hearthv1alpha1 "github.com/mchenetz/hearth/api/v1alpha1"
)

func TestValidatePolicyCompatibility_DenyPrivileged(t *testing.T) {
	err := validatePolicyCompatibility(
		hearthv1alpha1.ExecutionSpec{Security: hearthv1alpha1.ExecutionSecurity{Privileged: true}},
		&hearthv1alpha1.PolicySet{Spec: hearthv1alpha1.PolicySetSpec{DenyPrivileged: true}},
	)
	if err == nil {
		t.Fatalf("expected privileged execution to be denied")
	}
}

func TestValidatePolicyCompatibility_ScopeMismatch(t *testing.T) {
	err := validatePolicyCompatibility(
		hearthv1alpha1.ExecutionSpec{Identity: hearthv1alpha1.IdentitySpec{Scopes: []string{"write:prod"}}},
		&hearthv1alpha1.PolicySet{Spec: hearthv1alpha1.PolicySetSpec{AllowedToolScopes: []string{"read:prod"}}},
	)
	if err == nil {
		t.Fatalf("expected scope mismatch to be denied")
	}
}

func TestValidatePolicyCompatibility_EgressAllowed(t *testing.T) {
	err := validatePolicyCompatibility(
		hearthv1alpha1.ExecutionSpec{Egress: []hearthv1alpha1.EgressRule{{CIDR: "10.1.0.0/16"}}},
		&hearthv1alpha1.PolicySet{Spec: hearthv1alpha1.PolicySetSpec{
			DefaultDenyEgress:  true,
			AllowedEgressCIDRs: []string{"10.0.0.0/8"},
		}},
	)
	if err != nil {
		t.Fatalf("expected egress to be allowed, got: %v", err)
	}
}
