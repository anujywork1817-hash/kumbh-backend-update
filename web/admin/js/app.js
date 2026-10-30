// ── Admin console bootstrap + hash router ────────────────────────────────────
import { Admin, auth, setUnauthorizedHandler, ApiError } from './api.js';
import { toastErr, esc } from './ui.js';

import dashboard from './views/dashboard.js';
import finance from './views/finance.js';
import expenses from './views/expenses.js';
import bookings from './views/bookings.js';
import checkin from './views/checkin.js';
import tents from './views/tents.js';
import guests from './views/guests.js';
import refunds from './views/refunds.js';
import news from './views/news.js';
import events from './views/events.js';
import offers from './views/offers.js';
import coupons from './views/coupons.js';
import audit from './views/audit.js';
import notify from './views/notify.js';
import settings from './views/settings.js';
import late from './views/late.js';
import tentqr from './views/tentqr.js';

const ROUTES = {
  dashboard: { title: 'Dashboard', view: dashboard },
  finance: { title: 'Finance', view: finance },
  expenses: { title: 'Expenses', view: expenses },
  bookings: { title: 'Bookings', view: bookings },
  checkin: { title: 'Check-in Desk', view: checkin },
  tents: { title: 'Tents', view: tents },
  guests: { title: 'Guests', view: guests },
  refunds: { title: 'Refunds', view: refunds },
  news: { title: 'News', view: news },
  events: { title: 'Kumbh Calendar', view: events },
  offers: { title: 'Offers', view: offers },
  coupons: { title: 'Coupons', view: coupons },
  audit: { title: 'Audit Log', view: audit },
  notify: { title: 'Send Notification', view: notify },
  settings: { title: 'Settings', view: settings },
  late: { title: 'Late Arrivals', view: late },
  tentqr: { title: 'Tent QR Codes', view: tentqr },
};

const el = {
  login: document.getElementById('login-screen'),
  shell: document.getElementById('app-shell'),
  view: document.getElementById('view'),
  title: document.getElementById('page-title'),
  actions: document.getElementById('topbar-actions'),
  nav: document.getElementById('nav'),
  sidebar: document.getElementById('sidebar'),
  scrim: document.getElementById('scrim'),
};

// ── Session ──────────────────────────────────────────────────────────────────

setUnauthorizedHandler((message) => {
  auth.clear();
  showLogin(message);
});

function showLogin(message) {
  el.shell.classList.add('hidden');
  el.login.classList.remove('hidden');
  const box = document.getElementById('login-error');
  if (message) {
    box.textContent = message;
    box.classList.remove('hidden');
  } else {
    box.classList.add('hidden');
  }
}

function showApp() {
  el.login.classList.add('hidden');
  el.shell.classList.remove('hidden');

  const user = auth.user || {};
  document.getElementById('who-name').textContent = user.name || 'Admin';
  document.getElementById('who-email').textContent = user.email || '';
  document.getElementById('who-avatar').textContent =
    (user.name || 'A').trim().charAt(0).toUpperCase();

  router();
  refreshBadges();
}

document.getElementById('login-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const btn = document.getElementById('login-submit');
  const errBox = document.getElementById('login-error');
  const email = document.getElementById('login-email').value.trim();
  const password = document.getElementById('login-password').value;

  btn.disabled = true;
  btn.textContent = 'Signing in…';
  errBox.classList.add('hidden');

  try {
    const res = await Admin.login(email, password);
    const { access_token: token, user } = res.data || {};

    // The API issues tokens to guests too — only admins may use this console.
    if (!user || user.role !== 'admin') {
      throw new ApiError('This account is not an administrator.', 403);
    }

    auth.save(token, user);
    document.getElementById('login-password').value = '';
    showApp();
  } catch (err) {
    errBox.textContent = err.message || 'Sign in failed';
    errBox.classList.remove('hidden');
  } finally {
    btn.disabled = false;
    btn.textContent = 'Sign in';
  }
});

document.getElementById('logout-btn').addEventListener('click', () => {
  auth.clear();
  location.hash = '#/dashboard';
  showLogin();
});

// ── Sidebar (mobile) ─────────────────────────────────────────────────────────

function closeSidebar() {
  el.sidebar.classList.remove('open');
  el.scrim.classList.add('hidden');
}
document.getElementById('menu-btn').addEventListener('click', () => {
  el.sidebar.classList.toggle('open');
  el.scrim.classList.toggle('hidden', !el.sidebar.classList.contains('open'));
});
el.scrim.addEventListener('click', closeSidebar);
el.nav.addEventListener('click', (e) => {
  if (e.target.closest('a')) closeSidebar();
});

// ── Router ───────────────────────────────────────────────────────────────────

function currentRoute() {
  const name = (location.hash || '#/dashboard').replace(/^#\//, '').split('/')[0];
  return ROUTES[name] ? name : 'dashboard';
}

async function router() {
  if (!auth.isLoggedIn) {
    showLogin();
    return;
  }

  const name = currentRoute();
  const route = ROUTES[name];

  el.title.textContent = route.title;
  el.actions.innerHTML = '';
  el.view.innerHTML = '';

  el.nav.querySelectorAll('a').forEach((a) => {
    a.classList.toggle('active', a.dataset.route === name);
  });

  try {
    await route.view.render(el.view, el.actions);
  } catch (err) {
    if (err instanceof ApiError && (err.status === 401 || err.status === 403)) return;
    el.view.innerHTML = `<div class="card"><div class="empty" style="color:var(--red)">
        <span class="empty-ico">⚠</span>${esc(err.message || 'Something went wrong')}
      </div></div>`;
    toastErr(err.message || 'Failed to load this page');
  }
}

window.addEventListener('hashchange', router);

// ── Sidebar badges (pending passports / refunds needing attention) ───────────

export async function refreshBadges() {
  if (!auth.isLoggedIn) return;
  try {
    const res = await Admin.dashboard();
    const s = (res.data && res.data.stats) || {};
    setBadge('badge-passports', s.pending_passports);
    setBadge('badge-refunds', (s.pending_refunds || 0) + (s.failed_refunds || 0));
    const late = await Admin.lateArrivals({ status: 'new' });
    setBadge('badge-late', (late.data || []).length);
  } catch {
    /* badges are decorative — never block the UI on them */
  }
}

function setBadge(id, count) {
  const node = document.getElementById(id);
  if (!node) return;
  if (count > 0) {
    node.textContent = count > 99 ? '99+' : count;
    node.classList.remove('hidden');
  } else {
    node.classList.add('hidden');
  }
}

// ── Start ────────────────────────────────────────────────────────────────────

if (!location.hash) location.hash = '#/dashboard';
if (auth.isLoggedIn) showApp();
else showLogin();

// Sidebar badges (pending passports / refunds) stay live everywhere in the
// console, not just on views that happen to refetch them — refreshBadges()
// itself is a no-op while logged out.
setInterval(refreshBadges, 30000);
