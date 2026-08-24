// ── Guests & passport verification ───────────────────────────────────────────
import { Admin, API_BASE } from '../api.js';
import {
  esc, money, fmtDate, statusBadge, spinner, empty, errorBox,
  pager, debounce, toastOk, toastErr, modal,
} from '../ui.js';
import { refreshBadges } from '../app.js';

const state = { search: '', passportStatus: '', page: 1 };

export default {
  async render(view, actions) {
    const pending = document.createElement('button');
    pending.className = 'btn btn-gold btn-sm';
    pending.textContent = 'Show pending passports';
    pending.onclick = () => {
      state.passportStatus = 'uploaded';
      state.page = 1;
      view.querySelector('#f-passport').value = 'uploaded';
      load(view);
    };
    actions.appendChild(pending);

    view.innerHTML = `
      <div class="card">
        <div class="toolbar">
          <label class="field grow">
            <span>Search</span>
            <input type="search" id="f-guest-search" placeholder="Name, email or phone"
                   value="${esc(state.search)}" />
          </label>
          <label class="field">
            <span>Passport</span>
            <select id="f-passport">
              <option value="">All</option>
              <option value="uploaded">Awaiting review</option>
              <option value="verified">Verified</option>
              <option value="rejected">Rejected</option>
              <option value="none">Not uploaded</option>
            </select>
          </label>
        </div>
        <div id="guests-body">${spinner()}</div>
      </div>`;

    view.querySelector('#f-passport').value = state.passportStatus;

    view.querySelector('#f-guest-search').addEventListener(
      'input',
      debounce((e) => {
        state.search = e.target.value.trim();
        state.page = 1;
        load(view);
      })
    );
    view.querySelector('#f-passport').addEventListener('change', (e) => {
      state.passportStatus = e.target.value;
      state.page = 1;
      load(view);
    });

    await load(view);
  },
};

async function load(view) {
  const body = view.querySelector('#guests-body');
  body.innerHTML = spinner();

  let res;
  try {
    res = await Admin.guests({
      search: state.search || undefined,
      passport_status: state.passportStatus || undefined,
      page: state.page,
      limit: 25,
    });
  } catch (err) {
    body.innerHTML = errorBox(err.message || 'Failed to load guests');
    return;
  }

  const rows = res.data || [];
  if (!rows.length) {
    body.innerHTML = empty('No guests match this filter', '☺');
    return;
  }

  body.innerHTML = `
    <div class="table-wrap"><table>
      <thead><tr>
        <th>Guest</th><th>Contact</th><th>From</th>
        <th class="num">Bookings</th><th class="num">Spent</th>
        <th>Passport</th><th>Joined</th><th></th>
      </tr></thead>
      <tbody>${rows.map(rowHTML).join('')}</tbody>
    </table></div>
    <div id="guests-pager"></div>`;

  body.querySelectorAll('[data-passport]').forEach((btn) => {
    btn.onclick = () => openPassport(rows.find((g) => g.id === btn.dataset.passport), view);
  });

  body
    .querySelector('#guests-pager')
    .appendChild(
      pager(res.meta, (p) => {
        state.page = p;
        load(view);
      })
    );
}

function rowHTML(g) {
  const reviewable = g.passport_status !== 'none';
  return `
    <tr>
      <td><strong>${esc(g.name)}</strong>
          ${g.is_verified ? '<span class="sub">✓ Verified account</span>' : ''}</td>
      <td>${esc(g.email)}<span class="sub">${esc(g.phone)}</span></td>
      <td>${esc(g.nationality)}<span class="sub">${esc(g.country)}</span></td>
      <td class="num">${esc(g.booking_count)}</td>
      <td class="num">${esc(money(g.total_spent))}</td>
      <td>${statusBadge(g.passport_status)}</td>
      <td>${esc(fmtDate(g.created_at))}</td>
      <td class="row-actions">
        ${reviewable
          ? `<button class="btn ${g.passport_status === 'uploaded' ? 'btn-gold' : 'btn-ghost'} btn-sm"
                     data-passport="${esc(g.id)}">
               ${g.passport_status === 'uploaded' ? 'Review' : 'View'}
             </button>`
          : '<span class="sub">No upload</span>'}
      </td>
    </tr>`;
}

