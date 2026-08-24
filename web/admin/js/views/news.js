// ── News ─────────────────────────────────────────────────────────────────────
import { Admin } from '../api.js';
import {
  esc, fmtDateTime, statusBadge, spinner, empty, errorBox,
  toastOk, toastErr, modal, confirmDialog,
} from '../ui.js';

export default {
  async render(view, actions) {
    const addBtn = document.createElement('button');
    addBtn.className = 'btn btn-primary btn-sm';
    addBtn.textContent = '+ New announcement';
    addBtn.onclick = () => openForm(null, view);
    actions.appendChild(addBtn);

    view.innerHTML = `<div class="card"><div id="news-body">${spinner()}</div></div>`;
    await load(view);
  },
};

async function load(view) {
  const body = view.querySelector('#news-body');
  body.innerHTML = spinner();

  let items;
  try {
    const res = await Admin.news();
    items = res.data || [];
  } catch (err) {
    body.innerHTML = errorBox(err.message || 'Failed to load news');
    return;
  }

  if (!items.length) {
    body.innerHTML = empty('No announcements yet — post your first one', '📰');
    return;
  }

  body.innerHTML = `
    <div class="table-wrap"><table>
      <thead><tr>
        <th>Title</th><th>Status</th><th>Posted</th><th></th>
      </tr></thead>
      <tbody>${items.map(rowHTML).join('')}</tbody>
    </table></div>`;

  body.querySelectorAll('[data-edit]').forEach((btn) => {
    btn.onclick = () => openForm(items.find((n) => n.id === btn.dataset.edit), view);
  });

  body.querySelectorAll('[data-delete]').forEach((btn) => {
    btn.onclick = async () => {
      const item = items.find((n) => n.id === btn.dataset.delete);
      const ok = await confirmDialog({
        title: 'Delete this announcement?',
        message: `<strong>${esc(item.title)}</strong> will be removed permanently and will
                  disappear from the app immediately.`,
        confirmLabel: 'Delete',
        danger: true,
      });
      if (!ok) return;
      try {
        await Admin.deleteNews(item.id);
        toastOk('Announcement deleted');
        load(view);
      } catch (err) {
        toastErr(err.message || 'Could not delete announcement');
      }
    };
  });
}

function rowHTML(n) {
  return `
    <tr>
      <td><strong>${esc(n.title)}</strong>
          <span class="sub">${esc((n.body || '').slice(0, 80))}${n.body.length > 80 ? '…' : ''}</span></td>
      <td>${statusBadge(n.is_published ? 'published' : 'draft')}</td>
      <td>${esc(fmtDateTime(n.created_at))}</td>
      <td class="row-actions">
        <button class="btn btn-ghost btn-sm" data-edit="${esc(n.id)}">Edit</button>
        <button class="btn btn-danger btn-sm" data-delete="${esc(n.id)}">Delete</button>
      </td>
    </tr>`;
}

// ── Create / edit form ───────────────────────────────────────────────────────

function openForm(item, view) {
  const isEdit = !!item;
  const n = item || { title: '', body: '', image_url: '', is_published: true };

  modal({
    title: isEdit ? 'Edit announcement' : 'New announcement',
    body: `
      <label class="field"><span>Title</span>
        <input id="n-title" value="${esc(n.title)}" placeholder="Kumbh Mela dates announced" /></label>
      <label class="field"><span>Body</span>
        <textarea id="n-body" rows="5">${esc(n.body)}</textarea></label>
      <label class="field"><span>Image URL (optional)</span>
        <input id="n-image" value="${esc(n.image_url || '')}" placeholder="https://…/image.jpg" /></label>
      <label class="field-checkbox">
        <input id="n-published" type="checkbox" ${n.is_published ? 'checked' : ''} />
        <span>Published (visible in the app)</span>
      </label>
      <div id="n-error" class="login-error hidden"></div>`,
    footer: (foot, close) => {
      const cancel = document.createElement('button');
      cancel.className = 'btn btn-ghost';
      cancel.textContent = 'Cancel';
      cancel.onclick = close;

      const save = document.createElement('button');
      save.className = 'btn btn-primary';
      save.textContent = isEdit ? 'Save changes' : 'Post announcement';
      save.onclick = async () => {
        const errBox = document.getElementById('n-error');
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
          if (isEdit) await Admin.updateNews(n.id, payload);
          else await Admin.createNews(payload);
          toastOk(isEdit ? 'Announcement updated' : 'Announcement posted');
          close();
          load(view);
        } catch (err) {
          errBox.textContent = err.message || 'Could not save announcement';
          errBox.classList.remove('hidden');
          save.disabled = false;
          save.textContent = isEdit ? 'Save changes' : 'Post announcement';
        }
      };

      foot.append(cancel, save);
    },
  });
}

function readForm() {
  const imageUrl = document.getElementById('n-image').value.trim();
  return {
    title: document.getElementById('n-title').value.trim(),
    body: document.getElementById('n-body').value.trim(),
    image_url: imageUrl || null,
    is_published: document.getElementById('n-published').checked,
  };
}

// The API requires these fields; catching it here gives a clearer message
// than the backend's binding error.
function validate(p) {
  if (!p.title) return 'Title is required.';
  if (!p.body) return 'Body is required.';
  return null;
}
