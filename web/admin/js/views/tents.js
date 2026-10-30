// ── Tents ────────────────────────────────────────────────────────────────────
import { Admin } from '../api.js';
import {
  esc, money, statusBadge, spinner, empty, errorBox,
  toastOk, toastErr, modal, confirmDialog,
} from '../ui.js';

const TYPES = ['regular', 'premium', 'deluxe'];

export default {
  async render(view, actions) {
    const addBtn = document.createElement('button');
    addBtn.className = 'btn btn-primary btn-sm';
    addBtn.textContent = '+ New tent';
    addBtn.onclick = () => openForm(null, view);
    actions.appendChild(addBtn);

    view.innerHTML = `<div class="card"><div id="tents-body">${spinner()}</div></div>`;
    await load(view);
  },
};

async function load(view) {
  const body = view.querySelector('#tents-body');
  body.innerHTML = spinner();

  let tents;
  try {
    const res = await Admin.tents();
    tents = res.data || [];
  } catch (err) {
    body.innerHTML = errorBox(err.message || 'Failed to load tents');
    return;
  }

  if (!tents.length) {
    body.innerHTML = empty('No tents yet — add your first one', '⌂');
    return;
  }

  body.innerHTML = `
    <div class="table-wrap"><table>
      <thead><tr>
        <th>Tent</th><th>Type</th><th class="num">Capacity</th>
        <th class="num">Price / night</th><th>Location</th><th>Amenities</th>
        <th>Status</th><th></th>
      </tr></thead>
      <tbody>${tents.map(rowHTML).join('')}</tbody>
    </table></div>`;

  body.querySelectorAll('[data-edit]').forEach((btn) => {
    btn.onclick = () => openForm(tents.find((t) => t.id === btn.dataset.edit), view);
  });

  body.querySelectorAll('[data-toggle]').forEach((btn) => {
    btn.onclick = async () => {
      btn.disabled = true;
      try {
        await Admin.toggleTent(btn.dataset.toggle);
        toastOk('Tent status updated');
        load(view);
      } catch (err) {
        toastErr(err.message || 'Could not update tent');
        btn.disabled = false;
      }
    };
  });

  body.querySelectorAll('[data-delete]').forEach((btn) => {
    btn.onclick = async () => {
      const tent = tents.find((t) => t.id === btn.dataset.delete);
      const ok = await confirmDialog({
        title: 'Delete this tent?',
        message: `Tent <strong>${esc(tent.tent_number)}</strong> will be removed permanently.
                  This is blocked if it has pending or confirmed bookings.`,
        confirmLabel: 'Delete tent',
        danger: true,
      });
      if (!ok) return;
      try {
        await Admin.deleteTent(tent.id);
        toastOk('Tent deleted');
        load(view);
      } catch (err) {
        toastErr(err.message || 'Could not delete tent');
      }
    };
  });
}

function rowHTML(t) {
  const amenities = t.amenities || [];
  const shown = amenities.slice(0, 3);
  const extra = amenities.length - shown.length;

  return `
    <tr>
      <td><strong>${esc(t.tent_number)}</strong>
          ${t.description ? `<span class="sub">${esc(t.description)}</span>` : ''}</td>
      <td>${esc(t.type)}</td>
      <td class="num">${esc(t.capacity)}</td>
      <td class="num">${esc(money(t.price_per_day))}</td>
      <td>${esc(t.location)}</td>
      <td><div class="chips">
        ${shown.map((a) => `<span class="chip">${esc(a)}</span>`).join('')}
        ${extra > 0 ? `<span class="chip">+${extra}</span>` : ''}
      </div></td>
      <td>${statusBadge(t.is_active ? 'active' : 'inactive')}</td>
      <td class="row-actions">
        <button class="btn btn-ghost btn-sm" data-edit="${esc(t.id)}">Edit</button>
        <button class="btn btn-ghost btn-sm" data-toggle="${esc(t.id)}">
          ${t.is_active ? 'Deactivate' : 'Activate'}
        </button>
        <button class="btn btn-danger btn-sm" data-delete="${esc(t.id)}">Delete</button>
      </td>
    </tr>`;
}

