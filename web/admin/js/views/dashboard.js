// ── Dashboard ────────────────────────────────────────────────────────────────
import { Admin } from '../api.js';
import { esc, money, fmtDateTime, fmtMonth, statusBadge, spinner, empty } from '../ui.js';

export default {
  async render(view, actions) {
    view.innerHTML = spinner();

    const refresh = document.createElement('button');
    refresh.className = 'btn btn-ghost btn-sm';
    refresh.textContent = '↻ Refresh';
    refresh.onclick = () => this.render(view, actions);
    actions.appendChild(refresh);

    const res = await Admin.dashboard();
    const data = res.data || {};
    const s = data.stats || {};
    const monthly = data.monthly_revenue || [];
    const recent = data.recent_bookings || [];

    view.innerHTML = `
      ${statCards(s)}

      <div class="card">
        <h3 class="card-title">Revenue — last 6 months</h3>
        ${barChart(monthly)}
      </div>

      <div class="card">
        <h3 class="card-title">Latest bookings</h3>
        ${recentTable(recent)}
      </div>
    `;
  },
};

function statCards(s) {
  const needsAttention =
    (s.pending_passports || 0) + (s.pending_refunds || 0) + (s.failed_refunds || 0);

  return `
    <div class="stat-grid">
      ${stat('Revenue', money(s.total_revenue), 'Confirmed + completed', 'accent-green')}
      ${stat('Bookings', s.total_bookings || 0,
        `${s.confirmed_bookings || 0} confirmed · ${s.pending_bookings || 0} pending`)}
      ${stat('Occupancy today', `${Math.round(s.occupancy_rate || 0)}%`,
        `${s.occupied_tents || 0} of ${s.active_tents || 0} active tents`, 'accent-gold')}
      ${stat('In-house now', s.currently_staying || 0, 'Checked in, not checked out')}
      ${stat('Arrivals today', s.today_check_ins || 0, `${s.today_check_outs || 0} departures`)}
      ${stat('Tents', `${s.active_tents || 0}/${s.total_tents || 0}`, 'Active / total')}
      ${stat('Refunded', money(s.total_refunded), `${s.pending_refunds || 0} in progress`,
        s.failed_refunds > 0 ? 'accent-red' : '')}
      ${stat('Needs attention', needsAttention,
        `${s.pending_passports || 0} passports · ${s.failed_refunds || 0} failed refunds`,
        needsAttention > 0 ? 'accent-red' : 'accent-green')}
    </div>`;
}

function stat(label, value, sub, accent = '') {
  return `
    <div class="stat ${accent}">
      <div class="stat-label">${esc(label)}</div>
      <div class="stat-value">${esc(value)}</div>
      <div class="stat-sub">${esc(sub || '')}</div>
    </div>`;
}

function barChart(monthly) {
  if (!monthly.length) return empty('No revenue recorded yet', '▦');

  const max = Math.max(...monthly.map((m) => Number(m.revenue) || 0), 1);

  return `<div class="bars">
    ${monthly
      .map((m) => {
        const val = Number(m.revenue) || 0;
        const pct = Math.max((val / max) * 100, 1.5);
        return `
        <div class="bar-col">
          <div class="bar-value">${esc(money(val))}</div>
          <div class="bar-track"><div class="bar" style="height:${pct}%"></div></div>
          <div class="bar-label">${esc(fmtMonth(m.month))}</div>
        </div>`;
      })
      .join('')}
  </div>`;
}

function recentTable(recent) {
  if (!recent.length) return empty('No bookings yet', '▤');

  return `<div class="table-wrap"><table>
    <thead><tr>
      <th>Reference</th><th>Guest</th><th>Tent</th>
      <th>Status</th><th class="num">Amount</th><th>Booked</th>
    </tr></thead>
    <tbody>
      ${recent
        .map(
          (b) => `
        <tr>
          <td class="mono">${esc(b.booking_ref)}</td>
          <td>${esc(b.guest)}</td>
          <td>${esc(b.tent)}</td>
          <td>${statusBadge(b.status)}</td>
          <td class="num">${esc(money(b.total_amount))}</td>
          <td>${esc(fmtDateTime(b.created_at))}</td>
        </tr>`
        )
        .join('')}
    </tbody>
  </table></div>`;
}