// ── Passport review ──────────────────────────────────────────────────────────

function openPassport(guest, view) {
  modal({
    title: `Passport — ${guest.name}`,
    wide: true,
    body: (bodyEl, close) => {
      bodyEl.innerHTML = `
        ${passportImage(guest.passport_url)}
        <div class="dl">
          <div class="dl-item"><span>Guest</span><strong>${esc(guest.name)}</strong></div>
          <div class="dl-item"><span>Email</span><strong>${esc(guest.email)}</strong></div>
          <div class="dl-item"><span>Nationality</span><strong>${esc(guest.nationality)}</strong></div>
          <div class="dl-item"><span>Country</span><strong>${esc(guest.country)}</strong></div>
          <div class="dl-item"><span>Current status</span>
            <strong>${statusBadge(guest.passport_status)}</strong></div>
          <div class="dl-item"><span>Verified on</span>
            <strong>${esc(fmtDate(guest.passport_verified_at))}</strong></div>
        </div>
        ${guest.passport_reject_note
          ? `<p style="color:var(--red);margin-top:12px;font-size:12.5px">
               Previous rejection: ${esc(guest.passport_reject_note)}</p>`
          : ''}
        <div class="section-sep"></div>
        <label class="field">
          <span>Rejection reason (only used when rejecting)</span>
          <input id="p-note" placeholder="e.g. Photo is blurred, details unreadable" />
        </label>
        <div id="p-error" class="login-error hidden"></div>`;
    },
    footer: (foot, close) => {
      const review = async (action, btn) => {
        const note = document.getElementById('p-note').value.trim();
        if (action === 'reject' && !note) {
          const errBox = document.getElementById('p-error');
          errBox.textContent = 'Please give a reason — the guest is told why it was rejected.';
          errBox.classList.remove('hidden');
          return;
        }
        btn.disabled = true;
        try {
          await Admin.reviewPassport(guest.id, action, note);
          toastOk(action === 'verify' ? 'Passport verified' : 'Passport rejected');
          close();
          load(view);
          refreshBadges();
        } catch (err) {
          toastErr(err.message || 'Could not update passport');
          btn.disabled = false;
        }
      };

      const cancel = document.createElement('button');
      cancel.className = 'btn btn-ghost';
      cancel.textContent = 'Close';
      cancel.onclick = close;

      const reject = document.createElement('button');
      reject.className = 'btn btn-danger';
      reject.textContent = 'Reject';
      reject.onclick = () => review('reject', reject);

      const verify = document.createElement('button');
      verify.className = 'btn btn-success';
      verify.textContent = 'Verify';
      verify.onclick = () => review('verify', verify);

      foot.append(cancel, reject, verify);
    },
  });
}

function passportImage(url) {
  if (!url) {
    return `<div class="empty" style="padding:26px">
              <span class="empty-ico">🛂</span>No passport file on record</div>`;
  }

  // Paths are stored host-relative; older rows may still be absolute.
  const src = /^https?:\/\//i.test(url)
    ? url
    : API_BASE.replace(/\/api\/v\d+$/, '') + url;

  // Uploads accept PDF as well as images — an <img> would silently render
  // nothing for those, which looks identical to a missing file.
  if (/\.pdf(\?|$)/i.test(src)) {
    return `<div class="card" style="margin:0 0 14px;text-align:center;padding:26px">
              <div style="font-size:34px;margin-bottom:8px">📄</div>
              <p style="margin:0 0 12px;color:var(--muted);font-size:13px">
                This guest submitted a PDF document.</p>
              <a class="btn btn-primary btn-sm" href="${esc(src)}"
                 target="_blank" rel="noopener">Open PDF</a>
            </div>`;
  }

  return `<a href="${esc(src)}" target="_blank" rel="noopener">
            <img class="passport-img" src="${esc(src)}" alt="Passport scan"
                 onerror="this.replaceWith(Object.assign(document.createElement('div'),{className:'empty',style:'padding:26px',textContent:'Preview unavailable — the file may be missing on the server.'}))" />
          </a>
          <p style="margin:-6px 0 14px;font-size:12px;color:var(--muted)">
            Click the image to open it full size.</p>`;
}
