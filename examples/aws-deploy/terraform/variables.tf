# --- OCI auth (from your API key; see the .tfvars.example) ---------------------
variable "tenancy_ocid" { type = string }
variable "user_ocid" { type = string }
variable "fingerprint" { type = string }
variable "private_key_path" { type = string }
variable "region" {
  type    = string
  default = "us-ashburn-1"
}

variable "compartment_ocid" {
  type        = string
  description = "Compartment to create resources in (often == tenancy_ocid for a personal account)."
}

# --- Instance sizing (Always Free Ampere A1) -----------------------------------
# Free allocation is up to 4 OCPUs / 24GB across all Ampere instances. The guide
# suggests starting at ~2 OCPU / 12GB, which comfortably runs the whole stack.
variable "instance_ocpus" {
  type    = number
  default = 2
}
variable "instance_memory_gb" {
  type    = number
  default = 12
}

variable "ssh_public_key_path" {
  type        = string
  description = "Path to the SSH public key to install on the VM (e.g. ~/.ssh/id_ed25519.pub)."
}

# Ubuntu 22.04 arm64 image. Leave blank to let the data source pick the latest.
variable "ubuntu_image_ocid" {
  type    = string
  default = ""
}

# Your IP (CIDR) for SSH. Default is open; tighten this to "x.x.x.x/32".
variable "ssh_ingress_cidr" {
  type    = string
  default = "0.0.0.0/0"
}
