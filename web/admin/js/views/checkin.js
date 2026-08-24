// ── Check-in desk ────────────────────────────────────────────────────────────
// Scans the guest's booking QR (or accepts a pasted token), shows who they are
// with any warnings, then checks them in.
import { Admin } from '../api.js';
import {
  esc, fmtDate, fmtDateTime, statusBadge, spinner, empty, errorBox,
  toastOk, toastErr,
} from '../ui.js';

let scanner = null; // { stream, raf } while the camera is live

export default {
  async render(view) {
    stopScanner();

    view.innerHTML = `
      <div class="card scan-box">
        <h3 class="card-title">Scan booking QR</h3>
        <div class="toolbar">
          <label class="field grow">
            <span>QR token</span>
            <input id="scan-input" placeholder="Paste the QR token or scanned URL"
                   autocomplete="off" />
          </label>
          <button class="btn btn-primary btn-sm" id="scan-lookup">Look up</button>
          <button class="btn btn-ghost btn-sm" id="scan-camera">📷 Use camera</button>
        </div>
        <video id="qr-video" class="hidden" playsinline muted></video>
        <p id="scan-hint" style="color:var(--muted);font-size:12.5px;margin:10px 0 0">
          The guest's QR is in their app under the booking. You can also paste the token.
        </p>
        <div id="scan-result" class="scan-result"></div>
      </div>

      <div class="card">
        <h3 class="card-title">Arrivals today</h3>
        <div id="arrivals">${spinner()}</div>
      </div>`;

    const input = view.querySelector('#scan-input');
    const lookup = () => doLookup(input.value.trim(), view);

    view.querySelector('#scan-lookup').onclick = lookup;
    input.addEventListener('keydown', (e) => {
      if (e.key === 'Enter') {
        e.preventDefault();
        lookup();
      }
    });
    view.querySelector('#scan-camera').onclick = () => toggleScanner(view);

    // Barcode scanners act as keyboards and usually type fast then hit Enter,
    // so autofocus makes the desk workflow zero-click.
    setTimeout(() => input.focus(), 60);

    await loadArrivals(view);
  },
};

// ── Lookup + check in ────────────────────────────────────────────────────────

