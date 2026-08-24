// ── Finance (Accounting Module) ──────────────────────────────────────────────
// Phase 1: Booking → Revenue → Customer Payment → Outstanding → Refund pipeline
//          (Dashboard tab). Operating Expenses / Payment Gateway Charges report
//          0 until their tracking modules exist (Phase 3/4).
// Phase 2: Revenue Summary (GST shown as a separate pass-through line, excluded
//          from Net Sales) with Month/Country/Tent reports, plus per-booking
//          Customer Payment Tracking with Paid/Partial/Pending/Refunded tags.
// Phase 3: Exchange Rates (admin-settable, append-only so past bookings' own
//          frozen rate is never touched) and the Foreign Exchange Gain/Loss
//          report — informational, since guests always actually pay INR.
import { Admin } from '../api.js';
import {
  esc, money, money2, fmtDateTime, spinner, empty, errorBox, toastOk, toastErr,
} from '../ui.js';

let activeTab = 'dashboard';

export default {
  async render(view, actions) {
    actions.innerHTML = '';
    const refresh = document.createElement('button');
    refresh.className = 'btn btn-ghost btn-sm';
    refresh.textContent = '↻ Refresh';
    refresh.onclick = () => renderTab(view);
    actions.appendChild(refresh);

    view.innerHTML = `
      <div class="tabs" id="finance-tabs">
        ${tabBtn('dashboard', 'Dashboard')}
        ${tabBtn('revenue', 'Revenue Summary')}
        ${tabBtn('payments', 'Payment Tracking')}
        ${tabBtn('currency', 'Exchange Rates')}
        ${tabBtn('fx', 'FX Gain/Loss')}
      </div>
      <div id="finance-body">${spinner()}</div>
    `;

    view.querySelectorAll('#finance-tabs [data-tab]').forEach((btn) => {
      btn.onclick = () => {
        activeTab = btn.dataset.tab;
        view.querySelectorAll('#finance-tabs [data-tab]').forEach((b) =>
          b.classList.toggle('active', b.dataset.tab === activeTab));
        renderTab(view);
      };
    });

    await renderTab(view);
  },
};

function tabBtn(tab, label) {
  return `<button class="tab-btn ${tab === activeTab ? 'active' : ''}" data-tab="${tab}">${esc(label)}</button>`;
}

async function renderTab(view) {
  const body = view.querySelector('#finance-body');
  body.innerHTML = spinner();
  if (activeTab === 'dashboard') return renderDashboard(body);
  if (activeTab === 'revenue') return renderRevenue(body);
  if (activeTab === 'payments') return renderPayments(body);
  if (activeTab === 'currency') return renderCurrency(body);
  if (activeTab === 'fx') return renderFX(body);
}

// ── Dashboard tab (Phase 1) ─────────────────────────────────────────────────

async function renderDashboard(body) {
  const res = await Admin.financeDashboard();
  const s = res.data || {};

  body.innerHTML = `
    <div class="stat-grid">
      ${stat('Total Bookings', s.total_bookings || 0, 'Excludes cancelled')}
      ${stat('Gross Booking Value', money(s.gross_booking_value), 'Value of business booked')}
      ${stat('Amount Received', money(s.amount_received), 'Successfully charged', 'accent-green')}
      ${stat('Outstanding', money(s.outstanding), 'Pending bookings, unpaid',
        (s.outstanding || 0) > 0 ? 'accent-amber' : '')}
      ${stat('Refunds', money(s.refunds), 'Processed refunds',
        (s.refunds || 0) > 0 ? 'accent-red' : '')}
      ${stat('Operating Expenses', money(s.operating_expenses), 'Not tracked yet · Phase 3')}
      ${stat('Payment Gateway Charges', money(s.payment_gateway_charges), 'Not tracked yet · Phase 4')}
      ${stat('Net Revenue', money(s.net_revenue), 'Gross − Refunds − Expenses − Charges',
        'accent-green')}
    </div>

    <div class="card">
      <h3 class="card-title">About this dashboard</h3>
      <p style="color:var(--muted);font-size:13px;line-height:1.6;margin:0">
        These cards are GST-inclusive — the actual amounts moving through Razorpay.
        For revenue net of tax (Gross Booking Value − Refunds = Net Sales, with GST
        broken out as its own pass-through line), see the <strong>Revenue Summary</strong> tab.
        Every booking's own breakdown is also in its <strong>Accounting Details</strong>
        section under Bookings.
      </p>
    </div>
  `;
}

// ── Revenue Summary tab (Phase 2) ───────────────────────────────────────────

