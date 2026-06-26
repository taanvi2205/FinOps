package controller

import (
	"context"
	"fmt"
	"strconv"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	finopsv1alpha1 "github.com/taanvi2205/FinOps/controller/api/v1alpha1"
	"github.com/taanvi2205/FinOps/controller/internal/datasource"
	"github.com/taanvi2205/FinOps/controller/internal/keda"
)

const (
	// Annotations the controller stamps on managed deployments. State lives on
	// the object so the controller is stateless across restarts.
	annOriginalReplicas = "finops.io/original-replicas"
	annLastActedAt      = "finops.io/last-acted-at"
	annSleepingSince    = "finops.io/sleeping-since"

	// requeueInterval — the guide requeues every 2 minutes.
	requeueInterval = 2 * time.Minute

	// costWindow — window passed to OpenCost. Longer = smoother, less noisy.
	costWindow = "24h"
)

// CostPolicyReconciler reconciles a CostPolicy by enforcing cost-aware scaling.
type CostPolicyReconciler struct {
	client.Client
	Scheme   *runtime.Scheme
	Recorder record.EventRecorder

	// DataSources holds the live Prometheus/OpenCost endpoints. Clients are built
	// per reconcile from it, so changes made in the web UI take effect next loop
	// without a restart. The controller is provider-agnostic — these can point at
	// any cluster's services (EKS/GKE/AKS/k3s) or the bundled mocks.
	DataSources *datasource.Store

	// Wake config defaults applied to each HTTPScaledObject we create.
	WakeMaxReplicas     int32
	WakeScaledownPeriod int32
	// HostTemplate turns a service name into the interceptor host, e.g.
	// "%s.example.com". The demo uses <svc>.<ns>.example.com via the manifests.
	HostTemplate string
}

// +kubebuilder:rbac:groups=finops.taanvi.dev,resources=costpolicies,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=finops.taanvi.dev,resources=costpolicies/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=http.keda.sh,resources=httpscaledobjects,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=events,verbs=create;patch
// +kubebuilder:rbac:groups="",resources=services,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=configmaps,verbs=get;list;watch;create;update;patch

