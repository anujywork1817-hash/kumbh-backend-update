# 🏕️ Nashik Kumbh — Capsule Tent Booking API

Backend REST API built with **Go (Gin) + PostgreSQL** for managing capsule tent bookings for foreign visitors at Nashik Kumbh Mela.

---

## Tech Stack

| Layer       | Technology          |
|-------------|---------------------|
| Language    | Go 1.22             |
| Framework   | Gin                 |
| Database    | PostgreSQL 16       |
| Auth        | JWT (HS256)         |
| Payments    | Razorpay            |
| Container   | Docker + Compose    |

---

## Project Structure

```
kumbh-backend/
├── cmd/api/            # Entry point (main.go + routes)
├── internal/
│   ├── auth/           # JWT helpers + Register/Login handlers
│   ├── booking/        # Tent listing + Booking CRUD + Availability
│   ├── payment/        # Razorpay order creation + verification
│   ├── admin/          # Admin dashboard, tent/booking/user management
│   ├── middleware/      # JWT auth guard, admin guard
│   ├── models/         # All domain structs + request/response DTOs
│   ├── database/       # pgxpool connection
│   └── config/         # .env loader
├── migrations/
│   └── 001_init.sql    # Full DB schema + seed data
├── Dockerfile
├── docker-compose.yml
├── Makefile
└── .env.example
```

---

## Quick Start

### 1. Clone & configure
```bash
git clone <your-repo>
cd kumbh-backend
cp .env.example .env
# Edit .env with your DB creds and Razorpay keys
```

### 2. Start with Docker (recommended)
```bash
make docker-up
# API → http://localhost:8080
# DB is auto-migrated on first start
```

### 3. Or run locally
```bash
# Start postgres separately, then:
make migrate    # run DB migration
make run        # start API server
```

---

## API Endpoints

### 🔐 Auth

| Method | Endpoint              | Auth    | Description               |
|--------|-----------------------|---------|---------------------------|
| POST   | `/api/v1/auth/register` | Public | Register new guest        |
| POST   | `/api/v1/auth/login`    | Public | Login, get JWT tokens     |
| POST   | `/api/v1/auth/refresh`  | Public | Refresh access token      |
| GET    | `/api/v1/auth/me`       | JWT    | Get current user profile  |

**Register body:**
```json
{
  "name": "John Smith",
  "email": "john@example.com",
  "phone": "+14155551234",
  "password": "password123",
  "nationality": "American",
  "passport_no": "US1234567",
  "country": "USA"
}
```

**Login body:**
```json
{ "email": "john@example.com", "password": "password123" }
```

---

### 🏕️ Tents (Public)

| Method | Endpoint                  | Auth   | Description                      |
|--------|---------------------------|--------|----------------------------------|
| GET    | `/api/v1/tents`           | Public | List all active tents            |
| GET    | `/api/v1/tents/:id`       | Public | Get single tent details          |
| GET    | `/api/v1/tents/availability` | Public | Check availability for dates  |

**Availability query params:**
```
?check_in=2025-02-10&check_out=2025-02-14&guests=2&type=double
```

---

### 📋 Bookings (JWT Required)

| Method | Endpoint                    | Description                   |
|--------|-----------------------------|-------------------------------|
| POST   | `/api/v1/bookings`          | Create a booking              |
| GET    | `/api/v1/bookings/my`       | List my bookings              |
| GET    | `/api/v1/bookings/:id`      | Get booking details           |
| PATCH  | `/api/v1/bookings/:id/cancel` | Cancel a booking            |

**Create booking body:**
```json
{
  "tent_id": "uuid-here",
  "check_in_date": "2025-02-10",
  "check_out_date": "2025-02-14",
  "guests": 2,
  "special_request": "Vegetarian meals please"
}
```

---

### 💳 Payments (JWT Required)

| Method | Endpoint                               | Description                     |
|--------|----------------------------------------|---------------------------------|
| POST   | `/api/v1/payments/create-order/:booking_id` | Create Razorpay order      |
| POST   | `/api/v1/payments/verify`              | Verify payment + confirm booking |
| GET    | `/api/v1/payments/status/:booking_id`  | Get payment status              |

