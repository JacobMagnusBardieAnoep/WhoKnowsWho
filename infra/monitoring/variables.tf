variable "region" {
  description = "The AWS region. Stockholm (eu-north-1): in the EU and close to the site VM in Norway"
  type        = string
  default     = "eu-north-1"
}

variable "prefix" {
  description = "Prefix used in the names of all resources"
  type        = string
  default     = "whoknows"
}

variable "instance_type" {
  description = "The VM size. t3.micro has 2 burstable vCPUs and 1 GiB of memory, enough for Prometheus, Grafana and nginx"
  type        = string
  default     = "t3.micro"
}

variable "disk_size_gb" {
  description = "Size of the VM's disk. Prometheus keeps at most 1 GB of history (compose.yaml)"
  type        = number
  default     = 16
}

variable "ssh_public_key_path" {
  description = "Public half of the SSH key for the VM. The private half is the GitHub secret MONITORING_VM_SSH_KEY"
  type        = string
  default     = "~/.ssh/whoknows-monitoring.pub"
}

variable "ssh_source_range" {
  description = <<-EOT
    Who may reach SSH. The deploy workflow runs on GitHub's runners, whose addresses change, so
    this has to be everyone. SSH accepts keys only, and fail2ban bans addresses that keep failing.
  EOT
  type        = string
  default     = "0.0.0.0/0"
}
