package controller

import (
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// accrueSavings is the "money shot": hourly cost * hours slept. Protect the math.
func TestAccrueSavings(t *testing.T) {
	r := &CostPolicyReconciler{}
	now := metav1.NewTime(time.Date(2026, 6, 13, 12, 0, 0, 0, time.UTC))

	cases := []struct {
		name        string
		sleepingAgo time.Duration
		monthlyCost float64
		want        float64 // dollars, within tolerance
	}{
		// $73/mo => $0.10/hr. Slept 10h => $1.00.
		{"ten hours at ten cents", 10 * time.Hour, 73.0, 1.00},
		// Never slept (no annotation parsed cleanly) handled separately below.
		{"one hour", 1 * time.Hour, 730.0, 1.00},
		{"zero cost", 5 * time.Hour, 0.0, 0.0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := &appsv1.Deployment{}
			d.Annotations = map[string]string{
				annSleepingSince: now.Add(-tc.sleepingAgo).Format(time.RFC3339),
			}
			got := r.accrueSavings(d, tc.monthlyCost, now)
			if diff := got - tc.want; diff < -0.001 || diff > 0.001 {
				t.Fatalf("accrueSavings = %.4f, want %.4f", got, tc.want)
			}
		})
	}
}

// A workload that isn't sleeping (no/invalid annotation) accrues nothing, and a
// future timestamp (clock skew) must not produce negative savings.
func TestAccrueSavingsEdgeCases(t *testing.T) {
	r := &CostPolicyReconciler{}
	now := metav1.Now()

	noAnn := &appsv1.Deployment{}
	if got := r.accrueSavings(noAnn, 100, now); got != 0 {
		t.Fatalf("no annotation: got %.4f, want 0", got)
	}

	future := &appsv1.Deployment{}
	future.Annotations = map[string]string{
		annSleepingSince: now.Add(2 * time.Hour).Format(time.RFC3339),
	}
	if got := r.accrueSavings(future, 100, now); got != 0 {
		t.Fatalf("future timestamp: got %.4f, want 0 (no negative savings)", got)
	}
}

// originalReplicas must return the stashed count so wake restores the right
// number, not always 1 (the guide's "restore correctly" requirement).
func TestOriginalReplicasRestore(t *testing.T) {
	d := &appsv1.Deployment{}
	d.Annotations = map[string]string{annOriginalReplicas: "3"}
	zero := int32(0)
	d.Spec.Replicas = &zero // currently scaled to zero

	if got := originalReplicas(d); got != 3 {
		t.Fatalf("originalReplicas = %d, want 3", got)
	}
}
