# The monitoring VM

Prometheus and Grafana run on their own VM, in another cloud than the site. The site (nginx, the
app and PostgreSQL) is on the Azure VM. [prometheus_grafana.md](prometheus_grafana.md) explains
what Prometheus and Grafana do; this page explains where they run and how the two VMs talk.

Public dashboard: https://grafana.whoknows.swag.dk/grafana/ (`https://whoknows.swag.dk/grafana`
redirects there).

## Why on its own VM

Until v1.0.1 everything ran on the one Azure VM. That had two costs:

- **Monitoring went down with the site.** When the VM, nginx or the network was down, Prometheus
  was down too and recorded nothing, so our uptime numbers could not see an outage of the VM.
  The course's monitoring lecture asks "Why do we NOT run our monitoring setup on the same
  server?" for this reason.
- **It took the site's memory.** Grafana and Prometheus used about 245 MiB of the VM's 887 MB.
  In the load test on 2026-12-15, Grafana pushed the app and PostgreSQL into swap and stalled
  the site (#188).

Now Prometheus fetches the metrics from outside, over the internet. `up{job="whoknows"}` is 0
whenever the site VM, its network, nginx or the app does not answer, so it measures what a
visitor would see. The top row of the dashboard shows it: "Site reachable now" (Up or Down),
"Uptime (selected period)" (the share of fetches that succeeded) and "Site reachable over time"
(red where a fetch failed).

Why AWS: we had no Azure student credits left for a second VM, and a new AWS account gets
credits that cover a small VM for six months. The VM is in Stockholm (`eu-north-1`), in the EU
and close to the site VM in Norway. The metrics hold no personal data, only routes, status
codes and counts ([metrics.md](metrics.md)).

## How it fits together

```
          visitors                              visitors of the dashboards
             |                                             |
             v                                             v
+--- site VM (Azure) -----------+           +--- monitoring VM (AWS) ------------+
| nginx :443                    |           | nginx :443                         |
|   /         -> app:8080       |  HTTPS    |   /grafana/ -> grafana:3000        |
|   /metrics  -> app:9091  <----+-----------+-- Prometheus, every 5 s            |
|   /grafana  -> 302 to the     |  only     | Grafana reads from Prometheus      |
|                monitoring VM  |  this IP  |                                    |
| app, PostgreSQL               |           |                                    |
+-------------------------------+           +------------------------------------+
   compose.server.yaml                         compose.monitoring.yaml
```

- **One definition of each service.** [`compose.yaml`](../../compose.yaml) still runs
  everything on one machine, for local development. [`compose.server.yaml`](../../compose.server.yaml)
  and [`compose.monitoring.yaml`](../../compose.monitoring.yaml) take their services from it with
  `extends` and only say which services run on which VM, and what differs there. The deploy
  writes `COMPOSE_FILE` into each VM's `/srv/whoknows/.env`, so plain `docker compose` commands
  on a VM use that VM's file.
- **The metrics path.** The app serves `/metrics` on its own port 9091, which is not published.
  nginx on the site VM passes `https://whoknows.swag.dk/metrics` on to it, for the monitoring
  VM's fixed IP only (`allow` in [`nginx.conf`](../../nginx.conf)); everyone else gets 403.
  Prometheus' side is [`monitoring/prometheus.production.yml`](../../monitoring/prometheus.production.yml).
- **Grafana and HTTPS.** nginx serves Grafana to the internet, with the same image as on the
  site VM and its own config ([`monitoring/nginx.conf.template`](../../monitoring/nginx.conf.template)).
  certbot on the VM gets the Let's Encrypt certificate: the deploy runs
  [`monitoring/get-certificate.sh`](../../monitoring/get-certificate.sh), which asks for one when
  the VM has none for its name and otherwise does nothing. certbot's timer then renews it and
  reloads nginx, so nothing is set up by hand on this VM. Check:
  `sudo certbot renew --dry-run --run-deploy-hooks` on the VM. Prometheus (9090) and Grafana's
  own port (3000) are not reachable from outside: the VM's firewall only opens 22, 80 and 443.
- **The name.** `grafana.whoknows.swag.dk` is a DNS A record to the VM's fixed IP,
  `13.62.133.221`. The name is set in two places: `MONITORING_HOST` in
  [`deploy.yaml`](../../.github/workflows/deploy.yaml) and the redirect in `nginx.conf`. To
  change it, add the new A record, change both and release: the deploy gets the certificate for
  the new name. The old name's certificate stays on the VM until it is removed with
  `sudo certbot delete --cert-name <old name>`.

## The VM is created with Terraform

[`infra/monitoring`](../../infra/monitoring) creates everything in AWS: the VM (t3.micro, Ubuntu
24.04, 16 GB disk), a fixed public IP, the firewall and the SSH key. On its first boot the VM
runs [`setup.sh`](../../infra/monitoring/setup.sh): Docker, certbot, 1 GB of swap and fail2ban.

```bash
cd infra/monitoring
terraform init
terraform plan     # shows what would change
terraform apply
terraform output   # public_ip, ssh_command
```

Terraform reads the AWS access key from the profile in `AWS_PROFILE` (`~/.aws/credentials`), of
an IAM user with the `AmazonEC2FullAccess` policy, and the public SSH key from
`~/.ssh/whoknows-monitoring.pub`.

- **The state is not in git.** `terraform.tfstate` records what exists in AWS and lives on the
  machine that ran `apply`. Without it, `plan` would try to create everything again. Every
  resource is tagged `Project=whoknows`, so they can be found in the AWS console. Moving the
  state to an S3 bucket, so all of us can run `plan`, is the next step.
- **The VM is not replaced by accident.** Prometheus' history is on the VM's disk. Terraform
  ignores a newer Ubuntu image and changes to `setup.sh`; rebuild the VM on purpose with
  `terraform apply -replace=aws_instance.monitoring`. The IP stays the same.
- **Cost:** about 13 USD a month (VM 8, IP 3.60, disk 1.40), paid from the account's credits.

## Deploying

A release to `main` deploys both VMs ([`deploy.yaml`](../../.github/workflows/deploy.yaml)):
first the site VM as before, then the `deploy-monitoring` job, which copies `compose.yaml`,
`compose.monitoring.yaml` and `monitoring/` to the monitoring VM, gets the certificate if it is
missing, checks the Prometheus and nginx config files, and starts the stack. It ends by checking that Grafana answers over HTTPS and that
Prometheus reaches the app (`up == 1`). A release is only tagged when both VMs are deployed.

GitHub secrets for the monitoring VM: `MONITORING_VM_HOST` (the IP), `MONITORING_VM_USER`
(`ubuntu`), `MONITORING_VM_SSH_KEY`, and `GRAFANA_ADMIN_PASSWORD` as before.

To look at Prometheus directly, open an SSH tunnel and browse to http://localhost:9090:

```bash
ssh -i ~/.ssh/whoknows-monitoring -L 9090:localhost:9090 ubuntu@13.62.133.221
```

## What can go wrong

| If | Then |
|---|---|
| The site VM is down | The dashboards still work and show it: "Site reachable now" says Down, and the other graphs have a gap |
| The monitoring VM is down | The site is not affected. Metrics for that time are lost, because the app only holds the current totals |
| The monitoring VM gets a new IP | Prometheus gets 403 from `/metrics`, and the dashboard's name points nowhere. Update `allow` in `nginx.conf`, the DNS A record and the secret `MONITORING_VM_HOST` |

Not done: no alert is sent when `up` turns 0. We see an outage on the dashboard, not in a
message.
