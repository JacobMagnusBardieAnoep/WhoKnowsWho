# Prometheus and Grafana

Prometheus fetches the app's metrics every 5 seconds and stores them. Grafana draws them as dashboards. [metrics.md](metrics.md) explains what each metric measures and why.

Public dashboard: https://whoknows.swag.dk/grafana/

## How it fits together

All of it runs in `compose.yaml` on the same VM as the app:

- The app serves `/metrics` on its internal port 9091.
- `prometheus` scrapes `app:9091` over the compose network ([monitoring/prometheus.yml](../../monitoring/prometheus.yml)) and keeps 30 days of history, at most 1 GB, in the `prometheus-data` volume.
- `grafana` reads from `http://prometheus:9090` and stores users and settings in the `grafana-data` volume.
- nginx forwards `https://whoknows.swag.dk/grafana/` to Grafana. That is the only part reachable from the internet.

Prometheus (9090) and Grafana (3000) are published on `127.0.0.1` only, so they can be reached from the VM itself or through an SSH tunnel, but not from outside.

## Who can do what

Anyone can open the dashboards without logging in, as a read-only viewer. Only the admin can change dashboards, add data sources or create users. Sign-up is turned off.

The admin password is the GitHub secret `GRAFANA_ADMIN_PASSWORD`. The deploy workflow writes it to `/srv/whoknows/grafana.env` on the VM. It can't contain a `'`.

Grafana reads the password only on its first start and then keeps it in the `grafana-data` volume, so changing the secret later has no effect. To change it, run this on the VM:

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

On the VM, open an SSH tunnel to see Prometheus directly:

```bash
ssh -L 9090:localhost:9090 <user>@<vm-ip>
```

## Why on the same VM

The course recommends running monitoring on a different server, so it keeps working when the app's server fails. We run it on the same VM.

- Cost: a second VM costs money every month. On the same VM it is free.
- Simplicity: Prometheus reaches the app over the compose network, so `/metrics` stays private and no extra ports or firewall rules are needed.
- Risk: if the VM goes down, the dashboards go down with it, so they can't show the outage. Our Postman monitoring runs outside the VM and still catches that.
- Risk: Prometheus and Grafana share the VM's memory and disk with the app. Retention is capped at 1 GB for that reason.

## Memory on the VM

The VM (Standard_B2ats_v2) has 1 GiB of RAM and a 2 GB swap file. Measured with `docker stats` on 2026-12-08, with the whole stack running:

| Container | Memory |
|---|---|
| Grafana | about 170 MB, plus about 80 MB in swap |
| Prometheus | 30 to 50 MB |
| PostgreSQL | 10 to 30 MB |
| App | 10 to 20 MB |
| nginx | under 5 MB |

Grafana is the largest by far. Because part of it sits in swap, the first dashboard request after a quiet period takes about a second, and the site gets slow for a moment when something else needs memory, such as a deploy or the nightly backup.

The [load test](load_test.md) on 2026-12-15 showed how slow (#188). Grafana 13.4.0 had 114 MB in RAM and 111 MB in swap, and ran 15 datasource plugin processes. While the dashboard was open, each 30-second refresh paged Grafana back in and pushed the app and PostgreSQL out to swap. The VM then waited on the disk 86–96% of the time, and every route took up to 30 seconds, `GET /` too. With the dashboard closed, the VM was 97–98% idle.

Since then compose.yaml:

- Loads only Grafana's Prometheus plugin (`GF_PLUGINS_DISABLE_PLUGINS`), which saves about 75 MB.
- Keeps the app and the database out of swap: `memswap_limit` equals `mem_limit`. When memory runs short, the kernel takes it from Grafana and Prometheus.
- Caps Grafana at 320 MB, so a slow dashboard slows down only Grafana. Measured locally, Grafana peaks at 253 MB while it answers every panel.

The kernel used to reserve 192 MB for crash dumps, although the kdump service is disabled. The reservation was removed on 2026-12-08 (`sudo grubby --update-kernel=ALL --remove-args="crashkernel"`, then a reboot), which raised the usable memory from 695 MB to 887 MB. Check: `cat /sys/kernel/kexec_crash_size` prints `0`.
