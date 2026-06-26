#!/usr/bin/env bash
# Phase 7 — drive the before/after demo. Assumes the stack, demo apps, KEDA, and
# the controller are all running, and the CostPolicy `default` is applied.
set -euo pipefail

NS=demo
INGRESS_HOST="${INGRESS_HOST:-localhost}"   # ingress controller address reachable from here

step() { echo; echo "=== $* ==="; }

step "1. Both apps running, costing money"
kubectl -n "$NS" get deploy -l finops.io/managed=true
echo "(watch the 'Cost per workload' panel in Grafana)"

step "2. Send a burst at podinfo-bursty, then go silent"
for i in $(seq 1 20); do
  curl -s -o /dev/null -H "Host: podinfo-bursty.example.com" "http://$INGRESS_HOST/" || true
done
echo "burst sent. podinfo-steady keeps getting its per-minute CronJob traffic; bursty now goes quiet."

step "3. Wait out idleAfter, then watch the controller scale bursty to zero"
echo "After ~idleAfter (default 30m; lower it in the CostPolicy for a fast demo) the controller scales podinfo-bursty to 0."
echo "  watch: kubectl -n $NS get deploy podinfo-bursty -w"
echo "  event: kubectl -n $NS get events --field-selector reason=ScaledToZero"
echo "  savings starts ticking: kubectl -n finops get costpolicy default -o jsonpath='{.status.estimatedSavings}'"

step "4. Wake it: one request through KEDA's interceptor"
echo "Send a request to the bursty host; KEDA holds it, scales 0->1, then forwards (slow first response, no error):"
echo "  curl -H 'Host: podinfo-bursty.example.com' http://$INGRESS_HOST/"
echo "Controller restores the ORIGINAL replica count (3), not 1, and accrues savings for the time slept."

step "5. Budget breach"
echo "Push namespace projected cost over spec.namespaceBudget (e.g. bump replicas) and watch:"
echo "  kubectl -n finops get events --field-selector reason=BudgetExceeded"
