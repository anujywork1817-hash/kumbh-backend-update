// ── Bookings ─────────────────────────────────────────────────────────────────
import { Admin } from '../api.js';
import {
  esc, money, money2, fmtDate, fmtDateTime, statusBadge, spinner, empty, errorBox,
  pager, debounce, toastOk, toastErr, modal, confirmDialog, downloadResponse,
} from '../ui.js';
import { refreshBadges } from '../app.js';

const state = { search: '', status: '', from: '', to: '', page: 1 };

export default {
  async render(view, actions) {
    const exportBtn = document.createElement('button');
    exportBtn.className = 'btn btn-ghost btn-sm';
    exportBtn.textContent = '⭳ Export CSV';
    exportBtn.onclick = async () => {
      exportBtn.disabled = true;
      try {
        const res = await Admin.exportBookings(filters());
        await downloadResponse(res, 'bookings.csv');
        toastOk('Export downloaded');
      } catch (err) {
        toastErr(err.message || 'Export failed');
      } finally {
        exportBtn.disabled = false;
      }
    };
    actions.appendChild(exportBtn);

    view.innerHTML = `
      <div class="card">
        ${toolbar()}
        <div id="bookings-body">${spinner()}</div>
      </div>`;

    wireToolbar(view);
    await load(view);
    startAutoRefresh(view);
  },
};

// ── Auto-refresh ─────────────────────────────────────────────────────────────
// New bookings (and status changes on existing ones) show up on their own so
// staff don't have to remember to hit reload. Quiet — no spinner, table just
// updates in place — and self-terminating once this view is navigated away
// from (app.js swaps el.view's contents on every route change but never
// tears down the previous view, so the interval has to check for itself).
const AUTO_REFRESH_MS = 20000;

function startAutoRefresh(view) {
  clearInterval(window.__bookTimer);
  const timer = window.__bookTimer = setInterval(() => {
    if (!location.hash.startsWith('#/bookings') || !document.body.contains(view)) {
      clearInterval(timer);
      return;
    }
    // Skip a tick while a detail modal is open — reloading the table under
    // an open modal is jarring and the modal has its own data anyway.
    if (document.querySelector('.modal-backdrop')) return;
    load(view, { quiet: true });
  }, AUTO_REFRESH_MS);
}

function filters() {
  return {
    search: state.search || undefined,
    status: state.status || undefined,
    from: state.from || undefined,
    to: state.to || undefined,
  };
}

function toolbar() {
  return `
    <div class="toolbar">
      <label class="field grow">
        <span>Search</span>
        <input type="search" id="f-search" placeholder="Reference, guest name, email or tent"
               value="${esc(state.search)}" />
      </label>
      <label class="field">
        <span>Status</span>
        <select id="f-status">
          <option value="">All statuses</option>
          ${['pending', 'confirmed', 'completed', 'cancelled']
            .map((s) => `<option value="${s}"${state.status === s ? ' selected' : ''}>
                          ${s[0].toUpperCase() + s.slice(1)}</option>`)
            .join('')}
        </select>
      </label>
      <label class="field">
        <span>Check-in from</span>
        <input type="date" id="f-from" value="${esc(state.from)}" />
      </label>
      <label class="field">
        <span>To</span>
        <input type="date" id="f-to" value="${esc(state.to)}" />
      </label>
      <button class="btn btn-ghost btn-sm" id="f-clear">Clear</button>
    </div>`;
}

function wireToolbar(view) {
  const reload = () => {
    state.page = 1;
    load(view);
  };

  view.querySelector('#f-search').addEventListener(
    'input',
    debounce((e) => {
      state.search = e.target.value.trim();
      reload();
    })
  );
  view.querySelector('#f-status').addEventListener('change', (e) => {
    state.status = e.target.value;
    reload();
  });
  view.querySelector('#f-from').addEventListener('change', (e) => {
    state.from = e.target.value;
    reload();
  });
  view.querySelector('#f-to').addEventListener('change', (e) => {
    state.to = e.target.value;
    reload();
  });
  view.querySelector('#f-clear').addEventListener('click', () => {
    Object.assign(state, { search: '', status: '', from: '', to: '', page: 1 });
    view.querySelector('#f-search').value = '';
    view.querySelector('#f-status').value = '';
    view.querySelector('#f-from').value = '';
    view.querySelector('#f-to').value = '';
    load(view);
  });
}