async function doLookup(token, view) {
  const box = view.querySelector('#scan-result');
  if (!token) {
    box.innerHTML = '';
    return;
  }

  box.innerHTML = spinner();
  let b;
  try {
    const res = await Admin.lookupToken(token);
    b = res.data;
  } catch (err) {
    box.innerHTML = errorBox(err.message || 'No booking matches this QR code');
    return;
  }

  const guest = b.guest || {};
  const tent = b.tent || {};
  const warnings = b.warnings || [];
  const otherGuests = b.additional_guests || [];

  box.innerHTML = `
    <div class="card" style="margin:0;border-color:${b.can_checkin ? 'var(--green)' : 'var(--amber)'}">
      <div style="display:flex;align-items:center;gap:10px;margin-bottom:14px;flex-wrap:wrap">
        <strong class="mono" style="font-size:15px">${esc(b.booking_ref)}</strong>
        ${statusBadge(b.status)}
        ${b.checked_in_at ? '<span class="badge badge-blue">CHECKED IN</span>' : ''}
      </div>
      <!-- Tent number/location first and largest: the one thing staff need
           at a glance to route the guest, not buried among eight equal-weight
           fields below. -->
      <div style="display:flex;align-items:center;gap:14px;padding:14px 16px;
                   margin-bottom:14px;background:var(--gold-soft);
                   border:1px solid rgba(212,137,26,0.35);border-radius:10px">
        <div style="font-size:26px;font-weight:800;color:var(--maroon);line-height:1">
          ${esc(tent.number) || '—'}
        </div>
        <div style="flex:1;min-width:0">
          <div style="font-size:11px;color:var(--muted);text-transform:uppercase;
                       letter-spacing:0.5px">Tent Location</div>
          <div style="font-size:14px;font-weight:600;color:var(--text)">
            ${esc(tent.location) || 'Not set'}
          </div>
        </div>
        <div style="text-align:right">
          <div style="font-size:11px;color:var(--muted);text-transform:uppercase;
                       letter-spacing:0.5px">Guest</div>
          <div style="font-size:14px;font-weight:700;color:var(--text)">${esc(guest.name)}</div>
        </div>
      </div>
      <div class="dl">
        <div class="dl-item"><span>Email</span><strong>${esc(guest.email)}</strong></div>
        <div class="dl-item"><span>Stay</span>
          <strong>${esc(fmtDate(b.check_in))} → ${esc(fmtDate(b.check_out))}</strong></div>
        <div class="dl-item"><span>Guests</span><strong>${esc(b.guests)}</strong></div>
        <div class="dl-item"><span>Passport</span>
          <strong>${statusBadge(guest.passport_status)}</strong></div>
        <div class="dl-item"><span>Checked in at</span>
          <strong>${esc(fmtDateTime(b.checked_in_at))}</strong></div>
      </div>
      ${otherGuests.length
        ? `<div class="dl" style="margin-top:6px">
             <div class="dl-item" style="grid-column:1/-1">
               <span>Other guests</span>
               <strong>${otherGuests
                 .map((g) => `${esc(g.name)} (${esc(g.phone)})`)
                 .join(', ')}</strong>
             </div>
           </div>`
        : ''}
      ${warnings.length
        ? `<ul class="warn-list">${warnings.map((w) => `<li>⚠ ${esc(w)}</li>`).join('')}</ul>`
        : ''}
      <div class="row-actions" style="justify-content:flex-start;margin-top:16px">
        ${b.can_checkin
          ? `<button class="btn btn-success" id="do-checkin">✓ Check in guest</button>`
          : b.checked_in_at && !b.checked_out_at
            ? `<button class="btn btn-primary" id="do-checkout">Check out guest</button>`
            : `<span style="color:var(--muted);font-size:12.5px">
                 No check-in action available for this booking.</span>`}
      </div>
    </div>`;

  const checkinBtn = box.querySelector('#do-checkin');
  if (checkinBtn) {
    checkinBtn.onclick = async () => {
      checkinBtn.disabled = true;
      checkinBtn.textContent = 'Checking in…';
      try {
        await Admin.checkIn(b.id);
        toastOk(`${guest.name || 'Guest'} checked in`);
        resetScan(view);
        loadArrivals(view);
      } catch (err) {
        toastErr(err.message || 'Check-in failed');
        checkinBtn.disabled = false;
        checkinBtn.textContent = '✓ Check in guest';
      }
    };
  }

  const checkoutBtn = box.querySelector('#do-checkout');
  if (checkoutBtn) {
    checkoutBtn.onclick = async () => {
      checkoutBtn.disabled = true;
      try {
        await Admin.checkOut(b.id);
        toastOk(`${guest.name || 'Guest'} checked out`);
        resetScan(view);
        loadArrivals(view);
      } catch (err) {
        toastErr(err.message || 'Check-out failed');
        checkoutBtn.disabled = false;
      }
    };
  }
}

function resetScan(view) {
  view.querySelector('#scan-result').innerHTML = '';
  const input = view.querySelector('#scan-input');
  input.value = '';
  input.focus();
}

// ── Today's arrivals ─────────────────────────────────────────────────────────