**Payment Flow:**
1. Create booking → get `booking_id`, status = `pending`
2. `POST /payments/create-order/:booking_id` → get `razorpay_order_id` + `amount`
3. Open Razorpay checkout on frontend
4. On success, `POST /payments/verify` with `razorpay_order_id`, `razorpay_payment_id`, `razorpay_signature`
5. Booking status changes to `confirmed` ✅

**Verify body:**
```json
{
  "razorpay_order_id": "order_xxx",
  "razorpay_payment_id": "pay_xxx",
  "razorpay_signature": "hmac_signature"
}
```

---

### 🛠️ Admin (JWT + Admin Role Required)

| Method | Endpoint                          | Description                   |
|--------|-----------------------------------|-------------------------------|
| GET    | `/api/v1/admin/dashboard`         | Stats & revenue overview      |
| GET    | `/api/v1/admin/tents`             | List all tents                |
| POST   | `/api/v1/admin/tents`             | Create new tent               |
| PUT    | `/api/v1/admin/tents/:id`         | Update tent                   |
| PATCH  | `/api/v1/admin/tents/:id/toggle`  | Activate/deactivate tent      |
| DELETE | `/api/v1/admin/tents/:id`         | Delete tent (no active bookings) |
| GET    | `/api/v1/admin/bookings`          | List all bookings (filterable)|
| PATCH  | `/api/v1/admin/bookings/:id/status` | Override booking status     |
| GET    | `/api/v1/admin/users`             | List all registered guests    |

**Default admin credentials:**
- Email: `admin@kumbhcapsule.com`
- Password: `Admin@123`

> ⚠️ Change the admin password immediately after first login!

---

## Tent Types & Sample Pricing

| Type    | Capacity | Price/Night | Zone              |
|---------|----------|-------------|-------------------|
| Single  | 1 guest  | ₹1,500      | Zone A – Riverside|
| Double  | 2 guests | ₹2,500      | Zone B – Panchvati|
| Luxury  | 2 guests | ₹5,000      | Zone C – VIP      |

---

## Health Check

```bash
GET /health
# → { "status": "ok", "service": "kumbh-capsule-booking" }
```

---

## Authorization

All protected endpoints require:
```
Authorization: Bearer <access_token>
```

---

## Environment Variables

See `.env.example` for full reference. Key variables:

```env
APP_PORT=8080
DB_HOST=localhost
DB_NAME=kumbh_capsule
JWT_SECRET=change_in_production
RAZORPAY_KEY_ID=rzp_test_xxx
RAZORPAY_KEY_SECRET=your_secret
RAZORPAY_WEBHOOK_SECRET=your_webhook_secret
REFUND_POLICY_TIERS=0:100
```

---

## Admin Console

A self-contained web console ships with the API at **`/admin`** (e.g.
`http://localhost:8080/admin`). It is plain HTML/CSS/ES modules — no build step,
no npm, no CDN — served from `web/admin/` by the Go binary, so it is always on
the same origin as the API and needs no CORS entry.

**Migration:** run `migrations/005_admin_panel.sql` before use.

Sign in with any user whose `role` is `admin` (seeded: `admin@kumbhcapsule.com`).
Guest accounts are rejected at the login screen.

| Section | What it does |
|---|---|
| **Dashboard** | Revenue, occupancy %, in-house count, arrivals/departures today, refund totals, a 6-month revenue chart, and a "needs attention" tile |
| **Bookings** | Search by ref/guest/email/tent, filter by status and check-in date range, paginated; detail view with guest, tent, payment and refund; confirm, cancel (auto-refunds), check in/out, internal notes; CSV export of the current filter |
| **Check-in Desk** | Scans the guest's booking QR with the device camera (native `BarcodeDetector`, no library) or accepts a pasted token/URL; shows the guest with warnings (unverified passport, wrong date, already checked in) before confirming; plus a today's-arrivals list |
| **Tents** | Full CRUD, activate/deactivate, amenities and image URLs; delete is blocked while active bookings exist |
| **Guests** | Search, passport review queue, view the uploaded passport image, verify or reject with a reason (the guest is notified either way) |
| **Refunds** | All refunds with totals, filter by status, retry failed refunds |

