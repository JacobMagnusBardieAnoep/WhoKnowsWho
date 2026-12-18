# Service Level Agreement

**Service:** WhoKnowsWho, https://whoknows.swag.dk
**Provider:** group JacobMagnusBardieAnoep
**Version:** 1.0, 16 December 2026

## 1. Service scope

Covered:

- Search (`/`, `/api/search`)
- Accounts: register, log in, log out, change password
- Weather (`/weather`, `/api/weather`)

Not covered: the Grafana dashboard, Swagger UI, the quality of search results, and the weather
data itself (it comes from Open-Meteo).

The service is paused from 18 December 2026 12:00 until the exam simulation in January. The
agreement applies only while the service is running.

## 2. Performance metrics

Measured per calendar month.

| Metric | Target | Measured by |
|---|---|---|
| Uptime | 99.5% (at most 3.6 hours down) | Postman monitor (hourly, from outside) and Prometheus (every 5 seconds) |
| Response time | 95% of requests within 0.5 seconds | Prometheus, inside the app |
| Server errors (5xx) | Under 0.5% of requests | Prometheus |

The targets hold for up to 9 requests per second.

We keep the targets low on purpose:

- The app and database run on one Azure VM with no backup server.
- Every release takes the site down for a few seconds.
- The database moved to PostgreSQL on 8 December and has not yet handled the simulator's
  traffic. A load test reached 43 requests per second with 95% answered within 134 ms, but only
  in 5-minute steps.

## 3. Response and resolution

Times are working hours: Monday to Friday, 09:00–16:00 Danish time.

| Severity | Example | First response | Resolved within |
|---|---|---|---|
| Critical | Site down, data lost, security breach | 4 hours | 1 working day |
| High | Search or login fails for everyone | 1 working day | 3 working days |
| Medium | Slow responses, a feature fails for some users | 3 working days | Next release |
| Low | Cosmetic errors | Best effort | Best effort |

Report problems as a [GitHub issue](https://github.com/JacobMagnusBardieAnoep/WhoKnowsWho/issues).
The Postman monitor e-mails us when the site is down.

The database is backed up every 12 hours and backups are kept for 14 days, so at most 12 hours
of data can be lost.

## 4. Security measures

- HTTPS only, with HSTS and security headers (Content-Security-Policy, X-Frame-Options and more)
- Passwords hashed with bcrypt; the session cookie is `HttpOnly`, `Secure` and `SameSite`
- All database queries use parameters (protection against SQL injection)
- Only the web ports (80, 443) and SSH are open; SSH accepts keys only, and fail2ban blocks
  repeated failed logins
- Every pull request runs tests, linting, SonarCloud and a Trivy vulnerability scan; Dependabot
  keeps dependencies updated
- Secrets are kept in GitHub Secrets, never in the code

## 5. Compliance standards

- **GDPR:** we store a username, e-mail address and password hash per user. The server is in
  Azure's Norway East region, inside the EEA. The search log does not store who searched.
  Accounts are deleted on request through a GitHub issue.
- **Cookies:** only the login session cookie, which is strictly necessary, so no consent banner
  is needed.
- **Accessibility:** Lighthouse accessibility score of 96–98 on the main pages. We do not claim
  full WCAG conformance.

## 6. Exclusions

The targets do not apply to:

- Maintenance announced at least 24 hours ahead in a GitHub issue
- Outages at Azure or other third parties
- Traffic above 9 requests per second, including attacks

## 7. Compensation

None. This is a student project.
