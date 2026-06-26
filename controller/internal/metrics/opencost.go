package metrics

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// hoursPerMonth is OpenCost's convention for projecting an hourly rate to a
// monthly figure (per the guide: hourlyCost * 730).
const hoursPerMonth = 730.0

// OpenCostClient queries the OpenCost allocation API for per-workload cost.
type OpenCostClient struct {
	base   string
	client *http.Client
}

// NewOpenCostClient builds a client against the OpenCost allocation API.
//
// base examples:
//   - port-forward dev:  http://localhost:9003
//   - in-cluster deploy: http://opencost.opencost:9003
func NewOpenCostClient(base string) *OpenCostClient {
	return &OpenCostClient{
		base:   base,
		client: &http.Client{Timeout: 15 * time.Second},
	}
}

// allocationResponse models the subset of the /allocation/compute response we
// need. The API returns an array of "result sets" (one per step in the window);
// each is a map keyed by the aggregation (here, controller name).
type allocationResponse struct {
	Code int                          `json:"code"`
	Data []map[string]allocationEntry `json:"data"`
}

type allocationEntry struct {
	Name      string  `json:"name"`
	TotalCost float64 `json:"totalCost"`
	// Window carries the start/end so we can convert a window cost into a rate.
	Window struct {
		Start time.Time `json:"start"`
		End   time.Time `json:"end"`
	} `json:"window"`
}

// MonthlyCostByController calls the allocation API aggregated by controller and
// returns a projected $/month for each controller (deployment) name.
//
// We average the cost across the window (OpenCost returns it as a single
// totalCost over the requested window) and project to a month. Averaging over
// the window — rather than reading a single instantaneous sample — is the
// guide's defence against OpenCost's cost lag / noisy readings.
func (o *OpenCostClient) MonthlyCostByController(ctx context.Context, window string) (map[string]float64, error) {
	u, err := url.Parse(o.base + "/allocation/compute")
	if err != nil {
		return nil, fmt.Errorf("opencost url: %w", err)
	}
	q := u.Query()
	q.Set("window", window) // e.g. "24h"
	q.Set("aggregate", "controller")
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := o.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("opencost request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("opencost: status %d", resp.StatusCode)
	}

	var ar allocationResponse
	if err := json.NewDecoder(resp.Body).Decode(&ar); err != nil {
		return nil, fmt.Errorf("opencost decode: %w", err)
	}

	out := map[string]float64{}
	for _, set := range ar.Data {
		for name, entry := range set {
			if name == "" || name == "__unallocated__" {
				continue
			}
			hours := entry.Window.End.Sub(entry.Window.Start).Hours()
			if hours <= 0 {
				continue
			}
			hourly := entry.TotalCost / hours
			out[name] += hourly * hoursPerMonth
		}
	}
	return out, nil
}