async function renderRevenue(body) {
  const [summaryRes, reportRes] = await Promise.all([
    Admin.financeRevenue(),
    Admin.financeRevenueReports('month'),
  ]);
  const s = summaryRes.data || {};

  body.innerHTML = `
    <div class="stat-grid">
      ${stat('Gross Booking Value', money(s.gross_booking_value), 'Pre-tax, excludes cancelled')}
      ${stat('GST Collected', money(s.gst_collected), 'Pass-through — not revenue', 'accent-gold')}
      ${stat('Refunds', money(s.refunds), 'Processed refunds',
        (s.refunds || 0) > 0 ? 'accent-red' : '')}
      ${stat('Net Sales', money(s.net_sales), 'Gross − Refunds, excl. GST', 'accent-green')}
      ${stat('Cancelled Bookings', s.cancelled_bookings || 0,
        `${money(s.cancelled_booking_value)} in cancelled value`,
        (s.cancelled_bookings || 0) > 0 ? 'accent-amber' : '')}
    </div>

    <div class="card">
      <div style="display:flex;align-items:center;justify-content:space-between;flex-wrap:wrap;gap:10px">
        <h3 class="card-title" style="margin:0">Revenue Report</h3>
        <div class="toolbar" id="report-group-toolbar">
          ${groupBtn('month', 'By Month')}
          ${groupBtn('country', 'By Country')}
          ${groupBtn('tent', 'By Tent')}
        </div>
      </div>
      <div id="report-table" style="margin-top:14px">${reportTable(reportRes.data)}</div>
    </div>
  `;

  body.querySelectorAll('#report-group-toolbar [data-group]').forEach((btn) => {
    btn.onclick = async () => {
      body.querySelectorAll('#report-group-toolbar [data-group]').forEach((b) =>
        b.classList.toggle('btn-primary', b === btn));
      const tableEl = body.querySelector('#report-table');
      tableEl.innerHTML = spinner();
      const res = await Admin.financeRevenueReports(btn.dataset.group);
      tableEl.innerHTML = reportTable(res.data);
    };
  });
}

function groupBtn(group, label) {
  return `<button class="btn btn-sm ${group === 'month' ? 'btn-primary' : 'btn-ghost'}" data-group="${group}">${esc(label)}</button>`;
}

function reportTable(data) {
  const rows = (data && data.report) || [];
  const groupLabel = { month: 'Month', country: 'Country', tent: 'Tent' }[data?.group_by] || 'Group';
  if (!rows.length) return empty('No revenue recorded yet', '▦');

  return `<div class="table-wrap"><table>
    <thead><tr>
      <th>${esc(groupLabel)}</th><th class="num">Bookings</th>
      <th class="num">Base Amount</th><th class="num">GST</th>
      <th class="num">Refunds</th><th class="num">Net Sales</th>
    </tr></thead>
    <tbody>
      ${rows.map((r) => `
        <tr>
          <td>${esc(r.group)}</td>
          <td class="num">${esc(r.bookings)}</td>
          <td class="num">${esc(money2(r.base_amount))}</td>
          <td class="num">${esc(money2(r.gst))}</td>
          <td class="num">${esc(money2(r.refunds))}</td>
          <td class="num"><strong>${esc(money2(r.net_sales))}</strong></td>
        </tr>`).join('')}
    </tbody>
  </table></div>`;
}

// ── Payment Tracking tab (Phase 2) ──────────────────────────────────────────

async function renderPayments(body) {
  const res = await Admin.financePaymentTracking({ limit: 50 });
  const bookings = (res.data && res.data.bookings) || [];

  if (!bookings.length) {
    body.innerHTML = empty('No bookings yet', '▤');
    return;
  }

  body.innerHTML = `
    <div class="card">
      <h3 class="card-title">Customer Payment Tracking</h3>
      <div class="table-wrap"><table>
        <thead><tr>
          <th>Reference</th><th>Guest</th><th class="num">Total Value</th>
          <th class="num">Received</th><th class="num">Pending</th>
          <th class="num">Refunded</th><th>Status</th><th>Booked</th>
        </tr></thead>
        <tbody>
          ${bookings.map((b) => `
            <tr>
              <td class="mono">${esc(b.booking_ref)}</td>
              <td>${esc(b.guest_name)}<span class="sub">${esc(b.guest_email)}</span></td>
              <td class="num">${esc(money2(b.total_value))}</td>
              <td class="num">${esc(money2(b.received))}</td>
              <td class="num">${esc(money2(b.pending))}</td>
              <td class="num">${esc(money2(b.refund_processed))}</td>
              <td>${paymentTag(b.status_tag)}</td>
              <td>${esc(fmtDateTime(b.booked_on))}</td>
            </tr>`).join('')}
        </tbody>
      </table></div>
    </div>
  `;
}

