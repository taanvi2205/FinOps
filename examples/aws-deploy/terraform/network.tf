# Phase 0 — networking. The OCI security list is the FIRST of the two firewall
# layers (the VM's iptables is the second, fixed by cloud-init). Open 80, 443,
# 6443 (k8s API), and SSH.

resource "oci_core_vcn" "finops" {
  compartment_id = var.compartment_ocid
  display_name   = "finops-vcn"
  cidr_blocks    = ["10.0.0.0/16"]
  dns_label      = "finops"
}

resource "oci_core_internet_gateway" "finops" {
  compartment_id = var.compartment_ocid
  vcn_id         = oci_core_vcn.finops.id
  display_name   = "finops-igw"
}

resource "oci_core_route_table" "finops" {
  compartment_id = var.compartment_ocid
  vcn_id         = oci_core_vcn.finops.id
  display_name   = "finops-rt"
  route_rules {
    destination       = "0.0.0.0/0"
    network_entity_id = oci_core_internet_gateway.finops.id
  }
}

resource "oci_core_security_list" "finops" {
  compartment_id = var.compartment_ocid
  vcn_id         = oci_core_vcn.finops.id
  display_name   = "finops-sl"

  egress_security_rules {
    destination = "0.0.0.0/0"
    protocol    = "all"
  }

  # SSH
  ingress_security_rules {
    protocol = "6" # TCP
    source   = var.ssh_ingress_cidr
    tcp_options {
      min = 22
      max = 22
    }
  }
  # HTTP / HTTPS ingress
  ingress_security_rules {
    protocol = "6"
    source   = "0.0.0.0/0"
    tcp_options {
      min = 80
      max = 80
    }
  }
  ingress_security_rules {
    protocol = "6"
    source   = "0.0.0.0/0"
    tcp_options {
      min = 443
      max = 443
    }
  }
  # Kubernetes API server (so you can use the kubeconfig from your laptop)
  ingress_security_rules {
    protocol = "6"
    source   = var.ssh_ingress_cidr
    tcp_options {
      min = 6443
      max = 6443
    }
  }
}

resource "oci_core_subnet" "finops" {
  compartment_id    = var.compartment_ocid
  vcn_id            = oci_core_vcn.finops.id
  display_name      = "finops-subnet"
  cidr_block        = "10.0.1.0/24"
  route_table_id    = oci_core_route_table.finops.id
  security_list_ids = [oci_core_security_list.finops.id]
  dns_label         = "finopssub"
}