// Reconcile runs the cost-aware policy loop. Structure mirrors the build guide:
// measure -> skip-cheap -> anti-flap -> decide+act -> per-namespace budget.
func (r *CostPolicyReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	l := log.FromContext(ctx)

	var policy finopsv1alpha1.CostPolicy
	if err := r.Get(ctx, req.NamespacedName, &policy); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	minCost, err := strconv.ParseFloat(policy.Spec.MinMonthlyCost, 64)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("spec.minMonthlyCost %q: %w", policy.Spec.MinMonthlyCost, err)
	}
	nsBudget, err := strconv.ParseFloat(policy.Spec.NamespaceBudget, 64)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("spec.namespaceBudget %q: %w", policy.Spec.NamespaceBudget, err)
	}

	sel, err := metav1.LabelSelectorAsSelector(&policy.Spec.Selector)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("spec.selector: %w", err)
	}

	var deploys appsv1.DeploymentList
	if err := r.List(ctx, &deploys, &client.ListOptions{LabelSelector: sel}); err != nil {
		return ctrl.Result{}, fmt.Errorf("list deployments: %w", err)
	}

	// Build Prometheus + OpenCost clients from the live data-source config, so a
	// change made in the UI's "Data sources" panel takes effect this loop.
	prom, openCost, err := r.DataSources.Clients()
	if err != nil {
		l.Error(err, "invalid data-source config; requeueing")
		return ctrl.Result{RequeueAfter: requeueInterval}, nil
	}

	// Projected monthly cost per controller (deployment), keyed by name.
	costByController, err := openCost.MonthlyCostByController(ctx, costWindow)
	if err != nil {
		// Cost lag / transient OpenCost errors shouldn't crash the loop; we just
		// requeue and try again. We don't act on workloads we can't price.
		l.Error(err, "opencost query failed; requeueing without acting")
		return ctrl.Result{RequeueAfter: requeueInterval}, nil
	}

	now := metav1.Now()
	nsCost := map[string]float64{}
	managed := make([]finopsv1alpha1.ManagedWorkload, 0, len(deploys.Items))
	savings := r.parseSavings(&policy)

	for i := range deploys.Items {
		d := &deploys.Items[i]

		// 1. measure
		reqs, err := prom.RequestsInWindow(ctx, d.Name, policy.Spec.IdleAfter.Duration)
		if err != nil {
			l.Error(err, "prometheus query failed; skipping workload", "deployment", d.Name)
			continue
		}
		costMo := costByController[d.Name]
		nsCost[d.Namespace] += costMo
		workloadMonthlyCost.WithLabelValues(d.Namespace, d.Name).Set(costMo)

		mw := finopsv1alpha1.ManagedWorkload{
			Namespace:        d.Namespace,
			Name:             d.Name,
			MonthlyCost:      fmt.Sprintf("%.2f", costMo),
			RequestsInWindow: int64(reqs),
			ScaledToZero:     replicas(d) == 0,
			OriginalReplicas: originalReplicas(d),
		}
		if t := lastActedAt(d); t != nil {
			mw.LastActedAt = t
		}

		idle := reqs == 0

		// If the app is awake again, accrue savings for the time it slept and clear
		// the sleeping annotations. (Wake itself is either KEDA's interceptor or,
		// without KEDA, the controller-driven restore below.)
		if replicas(d) > 0 && d.Annotations[annSleepingSince] != "" {
			savings += r.accrueSavings(d, costMo, now)
			if err := r.clearSleepAnnotations(ctx, d); err != nil {
				l.Error(err, "clearing sleep annotations", "deployment", d.Name)
			}
		}

		// Waking on returned traffic must NOT be gated by the cooldown — anti-flap
		// guards repeated scale-downs, not bringing an app back when it's needed.
		// With KEDA installed its interceptor usually wins this race; without it
		// (e.g. local dev) the controller restores the original replica count so
		// the loop still closes.
		if !idle && replicas(d) == 0 && d.Annotations[annSleepingSince] != "" {
			restored := r.restoreReplicas(ctx, d, now)
			r.Recorder.Eventf(d, corev1.EventTypeNormal, "Woken",
				"traffic returned; restored to %d replicas", restored)
			mw.ScaledToZero = false
			mw.LastActedAt = &now
			managed = append(managed, mw)
			continue
		}

		// 2. skip apps too cheap to matter.
		if costMo < minCost {
			managed = append(managed, mw)
			continue
		}

		// 3. anti-flap: don't scale DOWN again within the cooldown window. This is
		// the guard that stops a boundary app thrashing 0<->1 (which *increases* cost).
		if t := lastActedAt(d); t != nil && now.Sub(t.Time) < policy.Spec.Cooldown.Duration {
			managed = append(managed, mw)
			continue
		}

		// 4. decide + act: scale idle, expensive apps to zero.
		if idle && replicas(d) > 0 {
			if err := r.scaleToZero(ctx, d, policy.Spec.Wake, r.hostFor(d), now); err != nil {
				l.Error(err, "scale-to-zero failed", "deployment", d.Name)
				continue
			}
			r.Recorder.Eventf(d, corev1.EventTypeNormal, "ScaledToZero",
				"idle for %s, projected $%.2f/mo; handed wake-up to %s",
				policy.Spec.IdleAfter.Duration, costMo, policy.Spec.Wake)
			mw.ScaledToZero = true
			mw.LastActedAt = &now
		}

		managed = append(managed, mw)
	}

	// 5. budget enforcement, per namespace.
	nsCostStr := map[string]string{}
	for ns, projected := range nsCost {
		nsCostStr[ns] = fmt.Sprintf("%.2f", projected)
		namespaceMonthlyCost.WithLabelValues(ns).Set(projected)
		if projected > nsBudget {
			r.Recorder.Eventf(&policy, corev1.EventTypeWarning, "BudgetExceeded",
				"namespace %q projected $%.2f/mo exceeds budget $%.2f/mo", ns, projected, nsBudget)
		}
	}

	// Export aggregate metrics for the Grafana dashboard.
	estimatedSavings.Set(savings)
	managedWorkloads.Set(float64(len(managed)))
	var zeroCount float64
	for _, mw := range managed {
		if mw.ScaledToZero {
			zeroCount++
		}
	}
	scaledToZero.Set(zeroCount)

	// Persist observed state on the policy for dashboards / kubectl.
	policy.Status.ManagedWorkloads = managed
	policy.Status.NamespaceCost = nsCostStr
	policy.Status.EstimatedSavings = fmt.Sprintf("%.4f", savings)
	policy.Status.LastReconcile = &now
	if err := r.Status().Update(ctx, &policy); err != nil {
		l.Error(err, "status update failed")
	}

	return ctrl.Result{RequeueAfter: requeueInterval}, nil
}

