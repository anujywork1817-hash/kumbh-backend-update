// ── Refunds ──────────────────────────────────────────────────────────────────
import { Admin } from '../api.js';
import {
  esc, money, money2, fmtDateTime, statusBadge, spinner, empty, errorBox,
  toastOk, toastErr, confirmDialog,
} from '../ui.js';
import { refreshBadges } from '../app.js';

const state = { status: '' };

export default {
  async render(view, actions) {
    const refresh = document.createElement('button');
    refresh.className = 'btn btn-ghost btn-sm';
    refresh.textContent = '↻ Refresh';
    refresh.onclick = () => load(view);
    actions.appendChild(refresh);

    view.innerHTML = `
      <div id="refund-stats"></div>
      <div class="card">
        <div class="toolbar">
          <label class="field">
            <span>Status</span>
            <select id="f-refund-status">
              <option value="">All refunds</option>
              <option value="pending">In progress</option>
              <option value="processed">Completed</option>
              <option value="failed">Failed</option>
            </select>
          </label>
        </div>
        <div id="refunds-body">${spinner()}</div>
      </div>`;

    view.querySelector('#f-refund-status').value = state.status;
    view.querySelector('#f-refund-status').addEventListener('change', (e) => {
      state.status = e.target.value;
      load(view);
    });

    await load(view);
  },
};

async function load(view) {
  const body = view.querySelector('#refunds-body');
  body.innerHTML = spinner();

  let res;
  try {
    res = await Admin.refunds({ status: state.status || undefined, limit: 200 });
  } catch (err) {
    body.innerHTML = errorBox(err.message || 'Failed to load refunds');
    return;
  }

  const rows = res.data || [];
  const summary = res.summary || {};

  view.querySelector('#refund-stats').innerHTML = `
    <div class="stat-grid">
      <div class="stat accent-green">
        <div class="stat-label">Total refunded</div>
        <div class="stat-value">${esc(money(summary.total_refunded))}</div>
        <div class="stat-sub">Completed refunds</div>
      </div>
      <div class="stat accent-gold">
        <div class="stat-label">In progress</div>
        <div class="stat-value">${esc(summary.pending_count || 0)}</div>
        <div class="stat-sub">Awaiting bank settlement</div>
      </div>
      <div class="stat ${rows.filter((r) => r.status === 'failed').length ? 'accent-red' : ''}">
        <div class="stat-label">Failed</div>
        <div class="stat-value">${esc(rows.filter((r) => r.status === 'failed').length)}</div>
        <div class="stat-sub">Need a manual retry</div>
      </div>
    </div>`;

  if (!rows.length) {
    body.innerHTML = empty('No refunds match this filter', '₹');
    return;
  }

  body.innerHTML = `
    <div class="table-wrap"><table>
      <thead><tr>
        <th>Booking</th><th class="num">Refund</th><th class="num">Fee</th>
        <th>Status</th><th>Reference</th><th>Expected by</th><th>Raised</th><th></th>
      </tr></thead>
      <tbody>${rows.map(rowHTML).join('')}</tbody>
    </table></div>`;

  body.querySelectorAll('[data-retry]').forEach((btn) => {
    btn.onclick = async () => {
      const ok = await confirmDialog({
        title: 'Retry this refund?',
        message: `We will re-send this refund to Razorpay. Only do this if the earlier
                  attempt genuinely failed — the guest is notified again on success.`,
        confirmLabel: 'Retry refund',
      });
      if (!ok) return;

      btn.disabled = true;
      btn.textContent = 'Retrying…';
      try {
        await Admin.retryRefund(btn.dataset.retry);
        toastOk('Refund re-submitted');
        load(view);
        refreshBadges();
      } catch (err) {
        toastErr(err.message || 'Retry failed');
        btn.disabled = false;
        btn.textContent = 'Retry';
      }
    };
  });
}

function rowHTML(r) {
  const reference = r.razorpay_refund_id || r.id;
  return `
    <tr>
      <td class="mono">${esc(r.booking_ref || '—')}
        ${r.failure_reason
          ? `<span class="sub" style="color:var(--red)">${esc(r.failure_reason)}</span>`
          : ''}</td>
      <td class="num">${esc(money2(r.amount))}
        <span class="sub">of ${esc(money2(r.original_amount))}</span></td>
      <td class="num">${esc(money2(r.cancellation_fee))}</td>
      <td>${statusBadge(r.status)}</td>
      <td class="mono" style="font-size:11px">${esc(reference)}</td>
      <td>${esc(r.expected_completion_date || '—')}
        <span class="sub">${esc(r.expected_days_min)}–${esc(r.expected_days_max)} working days</span></td>
      <td>${esc(fmtDateTime(r.created_at))}</td>
      <td class="row-actions">
        ${r.status === 'failed'
          ? `<button class="btn btn-gold btn-sm" data-retry="${esc(r.id)}">Retry</button>`
          : ''}
      </td>
    </tr>`;
}
