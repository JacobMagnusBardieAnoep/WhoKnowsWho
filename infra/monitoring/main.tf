# The monitoring VM on AWS: Prometheus, Grafana and nginx (compose.monitoring.yaml).
# See Docs/monitoring/monitoring_vm.md for how to use this and how the pieces fit together.

terraform {
  required_version = ">= 1.9"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "= 6.75.0"
    }
  }
}

provider "aws" {
  region = var.region

  # Every resource gets these tags, so they can be found in the AWS console without the state
  default_tags {
    tags = {
      Project   = "whoknows"
      Component = "monitoring"
      ManagedBy = "terraform"
    }
  }
}

# ==============================================================================================
# Network: a new AWS account has a default VPC with public subnets in every region. One VM
# with a public IP needs nothing more.
# ==============================================================================================

data "aws_vpc" "default" {
  default = true
}

# The firewall. Inbound: HTTP and HTTPS for Grafana (certbot needs port 80 to get the
# certificate), and SSH. Everything else, Prometheus (9090) and Grafana's own port (3000)
# included, is closed.
resource "aws_security_group" "monitoring" {
  name        = "${var.prefix}-monitoring"
  description = "WhoKnows monitoring VM: HTTP, HTTPS and SSH in, everything out"
  vpc_id      = data.aws_vpc.default.id
}

resource "aws_vpc_security_group_ingress_rule" "web" {
  for_each = toset(["80", "443"])

  security_group_id = aws_security_group.monitoring.id
  description       = "Grafana through nginx"
  cidr_ipv4         = "0.0.0.0/0"
  ip_protocol       = "tcp"
  from_port         = tonumber(each.value)
  to_port           = tonumber(each.value)
}

resource "aws_vpc_security_group_ingress_rule" "ssh" {
  security_group_id = aws_security_group.monitoring.id
  description       = "SSH for the deploy workflow and for us"
  cidr_ipv4         = var.ssh_source_range
  ip_protocol       = "tcp"
  from_port         = 22
  to_port           = 22
}

# Outbound: scrape the site, pull images, install packages, ask for the certificate
resource "aws_vpc_security_group_egress_rule" "all" {
  security_group_id = aws_security_group.monitoring.id
  description       = "All outbound traffic"
  cidr_ipv4         = "0.0.0.0/0"
  ip_protocol       = "-1"
}

# ==============================================================================================
# The VM
# ==============================================================================================

# The newest Ubuntu 24.04 LTS image published by Canonical
data "aws_ami" "ubuntu" {
  most_recent = true
  owners      = ["099720109477"]

  filter {
    name   = "name"
    values = ["ubuntu/images/hvm-ssd-gp3/ubuntu-noble-24.04-amd64-server-*"]
  }
}

resource "aws_key_pair" "deploy" {
  key_name   = "${var.prefix}-monitoring"
  public_key = trimspace(file(pathexpand(var.ssh_public_key_path)))
}

resource "aws_instance" "monitoring" {
  ami                    = data.aws_ami.ubuntu.id
  instance_type          = var.instance_type
  key_name               = aws_key_pair.deploy.key_name
  vpc_security_group_ids = [aws_security_group.monitoring.id]

  # Installs Docker, swap and fail2ban on the first boot, so nothing is set up by hand
  user_data = file("${path.module}/setup.sh")

  root_block_device {
    volume_type = "gp3"
    volume_size = var.disk_size_gb
    encrypted   = true
  }

  # The VM's metadata service only answers requests that carry a session token (IMDSv2), so a
  # container tricked into fetching a URL cannot read the VM's credentials from it
  metadata_options {
    http_tokens = "required"
  }

  tags = {
    Name = "${var.prefix}-monitoring"
  }

  lifecycle {
    # Prometheus' history lives on this VM's disk. Canonical publishes a new image every few
    # weeks, and a changed image or setup script would make Terraform replace the VM and its
    # disk. Ignore both: to rebuild the VM on purpose, use `terraform apply -replace`.
    ignore_changes = [ami, user_data]
  }
}

# A fixed public IP: it stays the same when the VM is stopped, started or replaced. The site's
# nginx only lets this IP read /metrics, and the VM's public name is built from it.
resource "aws_eip" "monitoring" {
  domain   = "vpc"
  instance = aws_instance.monitoring.id

  tags = {
    Name = "${var.prefix}-monitoring"
  }
}
