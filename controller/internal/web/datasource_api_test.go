package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	finopsv1alpha1 "github.com/taanvi2205/FinOps/controller/api/v1alpha1"
	"github.com/taanvi2205/FinOps/controller/internal/datasource"
)

func newTestHandler(t *testing.T, ds *datasource.Store) http.Handler {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := finopsv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	return Handler(c, ds)
}

// GET returns the seeded config; POST updates it and the change is visible to
// the controller (same Store), which is the whole point of connect-your-own.
func TestDataSourcesGetAndPost(t *testing.T) {
	ds := datasource.New("http://localhost:9090", "http://localhost:9003", true)
	h := newTestHandler(t, ds)

	// GET
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/datasources", nil))
	if rr.Code != 200 {
		t.Fatalf("GET status %d", rr.Code)
	}
	var got datasource.Config
	_ = json.Unmarshal(rr.Body.Bytes(), &got)
	if got.PrometheusURL != "http://localhost:9090" || !got.Mocked {
		t.Fatalf("GET returned %+v", got)
	}

	// POST new endpoints (simulating "connect your EKS cluster")
	body := `{"prometheusURL":"http://prometheus.monitoring:9090","openCostURL":"http://opencost.opencost:9003"}`
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/api/datasources", strings.NewReader(body)))
	if rr.Code != 200 {
		t.Fatalf("POST status %d: %s", rr.Code, rr.Body.String())
	}

	// The Store the controller reads from must now reflect the new URLs, no longer mocked.
	cur := ds.Get()
	if cur.OpenCostURL != "http://opencost.opencost:9003" || cur.Mocked {
		t.Fatalf("store not updated: %+v", cur)
	}
}

// POST with a missing field is rejected so the controller never gets an unusable config.
func TestDataSourcesRejectsEmpty(t *testing.T) {
	ds := datasource.New("http://localhost:9090", "http://localhost:9003", true)
	h := newTestHandler(t, ds)

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/api/datasources",
		strings.NewReader(`{"prometheusURL":"http://x:9090"}`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing openCostURL, got %d", rr.Code)
	}
}