async function load(view, { quiet = false } = {}) {
  const body = view.querySelector('#bookings-body');
  if (!quiet) body.innerHTML = spinner();

  let res;
  try {
    res = await Admin.bookings({ ...filters(), page: state.page, limit: 25 });
  } catch (err) {
    // A quiet background poll that fails shouldn't blank out a table the
    // admin is actively looking at — just try again next tick.
    if (!quiet) body.innerHTML = errorBox(err.message || 'Failed to load bookings');
    return;
  }

  const rows = res.data || [];
  if (!rows.length) {
    body.innerHTML = empty('No bookings match these filters', '▤');
    return;
  }

  body.innerHTML = `
    <div class="table-wrap"><table>
      <thead><tr>
        <th>Reference</th><th>Guest</th><th>Tent</th><th>Stay</th>
        <th>Status</th><th class="num">Amount</th><th></th>
      </tr></thead>
      <tbody>
        ${rows.map(rowHTML).join('')}
      </tbody>
    </table></div>
    <div id="bookings-pager"></div>`;

  body.querySelectorAll('[data-view]').forEach((btn) => {
    btn.onclick = () => openDetail(btn.dataset.view, view);
  });

  body
    .querySelector('#bookings-pager')
    .appendChild(
      pager(res.meta, (p) => {
        state.page = p;
        load(view);
      })
    );
}

function rowHTML(b) {
  const guest = b.guest || {};
  const tent = b.tent || {};
  const stayed = b.checked_in_at
    ? `<span class="sub">${b.checked_out_at ? 'Checked out' : 'In-house'}</span>`
    : '';

  return `
    <tr>
      <td class="mono">${esc(b.booking_ref)}</td>
      <td>${esc(guest.name)}<span class="sub">${esc(guest.email)}</span></td>
      <td>${esc(tent.number)}<span class="sub">${esc(tent.type)}</span></td>
      <td>${esc(fmtDate(b.check_in))} → ${esc(fmtDate(b.check_out))}
          <span class="sub">${esc(b.nights)} night(s) · ${esc(b.guests)} guest(s)</span></td>
      <td>${statusBadge(b.status)}${stayed}</td>
      <td class="num">${esc(money(b.total_amount))}</td>
      <td class="row-actions">
        <button class="btn btn-ghost btn-sm" data-view="${esc(b.id)}">View</button>
      </td>
    </tr>`;
}

// ── Detail modal ─────────────────────────────────────────────────────────────

async function openDetail(id, view) {
  modal({
    title: 'Booking details',
    wide: true,
    body: (bodyEl, close) => {
      bodyEl.innerHTML = spinner();
      renderDetail(id, bodyEl, close, view);
    },
  });
}

