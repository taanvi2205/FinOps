# Optional: deploy on a real arm64 cloud VM

This is an **example**, not a dependency. The core project runs locally with no cloud account (see the root README). Use this only if you want real cost numbers on a dedicated always-on box and a "provisioned from zero with Terraform" story.

The Terraform here targets an **Oracle Always Free Ampere A1** (arm64) VM — genuinely free forever. To use **AWS Graviton** instead, swap the `oci` provider/resources for `aws` (`aws_instance` on a `t4g.*` shape + VPC + security group); the cloud-init and everything downstream are identical because both are arm64. Note AWS has no perpetual free tier that fits this stack (~$7–24/mo for a `t4g.medium`).

## Steps

```bash
cd terraform
cp terraform.tfvars.example terraform.tfvars   # fill in real cloud creds
terraform init && terraform apply              # VM + network + firewall + k3s (via cloud-init)
eval "$(terraform output -raw fetch_kubeconfig)"   # pull kubeconfig to ../../kubeconfig
export KUBECONFIG=$PWD/../../kubeconfig

# Install the full REAL stack: Prometheus/Grafana, ingress-nginx, OpenCost, KEDA
../10-install-stack.sh

# Deploy demo apps + CRD + policy (paths relative to repo root)
kubectl apply -f ../../k8s/demo/
kubectl apply -f ../../k8s/crd-costpolicy.yaml
kubectl apply -f ../../k8s/costpolicy-default.yaml

# Run the controller in-cluster (or locally via scripts/20-dev-portforward.sh)
kubectl apply -f ../../k8s/rbac.yaml
kubectl apply -f ../../k8s/controller-deployment.yaml
kubectl apply -f ../../k8s/controller-metrics.yaml
```

Then either import `dashboards/finops-dashboard.json` into Grafana, or open the controller's
built-in web UI and point its **Data sources** panel at the in-cluster Prometheus/OpenCost.

## Files

- `terraform/` — VM + VCN/subnet + security list (80/443/6443) + cloud-init (iptables fix + k3s)
- `00-vm-bootstrap.sh` — same bootstrap as a manual script, if you skip cloud-init
- `10-install-stack.sh` — Helm install of the real observability + cost + KEDA stack