function paymentTag(tag) {
  const cls = {
    Paid: 'badge-green',
    Partial: 'badge-amber',
    Pending: 'badge-amber',
    Refunded: 'badge-blue',
  }[tag] || 'badge-amber';
  return `<span class="badge ${cls}">${esc(tag).toUpperCase()}</span>`;
}

// ── Exchange Rates tab (Phase 3) ────────────────────────────────────────────

async function renderCurrency(body) {
  const res = await Admin.exchangeRates();
  const rates = res.data || [];

  body.innerHTML = `
    <div class="card">
      <h3 class="card-title">Exchange Rates</h3>
      <p style="color:var(--muted);font-size:13px;line-height:1.6;margin:0 0 16px">
        Shown to guests as a converted price preview — the actual Razorpay charge is
        always INR. Updating a rate here never changes what a past booking already
        recorded; it only affects new bookings and the price preview from now on.
      </p>
      <div class="table-wrap"><table>
        <thead><tr><th>Currency</th><th class="num">Rate to ₹1 INR</th><th>Last Updated</th><th></th></tr></thead>
        <tbody>
          ${rates.map((r) => `
            <tr>
              <td class="mono">${esc(r.currency)}</td>
              <td class="num">${esc(Number(r.rate_to_inr).toFixed(4))}</td>
              <td>${esc(fmtDateTime(r.updated_at))}</td>
              <td class="row-actions">
                <button class="btn btn-ghost btn-sm" data-edit="${esc(r.currency)}">Update</button>
              </td>
            </tr>`).join('')}
        </tbody>
      </table></div>
      <div id="rate-form-error"></div>
    </div>`;

  body.querySelectorAll('[data-edit]').forEach((btn) => {
    btn.onclick = async () => {
      const currency = btn.dataset.edit;
      const input = prompt(`New INR rate for 1 ${currency}:`);
      if (!input) return;
      const rate = Number(input);
      if (!rate || rate <= 0) {
        toastErr('Enter a valid positive number');
        return;
      }
      try {
        await Admin.setExchangeRate(currency, rate);
        toastOk(`${currency} rate updated`);
        renderCurrency(body);
      } catch (err) {
        toastErr(err.message || 'Failed to update rate');
      }
    };
  });
}

// ── FX Gain/Loss tab (Phase 3) ──────────────────────────────────────────────

async function renderFX(body) {
  let res;
  try {
    res = await Admin.fxReport();
  } catch (err) {
    body.innerHTML = errorBox(err.message || 'Failed to load FX report');
    return;
  }
  const rows = res.data || [];

  body.innerHTML = `
    <div class="card">
      <h3 class="card-title">Foreign Exchange Gain/Loss</h3>
      <p style="color:var(--muted);font-size:13px;line-height:1.6;margin:0 0 16px">
        Compares the rate a foreign guest was quoted at booking time against the rate
        at settlement (payment). Informational only — the guest is always actually
        charged in INR, so this is not real cash exposure, just pricing drift.
      </p>
      ${rows.length ? `<div class="table-wrap"><table>
        <thead><tr>
          <th>Booking</th><th>Guest</th><th>Currency</th>
          <th class="num">Booked Rate</th><th class="num">Settlement Rate</th>
          <th class="num">Foreign Amount</th><th class="num">FX Gain/Loss (₹)</th>
        </tr></thead>
        <tbody>
          ${rows.map((r) => `
            <tr>
              <td class="mono">${esc(r.booking_ref)}</td>
              <td>${esc(r.guest_name)}</td>
              <td>${esc(r.currency)}</td>
              <td class="num">${esc(Number(r.booked_rate).toFixed(4))}</td>
              <td class="num">${r.settled ? esc(Number(r.settlement_rate).toFixed(4)) : '<span class="sub">not settled</span>'}</td>
              <td class="num">${esc(Number(r.foreign_amount).toFixed(2))} ${esc(r.currency)}</td>
              <td class="num">${r.settled
                ? `<strong style="color:${r.fx_gain_loss >= 0 ? 'var(--green)' : 'var(--red)'}">${esc(money2(r.fx_gain_loss))}</strong>`
                : '—'}</td>
            </tr>`).join('')}
        </tbody>
      </table></div>` : empty('No foreign-currency bookings yet', '⇄')}
    </div>`;
}

// ── Shared ───────────────────────────────────────────────────────────────────

function stat(label, value, sub, accent = '') {
  return `
    <div class="stat ${accent}">
      <div class="stat-label">${esc(label)}</div>
      <div class="stat-value">${esc(value)}</div>
      <div class="stat-sub">${esc(sub || '')}</div>
    </div>`;
}
