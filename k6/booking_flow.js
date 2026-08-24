// k6 load test — full booking flow against the live backend.
//
// Run:
//   k6 run -e BASE_URL=http://localhost:9090 -e RAZORPAY_KEY_SECRET=xxx k6/booking_flow.js
//
// Every user this test creates is emailed as k6_<vu>_<iter>_<ts>@loadtest.local
// so it can be found and deleted afterwards. Cascading FKs (bookings ->
// payments -> refunds all ON DELETE CASCADE from users) mean deleting the
// test users cleans up everything else. See k6/cleanup.sql.
import http from 'k6/http';
import { check, sleep } from 'k6';
import { Counter } from 'k6/metrics';
import crypto from 'k6/crypto';

const BASE_URL = __ENV.BASE_URL || 'http://localhost:9090';
const API = `${BASE_URL}/api/v1`;
const RAZORPAY_KEY_SECRET = __ENV.RAZORPAY_KEY_SECRET;

if (!RAZORPAY_KEY_SECRET) {
  throw new Error('Set -e RAZORPAY_KEY_SECRET=<value from .env> to sign fake payments');
}

const bookingFailures = new Counter('booking_flow_failures');

// SMOKE=1 runs a tiny 1-VU/20-iteration pass instead of the full ramp — use
// it to sanity-check the script before spending a full 2-minute run.
const SMOKE = __ENV.SMOKE === '1';

export const options = {
  scenarios: {
    booking_flow: SMOKE
      ? { executor: 'shared-iterations', vus: 1, iterations: 10, maxDuration: '1m' }
      : {
          executor: 'ramping-vus',
          startVUs: 0,
          stages: [
            { duration: '30s', target: 5 },
            { duration: '1m', target: 15 },
            { duration: '30s', target: 0 },
          ],
          gracefulRampDown: '10s',
        },
  },
  thresholds: {
    http_req_failed: ['rate<0.05'],
    http_req_duration: ['p(95)<1500'],
    booking_flow_failures: ['count<1'],
  },
};

// Fetched once per VU on first iteration, reused after — avoids hitting
// /tents on every single iteration just to find a tent to book.
let tentPool = null;

function pickTent() {
  if (tentPool) return tentPool[Math.floor(Math.random() * tentPool.length)];
  const res = http.get(`${API}/tents`);
  check(res, { 'list tents 200': (r) => r.status === 200 });
  const tents = res.json('data') || [];
  if (!tents.length) throw new Error('No tents returned by /tents — seed data missing?');
  tentPool = tents;
  return tentPool[Math.floor(Math.random() * tentPool.length)];
}

function futureDate(daysFromNow) {
  const d = new Date();
  d.setDate(d.getDate() + daysFromNow);
  return d.toISOString().slice(0, 10);
}

// The seed DB only has a handful of tents. Spreading each iteration's stay
// across a ~5-year window (instead of a narrow 30-day range) keeps the
// "tent already booked for those dates" business rule from dominating the
// results under load — this test is measuring the booking-write path, not
// how much inventory 5 tents can hold over one month.
function bookingWindowOffset() {
  return 30 + ((Number(__VU) * 97 + Number(__ITER) * 3) % 1800);
}

function hmacHex(orderId, paymentId) {
  return crypto.hmac('sha256', RAZORPAY_KEY_SECRET, `${orderId}|${paymentId}`, 'hex');
}

export default function () {
  const uniq = `${__VU}_${__ITER}_${Date.now()}`;
  const email = `k6_${uniq}@loadtest.local`;

  // ── Register ──────────────────────────────────────────────────────────
  const regRes = http.post(
    `${API}/auth/register`,
    JSON.stringify({
      name: `K6 Load Test ${uniq}`,
      email,
      password: 'Passw0rd!23',
      phone: '9' + String(Math.floor(100000000 + Math.random() * 899999999)),
      nationality: 'Indian',
      country: 'India',
    }),
    { headers: { 'Content-Type': 'application/json' } },
  );
  const registered = check(regRes, {
    'register 200/201': (r) => r.status === 200 || r.status === 201,
  });
  if (!registered) {
    bookingFailures.add(1);
    return;
  }
  const token = regRes.json('data.access_token');
  const authHeaders = {
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    },
  };

  // ── Browse tents, pick one ───────────────────────────────────────────
  const tent = pickTent();

  // ── Create booking (solo guest — keeps the flow simple under load) ──
  const startOffset = bookingWindowOffset();
  const checkIn = futureDate(startOffset);
  const checkOut = futureDate(startOffset + 1);
  const bookRes = http.post(
    `${API}/bookings`,
    JSON.stringify({
      tent_id: tent.id,
      check_in: checkIn,
      check_out: checkOut,
      guests: 1,
      additional_guests: [],
    }),
    authHeaders,
  );
  const booked = check(bookRes, {
    'create booking 200/201': (r) => r.status === 200 || r.status === 201,
  });
  if (!booked) {
    bookingFailures.add(1);
    return;
  }
  const bookingId = bookRes.json('data.id');

  // ── Create Razorpay order ────────────────────────────────────────────
  const orderRes = http.post(`${API}/payments/create-order/${bookingId}`, null, authHeaders);
  const ordered = check(orderRes, { 'create order 200': (r) => r.status === 200 });
  if (!ordered) {
    bookingFailures.add(1);
    return;
  }
  const orderId = orderRes.json('data.razorpay_order_id');

  // ── Verify payment with a self-signed fake signature ─────────────────
  const paymentId = `pay_k6_${uniq}`;
  const signature = hmacHex(orderId, paymentId);
  const verifyRes = http.post(
    `${API}/payments/verify`,
    JSON.stringify({
      razorpay_order_id: orderId,
      razorpay_payment_id: paymentId,
      razorpay_signature: signature,
    }),
    authHeaders,
  );
  const verified = check(verifyRes, { 'verify payment 200': (r) => r.status === 200 });
  if (!verified) bookingFailures.add(1);

  sleep(1);
}
