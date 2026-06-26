#!/usr/bin/env bash
# Local-dev mode: forward Prometheus + OpenCost to localhost so you can run the
# controller on your Mac (`make run` in controller/) against the remote cluster.
# Leave this running in its own terminal; Ctrl-C tears the forwards down.
set -euo pipefail

cleanup() { echo; echo ">> stopping port-forwards"; kill 0; }
trap cleanup EXIT INT TERM

echo ">> Prometheus -> http://localhost:9090"
kubectl -n monitoring port-forward svc/kube-prom-kube-prometheus-prometheus 9090:9090 &

echo ">> OpenCost   -> http://localhost:9003"
kubectl -n opencost port-forward svc/opencost 9003:9003 &

echo ">> Grafana    -> http://localhost:3000"
kubectl -n monitoring port-forward svc/kube-prom-grafana 3000:80 &

echo
echo ">> Forwards up. In another terminal:"
echo "   cd controller && make run"
echo "   (defaults already point at localhost:9090 / localhost:9003)"
wait
