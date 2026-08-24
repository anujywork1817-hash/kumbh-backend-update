// ── Shared UI helpers ────────────────────────────────────────────────────────

/** Escapes text destined for innerHTML. Every value from the API goes through
 *  this — guest names and notes are user-supplied. */
export function esc(value) {
  if (value === null || value === undefined) return '';
  return String(value)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

export function money(amount) {
  const n = Number(amount || 0);
  return '₹' + n.toLocaleString('en-IN', { maximumFractionDigits: 0 });
}

export function money2(amount) {
  const n = Number(amount || 0);
  return '₹' + n.toLocaleString('en-IN', { minimumFractionDigits: 2, maximumFractionDigits: 2 });
}

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

export function fmtDate(value) {
  if (!value) return '—';
  const d = new Date(value);
  if (isNaN(d)) return '—';
  return `${String(d.getDate()).padStart(2, '0')} ${MONTHS[d.getMonth()]} ${d.getFullYear()}`;
}

export function fmtDateTime(value) {
  if (!value) return '—';
  const d = new Date(value);
  if (isNaN(d)) return '—';
  let h = d.getHours();
  const ampm = h >= 12 ? 'PM' : 'AM';
  h = h % 12 || 12;
  return `${fmtDate(value)}, ${h}:${String(d.getMinutes()).padStart(2, '0')} ${ampm}`;
}

export function fmtMonth(ym) {
  const [y, m] = String(ym || '').split('-');
  const idx = parseInt(m, 10) - 1;
  if (isNaN(idx) || !MONTHS[idx]) return ym || '';
  return `${MONTHS[idx]} ${String(y).slice(2)}`;
}

/** Maps a status string to a badge class. */
export function statusBadge(status) {
  const s = String(status || '').toLowerCase();
  const map = {
    confirmed: 'badge-green',
    completed: 'badge-blue',
    cancelled: 'badge-red',
    pending: 'badge-amber',
    processed: 'badge-green',
    failed: 'badge-red',
    success: 'badge-green',
    refunded: 'badge-blue',
    partially_refunded: 'badge-blue',
    verified: 'badge-green',
    rejected: 'badge-red',
    uploaded: 'badge-amber',
    none: 'badge-grey',
    active: 'badge-green',
    inactive: 'badge-grey',
    published: 'badge-green',
    draft: 'badge-amber',
  };
  const cls = map[s] || 'badge-grey';
  const label = s.replace(/_/g, ' ').toUpperCase();
  return `<span class="badge ${cls}">${esc(label)}</span>`;
}

// ── Toasts ───────────────────────────────────────────────────────────────────

export function toast(message, kind = 'info', ms = 3600) {
  const root = document.getElementById('toasts');
  const el = document.createElement('div');
  el.className = `toast toast-${kind}`;
  el.textContent = message;
  root.appendChild(el);
  setTimeout(() => {
    el.style.opacity = '0';
    el.style.transition = 'opacity .25s';
    setTimeout(() => el.remove(), 260);
  }, ms);
}

export const toastOk = (m) => toast(m, 'success');
export const toastErr = (m) => toast(m, 'error', 5000);

// ── Modal ────────────────────────────────────────────────────────────────────

let closeCurrentModal = null;

/**
 * Opens a modal. `render` receives the body element and a close() function.
 * Returns close(). Only one modal is open at a time.
 */
export function modal({ title, wide = false, body, footer }) {
  closeModal();

  const root = document.getElementById('modal-root');
  const backdrop = document.createElement('div');
  backdrop.className = 'modal-backdrop';
  backdrop.innerHTML = `
    <div class="modal ${wide ? 'modal-wide' : ''}" role="dialog" aria-modal="true">
      <div class="modal-head">
        <h3>${esc(title)}</h3>
        <button class="icon-btn" data-close aria-label="Close">×</button>
      </div>
      <div class="modal-body"></div>
      ${footer ? '<div class="modal-foot"></div>' : ''}
    </div>`;
  root.appendChild(backdrop);

  const close = () => {
    backdrop.remove();
    document.removeEventListener('keydown', onKey);
    closeCurrentModal = null;
  };
  const onKey = (e) => {
    if (e.key === 'Escape') close();
  };
  document.addEventListener('keydown', onKey);
  closeCurrentModal = close;

  backdrop.addEventListener('click', (e) => {
    if (e.target === backdrop || e.target.hasAttribute('data-close')) close();
  });

  const bodyEl = backdrop.querySelector('.modal-body');
  if (typeof body === 'string') bodyEl.innerHTML = body;
  else if (typeof body === 'function') body(bodyEl, close);

  if (footer) {
    const footEl = backdrop.querySelector('.modal-foot');
    if (typeof footer === 'string') footEl.innerHTML = footer;
    else footer(footEl, close);
  }

  return close;
}

export function closeModal() {
  if (closeCurrentModal) closeCurrentModal();
}

/** Promise-based confirm dialog. Resolves true when the guest confirms. */
export function confirmDialog({ title, message, confirmLabel = 'Confirm', danger = false }) {
  return new Promise((resolve) => {
    let settled = false;
    const finish = (v, close) => {
      if (settled) return;
      settled = true;
      close();
      resolve(v);
    };

    modal({
      title,
      body: `<p style="margin:0;color:var(--muted);line-height:1.55">${message}</p>`,
      footer: (foot, close) => {
        const cancel = document.createElement('button');
        cancel.className = 'btn btn-ghost';
        cancel.textContent = 'Cancel';
        cancel.onclick = () => finish(false, close);

        const ok = document.createElement('button');
        ok.className = 'btn ' + (danger ? 'btn-danger' : 'btn-primary');
        ok.textContent = confirmLabel;
        ok.onclick = () => finish(true, close);

        foot.append(cancel, ok);
        setTimeout(() => ok.focus(), 30);
      },
    });

    // Closing via ✕/Esc/backdrop resolves false.
    const observer = new MutationObserver(() => {
      if (!document.querySelector('.modal-backdrop') && !settled) {
        settled = true;
        observer.disconnect();
        resolve(false);
      }
    });
    observer.observe(document.getElementById('modal-root'), { childList: true });
  });
}

// ── Rendering helpers ────────────────────────────────────────────────────────

export function spinner() {
  return '<div class="spinner"></div>';
}

export function empty(message, icon = '∅') {
  return `<div class="empty"><span class="empty-ico">${icon}</span>${esc(message)}</div>`;
}

export function errorBox(message) {
  return `<div class="empty" style="color:var(--red)">
            <span class="empty-ico">⚠</span>${esc(message)}
          </div>`;
}

/** Renders pagination controls; onPage(newPage) fires on click. */
export function pager(meta, onPage) {
  if (!meta) return document.createDocumentFragment();
  const { page = 1, total_pages: totalPages = 1, total = 0, limit = 25 } = meta;

  const wrap = document.createElement('div');
  wrap.className = 'pager';

  const from = total === 0 ? 0 : (page - 1) * limit + 1;
  const to = Math.min(page * limit, total);

  const info = document.createElement('div');
  info.className = 'pager-info';
  info.textContent = `Showing ${from}–${to} of ${total}`;

  const btns = document.createElement('div');
  btns.className = 'pager-btns';

  const prev = document.createElement('button');
  prev.className = 'btn btn-ghost btn-sm';
  prev.textContent = '← Prev';
  prev.disabled = page <= 1;
  prev.onclick = () => onPage(page - 1);

  const label = document.createElement('span');
  label.className = 'pager-info';
  label.style.alignSelf = 'center';
  label.textContent = `Page ${page} of ${totalPages}`;

  const next = document.createElement('button');
  next.className = 'btn btn-ghost btn-sm';
  next.textContent = 'Next →';
  next.disabled = page >= totalPages;
  next.onclick = () => onPage(page + 1);

  btns.append(prev, label, next);
  wrap.append(info, btns);
  return wrap;
}

/** Debounces a function — used for search-as-you-type. */
export function debounce(fn, ms = 320) {
  let t;
  return (...args) => {
    clearTimeout(t);
    t = setTimeout(() => fn(...args), ms);
  };
}

/** Triggers a browser download from a fetch Response. */
export async function downloadResponse(res, fallbackName) {
  const blob = await res.blob();
  const disposition = res.headers.get('Content-Disposition') || '';
  const match = disposition.match(/filename="?([^"]+)"?/);
  const url = URL.createObjectURL(blob);

  const a = document.createElement('a');
  a.href = url;
  a.download = match ? match[1] : fallbackName;
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(url);
}
