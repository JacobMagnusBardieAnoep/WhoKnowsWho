# Server and pipeline hardening

What is hardened, where it is configured, and how to check it (issues #85 and #123).

## Pipeline

Based on GitHub's [security hardening for GitHub Actions](https://docs.github.com/en/actions/security-for-github-actions/security-guides/security-hardening-for-github-actions).

| What | Where | Why |
|---|---|---|
| Least-privilege tokens | `permissions:` in every workflow; `deploy.yaml` starts from `permissions: {}` and each job asks for what it needs | A step that is tricked into running other code can only do what the token allows |
| Third-party actions pinned to a commit SHA, with the version as a comment | `uses:` lines in `.github/workflows/` | A tag can be moved to other code, a SHA cannot |
| The VMs' SSH keys are only handed to OpenSSH on the runner, never to a third-party action | the `Set up SSH to ...` steps in `deploy.yaml` and `scrape.yaml` | Copying and running scripts on the VMs is plain `ssh` and `tar`, so no outside code ever holds a key that logs in to production. Secrets for the VM go over the SSH connection's stdin, so they are not in the VM's process list |
| Pins kept up to date | `github-actions` in `.github/dependabot.yml` | Dependabot updates the SHA and the version comment together, so pinning does not mean falling behind |
| No untrusted input inside `run:` scripts | `release-check.yaml` passes the PR title through `env:` | Text an outsider controls must not become part of a shell script |

## Image

| What | Where | Check |
|---|---|---|
| Trivy scans the app image on every pull request and fails on HIGH/CRITICAL vulnerabilities that have a fix | `trivy` job in `ci.yaml` | The `Trivy image scan` check on the pull request |
| Alpine packages are upgraded while building | `apk upgrade` in `Dockerfile` | The Trivy table shows 0 for the alpine target |
| The app runs as a non-root user (10001) | `USER` in `Dockerfile` | `docker compose exec app id` |

Vulnerabilities without a fix are not reported, because there is nothing to upgrade to yet.

The third-party images (nginx, Grafana, Prometheus) are not scanned. A finding there can only be
fixed by a newer image, which Dependabot (`docker-compose`) proposes. For reference, on
2026-12-08 a scan of `nginx:1.31-alpine` showed 13 fixable HIGH findings in busybox, openssl and
libxml2, the same base-image lag that `apk upgrade` solves for our own image.

## Web server

| What | Where | Check |
|---|---|---|
| The nginx version is not shown in the `Server` header or on error pages | `server_tokens off` in `nginx.conf` | `curl -sI https://whoknows.swag.dk/ \| grep -i server` prints `Server: nginx` |
| Prometheus and the Grafana port are bound to localhost on the monitoring VM, and its firewall only opens 22, 80 and 443; Grafana is public only through nginx | `ports:` in `compose.yaml`; the security group in `infra/monitoring/main.tf` | `sudo ss -tlnp` on the monitoring VM shows `127.0.0.1:9090` and `127.0.0.1:3000` |
| The app's metrics answer the monitoring VM only | `allow` and `deny all` on `/metrics` in `nginx.conf` | `curl -s -o /dev/null -w '%{http_code}\n' https://whoknows.swag.dk/metrics` prints `403` from anywhere else |
| HTTPS only: browsers go straight to HTTPS for a year (HSTS) | `Strict-Transport-Security` in `nginx.conf` | `curl -sI https://whoknows.swag.dk/ \| grep -i strict` |
| The app's pages run scripts, styles and images from our own site only, never inline code, so HTML that slips into a page cannot run JavaScript | `Content-Security-Policy` in `nginx.conf`; the search page's script is in `frontend/static/search.js` | `curl -sI https://whoknows.swag.dk/ \| grep -i content-security`; the browser console shows no CSP errors |
| Our pages cannot be shown inside another site's frame (clickjacking) | `X-Frame-Options: DENY` and `frame-ancestors 'none'` | `curl -sI https://whoknows.swag.dk/ \| grep -i x-frame` |
| Browsers do not guess a file's type from its content | `X-Content-Type-Options: nosniff` | `curl -sI https://whoknows.swag.dk/static/style.css \| grep -i nosniff` |
| Links to other sites send our domain, not the full URL with the search query | `Referrer-Policy: strict-origin-when-cross-origin` | `curl -sI https://whoknows.swag.dk/ \| grep -i referrer` |

Swagger UI (`/swagger/`) needs inline scripts, so it gets no Content-Security-Policy from nginx.
Tested on 2026-12-15 with the compose stack behind nginx and a headless Chromium: search (button
and Enter), register, log out, log in, weather, about and Swagger UI all work with no CSP errors.

Grafana is not behind this nginx: the monitoring VM has its own nginx
([monitoring_vm.md](../monitoring/monitoring_vm.md)). It adds the same
`Strict-Transport-Security` header, and Grafana sends its own `X-Frame-Options: deny` and
`X-Content-Type-Options: nosniff` (checked on 2026-12-16 with `curl -sI`).

## VM

| What | Check |
|---|---|
| SSH accepts keys only: no password login, no root login | `sudo sshd -T \| grep -E '^(passwordauthentication\|permitrootlogin)'` prints `no` for both |
| fail2ban bans an address for 10 minutes after 5 failed SSH logins within 10 minutes | `sudo fail2ban-client status sshd` shows the jail, the failed logins and the banned addresses |

Both rows hold for both VMs. On the monitoring VM, fail2ban is installed on the first boot by
`infra/monitoring/setup.sh`, and Ubuntu turns the `sshd` jail on by default.

On the site VM fail2ban is set up by hand, not by the deploy: the packages `fail2ban-server` and
`fail2ban-systemd` from EPEL, enabled with `sudo systemctl enable --now fail2ban`. The VM has no
firewalld, so the bans are nftables rules. `/etc/fail2ban/jail.local`:

```ini
[DEFAULT]
banaction = nftables-multiport
banaction_allports = nftables-allports

[sshd]
enabled = true
```

Password login is already off, so a guessed password would not get in anyway. fail2ban stops
the same address from trying over and over: in its first 90 minutes (2026-12-08) it counted 44
failed logins and banned one address.
