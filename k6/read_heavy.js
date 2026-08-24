// k6 load test — public read-only endpoints. No auth, no DB writes, safe to
// run at high VU counts to find basic throughput/latency limits.
//
// Run:
//   k6 run -e BASE_URL=http://localhost:9090 k6/read_heavy.js
import http from 'k6/http';
import { check, sleep } from 'k6';

const BASE_URL = __ENV.BASE_URL || 'http://localhost:9090';
const API = `${BASE_URL}/api/v1`;

export const options = {
  scenarios: {
    read_heavy: {
      executor: 'ramping-vus',
      startVUs: 0,
      stages: [
        { duration: '20s', target: 20 },
        { duration: '1m', target: 50 },
        { duration: '20s', target: 0 },
      ],
      gracefulRampDown: '10s',
    },
  },
  thresholds: {
    http_req_failed: ['rate<0.01'],
    http_req_duration: ['p(95)<500'],
  },
};

export default function () {
  const endpoints = [
    `${API}/tents`,
    `${API}/news`,
    `${API}/events`,
    `${API}/offers`,
  ];

  for (const url of endpoints) {
    const res = http.get(url);
    check(res, { [`${url} 200`]: (r) => r.status === 200 });
  }

  // Availability check needs query params; pull a tent id from the list.
  const tentsRes = http.get(`${API}/tents`);
  const tents = tentsRes.json('data') || [];
  if (tents.length) {
    const checkIn = new Date();
    checkIn.setDate(checkIn.getDate() + 15);
    const checkOut = new Date();
    checkOut.setDate(checkOut.getDate() + 17);
    const tentId = tents[Math.floor(Math.random() * tents.length)].id;
    const availRes = http.get(
      `${API}/tents/availability?tent_id=${tentId}&check_in=${checkIn.toISOString().slice(0, 10)}&check_out=${checkOut.toISOString().slice(0, 10)}`,
    );
    check(availRes, { 'availability 200': (r) => r.status === 200 });
  }

  sleep(0.5);
}
