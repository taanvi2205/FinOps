// Command finops-controller is the cost-aware "brain": it measures per-workload
// traffic (Prometheus) and cost (OpenCost), scales idle-but-expensive apps to
// zero via the KEDA HTTP add-on, enforces per-namespace budgets, and reports
// money saved.
package main

import (
	"context"
	"flag"
	"os"

	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	finopsv1alpha1 "github.com/taanvi2205/FinOps/controller/api/v1alpha1"
	"github.com/taanvi2205/FinOps/controller/internal/controller"
	"github.com/taanvi2205/FinOps/controller/internal/datasource"
	"github.com/taanvi2205/FinOps/controller/internal/web"
)

var scheme = runtime.NewScheme()

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(finopsv1alpha1.AddToScheme(scheme))
}

func main() {
	var (
		metricsAddr string
		probeAddr   string
		webAddr     string
		// Configurable endpoints. Defaults assume `kubectl port-forward` for
		// local dev; override with the in-cluster service DNS at deploy time.
		promURL      string
		openCostURL  string
		hostTemplate string
		wakeMax      int
		scaledown    int
		configNS     string
	)
	flag.StringVar(&metricsAddr, "metrics-bind-address", ":8080", "metrics endpoint bind address")
	flag.StringVar(&probeAddr, "health-probe-bind-address", ":8081", "health probe bind address")
	flag.StringVar(&webAddr, "web-bind-address", ":8082", "status web page bind address (read-only UI + /api/status)")
	flag.StringVar(&promURL, "prometheus-url", envOr("PROMETHEUS_URL", "http://localhost:9090"),
		"Prometheus base URL (dev: localhost via port-forward; deploy: in-cluster service DNS)")
	flag.StringVar(&openCostURL, "opencost-url", envOr("OPENCOST_URL", "http://localhost:9003"),
		"OpenCost base URL (dev: localhost via port-forward; deploy: http://opencost.opencost:9003)")
	flag.StringVar(&hostTemplate, "host-template", envOr("HOST_TEMPLATE", "%s.example.com"),
		"printf template turning a service name into the KEDA interceptor host")
	flag.IntVar(&wakeMax, "wake-max-replicas", 3, "max replicas KEDA scales managed apps up to")
	flag.IntVar(&scaledown, "wake-scaledown-period", 300, "KEDA scaledownPeriod in seconds")
	flag.StringVar(&configNS, "config-namespace", envOr("CONFIG_NAMESPACE", "finops"),
		"namespace for the ConfigMap that persists UI-set data sources across restarts")

	opts := zap.Options{Development: true}
	opts.BindFlags(flag.CommandLine)
	flag.Parse()

	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))
	setupLog := ctrl.Log.WithName("setup")

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme:                 scheme,
		Metrics:                metricsserver.Options{BindAddress: metricsAddr},
		HealthProbeBindAddress: probeAddr,
	})
	if err != nil {
		setupLog.Error(err, "unable to start manager")
		os.Exit(1)
	}

	// Data sources are runtime-configurable (connect-your-own-cluster via the UI).
	// Startup flags seed the initial values. "mocked" is a UI hint: localhost
	// defaults point at the bundled mockstack.
	mocked := promURL == "http://localhost:9090" && openCostURL == "http://localhost:9003"
	dataSources := datasource.New(promURL, openCostURL, mocked)

	// Persist UI-set endpoints to a ConfigMap so "Connect" survives restarts.
	// Use a direct (uncached) client — the manager's cache isn't running yet.
	if directClient, err := client.New(mgr.GetConfig(), client.Options{Scheme: scheme}); err != nil {
		setupLog.Error(err, "data-source persistence disabled (couldn't build client)")
	} else {
		dataSources.WithPersister(datasource.NewConfigMapPersister(directClient, configNS, "finops-datasources"))
		if err := dataSources.LoadPersisted(context.Background()); err != nil {
			setupLog.Error(err, "could not load persisted data sources; using startup defaults")
		}
	}

	if err := (&controller.CostPolicyReconciler{
		Client:              mgr.GetClient(),
		Scheme:              mgr.GetScheme(),
		Recorder:            mgr.GetEventRecorderFor("finops-controller"),
		DataSources:         dataSources,
		WakeMaxReplicas:     int32(wakeMax),
		WakeScaledownPeriod: int32(scaledown),
		HostTemplate:        hostTemplate,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "CostPolicy")
		os.Exit(1)
	}

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		setupLog.Error(err, "unable to set up health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		setupLog.Error(err, "unable to set up ready check")
		os.Exit(1)
	}

	// Status web page (savings, managed apps, who's asleep) + the data-source
	// "connect your cluster" panel.
	if err := web.Start(mgr, dataSources, webAddr); err != nil {
		setupLog.Error(err, "unable to start status web server")
		os.Exit(1)
	}

	setupLog.Info("starting finops-controller",
		"prometheus", promURL, "opencost", openCostURL, "web", webAddr)
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		setupLog.Error(err, "problem running manager")
		os.Exit(1)
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
