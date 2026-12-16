# Prometheus and Grafana

Prometheus fetches the app's metrics every 5 seconds and stores them. Grafana draws them as dashboards. [metrics.md](metrics.md) explains what each metric measures and why.

Public dashboard: https://grafana.whoknows.swag.dk/grafana/ (`https://whoknows.swag.dk/grafana` redirects there).

## How it fits together

In production Prometheus and Grafana run on their own VM, apart from the site. [monitoring_vm.md](monitoring_vm.md) explains that setup: the VM, how Prometheus reaches the app from there, and how it is deployed. On a developer machine `compose.yaml` runs all of it together. The parts are the same in both:

- The app serves `/metrics` on its internal port 9091.
- `prometheus` scrapes it every 5 seconds and keeps 30 days of history, at most 1 GB, in the `prometheus-data` volume. Locally it scrapes `app:9091` over the compose network ([monitoring/prometheus.yml](../../monitoring/prometheus.yml)); in production it scrapes `https://whoknows.swag.dk/metrics`, which the site's nginx serves to the monitoring VM only ([monitoring/prometheus.production.yml](../../monitoring/prometheus.production.yml)).
- `grafana` reads from `http://prometheus:9090` and stores users and settings in the `grafana-data` volume.
- In production nginx on the monitoring VM serves Grafana over HTTPS. That is the only part reachable from the internet.

Prometheus (9090) and Grafana (3000) are published on `127.0.0.1` only, so they can be reached from the machine itself or through an SSH tunnel, but not from outside.

## Who can do what

Anyone can open the dashboards without logging in, as a read-only viewer. Only the admin can change dashboards, add data sources or create users. Sign-up is turned off.

The admin password is the GitHub secret `GRAFANA_ADMIN_PASSWORD`. The deploy workflow writes it to `/srv/whoknows/grafana.env` on the monitoring VM. It can't contain a `'`.

Grafana reads the password only on its first start and then keeps it in the `grafana-data` volume, so changing the secret later has no effect. To change it, run this on the monitoring VM:

```bash
cd /srv/whoknows
docker compose exec grafana grafana cli admin reset-admin-password '<new password>'
```

Then update the secret to match.

## Dashboards as code

The dashboard is [monitoring/grafana/dashboards/whoknows.json](../../monitoring/grafana/dashboards/whoknows.json), and Grafana loads it on startup together with the Prometheus data source ([monitoring/grafana/provisioning](../../monitoring/grafana/provisioning)). The admin can edit the dashboard in the UI, but the file can overwrite those edits. To keep a change, export the dashboard as JSON from Grafana and commit it in place of the file.

## Running it locally

```bash
docker compose up --build app prometheus grafana
```

- Grafana: http://localhost:3000/grafana/ (admin / admin, from [monitoring/grafana/defaults.env](../../monitoring/grafana/defaults.env))
- Prometheus: http://localhost:9090

nginx doesn't start locally, because it needs the VM's Let's Encrypt certificates.

## Memory on the site VM, before monitoring moved

Until v1.0.1 Prometheus and Grafana ran on the site VM. We chose that for cost (a second VM costs money every month) and simplicity (`/metrics` stayed on the compose network). This section records what that cost in memory, which is one of the two reasons they moved ([monitoring_vm.md](monitoring_vm.md)).

The VM (Standard_B2ats_v2) has 1 GiB of RAM and a 2 GB swap file. Measured with `docker stats` on 2026-12-08, with the whole stack running:

| Container | Memory |
|---|---|
| Grafana | about 170 MB, plus about 80 MB in swap |
| Prometheus | 30 to 50 MB |
| PostgreSQL | 10 to 30 MB |
| App | 10 to 20 MB |
| nginx | under 5 MB |

Grafana is the largest by far. Because part of it sits in swap, the first dashboard request after a quiet period takes about a second, and the site gets slow for a moment when something else needs memory, such as a deploy or the nightly backup.

The load test on 2026-12-15 showed how slow (#188). Grafana 13.4.0 had 114 MB in RAM and 111 MB in swap, and ran 15 datasource plugin processes. While the dashboard was open, each 30-second refresh paged Grafana back in and pushed the app and PostgreSQL out to swap. The VM then waited on the disk 86–96% of the time, and every route took up to 30 seconds, `GET /` too. With the dashboard closed, the VM was 97–98% idle.

After that, in v1.0.1, compose.yaml:

- Loads only Grafana's Prometheus plugin (`GF_PLUGINS_DISABLE_PLUGINS`), which saves about 75 MB.
- Keeps the app and the database out of swap: `memswap_limit` equals `mem_limit`. When memory runs short, the kernel takes it from Grafana and Prometheus.
- Caps Grafana at 320 MB, so a slow dashboard slows down only Grafana. Measured locally, Grafana peaks at 253 MB while it answers every panel.

These limits still apply: the monitoring VM uses the same service definitions.

The kernel used to reserve 192 MB for crash dumps, although the kdump service is disabled. The reservation was removed on 2026-12-08 (`sudo grubby --update-kernel=ALL --remove-args="crashkernel"`, then a reboot), which raised the usable memory from 695 MB to 887 MB. Check: `cat /sys/kernel/kexec_crash_size` prints `0`.
