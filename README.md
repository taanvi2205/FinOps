# Cost-Aware Kubernetes

**A cloud-agnostic Kubernetes controller that measures each app's cost, scales idle-but-expensive workloads to zero on its own, wakes them on the next request, enforces per-namespace budgets, and reports the money it saved.**

OpenCost *measures*. KEDA *scales on traffic*. Neither decides **which** apps are worth sleeping or enforces a budget. That decision — the cost-aware policy — is the `finops-controller` in this repo, and it's the part that isn't off the shelf.

**Runs locally in minutes** on a kind cluster with bundled mock data sources — no cloud account needed. To get **real** cost numbers, point it at any cluster's Prometheus + OpenCost (EKS / GKE / AKS / k3s) right from the web UI, or use the optional Terraform in [`examples/aws-deploy/`](examples/aws-deploy). The controller is provider-agnostic — nothing is hardcoded to one cloud.

---

## Architecture

```
request ───► ┌─────────────────────────────────────────────┐
             │ KEDA HTTP interceptor (holds req, scales 0→1)│
             └───────────────┬─────────────────────────────┘
                             ▼
                   ┌──────────────────┐
                   │  app deployment  │  (replicas 0 when idle)
                   └──────────────────┘
                             ▲
   ┌─────────────────────────┴────────────────────────────────┐
   │ finops-controller (Go, controller-runtime)                │
   │  • reads traffic ← Prometheus (nginx_ingress_*_requests)  │
   │  • reads cost    ← OpenCost /allocation/compute           │
   │  • decides: enroll / scale-to-zero / budget breach        │
   │  • configures KEDA HTTPScaledObjects per managed app      │
   │  • reports savings (hourly cost × time at zero)           │
   └──────────────────────────────────────────────────────────┘
        ▲                                  │
        │ metrics                          │ cost
   ┌────┴───────┐   scrapes   ┌────────────▼─────┐
   │ Prometheus │◄────────────│     OpenCost     │
   └─────┬──────┘             └──────────────────┘
         │
   ┌─────▼──────┐
   │  Grafana   │  cost / savings / budget dashboards
   └────────────┘
```

| Component | Role | Source |
|---|---|---|
| OpenCost | Measures `$/workload` | off the shelf |
| KEDA HTTP add-on | Safely scales `0↔1` on traffic | off the shelf |
| Prometheus + Grafana | Stores metrics, draws dashboards | off the shelf |
| **finops-controller** | **Cost-aware policy: which apps to manage, budgets, savings reporting** | **this repo (Go)** |

The controller talks to Prometheus and OpenCost over their HTTP APIs, so it works on **any** Kubernetes cluster — EKS, GKE, AKS, or bare k3s. You connect your own cluster's endpoints (see *Connect your own cluster*); nothing is tied to a single provider. All components also have `arm64` images, so it runs equally on Graviton/Ampere.

---

## The savings number

The **money shot** is one number: `Σ (workload hourly cost × time spent at zero)`. The controller starts a savings clock when it sleeps an app and banks the elapsed time when the app wakes. It's exported as `finops_estimated_savings_dollars` and rendered front-and-centre on the Grafana dashboard — the panel that makes the project legible to a non-engineer in five seconds: *"this thing saved $X."*

---

## Why this isn't just OpenCost

OpenCost answers *"what does this cost?"* and stops. It never touches a replica count. This controller is the half that **acts**:

- It only enrolls apps whose projected cost clears `minMonthlyCost` — cheap apps aren't worth the risk of sleeping.
- It enforces a **per-namespace budget** and emits a Kubernetes `BudgetExceeded` event on breach.
- It scales idle-but-expensive apps to **zero**, stashing the original replica count so wake restores the *right* number (not always 1).
- It has an **anti-flap cooldown** so an app sitting on the idle boundary can't thrash `0↔1` (which would *increase* cost — the classic bug).
- It delegates the genuinely hard part — holding an inbound request while the app cold-starts — to KEDA's HTTP add-on, and reports the savings KEDA-alone can't attribute.

That policy layer is the contribution. KEDA scales on traffic; this controller layers cost awareness on top.

---

## Run it locally (no cloud, no Helm) — verified

