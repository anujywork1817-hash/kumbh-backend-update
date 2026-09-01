// ── Coupons ──────────────────────────────────────────────────────────────────
// Create/list/toggle/delete only — redemption at checkout isn't wired up yet,
// so there's no "edit" flow, just retire a code and make a new one.
import { Admin } from '../api.js';
import {
  esc, fmtDate, statusBadge, spinner, empty, errorBox,
  toastOk, toastErr, modal, confirmDialog,
} from '../ui.js';

export default {
  async render(view, actions) {
    const addBtn = document.createElement('button');
    addBtn.className = 'btn btn-primary btn-sm';
    addBtn.textContent = '+ New coupon';
    addBtn.onclick = () => openForm(view);
    actions.appendChild(addBtn);

    view.innerHTML = `<div class="card"><div id="coupons-body">${spinner()}</div></div>`;
    await load(view);
  },
};

async function load(view) {
  const body = view.querySelector('#coupons-body');
  body.innerHTML = spinner();

  let items;
  try {
    const res = await Admin.coupons();
    items = res.data || [];
  } catch (err) {
    body.innerHTML = errorBox(err.message || 'Failed to load coupons');
    return;
  }

  if (!items.length) {
    body.innerHTML = empty('No coupons yet — add your first one', '🎟');
    return;
  }

  body.innerHTML = `
    <div class="table-wrap"><table>
      <thead><tr>
        <th>Code</th><th>Discount</th><th>Status</th><th>Expires</th><th>Uses</th><th></th>
      </tr></thead>
      <tbody>${items.map(rowHTML).join('')}</tbody>
    </table></div>`;

  body.querySelectorAll('[data-toggle]').forEach((btn) => {
    btn.onclick = async () => {
      btn.disabled = true;
      try {
        await Admin.toggleCoupon(btn.dataset.toggle);
        load(view);
      } catch (err) {
        toastErr(err.message || 'Could not update coupon');
        btn.disabled = false;
      }
    };
  });

  body.querySelectorAll('[data-delete]').forEach((btn) => {
    btn.onclick = async () => {
      const item = items.find((c) => c.id === btn.dataset.delete);
      const ok = await confirmDialog({
        title: 'Delete this coupon?',
        message: `<strong>${esc(item.code)}</strong> will be removed permanently and can no
                  longer be redeemed.`,
        confirmLabel: 'Delete',
        danger: true,
      });
      if (!ok) return;
      try {
        await Admin.deleteCoupon(item.id);
        toastOk('Coupon deleted');
        load(view);
      } catch (err) {
        toastErr(err.message || 'Could not delete coupon');
      }
    };
  });
}

function couponStatus(c) {
  if (!c.is_active) return 'inactive';
  if (c.expires_at && new Date(c.expires_at) < new Date(new Date().toDateString())) return 'inactive';
  if (c.max_uses && c.used_count >= c.max_uses) return 'inactive';
  return 'active';
}

function rowHTML(c) {
  const discount = c.discount_type === 'percent'
    ? `${c.discount_value}% OFF`
    : `₹${c.discount_value} OFF`;
  return `
    <tr>
      <td><strong>${esc(c.code)}</strong></td>
      <td><span class="chip">${esc(discount)}</span></td>
      <td>${statusBadge(couponStatus(c))}</td>
      <td>${c.expires_at ? esc(fmtDate(c.expires_at)) : 'No expiry'}</td>
      <td>${c.used_count}${c.max_uses ? ` / ${c.max_uses}` : ''}</td>
      <td class="row-actions">
        <button class="btn btn-ghost btn-sm" data-toggle="${esc(c.id)}">${c.is_active ? 'Deactivate' : 'Activate'}</button>
        <button class="btn btn-danger btn-sm" data-delete="${esc(c.id)}">Delete</button>
      </td>
    </tr>`;
}

// ── Create form ──────────────────────────────────────────────────────────────

function openForm(view) {
  modal({
    title: 'New coupon',
    body: `
      <div class="field-row">
        <label class="field"><span>Code</span>
          <input id="c-code" placeholder="KUMBH20" style="text-transform:uppercase" /></label>
        <label class="field"><span>Discount type</span>
          <select id="c-type">
            <option value="percent">Percent (%)</option>
            <option value="flat">Flat (₹)</option>
          </select></label>
      </div>
      <div class="field-row">
        <label class="field"><span>Discount value</span>
          <input id="c-value" type="number" min="0" step="0.01" placeholder="20" /></label>
        <label class="field"><span>Max uses (optional)</span>
          <input id="c-max-uses" type="number" min="1" step="1" placeholder="Unlimited" /></label>
      </div>
      <label class="field"><span>Expires on (optional)</span>
        <input id="c-expires" type="date" /></label>
      <div id="c-error" class="login-error hidden"></div>`,
    footer: (foot, close) => {
      const cancel = document.createElement('button');
      cancel.className = 'btn btn-ghost';
      cancel.textContent = 'Cancel';
      cancel.onclick = close;

      const save = document.createElement('button');
      save.className = 'btn btn-primary';
      save.textContent = 'Create coupon';
      save.onclick = async () => {
        const errBox = document.getElementById('c-error');
        const payload = readForm();

        const problem = validate(payload);
        if (problem) {
          errBox.textContent = problem;
          errBox.classList.remove('hidden');
          return;
        }

        save.disabled = true;
        save.textContent = 'Saving…';
        try {
          await Admin.createCoupon(payload);
          toastOk('Coupon created');
          close();
          load(view);
        } catch (err) {
          errBox.textContent = err.message || 'Could not save coupon';
          errBox.classList.remove('hidden');
          save.disabled = false;
          save.textContent = 'Create coupon';
        }
      };

      foot.append(cancel, save);
    },
  });
}

function readForm() {
  const maxUses = document.getElementById('c-max-uses').value;
  const expiresAt = document.getElementById('c-expires').value;
  return {
    code: document.getElementById('c-code').value.trim().toUpperCase(),
    discount_type: document.getElementById('c-type').value,
    discount_value: parseFloat(document.getElementById('c-value').value),
    max_uses: maxUses ? parseInt(maxUses, 10) : null,
    expires_at: expiresAt || null,
  };
}

// The API requires these fields; catching it here gives a clearer message
// than the backend's binding error.
function validate(p) {
  if (!p.code) return 'Code is required.';
  if (!p.discount_value || p.discount_value <= 0) return 'Discount value must be greater than zero.';
  if (p.discount_type === 'percent' && p.discount_value > 100) return "A percent discount can't exceed 100.";
  return null;
}