async function renderDetail(id, bodyEl, close, view) {
  let b;
  try {
    const res = await Admin.booking(id);
    b = res.data;
  } catch (err) {
    bodyEl.innerHTML = errorBox(err.message || 'Failed to load booking');
    return;
  }

  const guest = b.guest || {};
  const tent = b.tent || {};
  const payment = b.payment || {};
  const refund = b.refund;
  const otherGuests = b.additional_guests || [];
  const acct = b.accounting || {};

  bodyEl.innerHTML = `
    <div style="display:flex;align-items:center;gap:10px;margin-bottom:16px;flex-wrap:wrap">
      <span class="mono" style="font-size:15px;font-weight:700">${esc(b.booking_ref)}</span>
      ${statusBadge(b.status)}
      ${b.checked_in_at && !b.checked_out_at ? '<span class="badge badge-blue">IN-HOUSE</span>' : ''}
    </div>

    <div class="dl">
      ${item('Guest', guest.name)}
      ${item('Email', guest.email)}
      ${item('Phone', guest.phone)}
      ${item('Nationality', `${guest.nationality || '—'} · ${guest.country || ''}`)}
      ${item('Passport', statusBadge(guest.passport_status), true)}
      ${item('Tent', `${tent.number || '—'} (${tent.type || '—'})`)}
      ${item('Location', tent.location)}
      ${item('Guests', b.guests)}
    </div>

    <div class="section-sep"></div>
    <div class="dl">
      ${item('Check-in', fmtDate(b.check_in))}
      ${item('Check-out', fmtDate(b.check_out))}
      ${item('Nights', b.nights)}
      ${item('Total amount', money2(b.total_amount))}
      ${item('Booked on', fmtDateTime(b.created_at))}
      ${item('Checked in at', fmtDateTime(b.checked_in_at))}
      ${item('Checked out at', fmtDateTime(b.checked_out_at))}
      ${b.cancelled_at ? item('Cancelled at', fmtDateTime(b.cancelled_at)) : ''}
    </div>

    ${b.special_request ? `
      <div class="section-sep"></div>
      <div class="dl-item"><span>Special request</span>
        <strong style="font-weight:400">${esc(b.special_request)}</strong></div>` : ''}

    ${otherGuests.length ? `
      <div class="section-sep"></div>
      <h4 class="card-title">Other Guests</h4>
      <div class="dl">
        ${otherGuests.map((g) => item(g.name, g.phone)).join('')}
      </div>` : ''}

    <div class="section-sep"></div>
    <h4 class="card-title">Accounting Details</h4>
    <div class="dl">
      ${item('Booking Value', money2(acct.booking_value))}
      ${item('Paid', money2(acct.paid))}
      ${item('Outstanding', money2(acct.outstanding))}
      ${item('Refund', money2(acct.refund))}
      ${item('Gateway Charges', money2(acct.gateway_charges))}
    </div>

    <div class="section-sep"></div>
    <h4 class="card-title">Payment</h4>
    ${payment.status ? `
      <div class="dl">
        ${item('Status', statusBadge(payment.status), true)}
        ${item('Amount', money2(payment.amount))}
        ${item('Refunded', money2(payment.refunded_amount))}
        ${item('Razorpay payment', payment.razorpay_payment_id || '—')}
      </div>` : '<p style="color:var(--muted);margin:0">No online payment recorded.</p>'}

    ${refund ? `
      <div class="section-sep"></div>
      <h4 class="card-title">Refund</h4>
      <div class="dl">
        ${item('Status', statusBadge(refund.status), true)}
        ${item('Amount', money2(refund.amount))}
        ${item('Cancellation fee', money2(refund.cancellation_fee))}
        ${item('Reference', refund.razorpay_refund_id || refund.id)}
        ${item('Expected by', refund.expected_completion_date || '—')}
      </div>
      <p style="color:var(--muted);margin:10px 0 0;font-size:12.5px">${esc(refund.message || '')}</p>
      ${refund.failure_reason
        ? `<p style="color:var(--red);margin:6px 0 0;font-size:12.5px">${esc(refund.failure_reason)}</p>`
        : ''}` : ''}

    <div class="section-sep"></div>
    <label class="field">
      <span>Internal notes</span>
      <textarea id="d-notes" placeholder="Visible to staff only">${esc(b.admin_notes || '')}</textarea>
    </label>
    <button class="btn btn-ghost btn-sm" id="d-save-notes">Save notes</button>

    <div class="section-sep"></div>
    <div class="row-actions" style="justify-content:flex-start" id="d-actions"></div>
  `;

  bodyEl.querySelector('#d-save-notes').onclick = async (e) => {
    e.target.disabled = true;
    try {
      await Admin.setBookingNotes(b.id, bodyEl.querySelector('#d-notes').value);
      toastOk('Notes saved');
    } catch (err) {
      toastErr(err.message || 'Could not save notes');
    } finally {
      e.target.disabled = false;
    }
  };

  renderActions(bodyEl.querySelector('#d-actions'), b, close, view);
}

function item(label, value, isHTML = false) {
  return `<div class="dl-item"><span>${esc(label)}</span>
            <strong>${isHTML ? value : esc(value ?? '—')}</strong></div>`;
}

function renderActions(container, b, close, view) {
  const done = async (label, fn) => {
    try {
      const res = await fn();
      toastOk(res?.message || label);
      close();
      load(view);
      refreshBadges();
    } catch (err) {
      toastErr(err.message || 'Action failed');
    }
  };

  const addBtn = (label, cls, handler) => {
    const btn = document.createElement('button');
    btn.className = `btn ${cls} btn-sm`;
    btn.textContent = label;
    btn.onclick = handler;
    container.appendChild(btn);
  };

  if (b.status === 'pending') {
    addBtn('Mark confirmed', 'btn-success', () =>
      done('Booking confirmed', () => Admin.setBookingStatus(b.id, 'confirmed'))
    );
  }

  if (b.status === 'confirmed' && !b.checked_in_at) {
    addBtn('Check in', 'btn-primary', () =>
      done('Guest checked in', () => Admin.checkIn(b.id))
    );
  }

  if (b.checked_in_at && !b.checked_out_at) {
    addBtn('Check out', 'btn-primary', () =>
      done('Guest checked out', () => Admin.checkOut(b.id))
    );
  }

  if (b.status !== 'cancelled' && b.status !== 'completed') {
    addBtn('Cancel booking', 'btn-danger', async () => {
      const paidOnline = b.payment && b.payment.status === 'success';
      const ok = await confirmDialog({
        title: 'Cancel this booking?',
        message: paidOnline
          ? `This booking was paid online. Cancelling will automatically refund the guest
             under the cancellation policy, and they will be notified by email.`
          : `The guest will be notified that booking ${esc(b.booking_ref)} has been cancelled.
             No online payment is recorded, so there is nothing to refund.`,
        confirmLabel: paidOnline ? 'Cancel & refund' : 'Cancel booking',
        danger: true,
      });
      if (!ok) return;
      done('Booking cancelled', () => Admin.setBookingStatus(b.id, 'cancelled'));
    });
  }
}
