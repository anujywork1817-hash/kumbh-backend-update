// ── Refunds ──────────────────────────────────────────────────────────────────
import { Admin } from '../api.js';
import {
  esc, money, money2, fmtDateTime, statusBadge, spinner, empty, errorBox,
  toastOk, toastErr, confirmDialog, modal,
} from '../ui.js';
import { refreshBadges } from '../app.js';

// Marker set by the backend's Reject endpoint — see adminDeclinedPrefix in
// internal/refund/service.go. Used here only to hide the misleading "Retry"
// action on a row an admin already said no to (the API blocks it too, but a
// button that always errors is worse than no button).
const ADMIN_DECLINED_PREFIX = 'Declined by admin';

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
              <option value="pending">Awaiting approval / in progress</option>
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

  const awaitingApproval = summary.awaiting_approval_count || 0;

  view.querySelector('#refund-stats').innerHTML = `
    <div class="stat-grid">
      <div class="stat accent-green">
        <div class="stat-label">Total refunded</div>
        <div class="stat-value">${esc(money(summary.total_refunded))}</div>
        <div class="stat-sub">Completed refunds</div>
      </div>
      <div class="stat ${awaitingApproval ? 'accent-amber' : ''}">
        <div class="stat-label">Awaiting approval</div>
        <div class="stat-value">${esc(awaitingApproval)}</div>
        <div class="stat-sub">Needs your decision</div>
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

  body.querySelectorAll('[data-timeline]').forEach((btn) => {
    btn.onclick = () => openTimeline(btn.dataset.timeline);
  });

  body.querySelectorAll('[data-approve]').forEach((btn) => {
    btn.onclick = async () => {
      const ok = await confirmDialog({
        title: 'Approve this refund?',
        message: `This sends the refund to Razorpay for the first time — the guest is
                  notified once it's accepted by the gateway.`,
        confirmLabel: 'Approve & submit',
      });
      if (!ok) return;

      btn.disabled = true;
      btn.textContent = 'Submitting…';
      try {
        await Admin.approveRefund(btn.dataset.approve);
        toastOk('Refund approved and submitted');
        load(view);
        refreshBadges();
      } catch (err) {
        toastErr(err.message || 'Approval failed');
        btn.disabled = false;
        btn.textContent = 'Approve';
      }
    };
  });

  body.querySelectorAll('[data-reject]').forEach((btn) => {
    btn.onclick = () => openRejectDialog(btn.dataset.reject, view);
  });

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

function openRejectDialog(refundId, view) {
  modal({
    title: 'Decline this refund request?',
    body: `
      <p style="margin:0 0 14px;color:var(--muted);line-height:1.55">
        The guest is notified that their refund request was declined. This does not
        touch Razorpay — nothing has been submitted yet.
      </p>
      <label class="field"><span>Reason (shown to the guest, optional)</span>
        <textarea id="reject-reason" placeholder="e.g. Cancellation made after check-in"></textarea></label>`,
    footer: (foot, close) => {
      const cancel = document.createElement('button');
      cancel.className = 'btn btn-ghost';
      cancel.textContent = 'Cancel';
      cancel.onclick = close;

      const confirm = document.createElement('button');
      confirm.className = 'btn btn-danger';
      confirm.textContent = 'Decline refund';
      confirm.onclick = async () => {
        const reason = document.getElementById('reject-reason').value.trim();
        confirm.disabled = true;
        confirm.textContent = 'Declining…';
        try {
          await Admin.rejectRefund(refundId, reason);
          toastOk('Refund request declined');
          close();
          load(view);
          refreshBadges();
        } catch (err) {
          toastErr(err.message || 'Could not decline refund');
          confirm.disabled = false;
          confirm.textContent = 'Decline refund';
        }
      };

      foot.append(cancel, confirm);
    },
  });
}

// Requested → Approved → Processed (or → Rejected / Failed) audit trail —
// Phase 2 of the accounting module. Every step is system-logged, not just
// the refund's current status.
async function openTimeline(refundId) {
  modal({
    title: 'Refund Timeline',
    body: `<div id="timeline-body">${spinner()}</div>`,
  });

  const body = document.getElementById('timeline-body');
  try {
    const res = await Admin.refundEvents(refundId);
    const events = res.data || [];
    if (!events.length) {
      body.innerHTML = empty('No events logged yet', '⏱');
      return;
    }
    body.innerHTML = `<div class="dl">
      ${events.map((e) => `
        <div class="dl-item">
          <span>${eventBadge(e.event)} ${esc(fmtDateTime(e.created_at))}</span>
          <strong style="font-weight:400;text-align:right">
            ${e.amount ? esc(money2(e.amount)) : ''}
            ${e.transaction_id ? `<span class="sub mono">${esc(e.transaction_id)}</span>` : ''}
            ${e.reason ? `<span class="sub">${esc(e.reason)}</span>` : ''}
          </strong>
        </div>`).join('')}
    </div>`;
  } catch (err) {
    body.innerHTML = errorBox(err.message || 'Could not load timeline');
  }
}

function eventBadge(event) {
  const cls = {
    requested: 'badge-amber',
    approved: 'badge-blue',
    processed: 'badge-green',
    rejected: 'badge-red',
    failed: 'badge-red',
  }[event] || 'badge-grey';
  return `<span class="badge ${cls}">${esc(event).toUpperCase()}</span>`;
}

function rowHTML(r) {
  const reference = r.razorpay_refund_id || r.id;
  const awaitingApproval = r.status === 'pending' && !r.razorpay_refund_id;
  const adminDeclined = r.status === 'failed' && (r.failure_reason || '').startsWith(ADMIN_DECLINED_PREFIX);

  const statusCell = awaitingApproval
    ? '<span class="badge badge-amber">AWAITING APPROVAL</span>'
    : statusBadge(r.status);

  let actions = `<button class="btn btn-ghost btn-sm" data-timeline="${esc(r.id)}">Timeline</button>`;
  if (awaitingApproval) {
    actions += `
      <button class="btn btn-success btn-sm" data-approve="${esc(r.id)}">Approve</button>
      <button class="btn btn-danger btn-sm" data-reject="${esc(r.id)}">Decline</button>`;
  } else if (r.status === 'failed' && !adminDeclined) {
    actions += `<button class="btn btn-gold btn-sm" data-retry="${esc(r.id)}">Retry</button>`;
  }

  return `
    <tr>
      <td class="mono">${esc(r.booking_ref || '—')}
        ${r.failure_reason
          ? `<span class="sub" style="color:var(--red)">${esc(r.failure_reason)}</span>`
          : ''}</td>
      <td class="num">${esc(money2(r.amount))}
        <span class="sub">of ${esc(money2(r.original_amount))}</span></td>
      <td class="num">${esc(money2(r.cancellation_fee))}</td>
      <td>${statusCell}</td>
      <td class="mono" style="font-size:11px">${esc(reference)}</td>
      <td>${esc(r.expected_completion_date || '—')}
        <span class="sub">${esc(r.expected_days_min)}–${esc(r.expected_days_max)} working days</span></td>
      <td>${esc(fmtDateTime(r.created_at))}</td>
      <td class="row-actions">${actions}</td>
    </tr>`;
}
