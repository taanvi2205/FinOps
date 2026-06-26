#!/usr/bin/env bash
# Local end-to-end run WITHOUT the cloud VM or the Helm stack.
#
# Creates a kind cluster, installs the CostPolicy CRD + the two demo Deployments,
# and leaves you ready to run the controller against mock Prometheus/OpenCost.
# This proves the reconcile loop, scale-to-zero, replica restore, savings, and
# the status web page on your laptop. (Real $ figures need the actual VM +
# OpenCost; here costs are mocked.)
#
# Prereqs: Docker (running) + Go. kind is auto-installed via `go install` if missing.
set -euo pipefail
cd "$(dirname "$0")/.."

CLUSTER=finops-local

# --- ensure kind ---------------------------------------------------------------
if ! command -v kind >/dev/null 2>&1; then
  echo ">> installing kind via go install..."
  go install sigs.k8s.io/kind@v0.24.0
  export PATH="$PATH:$(go env GOPATH)/bin"
fi
command -v kind >/dev/null 2>&1 || { echo "kind still not on PATH; add $(go env GOPATH)/bin"; exit 1; }

# --- cluster -------------------------------------------------------------------
if kind get clusters 2>/dev/null | grep -qx "$CLUSTER"; then
  echo ">> kind cluster '$CLUSTER' already exists"
else
  echo ">> creating kind cluster '$CLUSTER'..."
  kind create cluster --name "$CLUSTER"
fi
kubectl config use-context "kind-$CLUSTER"

# --- CRD + demo workloads ------------------------------------------------------
echo ">> applying CostPolicy CRD"
kubectl apply -f k8s/crd-costpolicy.yaml

echo ">> creating finops namespace + default CostPolicy (fast-demo timings)"
kubectl create namespace finops --dry-run=client -o yaml | kubectl apply -f -
# Use short idle/cooldown so you don't wait 30m locally.
kubectl apply -f - <<'EOF'
apiVersion: finops.taanvi.dev/v1alpha1
kind: CostPolicy
metadata: { name: default, namespace: finops }
spec:
  selector: { matchLabels: { finops.io/managed: "true" } }
  idleAfter: 1m
  minMonthlyCost: "1.00"
  cooldown: 30s
  namespaceBudget: "5.00"
  wake: keda-http
EOF

echo ">> deploying demo apps (podinfo-steady, podinfo-bursty)"
kubectl apply -f k8s/demo/podinfo.yaml
# Note: KEDA is NOT installed locally. The controller will try to create an
# HTTPScaledObject and log a one-time error when it scales bursty to zero; the
# scale-to-zero, replica-restore, and savings logic all still run. To exercise
# the full KEDA path, use the real stack (examples/aws-deploy/10-install-stack.sh).

cat <<'EOF'

>> Cluster ready. Now, in two more terminals:

   # Terminal 2 — mock Prometheus + OpenCost:
   cd controller && go run ./cmd/mockstack

   # Terminal 3 — the controller (points at the mocks + this kind cluster).
   # NOTE: metrics default :8080 collides with Docker Desktop on macOS, so we
   # move metrics/web/health to :8085/:8086/:8087.
   cd controller && go run ./cmd \
       --prometheus-url=http://localhost:9090 \
       --opencost-url=http://localhost:9003 \
       --metrics-bind-address=:8085 \
       --web-bind-address=:8086 \
       --health-probe-bind-address=:8087 \
       --zap-devel

>> Then open the status page:   http://localhost:8086
   - podinfo-bursty starts idle -> watch it scale to 0 after ~1m, savings tick up
   - podinfo-steady stays up (mock reports steady traffic for it)
   - wake bursty:  curl localhost:9090/busy?service=podinfo-bursty
                   controller restores it to its ORIGINAL 3 replicas and banks savings
   - re-idle:      curl localhost:9090/idle?service=podinfo-bursty

   The controller requeues every 2 min. To force an immediate reconcile:
     kubectl -n finops annotate costpolicy default kick="$(date +%s)" --overwrite

>> Tear down:  kind delete cluster --name finops-local
EOF
