// -- Late arrivals: guests who told us they are running late ----------------
import { Admin } from '../api.js';
import { esc, fmtDateTime, spinner, empty, errorBox, toastOk, toastErr } from '../ui.js';
import { refreshBadges } from '../app.js';

const state = { status: 'new' };
let pollTimer = null;

export default {
  async render(view, actions) {
    const refresh = document.createElement('button');
    refresh.className = 'btn btn-ghost btn-sm';
    refresh.textContent = 'Refresh';
    refresh.onclick = () => load(view);
    actions.appendChild(refresh);

    view.innerHTML = `
      <div class="card">
        <div class="toolbar">
          <label class="field">
            <span>Show</span>
            <select id="f-late-status">
              <option value="new">Needs a call</option>
              <option value="acknowledged">Handled</option>
              <option value="all">All</option>
            </select>
          </label>
        </div>
        <div id="late-body">${spinner()}</div>
      </div>`;

    const select = view.querySelector('#f-late-status');
    select.value = state.status;
    select.addEventListener('change', (e) => {
      state.status = e.target.value;
      load(view);
    });

    // Keep the list live while this page is open.
    if (pollTimer) clearInterval(pollTimer);
    pollTimer = setInterval(() => {
      if (!location.hash.startsWith('#/late')) {
        clearInterval(pollTimer);
        pollTimer = null;
        return;
      }
      load(view, true);
    }, 30000);

    await load(view);
  },
};

async function load(view, quiet = false) {
  const body = view.querySelector('#late-body');
  if (!body) return;
  if (!quiet) body.innerHTML = spinner();

  let res;
  try {
    res = await Admin.lateArrivals({ status: state.status });
  } catch (err) {
    body.innerHTML = errorBox(err.message || 'Failed to load late arrivals');
    return;
  }

  const rows = res.data || [];
  if (!rows.length) {
    body.innerHTML = empty('No late-arrival updates here', '!');
    return;
  }

  body.innerHTML = `
    <div class="table-wrap"><table>
      <thead><tr>
        <th>Guest</th><th>Booking</th><th>Reason</th>
        <th>Expected</th><th>Location</th><th>Reported</th><th>Status</th><th></th>
      </tr></thead>
      <tbody>${rows.map(rowHTML).join('')}</tbody>
    </table></div>`;

  body.querySelectorAll('[data-ack]').forEach((btn) => {
    btn.onclick = async () => {
      btn.disabled = true;
      btn.textContent = 'Saving...';
      try {
        await Admin.ackLateArrival(btn.dataset.ack);
        toastOk('Marked as handled');
        load(view);
        refreshBadges();
      } catch (err) {
        toastErr(err.message || 'Could not update');
        btn.disabled = false;
        btn.textContent = 'Mark handled';
      }
    };
  });
}

function waDigits(phone) {
  const d = String(phone || '').replace(/\D/g, '');
  return d.length === 10 ? '91' + d : d;
}

function rowHTML(r) {
  const phone = r.guest_phone || '';
  const wa = waDigits(phone);
  const contact = phone
    ? `<a href="tel:${esc(phone.replace(/[^\d+]/g, ''))}">${esc(phone)}</a>` +
      (wa ? ` &middot; <a href="https://wa.me/${esc(wa)}" target="_blank" rel="noopener">WhatsApp</a>` : '')
    : '&mdash;';

  const hasMap = typeof r.map_url === 'string' && r.map_url.startsWith('https://www.google.com/maps');
  const map = hasMap
    ? `<a href="${esc(r.map_url)}" target="_blank" rel="noopener">Open map</a>`
    : '<span class="sub">Not shared</span>';

  const isNew = r.status === 'new';
  const status = isNew
    ? '<span class="badge badge-amber">NEW</span>'
    : `<span class="badge badge-green">HANDLED</span>
       <span class="sub">${esc(fmtDateTime(r.acknowledged_at))}</span>`;

  return `
    <tr>
      <td><strong>${esc(r.guest_name || '')}</strong><span class="sub">${contact}</span></td>
      <td class="mono">${esc(r.booking_ref || '')}<span class="sub">Tent ${esc(r.tent_number || '')}</span></td>
      <td style="max-width:260px">${esc(r.reason || '')}</td>
      <td>${esc(r.expected_arrival || '-')}</td>
      <td>${map}</td>
      <td>${esc(fmtDateTime(r.created_at))}</td>
      <td>${status}</td>
      <td class="row-actions">${isNew
        ? `<button class="btn btn-success btn-sm" data-ack="${esc(r.id)}">Mark handled</button>`
        : ''}</td>
    </tr>`;
}