The whole policy loop runs on your laptop against a local **kind** cluster, with tiny mock Prometheus/OpenCost servers standing in for the real stack. Costs are mocked here (real $ needs a real cluster's OpenCost — see *Connect your own cluster*), but scale-to-zero, replica restore, budget events, wake, and savings accrual all run for real.

**Prereqs:** Docker Desktop running + Go. (kind is auto-installed by the script.)

```bash
# Terminal 1 — cluster + CRD + demo apps (fast-demo timings: idleAfter 1m)
./scripts/40-local-kind.sh

# Terminal 2 — mock Prometheus (:9090) + OpenCost (:9003)
cd controller && go run ./cmd/mockstack

# Terminal 3 — the controller.
# NOTE: metrics default :8080 collides with Docker Desktop on macOS — moved to :8085/:8086/:8087.
cd controller && go run ./cmd \
    --prometheus-url=http://localhost:9090 \
    --opencost-url=http://localhost:9003 \
    --metrics-bind-address=:8085 \
    --web-bind-address=:8086 \
    --health-probe-bind-address=:8087 \
    --zap-devel
```

Open **http://localhost:8086** — the status web page. Then watch the loop:

- `podinfo-bursty` is idle → after ~1 min the controller scales it to **0**; savings tick up.
- `podinfo-steady` keeps reading traffic from the mock → **stays up**.
- Wake bursty: `curl localhost:9090/busy?service=podinfo-bursty` → controller restores it to its **original 3 replicas** (not 1) and banks the savings for the time it slept.
- Force an immediate reconcile (it requeues every 2 min): `kubectl -n finops annotate costpolicy default kick="$(date +%s)" --overwrite`
- Tear down: `kind delete cluster --name finops-local`

> KEDA isn't installed locally, so the controller logs once that it's scaling to zero without wake-on-demand wiring and then restores replicas itself when traffic returns — the cost-aware policy (the part this project owns) is fully exercised. For the real KEDA `0→1`-on-request interceptor, use the full stack below.

This was run end-to-end during development: bursty slept, steady stayed up, a `BudgetExceeded` event fired for the `demo` namespace, bursty woke back to 3 replicas, and `estimatedSavings` ticked above zero.

---

## Connect your own cluster (real cost data)

The controller is **cloud-agnostic** — it reads traffic from Prometheus and cost from OpenCost over their HTTP APIs, so it runs against any Kubernetes cluster. To replace the mocks with real numbers:

1. Install Prometheus + OpenCost in your cluster (any provider). OpenCost prices workloads from your cloud's node costs.
2. Open the web UI → **Data sources** panel → paste your `Prometheus URL` and `OpenCost URL` (in-cluster service DNS, or `localhost` via `kubectl port-forward`).
3. Click **Test** (green/red reachability check), then **Connect**. The change takes effect on the next reconcile — **no restart**.

You can also seed them at startup with `--prometheus-url` / `--opencost-url` flags or the `PROMETHEUS_URL` / `OPENCOST_URL` env vars. Same binary, any cluster.

> **Optional one-command cloud:** [`examples/aws-deploy/`](examples/aws-deploy) has Terraform that provisions an arm64 VM + k3s and a Helm script to install the full real stack (Prometheus/Grafana/OpenCost/KEDA/ingress). It's an *example*, not a dependency — the core project never requires a cloud account.

---

## Repository layout

```
controller/         The Go controller (controller-runtime): CRD types, Prom/OpenCost clients,
                    reconcile loop, KEDA glue, runtime data-source config, status web UI
controller/cmd/mockstack/   Mock Prometheus + OpenCost for free local runs
k8s/                CRD, default CostPolicy, RBAC, controller deploy + metrics, KEDA example
k8s/demo/           podinfo x2 + ingress + traffic CronJob (asymmetry)
dashboards/         Grafana dashboard JSON (savings, cost/workload, scaled-to-zero, budget vs actual)
scripts/            Local kind bootstrap, dev port-forwards, demo walkthrough
examples/aws-deploy/  OPTIONAL — Terraform (arm64 VM + k3s) + Helm install of the full real stack
```

## The controller, briefly

`controller/` is a standard controller-runtime project (no Kubebuilder install required):

- `api/v1alpha1/` — the `CostPolicy` CRD types (`finops.taanvi.dev/v1alpha1`).
- `internal/metrics/` — small HTTP clients for the Prometheus `/api/v1/query` and OpenCost `/allocation/compute` APIs (no shelling out). OpenCost cost is **averaged over the window** to ride out its cost lag.
- `internal/datasource/` — thread-safe holder for the Prometheus/OpenCost endpoints, shared by the reconciler and the web API. The reconciler builds fresh clients from it each loop, so a change made in the UI applies with no restart.
- `internal/keda/` — creates one `HTTPScaledObject` per managed app (unstructured, so no KEDA module dependency).
- `internal/web/` — the status web UI (`/`), JSON status (`/api/status`), and the data-source config endpoints (`/api/datasources`, `/api/datasources/test`).
- `internal/controller/` — the reconcile loop: *measure → skip-cheap → cooldown → decide+act → per-namespace budget*, plus the savings accounting and exported `finops_*` Prometheus metrics.

Endpoints are configurable three ways, in priority order: the **web UI** (live), startup **flags** (`--prometheus-url`/`--opencost-url`), or **env vars**. Same binary, any cluster.

```bash
cd controller
make test          # unit tests (savings math, replica restore)
make build         # local binary
make build-arm64   # cross-compile for the Ampere VM
make docker-push IMG=...   # arm64 image
```

## Demo (the pitch)

`scripts/30-demo.sh` walks the before/after:

1. Both apps running, costing money (Grafana).
2. `podinfo-bursty` goes silent → after `idleAfter` the controller scales it to **0**, savings counter starts ticking.
3. One request → KEDA wakes it (slow first response, **never an error**), original replica count restored.
4. Push a namespace over `namespaceBudget` → `BudgetExceeded` event fires.

> Tip for a fast demo: drop `idleAfter` and `cooldown` in `k8s/costpolicy-default.yaml` to `2m`/`1m` so you don't wait 30 minutes on camera.
