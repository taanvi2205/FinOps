#!/usr/bin/env bash
# Phase 0 — runs ON the Oracle Ampere VM (Ubuntu 22.04, arm64).
# Fixes the two things that silently break k3s on Oracle images, then installs
# k3s with its bundled Traefik disabled (we run ingress-nginx instead).
set -euo pipefail

echo ">> Oracle Ubuntu images ship restrictive iptables. Open the ports k3s + ingress need."
# These INPUT rules sit ABOVE the default REJECT and must be inserted, not appended.
sudo iptables -I INPUT 6 -m state --state NEW -p tcp --dport 6443 -j ACCEPT   # k8s API
sudo iptables -I INPUT 6 -m state --state NEW -p tcp --dport 80   -j ACCEPT   # http ingress
sudo iptables -I INPUT 6 -m state --state NEW -p tcp --dport 443  -j ACCEPT   # https ingress
# k3s flannel VXLAN + pod/cluster CIDRs (default k3s ranges).
sudo iptables -I INPUT 6 -p udp --dport 8472 -j ACCEPT                        # flannel vxlan
sudo iptables -I INPUT 6 -s 10.42.0.0/16 -j ACCEPT                            # pod CIDR
sudo iptables -I INPUT 6 -s 10.43.0.0/16 -j ACCEPT                            # service CIDR
# Persist across reboots.
sudo apt-get update -y && sudo apt-get install -y iptables-persistent
sudo netfilter-persistent save

echo ">> Installing k3s (single node, Traefik disabled so we control ingress)..."
curl -sfL https://get.k3s.io | INSTALL_K3S_EXEC="--disable traefik" sh -

echo ">> Waiting for node to be Ready..."
until sudo k3s kubectl get node 2>/dev/null | grep -q ' Ready '; do sleep 3; done
sudo k3s kubectl get node

echo
echo ">> Done. Copy the kubeconfig to your laptop:"
echo "   sudo cat /etc/rancher/k3s/k3s.yaml"
echo "   (then replace 127.0.0.1 with the VM's public IP, and open 6443 in the OCI security list)"
