// Command mockstack stands in for Prometheus and OpenCost during local dev, so
// you can run the controller against a kind cluster without the full Helm stack
// (and without a cloud account for real OpenCost prices).
//
//	go run ./cmd/mockstack                      # serves both on :9090 and :9003
//
// It assigns each managed deployment a fixed monthly cost and reports request
// counts you can flip at runtime:
//
//	curl localhost:9090/idle?service=podinfo-bursty    # report 0 reqs (go idle)
//	curl localhost:9090/busy?service=podinfo-bursty    # report many reqs (wake)
//
// Defaults: podinfo-bursty starts idle, podinfo-steady starts busy — matching
// the demo's traffic asymmetry.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type state struct {
	mu sync.RWMutex
	// requests reported per service over the idle window.
	requests map[string]float64
	// monthlyCost per controller (deployment) name.
	cost map[string]float64
}

func main() {
	promAddr := flag.String("prom-addr", ":9090", "fake Prometheus listen address")
	ocAddr := flag.String("opencost-addr", ":9003", "fake OpenCost listen address")
	flag.Parse()

	s := &state{
		requests: map[string]float64{
			"podinfo-steady": 42, // busy: stays alive
			"podinfo-bursty": 0,  // idle: gets scaled to zero
		},
		cost: map[string]float64{
			// Projected $/month. Above the default minMonthlyCost of $1 so both
			// are eligible for management.
			"podinfo-steady": 6.00,
			"podinfo-bursty": 9.00,
		},
	}

	// --- fake Prometheus -----------------------------------------------------
	promMux := http.NewServeMux()
	promMux.HandleFunc("/api/v1/query", s.handlePromQuery)
	promMux.HandleFunc("/idle", s.setReqs(0))
	promMux.HandleFunc("/busy", s.setReqs(50))
	promMux.HandleFunc("/-/healthy", ok)

	// --- fake OpenCost -------------------------------------------------------
	ocMux := http.NewServeMux()
	ocMux.HandleFunc("/allocation/compute", s.handleAllocation)
	ocMux.HandleFunc("/healthz", ok)

	go func() {
		log.Printf("mock Prometheus on %s (/idle, /busy to toggle traffic)", *promAddr)
		log.Fatal(http.ListenAndServe(*promAddr, promMux))
	}()
	log.Printf("mock OpenCost on %s", *ocAddr)
	log.Fatal(http.ListenAndServe(*ocAddr, ocMux))
}

func ok(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }

// handlePromQuery answers the controller's
//
//	sum(increase(nginx_ingress_controller_requests{service="X"}[..]))
//
// by parsing the service out of the query and returning its current count.
func (s *state) handlePromQuery(w http.ResponseWriter, r *http.Request) {
	// The Prometheus Go client sends the query as a POST form body, not a URL
	// param. ParseForm() merges URL query + POST body, so this handles both.
	_ = r.ParseForm()
	q := r.Form.Get("query")
	svc := serviceFromQuery(q)

	s.mu.RLock()
	val := s.requests[svc]
	s.mu.RUnlock()

	resp := map[string]any{
		"status": "success",
		"data": map[string]any{
			"resultType": "vector",
			"result": []any{
				map[string]any{
					"metric": map[string]string{"service": svc},
					"value":  []any{float64(time.Now().Unix()), strconv.FormatFloat(val, 'f', -1, 64)},
				},
			},
		},
	}
	writeJSON(w, resp)
}

// handleAllocation answers OpenCost's /allocation/compute aggregated by
// controller, returning a window with each deployment's total cost so the
// controller's per-hour projection lands on the configured monthly figure.
func (s *state) handleAllocation(w http.ResponseWriter, r *http.Request) {
	end := time.Now().UTC()
	start := end.Add(-24 * time.Hour)
	hours := end.Sub(start).Hours()

	s.mu.RLock()
	defer s.mu.RUnlock()

	set := map[string]any{}
	for name, monthly := range s.cost {
		hourly := monthly / 730.0
		set[name] = map[string]any{
			"name":      name,
			"totalCost": hourly * hours, // cost over the window
			"window": map[string]string{
				"start": start.Format(time.RFC3339),
				"end":   end.Format(time.RFC3339),
			},
		}
	}
	writeJSON(w, map[string]any{"code": 200, "data": []any{set}})
}

func (s *state) setReqs(v float64) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc := r.URL.Query().Get("service")
		if svc == "" {
			http.Error(w, "missing ?service=", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		s.requests[svc] = v
		s.mu.Unlock()
		fmt.Fprintf(w, "%s requests set to %.0f\n", svc, v)
	}
}

func serviceFromQuery(q string) string {
	// crude: pull the value inside service="..."
	const key = `service="`
	i := strings.Index(q, key)
	if i < 0 {
		return ""
	}
	rest := q[i+len(key):]
	j := strings.Index(rest, `"`)
	if j < 0 {
		return ""
	}
	return rest[:j]
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
