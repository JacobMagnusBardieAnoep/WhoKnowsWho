# Service level agreement

Version 1.0, 16 December 2026.

What WhoKnowsWho promises the people who use it, how we measure it, and what we do when
something breaks. Our own, stricter targets and the Prometheus queries behind every number are
in [slo_sli.md](slo_sli.md).

## 1. Service scope

**Provider:** the student group JacobMagnusBardieAnoep, DevOps at EK, autumn 2026.
**Service:** WhoKnowsWho, a search engine at https://whoknows.swag.dk.

Covered:

| Feature | Pages and API |
|---|---|
| Search | `/` and `/?q=`, `GET /api/search` |
| Accounts | `/register`, `/login`, `/change-password`; `POST /api/register`, `POST /api/login`, `GET /api/logout`, `POST /api/change-password` |
| Weather | `/weather`, `GET /api/weather` |
| Other | `/about`, the files under `/static/`, `GET /health` |
| Data | The users' accounts and the nightly backup of them (section 3) |

Not covered, best effort only:

- The Grafana dashboard (`/grafana/`) and Swagger UI (`/swagger/`).
- What a search finds. We promise that search answers, not that it finds a good page. A
  nightly scraper adds pages for searches that found nothing.
- The weather itself. It comes from [Open-Meteo](https://open-meteo.com), and we keep each
  answer for 15 minutes. When Open-Meteo fails, the weather page fails.

**When the agreement applies:** while the service is running. To save the group's student
credits, the server is paused from 18 December 2026 12:00 until the exam simulation in January.
We announce when it runs again (section 6).

## 2. Performance metrics

Each promise is measured over a calendar month, while the agreement applies.

| Metric | Promise |
|---|---|
| Availability (uptime) | The site answers at least **99.5%** of the month: at most 3 h 36 min down in a 30-day month |
| Response time | **95%** of requests are answered within **0.5 seconds** |
| Server errors | Fewer than **0.5%** of requests are answered with a server error (status 5xx) |
| Capacity | The promises above hold up to **9 requests a second**, 20 times the busiest minute of the course's simulator |

How we measure it:

- **Availability.** Prometheus checks every 5 seconds that the app answers. It runs on the same
  server as the app, so it cannot see the server, nginx or the network fail. A Postman monitor
  therefore also calls the site from outside, once an hour, and e-mails us when it fails.
  Downtime is every period that either of them shows the site as down. A failed Postman check
  counts as downtime until the next check passes.
- **Response time** is measured inside the app, from when it receives a request until it has
  answered. The network and nginx are not included; from Denmark they add about 0.05 seconds.
- **Server errors** are counted by the app for every request it answers.

Why we do not promise more:

- Everything runs on one Azure virtual machine, with no spare. Microsoft promises 99.9% for a
  single virtual machine with Premium SSD disks and 99.5% with Standard SSD disks, and we cannot
  promise more than our host does. Every release also restarts the app, which takes the site
  down for a few seconds.
- The database moved from SQLite to PostgreSQL on 8 December. In the week after, 95% of requests
  were answered within 5 ms, but the course's simulator was not running. With the simulator on
  SQLite, it took 2.2 seconds to answer 95% of requests. PostgreSQL gets the simulator's traffic
  for the first time in January.
- A load test on 15 December went up to 43 requests a second, 100 times the simulator's busiest
  minute. At that step, 95% of requests were answered within 134 ms, and the whole test had one
  error in 22,764 requests. But each step lasted only 5 minutes, from one laptop, and the server
  is a burstable type that runs on CPU credits. A whole day at that load was not tested, so we
  promise a fifth of it.

## 3. Response and resolution

We are a student group without on-call duty. The times below are working hours: Monday to
Friday, 09:00–16:00 Danish time, except Danish public holidays. They count from when an incident
is reported to us or our monitoring shows it.

| Severity | Example | First response | Fixed or worked around |
|---|---|---|---|
| Critical | The site is down, data is lost, a security breach | 4 working hours | 1 working day |
| High | Search, login or registration fails for everyone; more than 5% server errors | 1 working day | 3 working days |
| Medium | Slower than promised; a feature fails for some users | 3 working days | In the next release |
| Low | A cosmetic fault, an error in the documentation | Best effort | Best effort |

- **How to report:** open a GitHub issue with the
  [bug report template](https://github.com/JacobMagnusBardieAnoep/WhoKnowsWho/issues/new/choose).
  For a security problem, write in the issue only that you found one, without the details, and
  we will reply with a way to send them.
- **How we notice ourselves:** the Postman monitor e-mails us when the site does not answer, and
  the [Grafana dashboard](https://whoknows.swag.dk/grafana/) shows response times and errors.
  There are no automatic alerts for slow responses or errors yet: we see those when we look at
  the dashboard.
- **How we fix it:** a fix goes through our normal pipeline: a reviewed pull request, then a
  release, which deploys it. If a release breaks the site, we put the previous release back on
  the server by hand. Every release's image is kept in GitHub's container registry, so this
  takes minutes, unless the release changed the database's tables.
- **Afterwards:** for a critical or high incident, we write in the issue what happened and what
  we changed.
- **Data:** the database is backed up every night at 03:00 UTC. Each backup is restored once
  as a test before it counts, and backups are kept for 14 days. At most one day of data can be
  lost. The backups are on the same server's disk, so if that disk is lost, they are lost too.

## 4. Security measures

The details, and how to check each one, are in
[Docs/security/hardening.md](../security/hardening.md).

- **Connection:** HTTPS only, with a Let's Encrypt certificate. Plain HTTP is redirected, and
  browsers are told to use HTTPS for a year (HSTS).
- **Browser protection:** every page of the app is sent with a Content-Security-Policy that
  allows no inline scripts, and with headers against framing (clickjacking), content-type
  guessing and leaking the search in the referrer.
- **Accounts:** passwords are stored as bcrypt hashes, never in plain text. The session cookie
  is signed, and it is `HttpOnly`, `Secure` and `SameSite=Lax`.
- **Database:** every query sends the user's input as a parameter, never as part of the SQL.
  The database cannot be reached from the internet.
- **Server:** only nginx (ports 80 and 443) and SSH are reachable from the internet. The app,
  PostgreSQL, Prometheus and Grafana listen only on the server itself or on Docker's internal
  network, and nginx passes the site and the dashboard on. SSH accepts keys only and no root
  login, and fail2ban blocks an address for 10 minutes after 5 failed logins.
- **Code and pipeline:** every pull request is reviewed and checked by tests, golangci-lint,
  SonarCloud and a Trivy scan of the image, which fails on known high or critical
  vulnerabilities that have a fix. Dependabot keeps dependencies and GitHub Actions up to date.
  Workflows get only the permissions they need, and third-party actions are pinned to a commit.
  The app runs as a non-root user.
- **Secrets:** they are kept in GitHub Actions secrets and in a file on the server, never in
  the repository. GitHub's secret scanning and push protection block a key that is pushed by
  mistake.

## 5. Compliance standards

- **GDPR.** We store a username, an e-mail address and a password hash for each account. The
  search log keeps the search, its language and the number of results, not who searched or
  from where. The server runs in Microsoft Azure's Norway East region (Oslo), in the EEA, where
  the GDPR applies. To have an account deleted, ask in a GitHub issue; we delete it by hand.
- **Known gaps in GDPR:** nginx's access log, which holds visitors' IP addresses, has no fixed
  retention period: we have set no limit, and Docker keeps it until the nginx container is
  replaced. The site has no privacy notice yet.
- **Cookies.** The only cookie is the session cookie, set when you log in. It is needed for
  logging in, so no consent banner is needed. The other pages and the Grafana dashboard set no
  cookies (checked on 16 December 2026).
- **Accessibility.** Lighthouse gave the five main pages an accessibility score of 96–98 on 15
  December 2026. We do not claim formal conformance with WCAG.
- **Licence.** The code is open source under the MIT licence.
- We hold no certification such as ISO 27001 or SOC 2.

## 6. What does not count as a breach

- Maintenance announced at least 24 hours ahead in a pinned
  [GitHub issue](https://github.com/JacobMagnusBardieAnoep/WhoKnowsWho/issues). Pauses (section 1)
  and the date the service runs again are announced the same way.
- Time the service is paused.
- Outages of Microsoft Azure, DNS or Let's Encrypt.
- Traffic above the capacity in section 2, attacks included.
- Problems in the user's own network, browser or device.

Releases are not announced and not excluded: the few seconds each one takes count as downtime.

## 7. Compensation

None. WhoKnowsWho is a free student project. A professional SLA would pay service credits that
grow with the downtime beyond the promise.

## 8. Changes and review

We review this agreement after the January simulation, when we have the first numbers for
PostgreSQL under the simulator's traffic, and whenever the hosting changes. Changes go through
a pull request like the code, so the history of this file is the history of the agreement.
