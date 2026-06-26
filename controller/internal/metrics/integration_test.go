package metrics

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

// Verifies the Prometheus client parses a real-shaped query response and that
// the OpenCost client projects a window cost to the configured monthly figure.
// Uses httptest servers shaped exactly like cmd/mockstack.
func TestClientsAgainstMockShapes(t *testing.T) {
	prom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"metric":{"service":"podinfo-bursty"},"value":[1700000000,"0"]}]}}`))
	}))
	defer prom.Close()

	oc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Real OpenCost aggregates by pod and reports pod-shaped names. Two pods
		// of the same Deployment at $4.50/mo each must sum to $9.00 once the
		// controller strips the ReplicaSet/pod hash suffixes.
		hourly := 4.5 / 730.0
		perPod := strconv.FormatFloat(hourly*24, 'f', -1, 64)
		win := `,"window":{"start":"2026-06-18T00:00:00Z","end":"2026-06-19T00:00:00Z"}}`
		body := `{"code":200,"data":[{` +
			`"podinfo-bursty-54677749cd-48kdl":{"name":"podinfo-bursty-54677749cd-48kdl","totalCost":` + perPod + win + `,` +
			`"podinfo-bursty-54677749cd-vxtzl":{"name":"podinfo-bursty-54677749cd-vxtzl","totalCost":` + perPod + win +
			`}]}`
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer oc.Close()

	ctx := context.Background()

	pc, err := NewPromClient(prom.URL)
	if err != nil {
		t.Fatal(err)
	}
	reqs, err := pc.RequestsInWindow(ctx, "podinfo-bursty", time.Minute)
	if err != nil {
		t.Fatalf("RequestsInWindow: %v", err)
	}
	if reqs != 0 {
		t.Fatalf("requests = %v, want 0 (idle)", reqs)
	}

	occ := NewOpenCostClient(oc.URL)
	costs, err := occ.MonthlyCostByController(ctx, "24h")
	if err != nil {
		t.Fatalf("MonthlyCostByController: %v", err)
	}
	got := costs["podinfo-bursty"]
	if got < 8.99 || got > 9.01 {
		t.Fatalf("monthly cost = %.4f, want ~9.00", got)
	}
}
