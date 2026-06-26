package datasource

import (
	"context"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// ConfigMapPersister stores the data-source config in a single ConfigMap, so a
// user's "Connect" in the UI survives controller restarts and pod rescheduling.
type ConfigMapPersister struct {
	client    client.Client
	namespace string
	name      string
}

// NewConfigMapPersister persists to <namespace>/<name>. Typical: finops/finops-datasources.
func NewConfigMapPersister(c client.Client, namespace, name string) *ConfigMapPersister {
	return &ConfigMapPersister{client: c, namespace: namespace, name: name}
}

// Load reads the config. found=false (no error) when the ConfigMap doesn't exist
// yet — the caller keeps its startup defaults in that case.
func (p *ConfigMapPersister) Load(ctx context.Context) (Config, bool, error) {
	var cm corev1.ConfigMap
	err := p.client.Get(ctx, client.ObjectKey{Namespace: p.namespace, Name: p.name}, &cm)
	if apierrors.IsNotFound(err) {
		return Config{}, false, nil
	}
	if err != nil {
		return Config{}, false, err
	}
	prom := cm.Data["prometheusURL"]
	oc := cm.Data["openCostURL"]
	if prom == "" || oc == "" {
		return Config{}, false, nil
	}
	mocked, _ := strconv.ParseBool(cm.Data["mocked"])
	return Config{PrometheusURL: prom, OpenCostURL: oc, Mocked: mocked}, true, nil
}

// Save upserts the ConfigMap with the current endpoints.
func (p *ConfigMapPersister) Save(ctx context.Context, c Config) error {
	data := map[string]string{
		"prometheusURL": c.PrometheusURL,
		"openCostURL":   c.OpenCostURL,
		"mocked":        strconv.FormatBool(c.Mocked),
	}

	var cm corev1.ConfigMap
	err := p.client.Get(ctx, client.ObjectKey{Namespace: p.namespace, Name: p.name}, &cm)
	if apierrors.IsNotFound(err) {
		cm = corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: p.namespace,
				Name:      p.name,
				Labels:    map[string]string{"app.kubernetes.io/managed-by": "finops-controller"},
			},
			Data: data,
		}
		return p.client.Create(ctx, &cm)
	}
	if err != nil {
		return err
	}
	cm.Data = data
	return p.client.Update(ctx, &cm)
}
