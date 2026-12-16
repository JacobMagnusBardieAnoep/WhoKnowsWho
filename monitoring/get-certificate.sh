#!/bin/bash
# Gets the Let's Encrypt certificate for the monitoring VM's public name, when the VM does not
# have one yet. The deploy workflow runs it on the monitoring VM, in /srv/whoknows, before nginx
# starts: nginx does not start without its certificate.
#
#   bash monitoring/get-certificate.sh <public name of this VM>
#
# It only has work to do on the first deploy and when the VM gets a new name. After that certbot
# renews the certificate by itself (its systemd timer runs twice a day) and reloads nginx.
set -euo pipefail

host="${1:?usage: get-certificate.sh <public name of this VM>}"
webroot=/var/www/certbot

if sudo test -e "/etc/letsencrypt/live/$host/fullchain.pem"; then
  echo "The certificate for $host exists"
  exit 0
fi

# certbot proves that we control the name by writing a file under $webroot, which Let's Encrypt
# then fetches over port 80. If nginx runs already (the VM is getting a new name), it serves
# that folder. On the first deploy nothing listens on port 80 yet, so a throwaway nginx does.
if ! docker compose ps --status running --services | grep -qx nginx; then
  docker compose stop nginx 2> /dev/null || true
  docker run -d --rm --name acme-bootstrap -p 80:80 \
    -v "$webroot:/usr/share/nginx/html:ro" \
    "$(docker compose config --images | grep nginx)" > /dev/null
  trap 'docker stop acme-bootstrap > /dev/null' EXIT
fi

# --webroot is remembered for renewals, and so is the deploy hook: after each renewal nginx
# reloads and reads the new certificate. No e-mail address: we have no shared mailbox, and the
# certificate's expiry date is easy to check.
sudo certbot certonly --webroot -w "$webroot" -d "$host" \
  --non-interactive --agree-tos --register-unsafely-without-email \
  --deploy-hook "sh -c 'cd /srv/whoknows && if docker compose ps --status running --services | grep -qx nginx; then docker compose exec -T nginx nginx -s reload; fi'"
