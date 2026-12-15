# Production on three Google Cloud VMs

Production runs on three VMs in Google Cloud, created with Terraform in [`core/`](../../core/). Each VM runs
one part of the stack with Docker Compose.

| VM | Runs | Private IP | Public IP | Compose file |
|---|---|---|---|---|
| `core-server` | nginx, the app, the `migrate` job | 10.0.2.10 | yes | [`compose.server.yaml`](../../compose.server.yaml) |
| `core-database` | PostgreSQL, the nightly backup | 10.0.2.12 | no | [`compose.database.yaml`](../../compose.database.yaml) |
| `core-monitoring` | Prometheus, Grafana | 10.0.2.11 | no | [`compose.monitoring.yaml`](../../compose.monitoring.yaml) |

Only the server can be reached from the internet. The database and monitoring VMs reach the
internet through Cloud NAT (for apt and `docker pull`), and you reach them over SSH with the
server as jump host:

```bash
ssh adminuser@<server-public-ip>
ssh -J adminuser@<server-public-ip> adminuser@10.0.2.12   # database
ssh -J adminuser@<server-public-ip> adminuser@10.0.2.11   # monitoring
```

`terraform output ssh_command` in `core/` prints these commands with the real IP.

## How the compose files fit together

[`compose.yaml`](../../compose.yaml) still runs everything on one machine, for local development.
Each `compose.<role>.yaml` takes its services from `compose.yaml` with `extends` and only changes
what is different when the services run on separate VMs:

- **Ports on the private IP.** PostgreSQL (5432), the app's `/metrics` (9091) and Grafana (3000)
  are published on their VM's private IP, so the other VMs can reach them. The GCP firewall only
  lets the VM that needs a port reach it.
- **The same host names.** `extra_hosts` points `db`, `grafana` and `app` at the other VMs' private
  IPs. That is why `nginx.conf`, `monitoring/prometheus.yml` and the app's `DATABASE_URL` are the
  same as in local development.
- **No `depends_on` across VMs.** Compose can only wait for services in its own file.

On each VM, `/srv/whoknows/.env` sets `COMPOSE_FILE` to that VM's file, so plain `docker compose ...`
commands (including `scripts/backup-db.sh`) use it without `-f`.

To check that a file is valid on your machine:

```bash
POSTGRES_PASSWORD=x SERVER_IP=10.0.2.10 DATABASE_IP=10.0.2.12 MONITORING_IP=10.0.2.11 \
  docker compose -f compose.server.yaml config
```

## Deploy

[`deploy.yaml`](../../.github/workflows/deploy.yaml) deploys the VMs in this order:

1. **Database**: writes `.env`, copies the files, installs the backup cron job and starts
   PostgreSQL. It waits until PostgreSQL is healthy.
2. **Monitoring**: writes `.env` and `grafana.env`, copies the files and starts Prometheus and
   Grafana.
3. **Server**: writes `.env`, copies the files, validates `nginx.conf`, runs the migrations
   against the database VM, starts nginx and the app, then checks that the site answers.

A failed step on any VM stops the deploy, and no release is created. The server goes last, so a
failure on the database or monitoring VM stops the deploy while the old app is still serving.

### GitHub secrets

| Secret | Value |
|---|---|
| `GCP_SERVER_HOST` | The server's public IP (`terraform output public_ip_address`) |
| `GCP_VM_USER` | `adminuser` |
| `GCP_VM_SSH_KEY` | The private key that matches `ssh_public_key_path` in `core/terraform.tfvars` |
| `SESSION_HASH_KEY`, `POSTGRES_PASSWORD`, `GRAFANA_ADMIN_PASSWORD` | Unchanged |

The server pulls the private app image with the deploy job's own `GITHUB_TOKEN`: it logs in to
ghcr.io just before the pull and out again right after, so no GitHub token is stored on the VM.

The private IPs are not secrets: they are fixed in `core/variables.tf` and set at the top of
`deploy.yaml`. If you change them in Terraform, change them in both places.

## Moving from the Azure VM (one time)

