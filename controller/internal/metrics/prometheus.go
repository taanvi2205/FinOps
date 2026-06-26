// Package metrics wraps the Prometheus and OpenCost HTTP APIs.
//
// The guide is explicit: talk to Prometheus over /api/v1/query and to OpenCost
// over /allocation/compute with a small HTTP client. Don't shell out.
package metrics

import (
	"context"
	"fmt"
	"time"

	"github.com/prometheus/client_golang/api"
	promv1 "github.com/prometheus/client_golang/api/prometheus/v1"
	"github.com/prometheus/common/model"
)

// PromClient queries Prometheus for per-service request counts.
type PromClient struct {
	api promv1.API
}

// NewPromClient dials the Prometheus HTTP API.
//
// addr examples:
//   - port-forward dev:  http://localhost:9090
//   - in-cluster deploy: http://kube-prom-kube-prometheus-prometheus.monitoring:9090
func NewPromClient(addr string) (*PromClient, error) {
	c, err := api.NewClient(api.Config{Address: addr})
	if err != nil {
		return nil, fmt.Errorf("prometheus client: %w", err)
	}
	return &PromClient{api: promv1.NewAPI(c)}, nil
}

// RequestsInWindow returns the number of ingress requests a service saw over
// the idle window. Mirrors the guide's PromQL:
//
//	sum(increase(nginx_ingress_controller_requests{service="<svc>"}[<window>]))
//
// A result of 0 means the service was idle for the whole window.
func (p *PromClient) RequestsInWindow(ctx context.Context, service string, window time.Duration) (float64, error) {
	q := fmt.Sprintf(
		`sum(increase(nginx_ingress_controller_requests{service=%q}[%s]))`,
		service, model.Duration(window).String(),
	)
	val, warnings, err := p.api.Query(ctx, q, time.Now())
	if err != nil {
		return 0, fmt.Errorf("prometheus query %q: %w", q, err)
	}
	if len(warnings) > 0 {
		// Non-fatal: log via caller if desired. We still trust the value.
		_ = warnings
	}

	vec, ok := val.(model.Vector)
	if !ok {
		return 0, fmt.Errorf("prometheus query %q: unexpected result type %T", q, val)
	}
	// An empty vector means the metric has no samples for this service in the
	// window — treat that as zero requests (idle), not an error.
	if len(vec) == 0 {
		return 0, nil
	}
	return float64(vec[0].Value), nil
}
