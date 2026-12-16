#!/bin/bash
# Runs once as root, on the VM's first boot (user_data in main.tf). The log is in
# /var/log/cloud-init-output.log on the VM.
set -euxo pipefail
export DEBIAN_FRONTEND=noninteractive

# 1 GB of swap, so a memory peak slows the VM down instead of killing a container
fallocate -l 1G /swapfile
chmod 600 /swapfile
mkswap /swapfile
swapon /swapfile
echo '/swapfile none swap sw 0 0' >> /etc/fstab

# Docker with the Compose plugin, from Docker's own package repository: Ubuntu's own packages
# are older, and compose.monitoring.yaml needs a recent Compose (extends with !override)
apt-get update
apt-get install -y ca-certificates curl
install -m 0755 -d /etc/apt/keyrings
curl -fsSL https://download.docker.com/linux/ubuntu/gpg -o /etc/apt/keyrings/docker.asc
chmod a+r /etc/apt/keyrings/docker.asc
echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/ubuntu $(. /etc/os-release && echo "$VERSION_CODENAME") stable" \
  > /etc/apt/sources.list.d/docker.list
apt-get update
apt-get install -y docker-ce docker-ce-cli containerd.io docker-compose-plugin

# SSH: this image already accepts keys only. Also refuse root, as on the site VM
# (Docs/security/hardening.md); we log in as ubuntu.
echo 'PermitRootLogin no' > /etc/ssh/sshd_config.d/50-whoknows.conf
systemctl restart ssh

# fail2ban bans an address for 10 minutes after 5 failed SSH logins. On Ubuntu the sshd jail is
# on by default.
apt-get install -y fail2ban
systemctl enable --now fail2ban

# certbot gets and renews the Let's Encrypt certificate for nginx. The deploy asks for the
# certificate (monitoring/get-certificate.sh), because only the deploy knows the VM's public
# name. The package's systemd timer then renews it. certbot writes its challenge files to
# /var/www/certbot, which nginx serves.
apt-get install -y certbot
install -d /var/www/certbot

# The deploy workflow logs in as ubuntu, runs docker and writes to /srv/whoknows
usermod -aG docker ubuntu
install -d -o ubuntu -g ubuntu /srv/whoknows
