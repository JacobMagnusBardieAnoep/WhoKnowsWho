// A load test that sends the same mix of requests as the course simulator did, first at the
// simulator's busiest rate and then at multiples of it, to see how far the VM goes.
// How to run it and what the results mean: Docs/monitoring/load_test.md.
//
//   mkdir -p loadtest/out
//   docker run --rm -i --network host --user "$(id -u):$(id -g)" \
//     -v "$PWD/loadtest:/lt:ro" -v "$PWD/loadtest/out:/out" grafana/k6 run \
//     -e BASE_URL=https://whoknows.swag.dk -e PROFILE=full --summary-export /out/summary.json /lt/simulator.js
//
// --network host: on some machines a container on Docker's default network cannot reach the
// site at all, and every request times out. --user: k6 can then write the summary to out/.
// Afterwards, delete the users and searches the run created: loadtest/cleanup.py.

import http from 'k6/http';
import { check } from 'k6';
import exec from 'k6/execution';
import { SharedArray } from 'k6/data';

const BASE_URL = (__ENV.BASE_URL || 'http://localhost:8080').replace(/\/$/, '');
const PROFILE = __ENV.PROFILE || 'quick';

// The simulator's busiest minute (3-4 December 2026, from Prometheus) had 26 requests.
const SIMULATOR_PEAK_PER_MINUTE = 26;

// Each step holds a multiple of the simulator's peak. "quick" only checks that the script works.
const PROFILES = {
  quick: [['x1', 1, '20s'], ['x5', 5, '20s']],
  full: [['x1', 1, '10m'], ['x5', 5, '5m'], ['x20', 20, '5m'], ['x50', 50, '5m'], ['x100', 100, '5m']],
};
const STEPS = PROFILES[PROFILE];
if (!STEPS) throw new Error(`unknown PROFILE ${PROFILE}`);

// Requests per hour that answered 200 while the simulator ran (Prometheus,
// whoknows_http_requests_total, 3 Dec 10:29 to 4 Dec 13:49 UTC). GET / is split into the
// front page and page searches (/?q=) in the proportion the nginx log showed.
const MIX = [
  ['front page', 105],
  ['page search', 63],
  ['static file', 61],
  ['login page', 28],
  ['login', 28],
  ['api search', 16],
  ['weather page', 14.5],
  ['logout', 14.3],
  ['weather api', 13.4],
  ['register', 13.4],
  ['register page', 12.8],
];
const MIX_TOTAL = MIX.reduce((sum, [, weight]) => sum + weight, 0);

// The simulator's own searches, each as often as it sent it (URL-encoded, as in the nginx log)
const QUERIES = new SharedArray('queries', () =>
  open('./queries.tsv').trim().split('\n').flatMap((line) => {
    const [count, query] = line.split('\t');
    return Array(Number(count)).fill(query);
  }),
);

// Every user this test creates starts with a prefix made in setup(), so they can be found and
// deleted. (Code at the top level runs once per virtual user, so it cannot make the prefix.)
const PASSWORD = 'load-test-password';
const LOGIN_USERS = 20;

function stepStarts() {
  let at = 0;
  return STEPS.map(([name, multiple, duration]) => {
    const start = at;
    at += parseDuration(duration);
    return { name, multiple, start };
  });
}

function parseDuration(text) {
  const n = parseInt(text, 10);
  return text.endsWith('m') ? n * 60 : n;
}

