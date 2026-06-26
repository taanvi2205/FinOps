# Phase 0 — the Always Free Ampere A1 (arm64) instance.

# Availability domains: Ampere capacity is scarce. If `terraform apply` fails
# with "Out of host capacity", change `ad_index` to try a different AD, or wrap
# apply in a retry loop. This is the single most common Phase-0 failure.
variable "ad_index" {
  type        = number
  default     = 0
  description = "Which availability domain to place the instance in (0-based)."
}

data "oci_identity_availability_domains" "ads" {
  compartment_id = var.tenancy_ocid
}

# Latest Ubuntu 22.04 aarch64 image if the user didn't pin one.
data "oci_core_images" "ubuntu_arm" {
  compartment_id           = var.compartment_ocid
  operating_system         = "Canonical Ubuntu"
  operating_system_version = "22.04"
  shape                    = "VM.Standard.A1.Flex"
  sort_by                  = "TIMECREATED"
  sort_order               = "DESC"
}

locals {
  image_id = var.ubuntu_image_ocid != "" ? var.ubuntu_image_ocid : data.oci_core_images.ubuntu_arm.images[0].id
}

resource "oci_core_instance" "finops" {
  compartment_id      = var.compartment_ocid
  availability_domain = data.oci_identity_availability_domains.ads.availability_domains[var.ad_index].name
  display_name        = "finops-k3s"
  shape               = "VM.Standard.A1.Flex" # Ampere A1 = arm64, Always Free

  shape_config {
    ocpus         = var.instance_ocpus
    memory_in_gbs = var.instance_memory_gb
  }

  create_vnic_details {
    subnet_id        = oci_core_subnet.finops.id
    assign_public_ip = true
    hostname_label   = "finops"
  }

  source_details {
    source_type = "image"
    source_id   = local.image_id
  }

  metadata = {
    ssh_authorized_keys = file(var.ssh_public_key_path)
    user_data           = base64encode(file("${path.module}/cloud-init.yaml"))
  }
}
