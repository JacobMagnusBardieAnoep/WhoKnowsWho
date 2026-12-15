terraform {
  required_providers {
    google = {
      source  = "hashicorp/google"
      version = "=8.12.0"
    }
  }
}

provider "google" {
  project = var.project_id
  region  = var.region
  zone    = var.zone
}

locals {
  # One network tag per VM role. Firewall rules target VMs by these tags.
  tags = {
    server     = "${var.prefix}-server"
    monitoring = "${var.prefix}-monitoring"
    database   = "${var.prefix}-database"
  }

  # monitoring and database have no public IP: they are reached through the server
  private_vms = { for name, vm in var.vms : name => vm if name != "server" }

  ssh_keys_metadata = {
    ssh-keys               = "${var.admin_username}:${trimspace(file(pathexpand(var.ssh_public_key_path)))}"
    block-project-ssh-keys = "true"
  }
}

# ==============================================================================================
# Network
# ==============================================================================================

# GCP has no resource groups: everything lives in the project.
resource "google_compute_network" "core" {
  name                    = "${var.prefix}-vpc"
  auto_create_subnetworks = false
}

resource "google_compute_subnetwork" "core" {
  name          = "${var.prefix}-internal"
  region        = var.region
  network       = google_compute_network.core.id
  ip_cidr_range = "10.0.2.0/24"
}

# Static external IP for the server, the only VM with a public IP.
# STANDARD tier is cheaper than PREMIUM for outbound traffic.
resource "google_compute_address" "server" {
  name         = "${var.prefix}-server-publicip"
  region       = var.region
  address_type = "EXTERNAL"
  network_tier = "STANDARD"
}

# Cloud NAT lets the private VMs reach the internet (apt, docker pull)
# without having a public IP of their own. Nothing can connect in through it.
resource "google_compute_router" "core" {
  name    = "${var.prefix}-router"
  region  = var.region
  network = google_compute_network.core.id
}

resource "google_compute_router_nat" "core" {
  name                               = "${var.prefix}-nat"
  router                             = google_compute_router.core.name
  region                             = var.region
  nat_ip_allocate_option             = "AUTO_ONLY"
  source_subnetwork_ip_ranges_to_nat = "LIST_OF_SUBNETWORKS"

  subnetwork {
    name                    = google_compute_subnetwork.core.id
    source_ip_ranges_to_nat = ["ALL_IP_RANGES"]
  }
}

# ==============================================================================================
# Firewall rules (the Azure network security group)
# source_tags only match traffic between VMs on their internal IPs.
# ==============================================================================================

# Internet -> server: nginx (HTTP/HTTPS) and the app's API
resource "google_compute_firewall" "server_web" {
  name          = "${var.prefix}-allow-web"
  network       = google_compute_network.core.name
  direction     = "INGRESS"
  priority      = 100
  source_ranges = ["0.0.0.0/0"]
  target_tags   = [local.tags.server]

  allow {
    protocol = "tcp"
    ports    = [for p in var.server_open_ports : tostring(p)]
  }
}

# You -> server: SSH
resource "google_compute_firewall" "server_ssh" {
  name          = "${var.prefix}-allow-ssh"
  network       = google_compute_network.core.name
  direction     = "INGRESS"
  priority      = 1000
  source_ranges = [var.ssh_source_range]
  target_tags   = [local.tags.server]

  allow {
    protocol = "tcp"
    ports    = ["22"]
  }
}

# server -> monitoring, database: SSH through the server as jump host
resource "google_compute_firewall" "bastion_ssh" {
  name        = "${var.prefix}-allow-bastion-ssh"
  network     = google_compute_network.core.name
  direction   = "INGRESS"
  priority    = 1000
  source_tags = [local.tags.server]
  target_tags = [local.tags.monitoring, local.tags.database]

  allow {
    protocol = "tcp"
    ports    = ["22"]
  }
}

# server (app), monitoring (postgres exporter) -> database: PostgreSQL
resource "google_compute_firewall" "database_postgres" {
  name        = "${var.prefix}-allow-postgres"
  network     = google_compute_network.core.name
  direction   = "INGRESS"
  priority    = 100
  source_tags = [local.tags.server, local.tags.monitoring]
  target_tags = [local.tags.database]

  allow {
    protocol = "tcp"
    ports    = ["5432"]
  }
}

