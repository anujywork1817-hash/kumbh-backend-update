// ── Operating Expenses (Phase 3 of the accounting module) ───────────────────
// Tents are self-owned, so this tracks outgoing costs directly rather than
// vendor payouts. Feeds the Finance Dashboard's Operating Expenses card.
import { Admin } from '../api.js';
import {
  esc, money2, fmtDate, spinner, empty, errorBox, toastOk, toastErr, confirmDialog,
} from '../ui.js';

const CATEGORIES = [
  ['tent_maintenance', 'Tent Maintenance'],
  ['transportation', 'Transportation'],
  ['staff_salary', 'Staff Salary'],
  ['cleaning', 'Cleaning'],
  ['electricity', 'Electricity'],
  ['marketing', 'Marketing'],
  ['rent', 'Rent'],
  ['insurance', 'Insurance'],
  ['equipment', 'Equipment'],
  ['repair', 'Repair'],
  ['other', 'Other'],
];
const CATEGORY_LABEL = Object.fromEntries(CATEGORIES);

const PAYMENT_MODES = ['bank_transfer', 'cash', 'upi', 'card', 'cheque'];

const state = { category: '' };

export default {
  async render(view, actions) {
    const addBtn = document.createElement('button');
    addBtn.className = 'btn btn-primary btn-sm';
    addBtn.textContent = '+ Add Expense';
    addBtn.onclick = () => openForm(view);
    actions.appendChild(addBtn);

    view.innerHTML = `
      <div class="card">
        <div class="toolbar">
          <label class="field">
            <span>Category</span>
            <select id="f-category">
              <option value="">All categories</option>
              ${CATEGORIES.map(([v, l]) => `<option value="${v}">${esc(l)}</option>`).join('')}
            </select>
          </label>
        </div>
        <div id="expenses-body">${spinner()}</div>
      </div>`;

    view.querySelector('#f-category').value = state.category;
    view.querySelector('#f-category').addEventListener('change', (e) => {
      state.category = e.target.value;
      load(view);
    });

    await load(view);
  },
};

async function load(view) {
  const body = view.querySelector('#expenses-body');
  body.innerHTML = spinner();

  let res;
  try {
    res = await Admin.expenses({ category: state.category || undefined, limit: 100 });
  } catch (err) {
    body.innerHTML = errorBox(err.message || 'Failed to load expenses');
    return;
  }

  const rows = (res.data && res.data.expenses) || [];
  if (!rows.length) {
    body.innerHTML = empty('No expenses recorded yet', '₹');
    return;
  }

  const total = rows.reduce((sum, e) => sum + Number(e.amount) + Number(e.tax), 0);

  body.innerHTML = `
    <div class="table-wrap"><table>
      <thead><tr>
        <th>Date</th><th>Category</th><th class="num">Amount</th><th class="num">Tax</th>
        <th>Payment Mode</th><th>Notes</th><th>Attachment</th><th>Approved By</th><th></th>
      </tr></thead>
      <tbody>
        ${rows.map(rowHTML).join('')}
      </tbody>
    </table></div>
    <p style="text-align:right;margin:12px 4px 0;font-size:13px;color:var(--muted)">
      Total: <strong style="color:var(--text)">${esc(money2(total))}</strong>
    </p>`;

  body.querySelectorAll('[data-approve]').forEach((btn) => {
    btn.onclick = async () => {
      btn.disabled = true;
      try {
        await Admin.approveExpense(btn.dataset.approve);
        toastOk('Expense approved');
        load(view);
      } catch (err) {
        toastErr(err.message || 'Approval failed');
        btn.disabled = false;
      }
    };
  });

  body.querySelectorAll('[data-delete]').forEach((btn) => {
    btn.onclick = async () => {
      const ok = await confirmDialog({
        title: 'Delete this expense?',
        message: 'This cannot be undone.',
        confirmLabel: 'Delete',
        danger: true,
      });
      if (!ok) return;
      try {
        await Admin.deleteExpense(btn.dataset.delete);
        toastOk('Expense deleted');
        load(view);
      } catch (err) {
        toastErr(err.message || 'Delete failed');
      }
    };
  });
}

