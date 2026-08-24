// ── Offers ───────────────────────────────────────────────────────────────────
import { Admin } from '../api.js';
import {
  esc, fmtDate, statusBadge, spinner, empty, errorBox,
  toastOk, toastErr, modal, confirmDialog,
} from '../ui.js';

export default {
  async render(view, actions) {
    const addBtn = document.createElement('button');
    addBtn.className = 'btn btn-primary btn-sm';
    addBtn.textContent = '+ New offer';
    addBtn.onclick = () => openForm(null, view);
    actions.appendChild(addBtn);

    view.innerHTML = `<div class="card"><div id="offers-body">${spinner()}</div></div>`;
    await load(view);
  },
};

async function load(view) {
  const body = view.querySelector('#offers-body');
  body.innerHTML = spinner();

  let items;
  try {
    const res = await Admin.offers();
    items = res.data || [];
  } catch (err) {
    body.innerHTML = errorBox(err.message || 'Failed to load offers');
    return;
  }

  if (!items.length) {
    body.innerHTML = empty('No offers yet — add your first one', '🏷');
    return;
  }

  body.innerHTML = `
    <div class="table-wrap"><table>
      <thead><tr>
        <th>Title</th><th>Discount</th><th>Status</th><th>Valid until</th><th></th>
      </tr></thead>
      <tbody>${items.map(rowHTML).join('')}</tbody>
    </table></div>`;

  body.querySelectorAll('[data-edit]').forEach((btn) => {
    btn.onclick = () => openForm(items.find((o) => o.id === btn.dataset.edit), view);
  });

  body.querySelectorAll('[data-delete]').forEach((btn) => {
    btn.onclick = async () => {
      const item = items.find((o) => o.id === btn.dataset.delete);
      const ok = await confirmDialog({
        title: 'Delete this offer?',
        message: `<strong>${esc(item.title)}</strong> will be removed permanently and will
                  disappear from the app immediately.`,
        confirmLabel: 'Delete',
        danger: true,
      });
      if (!ok) return;
      try {
        await Admin.deleteOffer(item.id);
        toastOk('Offer deleted');
        load(view);
      } catch (err) {
        toastErr(err.message || 'Could not delete offer');
      }
    };
  });
}

function offerStatus(o) {
  if (!o.is_active) return 'inactive';
  if (o.valid_until && new Date(o.valid_until) < new Date(new Date().toDateString())) return 'inactive';
  return 'active';
}

function rowHTML(o) {
  return `
    <tr>
      <td><strong>${esc(o.title)}</strong>
          <span class="sub">${esc((o.description || '').slice(0, 80))}${o.description.length > 80 ? '…' : ''}</span></td>
      <td>${o.discount_text ? `<span class="chip">${esc(o.discount_text)}</span>` : '—'}</td>
      <td>${statusBadge(offerStatus(o))}</td>
      <td>${o.valid_until ? esc(fmtDate(o.valid_until)) : 'No expiry'}</td>
      <td class="row-actions">
        <button class="btn btn-ghost btn-sm" data-edit="${esc(o.id)}">Edit</button>
        <button class="btn btn-danger btn-sm" data-delete="${esc(o.id)}">Delete</button>
      </td>
    </tr>`;
}

// ── Create / edit form ───────────────────────────────────────────────────────

function openForm(item, view) {
  const isEdit = !!item;
  const o = item || {
    title: '', description: '', discount_text: '', image_url: '',
    valid_until: '', is_active: true,
  };

  modal({
    title: isEdit ? 'Edit offer' : 'New offer',
    body: `
      <div class="field-row">
        <label class="field"><span>Title</span>
          <input id="o-title" value="${esc(o.title)}" placeholder="Early Bird Discount" /></label>
        <label class="field"><span>Discount badge (optional)</span>
          <input id="o-discount" value="${esc(o.discount_text || '')}" placeholder="20% OFF" /></label>
      </div>
      <label class="field"><span>Description</span>
        <textarea id="o-description">${esc(o.description)}</textarea></label>
      <div class="field-row">
        <label class="field"><span>Image URL (optional)</span>
          <input id="o-image" value="${esc(o.image_url || '')}" placeholder="https://…/image.jpg" /></label>
        <label class="field"><span>Valid until (optional)</span>
          <input id="o-valid-until" type="date" value="${esc(o.valid_until || '')}" /></label>
      </div>
      <label class="field-checkbox">
        <input id="o-active" type="checkbox" ${o.is_active ? 'checked' : ''} />
        <span>Active (visible in the app)</span>
      </label>
      <div id="o-error" class="login-error hidden"></div>`,
    footer: (foot, close) => {
      const cancel = document.createElement('button');
      cancel.className = 'btn btn-ghost';
      cancel.textContent = 'Cancel';
      cancel.onclick = close;

      const save = document.createElement('button');
      save.className = 'btn btn-primary';
      save.textContent = isEdit ? 'Save changes' : 'Create offer';
      save.onclick = async () => {
        const errBox = document.getElementById('o-error');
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
          if (isEdit) await Admin.updateOffer(o.id, payload);
          else await Admin.createOffer(payload);
          toastOk(isEdit ? 'Offer updated' : 'Offer created');
          close();
          load(view);
        } catch (err) {
          errBox.textContent = err.message || 'Could not save offer';
          errBox.classList.remove('hidden');
          save.disabled = false;
          save.textContent = isEdit ? 'Save changes' : 'Create offer';
        }
      };

      foot.append(cancel, save);
    },
  });
}

function readForm() {
  const imageUrl = document.getElementById('o-image').value.trim();
  const validUntil = document.getElementById('o-valid-until').value;
  return {
    title: document.getElementById('o-title').value.trim(),
    description: document.getElementById('o-description').value.trim(),
    discount_text: document.getElementById('o-discount').value.trim(),
    image_url: imageUrl || null,
    valid_until: validUntil || null,
    is_active: document.getElementById('o-active').checked,
  };
}

// The API requires these fields; catching it here gives a clearer message
// than the backend's binding error.
function validate(p) {
  if (!p.title) return 'Title is required.';
  if (!p.description) return 'Description is required.';
  return null;
}