Sidebar badges surface pending passport reviews and refunds needing attention.

**Running the panel from a different host** (e.g. the CloudFront bucket) — append
the API base as a query param and add that origin to the CORS `AllowOrigins`
list in `cmd/api/main.go`:

```
https://your-host/admin/?api=https://api.example.com/api/v1
```

### Admin endpoints added for the console

| Endpoint | Purpose |
|---|---|
| `GET /admin/bookings` | Search / filter / paginate (`search`, `status`, `from`, `to`, `page`, `limit`) |
| `GET /admin/bookings/export` | CSV of the current filter |
| `GET /admin/bookings/:id` | Detail with guest, tent, payment, refund |
| `PATCH /admin/bookings/:id/notes` | Internal staff notes |
| `POST /admin/bookings/:id/checkin` | Mark arrived |
| `POST /admin/bookings/:id/checkout` | Close the stay, mark completed |
| `GET /admin/checkin?token=` | Resolve a scanned QR to a booking + warnings |
| `GET /admin/users` | Guests with passport status, booking count, spend |
| `PATCH /admin/users/:id/passport` | `{"action":"verify"\|"reject","note":"…"}` |

---

## Refunds

When a guest cancels a booking that was paid online, a refund to the original
payment method is initiated automatically.

**Migration:** run `migrations/004_refunds.sql` before deploying.

**Policy.** `REFUND_POLICY_TIERS` is a list of `hoursBeforeCheckIn:refundPercent`
pairs, evaluated widest-notice-first. The default `0:100` gives a **full refund
any time before check-in**. To charge a cancellation fee, set tiers, e.g.
`168:100,72:75,24:50,0:25` (7+ days 100%, 3+ days 75%, 1+ day 50%, later 25%).
Once check-in has passed nothing is refundable unless
`REFUND_ALLOW_AFTER_CHECKIN=true`.

**Guest-facing timeline.** The API and emails quote
`REFUND_ETA_DAYS_MIN`–`REFUND_ETA_DAYS_MAX` **working days** (default 3–4) and
compute an expected completion date that skips weekends.

**Flow.** `PATCH /bookings/:id/cancel` locks the booking row, records a pending
refund, and commits — then calls Razorpay outside the transaction so a slow
gateway never holds a DB lock. A gateway failure leaves the booking cancelled
and the refund `failed`, retryable by an admin. A unique index on
`refunds(booking_id) WHERE status <> 'failed'` makes double-refund impossible.
Admin cancellations via `PATCH /admin/bookings/:id/status` refund on the same
path.

**Webhook.** Point Razorpay at `POST /api/v1/payments/webhook` and subscribe to
`refund.processed` and `refund.failed`. It is authenticated by HMAC-SHA256 over
the raw body using `RAZORPAY_WEBHOOK_SECRET`, and rejects requests when that
secret is unset. This is what moves a refund from `pending` to `processed` and
sends the "Refund Completed" email.

| Endpoint | Who | Purpose |
|---|---|---|
| `GET /bookings/:id/refund-preview` | guest | Refund amount *before* confirming |
| `PATCH /bookings/:id/cancel` | guest | Cancel + auto-refund |
| `GET /bookings/:id/refund` | guest | Refund attached to a booking |
| `GET /refunds/my` | guest | Refund history |
| `GET /refunds/:id` | guest | A single refund |
| `GET /admin/refunds` | admin | All refunds + totals |
| `POST /admin/refunds/:id/retry` | admin | Retry a failed refund |
| `POST /payments/webhook` | Razorpay | Status callbacks |

Refund status: `pending` → `processed`, or `failed`.

---

## Booking Status Flow

```
pending → confirmed (after payment verified)
        → cancelled (by guest or admin)
confirmed → completed (after check-out date)
          → cancelled (by admin only)
```

---

## Contact Frontend Developer

Share these with the frontend team:
- Base URL: `http://localhost:8080/api/v1`
- Auth: Bearer token in `Authorization` header
- All responses follow `{ success, data, error, message }` format
- Dates: always `YYYY-MM-DD` format
- Amounts: in **INR (₹)**, payments in paise via Razorpay