// scaleToZero stashes the current replica count, ensures KEDA owns the wake-up,
// then scales the deployment to 0 and stamps the action timestamps.
func (r *CostPolicyReconciler) scaleToZero(ctx context.Context, d *appsv1.Deployment, wake, host string, now metav1.Time) error {
	orig := replicas(d)

	if wake == "keda-http" {
		svc, port := serviceAndPort(d)
		if err := keda.EnsureFor(ctx, r.Client, d, keda.Config{
			Host:            host,
			ServiceName:     svc,
			Port:            port,
			MaxReplicas:     r.WakeMaxReplicas,
			ScaledownPeriod: r.WakeScaledownPeriod,
		}); err != nil {
			// If the KEDA HTTP add-on isn't installed (e.g. local kind dev), the
			// HTTPScaledObject CRD is absent. Don't block scale-to-zero on that —
			// log and continue. Without KEDA the app won't auto-wake on a request,
			// but the cost-aware policy (the part we own) still works and is demoable.
			if meta.IsNoMatchError(err) || apierrors.IsNotFound(err) {
				log.FromContext(ctx).Info("KEDA HTTP add-on not installed; scaling to zero without wake-on-demand wiring",
					"deployment", d.Name)
			} else {
				return fmt.Errorf("ensure KEDA HTTPScaledObject: %w", err)
			}
		}
	}

	patch := client.MergeFrom(d.DeepCopy())
	if d.Annotations == nil {
		d.Annotations = map[string]string{}
	}
	// Restore correctly: stash the ORIGINAL replica count so wake restores the
	// right number, not always 1.
	d.Annotations[annOriginalReplicas] = strconv.Itoa(int(orig))
	d.Annotations[annLastActedAt] = now.Format(time.RFC3339)
	d.Annotations[annSleepingSince] = now.Format(time.RFC3339)
	zero := int32(0)
	d.Spec.Replicas = &zero
	return r.Patch(ctx, d, patch)
}

// restoreReplicas scales a slept deployment back to its stashed original count
// (the "restore correctly" requirement: bring back the right number, not 1).
// The sleeping annotations are cleared on the next pass, where savings for the
// elapsed sleep are accrued. Returns the replica count it restored to.
func (r *CostPolicyReconciler) restoreReplicas(ctx context.Context, d *appsv1.Deployment, now metav1.Time) int32 {
	orig := originalReplicas(d)
	patch := client.MergeFrom(d.DeepCopy())
	d.Annotations[annLastActedAt] = now.Format(time.RFC3339)
	want := orig
	d.Spec.Replicas = &want
	if err := r.Patch(ctx, d, patch); err != nil {
		log.FromContext(ctx).Error(err, "restoring replicas", "deployment", d.Name)
	}
	return orig
}

