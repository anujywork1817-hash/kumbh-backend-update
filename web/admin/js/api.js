// ── API client ───────────────────────────────────────────────────────────────
// The panel is served from the same origin as the API, so the base is relative.
// Override with ?api=https://host/api/v1 when opening the panel from elsewhere.

const OVERRIDE = new URLSearchParams(location.search).get('api');
export const API_BASE = (OVERRIDE || '/api/v1').replace(/\/$/, '');

const TOKEN_KEY = 'kumbh_admin_token';
const USER_KEY = 'kumbh_admin_user';

export const auth = {
  get token() {
    return localStorage.getItem(TOKEN_KEY);
  },
  get user() {
    try {
      return JSON.parse(localStorage.getItem(USER_KEY) || 'null');
    } catch {
      return null;
    }
  },
  save(token, user) {
    localStorage.setItem(TOKEN_KEY, token);
    localStorage.setItem(USER_KEY, JSON.stringify(user || {}));
  },
  clear() {
    localStorage.removeItem(TOKEN_KEY);
    localStorage.removeItem(USER_KEY);
  },
  get isLoggedIn() {
    return !!this.token;
  },
};

/** Thrown for any non-2xx response, carrying the server's message. */
export class ApiError extends Error {
  constructor(message, status) {
    super(message);
    this.status = status;
  }
}

let onUnauthorized = () => {};
export function setUnauthorizedHandler(fn) {
  onUnauthorized = fn;
}

