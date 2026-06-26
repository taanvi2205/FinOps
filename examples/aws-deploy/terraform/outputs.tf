output "public_ip" {
  value       = oci_core_instance.finops.public_ip
  description = "Public IP of the k3s VM."
}

output "ssh" {
  value       = "ssh ubuntu@${oci_core_instance.finops.public_ip}"
  description = "SSH into the VM."
}

output "fetch_kubeconfig" {
  value = join(" ", [
    "ssh ubuntu@${oci_core_instance.finops.public_ip}",
    "'sudo cat /etc/rancher/k3s/k3s.yaml'",
    "| sed 's/127.0.0.1/${oci_core_instance.finops.public_ip}/' > ../kubeconfig",
  ])
  description = "One-liner to pull the kubeconfig to your laptop (rewrites the API server address)."
}