The new VMs start empty. Do these steps once, in this order. `whoknows.swag.dk` keeps pointing at
Azure until step 6, so the new VMs can be tested on `gcp.whoknows.swag.dk` first and users see no
downtime.

1. **Create the VMs**: `terraform apply` in `core/`.
2. **Add the GitHub secrets** in the table above.
3. **DNS.** Add an A record `gcp.whoknows.swag.dk` with the server's public IP. Lower the TTL of
   `whoknows.swag.dk` and `www.whoknows.swag.dk` (e.g. to 300 seconds) at least one old TTL
   before step 6, so the switch spreads quickly.
4. **TLS certificate on the server.** nginx cannot start without the certificate in
   `/etc/letsencrypt/live/whoknows.swag.dk/`. One certificate covers all three names. The main
   domain still points at Azure, so Let's Encrypt cannot check it over HTTP; it checks DNS (TXT)
   records instead:

   ```bash
   sudo apt-get install -y certbot
   sudo mkdir -p /var/www/certbot
   sudo certbot certonly --manual --preferred-challenges dns \
     --cert-name whoknows.swag.dk \
     -d whoknows.swag.dk -d www.whoknows.swag.dk -d gcp.whoknows.swag.dk
   ```

   certbot shows one TXT record at a time (`_acme-challenge.whoknows.swag.dk`,
   `_acme-challenge.www.whoknows.swag.dk`, `_acme-challenge.gcp.whoknows.swag.dk`). Add each at
   the DNS provider and press Enter for the next. Before the last Enter, check from your own
   machine that all three are visible:

   ```bash
   for n in gcp. www. ""; do dig +short TXT _acme-challenge.${n}whoknows.swag.dk @1.1.1.1; done
   ```

   `sudo certbot certificates` should then list all three names. The TXT records can be deleted
   afterwards. A certificate made with `--manual` does not renew by itself: step 7 fixes that.
5. **Deploy**: re-run the latest deploy, or merge the next release. The database VM gets an empty
   database with the tables from the migrations. Test the site on `https://gcp.whoknows.swag.dk`.
6. **Copy the data and switch DNS.** Take a fresh backup on the Azure VM and restore it on the
   database VM (see below). Then point `whoknows.swag.dk` and `www.whoknows.swag.dk` at the
   server's public IP. Do it while the site is quiet: users who sign up on the old VM after the
   backup are not copied.
7. **Renew the certificate through nginx.** Once the main domain points at the server, switch
   renewal to webroot (nginx serves `/var/www/certbot`) and reload nginx after each renewal. Do
   it within 60 days of step 4; the certificate lasts 90:

   ```bash
   sudo certbot reconfigure --cert-name whoknows.swag.dk --webroot -w /var/www/certbot \
     --deploy-hook "cd /srv/whoknows && docker compose exec nginx nginx -s reload"
   sudo certbot renew --dry-run
   ```

   `reconfigure` runs a test renewal, so it fails while the main domain still points at Azure.
8. **Turn off the Azure VM** once the site works on Google Cloud, and delete the `AZURE_VM_*`
   secrets.

## Restore a backup

The nightly backups are on the database VM in `/var/backups/whoknows`. Restoring replaces all
data. The app runs on the server and the database on the database VM, so stop the app first:

```bash
# On the server
cd /srv/whoknows && docker compose stop app

# On the database VM (copy the .dump file there first, e.g. with scp -J)
cd /srv/whoknows
docker compose exec -T db psql -U postgres -c "DROP TABLE IF EXISTS schema_migrations"
sudo cat /var/backups/whoknows/whoknows-<timestamp>.dump |
  docker compose exec -T db pg_restore -h 127.0.0.1 -U postgres --clean --if-exists --no-owner --dbname postgres

# On the server: bring schema_migrations back in step, then start the app
cd /srv/whoknows && docker compose run --rm migrate && docker compose start app
```

[`postgres_migration.md`](../database/postgres_migration.md) explains why `schema_migrations` is
dropped and rebuilt.