function rowHTML(e) {
  return `
    <tr>
      <td>${esc(fmtDate(e.expense_date))}</td>
      <td>${esc(CATEGORY_LABEL[e.category] || e.category)}</td>
      <td class="num">${esc(money2(e.amount))}</td>
      <td class="num">${esc(money2(e.tax))}</td>
      <td>${esc(e.payment_mode)}</td>
      <td>${esc(e.notes || '—')}</td>
      <td>${e.attachment_url
        ? `<a href="${esc(e.attachment_url)}" target="_blank" rel="noopener">View</a>`
        : '—'}</td>
      <td>${e.approved_by_name
        ? `<span class="badge badge-green">${esc(e.approved_by_name)}</span>`
        : '<span class="badge badge-amber">PENDING</span>'}</td>
      <td class="row-actions">
        ${!e.approved_by ? `<button class="btn btn-success btn-sm" data-approve="${esc(e.id)}">Approve</button>` : ''}
        <button class="btn btn-danger btn-sm" data-delete="${esc(e.id)}">Delete</button>
      </td>
    </tr>`;
}

function openForm(view) {
  const overlay = document.createElement('div');
  overlay.className = 'modal-backdrop';
  overlay.innerHTML = `
    <div class="modal" role="dialog" aria-modal="true">
      <div class="modal-head">
        <h3>Add Expense</h3>
        <button class="icon-btn" data-close aria-label="Close">×</button>
      </div>
      <div class="modal-body">
        <form id="expense-form">
          <label class="field"><span>Expense Date *</span>
            <input type="date" name="expense_date" required /></label>
          <label class="field"><span>Category *</span>
            <select name="category" required>
              <option value="">Select category</option>
              ${CATEGORIES.map(([v, l]) => `<option value="${v}">${esc(l)}</option>`).join('')}
            </select></label>
          <label class="field"><span>Amount *</span>
            <input type="number" name="amount" min="0.01" step="0.01" required /></label>
          <label class="field"><span>Tax</span>
            <input type="number" name="tax" min="0" step="0.01" value="0" /></label>
          <label class="field"><span>Payment Mode</span>
            <select name="payment_mode">
              ${PAYMENT_MODES.map((m) => `<option value="${m}">${esc(m.replace('_', ' '))}</option>`).join('')}
            </select></label>
          <label class="field"><span>Notes</span>
            <textarea name="notes" placeholder="Optional"></textarea></label>
          <label class="field"><span>Attachment / Bill (JPG, PNG or PDF, optional)</span>
            <input type="file" name="attachment" accept=".jpg,.jpeg,.png,.pdf" /></label>
          <div id="expense-form-error"></div>
        </form>
      </div>
      <div class="modal-foot" id="expense-form-foot"></div>
    </div>`;
  document.getElementById('modal-root').appendChild(overlay);

  const close = () => overlay.remove();
  overlay.querySelector('[data-close]').onclick = close;
  overlay.addEventListener('click', (e) => { if (e.target === overlay) close(); });

  const foot = overlay.querySelector('#expense-form-foot');
  const cancel = document.createElement('button');
  cancel.className = 'btn btn-ghost';
  cancel.textContent = 'Cancel';
  cancel.onclick = close;

  const submit = document.createElement('button');
  submit.className = 'btn btn-primary';
  submit.textContent = 'Save Expense';
  submit.onclick = async () => {
    const form = overlay.querySelector('#expense-form');
    if (!form.reportValidity()) return;

    submit.disabled = true;
    submit.textContent = 'Saving…';
    try {
      await Admin.createExpense(new FormData(form));
      toastOk('Expense recorded');
      close();
      load(view);
    } catch (err) {
      overlay.querySelector('#expense-form-error').innerHTML =
        errorBox(err.message || 'Failed to save expense');
      submit.disabled = false;
      submit.textContent = 'Save Expense';
    }
  };

  foot.append(cancel, submit);
}
