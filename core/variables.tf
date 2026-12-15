variable "project_id" {
  description = "The Google Cloud project ID"
  type        = string
}

variable "prefix" {
  description = "Prefix used in the names of all resources (lowercase letters, digits and hyphens)"
  type        = string
  default     = "core-infra"
}

variable "region" {
  description = "The Google Cloud region. The free e2-micro is only free in us-west1, us-central1 and us-east1"
  type        = string
  default     = "us-central1"
}

variable "zone" {
  description = "The zone in the region that the VMs run in"
  type        = string
  default     = "us-central1-a"
}

variable "vms" {
  description = <<-EOT
    The three VMs. machine_type: e2-micro (2 shared vCPU, 1 GB) is cheapest, e2-small has 2 GB.
    spot: much cheaper, but Google can stop the VM at any time (it stays stopped until you start it).
    The free tier covers one standard (non-spot) e2-micro and 30 GB standard disk in total.
  EOT
  type = map(object({
    machine_type = string
    spot         = bool
    disk_size_gb = number
    private_ip   = string
  }))
  default = {
    # Free tier e2-micro: nginx + the app
    server = {
      machine_type = "e2-micro"
      spot         = false
      disk_size_gb = 10
      private_ip   = "10.0.2.10"
    }
    # Prometheus + Grafana: fine to be interrupted now and then, so spot
    monitoring = {
      machine_type = "e2-micro"
      spot         = false
      disk_size_gb = 10
      private_ip   = "10.0.2.11"
    }
    # PostgreSQL: never spot, the database must stay up
    database = {
      machine_type = "e2-micro"
      spot         = false
      disk_size_gb = 10
      private_ip   = "10.0.2.12"
    }
  }

  validation {
    condition     = toset(keys(var.vms)) == toset(["server", "monitoring", "database"])
    error_message = "vms must have exactly the keys server, monitoring and database."
  }
  validation {
    condition     = alltrue([for vm in values(var.vms) : vm.disk_size_gb >= 10])
    error_message = "The Ubuntu image needs a disk of at least 10 GB."
  }
}

variable "image" {
  description = "The boot disk image, as project/family"
  type        = string
  default     = "ubuntu-os-cloud/ubuntu-2604-lts-amd64"
}

variable "admin_username" {
  description = "The admin user on the virtual machines"
  type        = string
  default     = "adminuser"
}

variable "ssh_public_key_path" {
  description = "Path to the public SSH key that is installed on the VMs"
  type        = string

  validation {
    condition     = fileexists(pathexpand(var.ssh_public_key_path))
    error_message = "No public key at ssh_public_key_path. Set ssh_public_key_path in terraform.tfvars to an existing key."
  }
}

variable "ssh_private_key_path" {
  description = "Path to the private SSH key used by the provisioner"
  type        = string

  validation {
    condition     = fileexists(pathexpand(var.ssh_private_key_path))
    error_message = "No private key at ssh_private_key_path. Set ssh_private_key_path in terraform.tfvars to an existing key."
  }
}

variable "ssh_source_range" {
  description = "Who may SSH into the server, e.g. your own IP as \"1.2.3.4/32\". \"0.0.0.0/0\" allows everyone"
  type        = string
  default     = "0.0.0.0/0"
}

variable "server_open_ports" {
  description = "Inbound TCP ports on the server open to the internet (nginx HTTP/HTTPS and the app API)"
  type        = list(number)
  default     = [80, 443, 8080]
}

variable "metrics_ports" {
  description = "Ports Prometheus may scrape on the server and database (app metrics, node exporter, postgres exporter)"
  type        = list(number)
  default     = [9091, 9100, 9187]
}