async function loadArrivals(view) {
  const box = view.querySelector('#arrivals');
  if (!box) return;
  box.innerHTML = spinner();

  const today = new Date().toISOString().slice(0, 10);

  let rows;
  try {
    const res = await Admin.bookings({ from: today, to: today, status: 'confirmed', limit: 100 });
    rows = res.data || [];
  } catch (err) {
    box.innerHTML = errorBox(err.message || 'Could not load arrivals');
    return;
  }

  if (!rows.length) {
    box.innerHTML = empty('No arrivals scheduled for today', '⚑');
    return;
  }

  box.innerHTML = `
    <div class="table-wrap"><table>
      <thead><tr><th>Reference</th><th>Guest</th><th>Tent</th>
        <th class="num">Guests</th><th>Status</th><th></th></tr></thead>
      <tbody>
        ${rows
          .map((b) => {
            const g = b.guest || {};
            const t = b.tent || {};
            return `<tr>
              <td class="mono">${esc(b.booking_ref)}</td>
              <td>${esc(g.name)}<span class="sub">${esc(g.email)}</span></td>
              <td>${esc(t.number)}</td>
              <td class="num">${esc(b.guests)}</td>
              <td>${b.checked_out_at
                ? '<span class="badge badge-blue">CHECKED OUT</span>'
                : b.checked_in_at
                  ? '<span class="badge badge-blue">CHECKED IN</span>'
                  : '<span class="badge badge-amber">EXPECTED</span>'}</td>
              <td class="row-actions">
                ${b.checked_out_at
                  ? ''
                  : b.checked_in_at
                    ? `<button class="btn btn-primary btn-sm" data-out="${esc(b.id)}">Check out</button>`
                    : `<button class="btn btn-success btn-sm" data-in="${esc(b.id)}">Check in</button>`}
              </td>
            </tr>`;
          })
          .join('')}
      </tbody>
    </table></div>`;

  box.querySelectorAll('[data-in]').forEach((btn) => {
    btn.onclick = async () => {
      btn.disabled = true;
      try {
        await Admin.checkIn(btn.dataset.in);
        toastOk('Guest checked in');
        loadArrivals(view);
      } catch (err) {
        toastErr(err.message || 'Check-in failed');
        btn.disabled = false;
      }
    };
  });

  box.querySelectorAll('[data-out]').forEach((btn) => {
    btn.onclick = async () => {
      btn.disabled = true;
      try {
        await Admin.checkOut(btn.dataset.out);
        toastOk('Guest checked out');
        loadArrivals(view);
      } catch (err) {
        toastErr(err.message || 'Check-out failed');
        btn.disabled = false;
      }
    };
  });
}

// ── Camera scanning (native BarcodeDetector, no external library) ────────────

async function toggleScanner(view) {
  const video = view.querySelector('#qr-video');
  const btn = view.querySelector('#scan-camera');
  const hint = view.querySelector('#scan-hint');

  if (scanner) {
    stopScanner();
    video.classList.add('hidden');
    btn.textContent = '📷 Use camera';
    return;
  }

  if (!('BarcodeDetector' in window)) {
    hint.textContent =
      'This browser cannot scan QR codes. Use Chrome or Edge, or paste the token above.';
    hint.style.color = 'var(--red)';
    return;
  }

  let stream;
  try {
    stream = await navigator.mediaDevices.getUserMedia({
      video: { facingMode: 'environment' },
    });
  } catch {
    hint.textContent = 'Camera permission denied. Paste the token above instead.';
    hint.style.color = 'var(--red)';
    return;
  }

  video.srcObject = stream;
  video.classList.remove('hidden');
  await video.play();
  btn.textContent = '✕ Stop camera';
  hint.textContent = 'Point the camera at the guest’s QR code.';
  hint.style.color = 'var(--muted)';

  const detector = new window.BarcodeDetector({ formats: ['qr_code'] });
  scanner = { stream, raf: null };

  const tick = async () => {
    if (!scanner) return;
    try {
      const codes = await detector.detect(video);
      if (codes.length) {
        const value = codes[0].rawValue;
        stopScanner();
        video.classList.add('hidden');
        btn.textContent = '📷 Use camera';
        view.querySelector('#scan-input').value = value;
        doLookup(value, view);
        return;
      }
    } catch {
      /* transient decode errors are expected between frames */
    }
    scanner.raf = requestAnimationFrame(tick);
  };
  scanner.raf = requestAnimationFrame(tick);
}

function stopScanner() {
  if (!scanner) return;
  cancelAnimationFrame(scanner.raf);
  scanner.stream.getTracks().forEach((t) => t.stop());
  scanner = null;
}
