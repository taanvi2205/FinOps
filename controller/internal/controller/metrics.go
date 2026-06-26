package controller

import (
	"github.com/prometheus/client_golang/prometheus"
	ctrlmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"
)

// Prometheus metrics the controller exports on its /metrics endpoint. The
// Grafana dashboard reads these for the savings / scaled-to-zero / budget panels
// — cleaner than scraping CRD status.
var (
	estimatedSavings = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "finops_estimated_savings_dollars",
		Help: "Cumulative estimated dollars saved by scaling idle workloads to zero.",
	})

	managedWorkloads = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "finops_managed_workloads",
		Help: "Number of workloads currently under management by a CostPolicy.",
	})

	scaledToZero = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "finops_scaled_to_zero_workloads",
		Help: "Number of managed workloads currently scaled to zero.",
	})

	workloadMonthlyCost = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "finops_workload_monthly_cost_dollars",
		Help: "Projected $/month per managed workload.",
	}, []string{"namespace", "workload"})

	namespaceMonthlyCost = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "finops_namespace_monthly_cost_dollars",
		Help: "Projected $/month per managed namespace.",
	}, []string{"namespace"})
)

func init() {
	ctrlmetrics.Registry.MustRegister(
		estimatedSavings,
		managedWorkloads,
		scaledToZero,
		workloadMonthlyCost,
		namespaceMonthlyCost,
	)
}
