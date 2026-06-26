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
		// $9.00/mo => hourly 9/730 => totalCost over 24h.
		hourly := 9.0 / 730.0
		total := hourly * 24
		w.Header().Set("Content-Type", "application/json")
		body := `{"code":200,"data":[{"podinfo-bursty":{"name":"podinfo-bursty","totalCost":` +
			strconv.FormatFloat(total, 'f', -1, 64) + `,"window":{"start":"2026-06-18T00:00:00Z","end":"2026-06-19T00:00:00Z"}}}]}`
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
