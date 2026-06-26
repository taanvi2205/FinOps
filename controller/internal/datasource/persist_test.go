package datasource

import (
	"context"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// A Set then a fresh Store.LoadPersisted must recover the same config — this is
// the "Connect survives restart" guarantee.
func TestConfigMapPersistenceRoundTrip(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	p := NewConfigMapPersister(c, "finops", "finops-datasources")

	// First "session": user connects their real cluster via the UI.
	s1 := New("http://localhost:9090", "http://localhost:9003", true).WithPersister(p)
	if err := s1.Set(Config{PrometheusURL: "http://prometheus.monitoring:9090", OpenCostURL: "http://opencost.opencost:9003"}); err != nil {
		t.Fatalf("Set: %v", err)
	}

	// Second "session": controller restarts with mock defaults, then loads.
	s2 := New("http://localhost:9090", "http://localhost:9003", true).WithPersister(p)
	if err := s2.LoadPersisted(context.Background()); err != nil {
		t.Fatalf("LoadPersisted: %v", err)
	}
	got := s2.Get()
	if got.OpenCostURL != "http://opencost.opencost:9003" || got.PrometheusURL != "http://prometheus.monitoring:9090" {
		t.Fatalf("persisted config not recovered: %+v", got)
	}
	if got.Mocked {
		t.Fatalf("expected mocked=false after connecting a real cluster")
	}
}

// No saved ConfigMap -> LoadPersisted is a no-op and startup defaults stand.
func TestLoadPersistedNoConfigMap(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	c := fake.NewClientBuilder().WithScheme(scheme).Build()

	s := New("http://seed:9090", "http://seed:9003", false).
		WithPersister(NewConfigMapPersister(c, "finops", "finops-datasources"))
	if err := s.LoadPersisted(context.Background()); err != nil {
		t.Fatalf("LoadPersisted with no CM should not error: %v", err)
	}
	if s.Get().PrometheusURL != "http://seed:9090" {
		t.Fatalf("defaults should stand when nothing persisted, got %+v", s.Get())
	}
}