async function request(method, path, { body, query, raw } = {}) {
  let url = API_BASE + path;

  if (query) {
    const params = new URLSearchParams();
    for (const [k, v] of Object.entries(query)) {
      if (v !== undefined && v !== null && v !== '') params.append(k, v);
    }
    const qs = params.toString();
    if (qs) url += '?' + qs;
  }

  const headers = {};
  if (auth.token) headers['Authorization'] = 'Bearer ' + auth.token;
  if (body !== undefined) headers['Content-Type'] = 'application/json';

  let res;
  try {
    res = await fetch(url, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    throw new ApiError('Cannot reach the server. Check your connection.', 0);
  }

  // The session expired or the account is not an admin.
  if (res.status === 401 || res.status === 403) {
    const payload = await res.json().catch(() => ({}));
    const msg = payload.error || 'Your session has expired. Please sign in again.';
    onUnauthorized(msg);
    throw new ApiError(msg, res.status);
  }

  if (raw) {
    if (!res.ok) throw new ApiError('Export failed', res.status);
    return res;
  }

  const payload = await res.json().catch(() => ({}));
  if (!res.ok || payload.success === false) {
    throw new ApiError(payload.error || payload.message || `Request failed (${res.status})`, res.status);
  }
  return payload;
}

/** POST a FormData body (file upload) — no Content-Type header, so the
 * browser sets the multipart boundary itself. */
async function requestForm(method, path, formData) {
  const headers = {};
  if (auth.token) headers['Authorization'] = 'Bearer ' + auth.token;

  let res;
  try {
    res = await fetch(API_BASE + path, { method, headers, body: formData });
  } catch {
    throw new ApiError('Cannot reach the server. Check your connection.', 0);
  }
  if (res.status === 401 || res.status === 403) {
    const payload = await res.json().catch(() => ({}));
    const msg = payload.error || 'Your session has expired. Please sign in again.';
    onUnauthorized(msg);
    throw new ApiError(msg, res.status);
  }
  const payload = await res.json().catch(() => ({}));
  if (!res.ok || payload.success === false) {
    throw new ApiError(payload.error || payload.message || `Request failed (${res.status})`, res.status);
  }
  return payload;
}

export const api = {
  get: (path, query) => request('GET', path, { query }),
  post: (path, body) => request('POST', path, { body }),
  patch: (path, body) => request('PATCH', path, { body }),
  put: (path, body) => request('PUT', path, { body }),
  del: (path) => request('DELETE', path),
  getRaw: (path, query) => request('GET', path, { query, raw: true }),
  postForm: (path, formData) => requestForm('POST', path, formData),
};

// ── Endpoint wrappers ────────────────────────────────────────────────────────

export const Admin = {
  login: (email, password) => api.post('/auth/login', { email, password }),

  dashboard: () => api.get('/admin/dashboard'),
  financeDashboard: () => api.get('/admin/finance/dashboard'),
  financeRevenue: () => api.get('/admin/finance/revenue'),
  financeRevenueReports: (groupBy) => api.get('/admin/finance/revenue/reports', { group_by: groupBy }),
  financePaymentTracking: (params) => api.get('/admin/finance/payments', params),
  refundEvents: (id) => api.get(`/admin/refunds/${id}/events`),

  expenses: (params) => api.get('/admin/expenses', params),
  createExpense: (formData) => api.postForm('/admin/expenses', formData),
  approveExpense: (id) => api.patch(`/admin/expenses/${id}/approve`),
  deleteExpense: (id) => api.del(`/admin/expenses/${id}`),

  exchangeRates: () => api.get('/admin/finance/exchange-rates'),
  setExchangeRate: (currency, rateToInr) =>
    api.post('/admin/finance/exchange-rates', { currency, rate_to_inr: rateToInr }),
  fxReport: () => api.get('/admin/finance/fx-report'),

  bookings: (params) => api.get('/admin/bookings', params),
  booking: (id) => api.get(`/admin/bookings/${id}`),
  setBookingStatus: (id, status) => api.patch(`/admin/bookings/${id}/status`, { status }),
  setBookingNotes: (id, notes) => api.patch(`/admin/bookings/${id}/notes`, { notes }),
  checkIn: (id) => api.post(`/admin/bookings/${id}/checkin`),
  checkOut: (id) => api.post(`/admin/bookings/${id}/checkout`),
  lookupToken: (token) => api.get('/admin/checkin', { token }),
  exportBookings: (params) => api.getRaw('/admin/bookings/export', params),

  tents: () => api.get('/admin/tents'),
  createTent: (body) => api.post('/admin/tents', body),
  updateTent: (id, body) => api.put(`/admin/tents/${id}`, body),
  toggleTent: (id) => api.patch(`/admin/tents/${id}/toggle`),
  deleteTent: (id) => api.del(`/admin/tents/${id}`),

  news: () => api.get('/admin/news'),
  createNews: (body) => api.post('/admin/news', body),
  updateNews: (id, body) => api.put(`/admin/news/${id}`, body),
  deleteNews: (id) => api.del(`/admin/news/${id}`),

  events: () => api.get('/admin/events'),
  createEvent: (body) => api.post('/admin/events', body),
  updateEvent: (id, body) => api.put(`/admin/events/${id}`, body),
  deleteEvent: (id) => api.del(`/admin/events/${id}`),

  offers: () => api.get('/admin/offers'),
  createOffer: (body) => api.post('/admin/offers', body),
  updateOffer: (id, body) => api.put(`/admin/offers/${id}`, body),
  deleteOffer: (id) => api.del(`/admin/offers/${id}`),

  coupons: () => api.get('/admin/coupons'),
  createCoupon: (body) => api.post('/admin/coupons', body),
  toggleCoupon: (id) => api.patch(`/admin/coupons/${id}/toggle`),
  deleteCoupon: (id) => api.del(`/admin/coupons/${id}`),

  auditLog: (params) => api.get('/admin/audit-log', params),

  sendBroadcast: (body) => api.post('/admin/notifications/broadcast', body),

  settings: () => api.get('/admin/settings'),
  updateSettings: (body) => api.put('/admin/settings', body),

  guests: (params) => api.get('/admin/users', params),
  reviewPassport: (id, action, note) => api.patch(`/admin/users/${id}/passport`, { action, note }),

  refunds: (params) => api.get('/admin/refunds', params),
  approveRefund: (id) => api.post(`/admin/refunds/${id}/approve`),
  rejectRefund: (id, reason) => api.post(`/admin/refunds/${id}/reject`, { reason }),
  retryRefund: (id) => api.post(`/admin/refunds/${id}/retry`),

  lateArrivals: (params) => api.get('/admin/late-arrivals', params),
  ackLateArrival: (id) => api.post(`/admin/late-arrivals/${id}/ack`),
  tentCheckinQrs: () => api.get('/admin/tent-checkin-qrs'),
};