// clearSleepAnnotations removes the sleeping/original-replicas markers once the
// app is awake again. lastActedAt is kept so the cooldown still applies post-wake.
func (r *CostPolicyReconciler) clearSleepAnnotations(ctx context.Context, d *appsv1.Deployment) error {
	patch := client.MergeFrom(d.DeepCopy())
	delete(d.Annotations, annSleepingSince)
	delete(d.Annotations, annOriginalReplicas)
	return r.Patch(ctx, d, patch)
}

// accrueSavings adds (hourly cost * hours slept) for a workload that just woke.
func (r *CostPolicyReconciler) accrueSavings(d *appsv1.Deployment, monthlyCost float64, now metav1.Time) float64 {
	since, err := time.Parse(time.RFC3339, d.Annotations[annSleepingSince])
	if err != nil {
		return 0
	}
	hoursSlept := now.Sub(since).Hours()
	if hoursSlept <= 0 {
		return 0
	}
	hourly := monthlyCost / 730.0
	return hourly * hoursSlept
}

func (r *CostPolicyReconciler) parseSavings(p *finopsv1alpha1.CostPolicy) float64 {
	if p.Status.EstimatedSavings == "" {
		return 0
	}
	v, err := strconv.ParseFloat(p.Status.EstimatedSavings, 64)
	if err != nil {
		return 0
	}
	return v
}

func (r *CostPolicyReconciler) hostFor(d *appsv1.Deployment) string {
	if r.HostTemplate == "" {
		return d.Name + ".example.com"
	}
	return fmt.Sprintf(r.HostTemplate, d.Name)
}

// --- small helpers on Deployment ---------------------------------------------

func replicas(d *appsv1.Deployment) int32 {
	if d.Spec.Replicas == nil {
		return 1 // k8s default
	}
	return *d.Spec.Replicas
}

func originalReplicas(d *appsv1.Deployment) int32 {
	if v, ok := d.Annotations[annOriginalReplicas]; ok {
		if n, err := strconv.Atoi(v); err == nil {
			return int32(n)
		}
	}
	return replicas(d)
}

func lastActedAt(d *appsv1.Deployment) *metav1.Time {
	if v, ok := d.Annotations[annLastActedAt]; ok {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			mt := metav1.NewTime(t)
			return &mt
		}
	}
	return nil
}

// serviceAndPort derives the Service name and port to wake. Convention: the
// Service shares the Deployment's name; port comes from the first container
// port, falling back to 80.
func serviceAndPort(d *appsv1.Deployment) (string, int32) {
	port := int32(80)
	for _, c := range d.Spec.Template.Spec.Containers {
		if len(c.Ports) > 0 {
			port = c.Ports[0].ContainerPort
			break
		}
	}
	return d.Name, port
}

// SetupWithManager wires the reconciler. We also map Deployment changes back to
// the owning policy so a manual scale or KEDA wake triggers a reconcile.
func (r *CostPolicyReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&finopsv1alpha1.CostPolicy{}).
		Watches(&appsv1.Deployment{}, handler.EnqueueRequestsFromMapFunc(r.policiesForDeployment)).
		Complete(r)
}

// policiesForDeployment enqueues every CostPolicy whose selector matches a
// changed Deployment, so the loop runs promptly on scale/wake events.
func (r *CostPolicyReconciler) policiesForDeployment(ctx context.Context, obj client.Object) []reconcile.Request {
	d, ok := obj.(*appsv1.Deployment)
	if !ok {
		return nil
	}
	var policies finopsv1alpha1.CostPolicyList
	if err := r.List(ctx, &policies); err != nil {
		return nil
	}
	var out []reconcile.Request
	for i := range policies.Items {
		p := &policies.Items[i]
		sel, err := metav1.LabelSelectorAsSelector(&p.Spec.Selector)
		if err != nil {
			continue
		}
		if sel.Matches(labels.Set(d.Labels)) {
			out = append(out, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(p)})
		}
	}
	return out
}
