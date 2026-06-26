#!/usr/bin/env bash
# Phase 1 — install the observability + cost + wake stack via Helm.
# Run with a kubeconfig pointing at the k3s cluster (on the VM, or from your
# laptop once you've copied k3s.yaml). All images here have arm64 builds.
set -euo pipefail

echo ">> Helm repos"
helm repo add prometheus-community https://prometheus-community.github.io/helm-charts
helm repo add ingress-nginx https://kubernetes.github.io/ingress-nginx
helm repo add opencost https://opencost.github.io/opencost-helm-chart
helm repo add kedacore https://kedacore.github.io/charts
helm repo update

echo ">> Prometheus + Grafana (kube-prometheus-stack)"
helm upgrade --install kube-prom prometheus-community/kube-prometheus-stack \
  -n monitoring --create-namespace

echo ">> ingress-nginx (per-service request metrics: nginx_ingress_controller_requests)"
helm upgrade --install ingress ingress-nginx/ingress-nginx \
  -n ingress --create-namespace \
  --set controller.metrics.enabled=true \
  --set controller.metrics.serviceMonitor.enabled=true \
  --set controller.metrics.serviceMonitor.additionalLabels.release=kube-prom

echo ">> OpenCost (prices each workload; reads from in-cluster Prometheus)"
helm upgrade --install opencost opencost/opencost \
  -n opencost --create-namespace \
  --set opencost.prometheus.internal.serviceName=kube-prom-kube-prometheus-prometheus \
  --set opencost.prometheus.internal.namespaceName=monitoring \
  --set opencost.prometheus.internal.port=9090

echo ">> KEDA + HTTP add-on (owns wake-on-demand 0->1)"
helm upgrade --install keda kedacore/keda -n keda --create-namespace
helm upgrade --install keda-http kedacore/keda-add-ons-http -n keda

echo
echo ">> Waiting for core deployments to roll out..."
kubectl -n monitoring rollout status deploy/kube-prom-grafana --timeout=300s
kubectl -n ingress    rollout status deploy/ingress-ingress-nginx-controller --timeout=300s
kubectl -n opencost   rollout status deploy/opencost --timeout=300s

echo
echo ">> Stack installed. Sanity checks (from the guide):"
echo "   Grafana:   kubectl -n monitoring port-forward svc/kube-prom-grafana 3000:80"
echo "              (admin password: kubectl -n monitoring get secret kube-prom-grafana -o jsonpath='{.data.admin-password}' | base64 -d)"
echo "   OpenCost:  kubectl -n opencost port-forward svc/opencost 9003:9003"
echo "              curl localhost:9003/allocation/compute?window=1h"
echo "   Prom:      kubectl -n monitoring port-forward svc/kube-prom-kube-prometheus-prometheus 9090:9090"
