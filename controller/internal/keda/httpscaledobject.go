// Package keda creates HTTPScaledObjects for the KEDA HTTP add-on, which owns
// the hard part: holding an inbound request while it scales a deployment 0->1.
//
// We use unstructured objects so the controller doesn't take a build dependency
// on the KEDA add-on's Go module — the CRD only has to exist in the cluster.
package keda

import (
	"context"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// GVK for the KEDA HTTP add-on's HTTPScaledObject.
var httpSOGVK = schema.GroupVersionKind{
	Group:   "http.keda.sh",
	Version: "v1alpha1",
	Kind:    "HTTPScaledObject",
}

// Config describes the wake-on-demand intent for one deployment.
type Config struct {
	// Host the interceptor matches on, e.g. "podinfo.example.com".
	Host string
	// ServiceName / Port the interceptor forwards to once the app is up.
	ServiceName string
	Port        int32
	// MaxReplicas is the ceiling KEDA scales up to. Min is always 0 (the point).
	MaxReplicas int32
	// ScaledownPeriod (seconds) the add-on waits with no traffic before 0.
	ScaledownPeriod int32
}

// EnsureFor creates or updates the HTTPScaledObject for a deployment so that
// requests route through KEDA's interceptor and wake the app on demand.
//
// It is idempotent: safe to call every reconcile.
func EnsureFor(ctx context.Context, c client.Client, deploy *appsv1.Deployment, cfg Config) error {
	want := newHTTPScaledObject(deploy, cfg)

	var existing unstructured.Unstructured
	existing.SetGroupVersionKind(httpSOGVK)
	err := c.Get(ctx, client.ObjectKey{Namespace: deploy.Namespace, Name: deploy.Name}, &existing)
	switch {
	case apierrors.IsNotFound(err):
		return c.Create(ctx, want)
	case err != nil:
		return fmt.Errorf("get HTTPScaledObject %s/%s: %w", deploy.Namespace, deploy.Name, err)
	}

	// Preserve resourceVersion for the update, then overwrite the spec.
	want.SetResourceVersion(existing.GetResourceVersion())
	return c.Update(ctx, want)
}

func newHTTPScaledObject(deploy *appsv1.Deployment, cfg Config) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{
		Object: map[string]interface{}{
			"spec": map[string]interface{}{
				"hosts": []interface{}{cfg.Host},
				"scaleTargetRef": map[string]interface{}{
					"deployment": deploy.Name,
					"service":    cfg.ServiceName,
					"port":       int64(cfg.Port),
				},
				"replicas": map[string]interface{}{
					"min": int64(0),
					"max": int64(cfg.MaxReplicas),
				},
				"scaledownPeriod": int64(cfg.ScaledownPeriod),
			},
		},
	}
	obj.SetGroupVersionKind(httpSOGVK)
	obj.SetNamespace(deploy.Namespace)
	obj.SetName(deploy.Name)
	obj.SetLabels(map[string]string{
		"app.kubernetes.io/managed-by": "finops-controller",
	})
	// Garbage-collect the HTTPScaledObject if the Deployment is deleted.
	obj.SetOwnerReferences([]metav1.OwnerReference{{
		APIVersion: "apps/v1",
		Kind:       "Deployment",
		Name:       deploy.Name,
		UID:        deploy.UID,
	}})
	return obj
}