# monitoring (Prometheus) -> server, database: scrape metrics
resource "google_compute_firewall" "monitoring_scrape" {
  name        = "${var.prefix}-allow-metrics"
  network     = google_compute_network.core.name
  direction   = "INGRESS"
  priority    = 100
  source_tags = [local.tags.monitoring]
  target_tags = [local.tags.server, local.tags.database]

  allow {
    protocol = "tcp"
    ports    = [for p in var.metrics_ports : tostring(p)]
  }
}

# server (nginx /grafana/) -> monitoring: Grafana
resource "google_compute_firewall" "monitoring_grafana" {
  name        = "${var.prefix}-allow-grafana"
  network     = google_compute_network.core.name
  direction   = "INGRESS"
  priority    = 100
  source_tags = [local.tags.server]
  target_tags = [local.tags.monitoring]

  allow {
    protocol = "tcp"
    ports    = ["3000"]
  }
}

# ==============================================================================================
# Virtual machines
# ==============================================================================================

resource "google_compute_instance" "server" {
  name         = "${var.prefix}-server"
  machine_type = var.vms.server.machine_type
  zone         = var.zone
  tags         = [local.tags.server]

  boot_disk {
    initialize_params {
      image = var.image
      size  = var.vms.server.disk_size_gb
      type  = "pd-standard"
    }
  }

  network_interface {
    subnetwork = google_compute_subnetwork.core.id
    network_ip = var.vms.server.private_ip

    access_config {
      nat_ip       = google_compute_address.server.address
      network_tier = "STANDARD"
    }
  }

  # Spot VMs cost far less but Google can stop them at any time
  scheduling {
    provisioning_model          = var.vms.server.spot ? "SPOT" : "STANDARD"
    preemptible                 = var.vms.server.spot
    automatic_restart           = !var.vms.server.spot
    on_host_maintenance         = var.vms.server.spot ? "TERMINATE" : "MIGRATE"
    instance_termination_action = var.vms.server.spot ? "STOP" : null
  }

  metadata = local.ssh_keys_metadata

  # The SSH firewall rule must exist before the provisioner tries to connect
  depends_on = [google_compute_firewall.server_ssh]

  provisioner "remote-exec" {
    inline = split("\n", templatefile("${path.module}/inline_commands.sh", {}))
    connection {
      type        = "ssh"
      user        = var.admin_username
      private_key = file(pathexpand(var.ssh_private_key_path))
      host        = self.network_interface[0].access_config[0].nat_ip
      timeout     = "2m"
    }
  }
}

resource "google_compute_instance" "private" {
  for_each = local.private_vms

  name         = "${var.prefix}-${each.key}"
  machine_type = each.value.machine_type
  zone         = var.zone
  tags         = [local.tags[each.key]]

  boot_disk {
    initialize_params {
      image = var.image
      size  = each.value.disk_size_gb
      type  = "pd-standard"
    }
  }

  # No access_config block = no public IP
  network_interface {
    subnetwork = google_compute_subnetwork.core.id
    network_ip = each.value.private_ip
  }

  scheduling {
    provisioning_model          = each.value.spot ? "SPOT" : "STANDARD"
    preemptible                 = each.value.spot
    automatic_restart           = !each.value.spot
    on_host_maintenance         = each.value.spot ? "TERMINATE" : "MIGRATE"
    instance_termination_action = each.value.spot ? "STOP" : null
  }

  metadata = local.ssh_keys_metadata

  # Needs the server (jump host), the NAT (internet for apt) and the SSH rule before provisioning
  depends_on = [
    google_compute_instance.server,
    google_compute_router_nat.core,
    google_compute_firewall.bastion_ssh,
  ]

  provisioner "remote-exec" {
    inline = split("\n", templatefile("${path.module}/inline_commands.sh", {}))
    connection {
      type        = "ssh"
      user        = var.admin_username
      private_key = file(pathexpand(var.ssh_private_key_path))
      host        = self.network_interface[0].network_ip
      timeout     = "2m"

      bastion_host        = google_compute_address.server.address
      bastion_user        = var.admin_username
      bastion_private_key = file(pathexpand(var.ssh_private_key_path))
    }
  }
}

# ==============================================================================================
# Renames: the network resources were called core_infra. These tell Terraform to rename them in
# the state instead of destroying and recreating them. Safe to delete after one apply.
# ==============================================================================================

moved {
  from = google_compute_network.core_infra
  to   = google_compute_network.core
}

moved {
  from = google_compute_subnetwork.core_infra
  to   = google_compute_subnetwork.core
}

moved {
  from = google_compute_router.core_infra
  to   = google_compute_router.core
}

moved {
  from = google_compute_router_nat.core_infra
  to   = google_compute_router_nat.core
}
