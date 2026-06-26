package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// CostPolicySpec defines the desired state of CostPolicy — the cost-aware
// scaling policy that the finops-controller enforces.
type CostPolicySpec struct {
	// Selector picks which Deployments this policy manages. Typically
	// matchLabels: {finops.io/managed: "true"}.
	Selector metav1.LabelSelector `json:"selector"`

	// IdleAfter is how long a workload must see zero requests before it is
	// considered idle and a candidate for scale-to-zero. e.g. "30m".
	// +kubebuilder:default="30m"
	IdleAfter metav1.Duration `json:"idleAfter"`

	// MinMonthlyCost is the projected $/month below which a workload is too
	// cheap to bother managing. Stored as a string so "1.00" is unambiguous.
	// +kubebuilder:default="1.00"
	MinMonthlyCost string `json:"minMonthlyCost"`

	// Cooldown is the anti-flap window: the controller will not act on a
	// workload again within this duration of its last action. e.g. "10m".
	// +kubebuilder:default="10m"
	Cooldown metav1.Duration `json:"cooldown"`

	// NamespaceBudget is the projected $/month per namespace. A breach emits
	// a BudgetExceeded event. Stored as a string for the same reason as cost.
	// +kubebuilder:default="5.00"
	NamespaceBudget string `json:"namespaceBudget"`

	// Wake names the wake-on-demand strategy. Currently only "keda-http".
	// +kubebuilder:validation:Enum=keda-http
	// +kubebuilder:default="keda-http"
	Wake string `json:"wake"`
}

// ManagedWorkload is the per-workload status the controller tracks so the
// reconcile loop is stateless across restarts (state lives on the object).
type ManagedWorkload struct {
	Namespace        string       `json:"namespace"`
	Name             string       `json:"name"`
	MonthlyCost      string       `json:"monthlyCost,omitempty"`
	RequestsInWindow int64        `json:"requestsInWindow"`
	ScaledToZero     bool         `json:"scaledToZero"`
	OriginalReplicas int32        `json:"originalReplicas,omitempty"`
	LastActedAt      *metav1.Time `json:"lastActedAt,omitempty"`
}

// CostPolicyStatus is the observed state: what the controller is managing,
// the running savings total, and per-namespace projected cost.
type CostPolicyStatus struct {
	ManagedWorkloads []ManagedWorkload `json:"managedWorkloads,omitempty"`
	NamespaceCost    map[string]string `json:"namespaceCost,omitempty"`
	EstimatedSavings string            `json:"estimatedSavings,omitempty"`
	LastReconcile    *metav1.Time      `json:"lastReconcile,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Managed",type=integer,JSONPath=`.status.managedWorkloads`,description="Workloads under management"
// +kubebuilder:printcolumn:name="Savings",type=string,JSONPath=`.status.estimatedSavings`,description="Estimated $ saved so far"
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// CostPolicy is the Schema for the costpolicies API.
type CostPolicy struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   CostPolicySpec   `json:"spec,omitempty"`
	Status CostPolicyStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// CostPolicyList contains a list of CostPolicy.
type CostPolicyList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []CostPolicy `json:"items"`
}

func init() {
	SchemeBuilder.Register(&CostPolicy{}, &CostPolicyList{})
}
