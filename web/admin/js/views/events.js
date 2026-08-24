// ── Kumbh Calendar (event dates) ───────────────────────────────────────────
import { Admin } from '../api.js';
import {
  esc, fmtDate, spinner, empty, errorBox,
  toastOk, toastErr, modal, confirmDialog,
} from '../ui.js';

const TYPES = ['snan', 'festival', 'general'];
const TYPE_LABEL = { snan: 'Bathing Date', festival: 'Festival', general: 'General' };

export default {
  async render(view, actions) {
    const addBtn = document.createElement('button');
    addBtn.className = 'btn btn-primary btn-sm';
    addBtn.textContent = '+ New event';
    addBtn.onclick = () => openForm(null, view);
    actions.appendChild(addBtn);

    view.innerHTML = `<div class="card"><div id="events-body">${spinner()}</div></div>`;
    await load(view);
  },
};

async function load(view) {
  const body = view.querySelector('#events-body');
  body.innerHTML = spinner();

  let items;
  try {
    const res = await Admin.events();
    items = res.data || [];
  } catch (err) {
    body.innerHTML = errorBox(err.message || 'Failed to load events');
    return;
  }

  if (!items.length) {
    body.innerHTML = empty('No event dates yet — add the first one', '📅');
    return;
  }

  body.innerHTML = `
    <div class="table-wrap"><table>
      <thead><tr>
        <th>Date</th><th>Title</th><th>Type</th><th></th>
      </tr></thead>
      <tbody>${items.map(rowHTML).join('')}</tbody>
    </table></div>`;

  body.querySelectorAll('[data-edit]').forEach((btn) => {
    btn.onclick = () => openForm(items.find((e) => e.id === btn.dataset.edit), view);
  });

  body.querySelectorAll('[data-delete]').forEach((btn) => {
    btn.onclick = async () => {
      const item = items.find((e) => e.id === btn.dataset.delete);
      const ok = await confirmDialog({
        title: 'Delete this event?',
        message: `<strong>${esc(item.title)}</strong> will be removed permanently and will
                  disappear from the app's calendar immediately.`,
        confirmLabel: 'Delete',
        danger: true,
      });
      if (!ok) return;
      try {
        await Admin.deleteEvent(item.id);
        toastOk('Event deleted');
        load(view);
      } catch (err) {
        toastErr(err.message || 'Could not delete event');
      }
    };
  });
}

function typeBadge(type) {
  const cls = type === 'snan' ? 'badge-blue' : type === 'festival' ? 'badge-amber' : 'badge-grey';
  return `<span class="badge ${cls}">${esc((TYPE_LABEL[type] || type).toUpperCase())}</span>`;
}

function rowHTML(e) {
  return `
    <tr>
      <td class="mono">${esc(fmtDate(e.event_date))}</td>
      <td><strong>${esc(e.title)}</strong>
          ${e.description ? `<span class="sub">${esc(e.description)}</span>` : ''}</td>
      <td>${typeBadge(e.event_type)}</td>
      <td class="row-actions">
        <button class="btn btn-ghost btn-sm" data-edit="${esc(e.id)}">Edit</button>
        <button class="btn btn-danger btn-sm" data-delete="${esc(e.id)}">Delete</button>
      </td>
    </tr>`;
}

// ── Create / edit form ───────────────────────────────────────────────────────

function openForm(item, view) {
  const isEdit = !!item;
  const e = item || { title: '', description: '', event_date: '', event_type: 'snan' };

  modal({
    title: isEdit ? 'Edit event' : 'New Kumbh Mela event',
    body: `
      <div class="field-row">
        <label class="field"><span>Date</span>
          <input id="e-date" type="date" value="${esc(e.event_date)}" /></label>
        <label class="field"><span>Type</span>
          <select id="e-type">
            ${TYPES.map((t) => `<option value="${t}"${e.event_type === t ? ' selected' : ''}>
                                ${TYPE_LABEL[t]}</option>`).join('')}
          </select></label>
      </div>
      <label class="field"><span>Title</span>
        <input id="e-title" value="${esc(e.title)}" placeholder="First Amrit Snan" /></label>
      <label class="field"><span>Description (optional)</span>
        <textarea id="e-description">${esc(e.description || '')}</textarea></label>
      <div id="e-error" class="login-error hidden"></div>`,
    footer: (foot, close) => {
      const cancel = document.createElement('button');
      cancel.className = 'btn btn-ghost';
      cancel.textContent = 'Cancel';
      cancel.onclick = close;

      const save = document.createElement('button');
      save.className = 'btn btn-primary';
      save.textContent = isEdit ? 'Save changes' : 'Add event';
      save.onclick = async () => {
        const errBox = document.getElementById('e-error');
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
          if (isEdit) await Admin.updateEvent(e.id, payload);
          else await Admin.createEvent(payload);
          toastOk(isEdit ? 'Event updated' : 'Event added');
          close();
          load(view);
        } catch (err) {
          errBox.textContent = err.message || 'Could not save event';
          errBox.classList.remove('hidden');
          save.disabled = false;
          save.textContent = isEdit ? 'Save changes' : 'Add event';
        }
      };

      foot.append(cancel, save);
    },
  });
}

function readForm() {
  return {
    title: document.getElementById('e-title').value.trim(),
    description: document.getElementById('e-description').value.trim(),
    event_date: document.getElementById('e-date').value,
    event_type: document.getElementById('e-type').value,
  };
}

// The API requires these fields; catching it here gives a clearer message
// than the backend's binding error.
function validate(p) {
  if (!p.title) return 'Title is required.';
  if (!p.event_date) return 'Date is required.';
  return null;
}