export const options = {
  scenarios: {
    simulator: {
      executor: 'ramping-arrival-rate',
      timeUnit: '1m',
      startRate: SIMULATOR_PEAK_PER_MINUTE * STEPS[0][1],
      preAllocatedVUs: 20,
      maxVUs: 200,
      // Jump to each step's rate within 10 s, then hold it
      stages: STEPS.flatMap(([, multiple, duration]) => [
        { target: SIMULATOR_PEAK_PER_MINUTE * multiple, duration: '10s' },
        { target: SIMULATOR_PEAK_PER_MINUTE * multiple, duration: `${parseDuration(duration) - 10}s` },
      ]),
    },
  },
  // The simulator gives up on /api/search after 6 s and on pages after 10 s. Stop the test
  // when the site is clearly overloaded, so it never runs a production VM into the ground.
  thresholds: Object.assign(
    {
      http_req_failed: [{ threshold: 'rate<0.05', abortOnFail: true, delayAbortEval: '30s' }],
      http_req_duration: [{ threshold: 'p(95)<6000', abortOnFail: true, delayAbortEval: '30s' }],
    },
    // One entry per step, so the summary shows each step's numbers on their own
    Object.fromEntries(STEPS.map(([name]) => [`http_req_duration{step:${name}}`, ['p(95)<6000']])),
    Object.fromEntries(STEPS.map(([name]) => [`http_req_failed{step:${name}}`, ['rate<0.05']])),
  ),
  // setup() registers the login users one by one; bcrypt makes each take a moment on the VM
  setupTimeout: '2m',
  summaryTrendStats: ['avg', 'med', 'p(90)', 'p(95)', 'p(99)', 'max', 'count'],
  userAgent: 'WhoKnowsLoadTest/1.0 (+https://github.com/JacobMagnusBardieAnoep/WhoKnowsWho)',
};

const JSON_HEADERS = { 'Content-Type': 'application/json' };

// Registers the users the login requests use
export function setup() {
  const run = `lt${Date.now().toString(36)}`;
  for (let i = 0; i < LOGIN_USERS; i++) {
    const username = `${run}_login${i}`;
    const res = http.post(`${BASE_URL}/api/register`, JSON.stringify({
      username, email: `${username}@example.invalid`, password: PASSWORD, password2: PASSWORD,
    }), { headers: JSON_HEADERS, tags: { step: 'setup' } });
    if (res.status !== 200) throw new Error(`could not register ${username}: ${res.status} ${res.body}`);
  }
  return { run, started: Date.now(), steps: stepStarts() };
}

function currentStep(data) {
  const elapsed = (Date.now() - data.started) / 1000;
  let step = data.steps[0].name;
  for (const s of data.steps) if (elapsed >= s.start) step = s.name;
  return step;
}

function pick() {
  let r = Math.random() * MIX_TOTAL;
  for (const [name, weight] of MIX) {
    r -= weight;
    if (r < 0) return name;
  }
  return MIX[MIX.length - 1][0];
}

function randomQuery() {
  return QUERIES[Math.floor(Math.random() * QUERIES.length)];
}

export default function (data) {
  const tags = { step: currentStep(data) };
  const kind = pick();
  tags.request = kind;
  const params = { tags };
  let res;
  switch (kind) {
    case 'front page': res = http.get(`${BASE_URL}/`, params); break;
    case 'page search': res = http.get(`${BASE_URL}/?q=${randomQuery()}`, params); break;
    case 'static file': res = http.get(`${BASE_URL}/static/style.css`, params); break;
    case 'login page': res = http.get(`${BASE_URL}/login`, params); break;
    case 'register page': res = http.get(`${BASE_URL}/register`, params); break;
    case 'weather page': res = http.get(`${BASE_URL}/weather`, params); break;
    case 'weather api': res = http.get(`${BASE_URL}/api/weather`, params); break;
    case 'api search': res = http.get(`${BASE_URL}/api/search?q=${randomQuery()}`, params); break;
    case 'logout': res = http.get(`${BASE_URL}/api/logout`, params); break;
    case 'login': {
      const username = `${data.run}_login${Math.floor(Math.random() * LOGIN_USERS)}`;
      res = http.post(`${BASE_URL}/api/login`, JSON.stringify({ username, password: PASSWORD }),
        { headers: JSON_HEADERS, tags });
      break;
    }
    case 'register': {
      const username = `${data.run}_${exec.vu.idInTest}_${exec.vu.iterationInScenario}`;
      res = http.post(`${BASE_URL}/api/register`, JSON.stringify({
        username, email: `${username}@example.invalid`, password: PASSWORD, password2: PASSWORD,
      }), { headers: JSON_HEADERS, tags });
      break;
    }
  }
  const ok = check(res, { 'status is 200': (r) => r.status === 200 }, tags);
  if (!ok && __ENV.DEBUG) console.warn(`${kind} ${res.request.url}: ${res.status} ${String(res.body).slice(0, 120)}`);
}

export function teardown(data) {
  console.log(`users created by this run start with "${data.run}_"`);
}
