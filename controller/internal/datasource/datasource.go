// Package datasource holds the runtime-configurable endpoints the controller
// reads from: Prometheus (traffic) and OpenCost (cost). These are NOT tied to
// any cloud provider — point them at any cluster's in-cluster services (EKS,
// GKE, AKS, k3s) or at localhost via port-forward. They can be set at startup
// (flags) and changed live from the web UI's "Data sources" panel.
package datasource

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/taanvi2205/FinOps/controller/internal/metrics"
)

// Config is the user-facing shape exchanged with the web API.
type Config struct {
	PrometheusURL string `json:"prometheusURL"`
	OpenCostURL   string `json:"openCostURL"`
	// Mocked is a hint for the UI: true when pointing at the bundled mockstack.
	Mocked bool `json:"mocked"`
}

// Persister stores and loads the data-source config so a user's "Connect"
// survives controller restarts. The ConfigMap implementation lives in
// persist.go; tests use an in-memory fake. A nil Persister means in-memory only.
type Persister interface {
	Load(ctx context.Context) (Config, bool, error)
	Save(ctx context.Context, c Config) error
}

// Store is a concurrency-safe holder shared by the reconciler and the web server.
// The reconciler builds fresh clients from the current URLs each loop, so a
// change made in the UI takes effect on the next reconcile with no restart.
type Store struct {
	mu        sync.RWMutex
	cfg       Config
	persister Persister
}

func New(promURL, openCostURL string, mocked bool) *Store {
	return &Store{cfg: Config{PrometheusURL: promURL, OpenCostURL: openCostURL, Mocked: mocked}}
}

// WithPersister attaches durable storage. Call LoadPersisted afterward to seed
// the store from any previously saved config.
func (s *Store) WithPersister(p Persister) *Store {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.persister = p
	return s
}

// LoadPersisted seeds the store from durable storage if a config was saved
// before. If nothing is saved (or no persister), the startup defaults stand.
func (s *Store) LoadPersisted(ctx context.Context) error {
	s.mu.RLock()
	p := s.persister
	s.mu.RUnlock()
	if p == nil {
		return nil
	}
	cfg, found, err := p.Load(ctx)
	if err != nil || !found {
		return err
	}
	s.mu.Lock()
	s.cfg = cfg
	s.mu.Unlock()
	return nil
}

func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

// Set replaces the endpoints and persists them. Empty fields are rejected so the
// controller never ends up with an unusable config. Persistence failures are
// returned so the UI can surface them, but the in-memory value is still updated.
func (s *Store) Set(c Config) error {
	if c.PrometheusURL == "" || c.OpenCostURL == "" {
		return fmt.Errorf("both prometheusURL and openCostURL are required")
	}
	s.mu.Lock()
	s.cfg = c
	p := s.persister
	s.mu.Unlock()

	if p != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := p.Save(ctx, c); err != nil {
			return fmt.Errorf("saved in-memory but failed to persist: %w", err)
		}
	}
	return nil
}

// Clients builds Prometheus + OpenCost clients from the current config.
func (s *Store) Clients() (*metrics.PromClient, *metrics.OpenCostClient, error) {
	c := s.Get()
	prom, err := metrics.NewPromClient(c.PrometheusURL)
	if err != nil {
		return nil, nil, err
	}
	return prom, metrics.NewOpenCostClient(c.OpenCostURL), nil
}

// Reachability is the result of a lightweight connection test for the UI.
type Reachability struct {
	Prometheus bool   `json:"prometheus"`
	OpenCost   bool   `json:"openCost"`
	PromError  string `json:"promError,omitempty"`
	OCError    string `json:"ocError,omitempty"`
}

// Test does a quick HTTP probe of both endpoints so the UI can show a
// green/red status when the user pastes new URLs. It does NOT mutate the store.
func Test(ctx context.Context, c Config) Reachability {
	client := &http.Client{Timeout: 4 * time.Second}
	r := Reachability{}

	// Prometheus exposes /-/healthy; fall back to the base URL.
	if err := probe(ctx, client, c.PrometheusURL+"/-/healthy"); err != nil {
		if err2 := probe(ctx, client, c.PrometheusURL); err2 != nil {
			r.PromError = err.Error()
		} else {
			r.Prometheus = true
		}
	} else {
		r.Prometheus = true
	}

	// OpenCost: a cheap allocation call with a tiny window.
	if err := probe(ctx, client, c.OpenCostURL+"/allocation/compute?window=1h"); err != nil {
		r.OCError = err.Error()
	} else {
		r.OpenCost = true
	}
	return r
}

func probe(ctx context.Context, client *http.Client, url string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}
