// Package web serves a tiny, read-only status page for the finops-controller:
// the savings number, the managed workloads, and which are asleep right now.
// It reads live CostPolicy.status objects through the controller's cached
// client — no extra data store. Grafana remains the rich dashboard; this is the
// at-a-glance "is it working?" view.
package web

import (
	"context"
	_ "embed"
	"encoding/json"
	"net/http"
	"sort"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"

	finopsv1alpha1 "github.com/taanvi2205/FinOps/controller/api/v1alpha1"
	"github.com/taanvi2205/FinOps/controller/internal/datasource"
)

//go:embed index.html
var indexHTML []byte

// Status is the JSON shape the page fetches from /api/status.
type Status struct {
	UpdatedAt        string            `json:"updatedAt"`
	EstimatedSavings string            `json:"estimatedSavings"`
	ManagedCount     int               `json:"managedCount"`
	AsleepCount      int               `json:"asleepCount"`
	NamespaceCost    map[string]string `json:"namespaceCost"`
	Workloads        []WorkloadRow     `json:"workloads"`
}

type WorkloadRow struct {
	Namespace        string `json:"namespace"`
	Name             string `json:"name"`
	MonthlyCost      string `json:"monthlyCost"`
	RequestsInWindow int64  `json:"requestsInWindow"`
	ScaledToZero     bool   `json:"scaledToZero"`
	OriginalReplicas int32  `json:"originalReplicas"`
}

// Handler builds an http.Handler that renders the status page and a JSON API,
// reading CostPolicy objects through the manager's client and exposing the
// runtime data-source config (connect-your-own-cluster).
func Handler(c client.Client, ds *datasource.Store) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})

	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()

		st, err := collect(ctx, c)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, st)
	})

	// GET  -> current data-source config; POST -> update it (takes effect next reconcile).
	mux.HandleFunc("/api/datasources", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, ds.Get())
		case http.MethodPost:
			var cfg datasource.Config
			if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			cfg.Mocked = false // user-supplied endpoints are treated as real
			if err := ds.Set(cfg); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			writeJSON(w, ds.Get())
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})

	// Probe arbitrary endpoints without saving them, so the UI can show
	// green/red before the user commits.
	mux.HandleFunc("/api/datasources/test", func(w http.ResponseWriter, r *http.Request) {
		var cfg datasource.Config
		if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
		defer cancel()
		writeJSON(w, datasource.Test(ctx, cfg))
	})

	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})

	return mux
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// collect aggregates every CostPolicy's status into a single view. With the
// usual single "default" policy this is just that policy's status.
func collect(ctx context.Context, c client.Client) (Status, error) {
	var policies finopsv1alpha1.CostPolicyList
	if err := c.List(ctx, &policies); err != nil {
		return Status{}, err
	}

	st := Status{
		EstimatedSavings: "0.0000",
		NamespaceCost:    map[string]string{},
		Workloads:        []WorkloadRow{},
		UpdatedAt:        time.Now().Format(time.RFC3339),
	}

	var totalSavings float64
	for i := range policies.Items {
		p := &policies.Items[i]
		// Sum savings across policies; in practice there's one.
		if v := p.Status.EstimatedSavings; v != "" {
			totalSavings += parseFloat(v)
		}
		for k, v := range p.Status.NamespaceCost {
			st.NamespaceCost[k] = v
		}
		for _, mw := range p.Status.ManagedWorkloads {
			st.Workloads = append(st.Workloads, WorkloadRow{
				Namespace:        mw.Namespace,
				Name:             mw.Name,
				MonthlyCost:      mw.MonthlyCost,
				RequestsInWindow: mw.RequestsInWindow,
				ScaledToZero:     mw.ScaledToZero,
				OriginalReplicas: mw.OriginalReplicas,
			})
			if mw.ScaledToZero {
				st.AsleepCount++
			}
		}
		if p.Status.LastReconcile != nil {
			st.UpdatedAt = p.Status.LastReconcile.Time.Format(time.RFC3339)
		}
	}

	st.ManagedCount = len(st.Workloads)
	st.EstimatedSavings = formatMoney(totalSavings)

	sort.Slice(st.Workloads, func(i, j int) bool {
		if st.Workloads[i].Namespace != st.Workloads[j].Namespace {
			return st.Workloads[i].Namespace < st.Workloads[j].Namespace
		}
		return st.Workloads[i].Name < st.Workloads[j].Name
	})

	return st, nil
}

// Start runs the web server until the context is cancelled, registering it with
// the manager so its lifecycle matches the controller's.
func Start(mgr manager.Manager, ds *datasource.Store, addr string) error {
	srv := &http.Server{
		Addr:    addr,
		Handler: Handler(mgr.GetClient(), ds),
	}
	return mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		go func() {
			<-ctx.Done()
			shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = srv.Shutdown(shutCtx)
		}()
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			return err
		}
		return nil
	}))
}
