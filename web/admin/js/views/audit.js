// ── Audit log ────────────────────────────────────────────────────────────────
// Read-only: every mutating admin action gets recorded by the AuditLog
// middleware server-side. Nothing here writes anything back.
import { Admin } from '../api.js';
import { esc, fmtDateTime, spinner, empty, errorBox, debounce } from '../ui.js';

const PAGE_SIZE = 100;
const state = { actor: '', offset: 0 };

export default {
  async render(view, actions) {
    state.offset = 0;

    view.innerHTML = `
      <div class="card">
        ${toolbar()}
        <div id="audit-body">${spinner()}</div>
        <div class="pager" id="audit-pager"></div>
      </div>`;

    wireToolbar(view);
    await load(view);
  },
};

function toolbar() {
  return `
    <div class="toolbar">
      <label class="field grow">
        <span>Admin</span>
        <input type="search" id="f-actor" placeholder="Filter by admin email…" value="${esc(state.actor)}" />
      </label>
    </div>`;
}

function wireToolbar(view) {
  view.querySelector('#f-actor').addEventListener(
    'input',
    debounce((e) => {
      state.actor = e.target.value.trim();
      state.offset = 0;
      load(view);
    }),
  );
}

async function load(view) {
  const body = view.querySelector('#audit-body');
  const pagerEl = view.querySelector('#audit-pager');
  body.innerHTML = spinner();
  pagerEl.innerHTML = '';

  let items;
  try {
    const params = { limit: PAGE_SIZE, offset: state.offset };
    if (state.actor) params.actor = state.actor;
    const res = await Admin.auditLog(params);
    items = res.data || [];
  } catch (err) {
    body.innerHTML = errorBox(err.message || 'Failed to load audit log');
    return;
  }

  if (!items.length) {
    body.innerHTML = empty('No admin actions recorded yet', '🕵');
  } else {
    body.innerHTML = `
      <div class="table-wrap"><table>
        <thead><tr>
          <th>When</th><th>Admin</th><th>Action</th><th>Status</th><th>IP</th>
        </tr></thead>
        <tbody>${items.map(rowHTML).join('')}</tbody>
      </table></div>`;
  }

  const prevBtn = document.createElement('button');
  prevBtn.className = 'btn btn-ghost btn-sm';
  prevBtn.textContent = '← Newer';
  prevBtn.disabled = state.offset === 0;
  prevBtn.onclick = () => {
    state.offset = Math.max(0, state.offset - PAGE_SIZE);
    load(view);
  };

  const nextBtn = document.createElement('button');
  nextBtn.className = 'btn btn-ghost btn-sm';
  nextBtn.textContent = 'Older →';
  nextBtn.disabled = items.length < PAGE_SIZE;
  nextBtn.onclick = () => {
    state.offset += PAGE_SIZE;
    load(view);
  };

  pagerEl.append(prevBtn, nextBtn);
}

function methodBadge(method) {
  const map = { DELETE: 'badge-red', POST: 'badge-green', PUT: 'badge-blue', PATCH: 'badge-amber' };
  const cls = map[method] || 'badge-grey';
  return `<span class="badge ${cls}">${esc(method)}</span>`;
}

function rowHTML(e) {
  const ok = e.status_code >= 200 && e.status_code < 400;
  return `
    <tr>
      <td>${esc(fmtDateTime(e.created_at))}</td>
      <td>${esc(e.actor_email)}</td>
      <td>${methodBadge(e.method)} <span class="sub">${esc(e.path)}</span></td>
      <td><span class="badge ${ok ? 'badge-green' : 'badge-red'}">${e.status_code}</span></td>
      <td>${esc(e.ip_address || '—')}</td>
    </tr>`;
}