// ── Create / edit form ───────────────────────────────────────────────────────

function openForm(tent, view) {
  const isEdit = !!tent;
  const t = tent || {
    tent_number: '', type: 'regular', capacity: 1, price_per_day: '',
    location: '', amenities: [], image_urls: [], description: '',
  };

  modal({
    title: isEdit ? `Edit ${t.tent_number}` : 'New tent',
    body: `
      <div class="field-row">
        <label class="field"><span>Tent number</span>
          <input id="t-number" value="${esc(t.tent_number)}" placeholder="CAP-A01" required /></label>
        <label class="field"><span>Type</span>
          <select id="t-type">
            ${TYPES.map((x) => `<option value="${x}"${t.type === x ? ' selected' : ''}>
                                ${x[0].toUpperCase() + x.slice(1)}</option>`).join('')}
          </select></label>
      </div>
      <div class="field-row">
        <label class="field"><span>Capacity</span>
          <input id="t-capacity" type="number" min="1" value="${esc(t.capacity)}" /></label>
        <label class="field"><span>Price per night (₹)</span>
          <input id="t-price" type="number" min="0" step="0.01"
                 value="${esc(t.price_per_day)}" /></label>
      </div>
      <label class="field"><span>Location</span>
        <input id="t-location" value="${esc(t.location)}"
               placeholder="Zone A - Godavari Riverside" /></label>
      <label class="field"><span>Amenities (comma separated)</span>
        <input id="t-amenities" value="${esc((t.amenities || []).join(', '))}"
               placeholder="AC, WiFi, Locker" /></label>
      <label class="field"><span>Image URLs (comma separated)</span>
        <input id="t-images" value="${esc((t.image_urls || []).join(', '))}"
               placeholder="https://…/tent.jpg" /></label>
      <label class="field"><span>Description</span>
        <textarea id="t-description">${esc(t.description)}</textarea></label>
      <div id="t-error" class="login-error hidden"></div>`,
    footer: (foot, close) => {
      const cancel = document.createElement('button');
      cancel.className = 'btn btn-ghost';
      cancel.textContent = 'Cancel';
      cancel.onclick = close;

      const save = document.createElement('button');
      save.className = 'btn btn-primary';
      save.textContent = isEdit ? 'Save changes' : 'Create tent';
      save.onclick = async () => {
        const errBox = document.getElementById('t-error');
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
          if (isEdit) await Admin.updateTent(t.id, payload);
          else await Admin.createTent(payload);
          toastOk(isEdit ? 'Tent updated' : 'Tent created');
          close();
          load(view);
        } catch (err) {
          errBox.textContent = err.message || 'Could not save tent';
          errBox.classList.remove('hidden');
          save.disabled = false;
          save.textContent = isEdit ? 'Save changes' : 'Create tent';
        }
      };

      foot.append(cancel, save);
    },
  });
}

function readForm() {
  const list = (id) =>
    document.getElementById(id).value.split(',').map((s) => s.trim()).filter(Boolean);

  return {
    tent_number: document.getElementById('t-number').value.trim(),
    type: document.getElementById('t-type').value,
    capacity: parseInt(document.getElementById('t-capacity').value, 10) || 0,
    price_per_day: parseFloat(document.getElementById('t-price').value) || 0,
    location: document.getElementById('t-location').value.trim(),
    amenities: list('t-amenities'),
    image_urls: list('t-images'),
    description: document.getElementById('t-description').value.trim(),
  };
}

// The API requires these fields; catching it here gives a clearer message
// than the backend's binding error.
function validate(p) {
  if (!p.tent_number) return 'Tent number is required.';
  if (!p.location) return 'Location is required.';
  if (p.capacity < 1) return 'Capacity must be at least 1.';
  if (p.price_per_day <= 0) return 'Price per night must be greater than zero.';
  return null;
}
