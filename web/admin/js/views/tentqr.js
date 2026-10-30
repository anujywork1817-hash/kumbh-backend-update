// -- Printable check-in QR codes, one per active tent -----------------------
import { Admin } from '../api.js';
import { esc, spinner, empty, errorBox } from '../ui.js';

export default {
  async render(view, actions) {
    const print = document.createElement('button');
    print.className = 'btn btn-primary btn-sm';
    print.textContent = 'Print';
    print.onclick = () => window.print();
    actions.appendChild(print);

    view.innerHTML = `
      <style>
        .qr-grid { display: grid; grid-template-columns: repeat(2, 1fr); gap: 16px; }
        .qr-card { border: 2px solid #4A1000; border-radius: 14px; padding: 18px;
                   text-align: center; background: #fff; break-inside: avoid; page-break-inside: avoid; }
        .qr-card .brand { color: #D4891A; font-weight: 800; letter-spacing: .5px; font-size: 14px; }
        .qr-card .tent  { color: #4A1000; font-weight: 800; font-size: 30px; margin: 4px 0 2px; }
        .qr-card .loc   { color: #7A4A30; font-size: 13px; margin-bottom: 10px; min-height: 16px; }
        .qr-card img    { width: 100%; max-width: 260px; image-rendering: pixelated; }
        .qr-card .how   { color: #2D0F05; font-size: 13px; margin-top: 8px; line-height: 1.4; }
        @media print {
          @page { size: A4; margin: 10mm; }
          .sidebar, .topbar, .scrim, .no-print { display: none !important; }
          .main, .content { margin: 0 !important; padding: 0 !important; }
          body { background: #fff !important; }
        }
      </style>
      <div class="card no-print" style="border-left:4px solid var(--red,#c0392b);margin-bottom:14px">
        <strong>Print these from the production admin panel only.</strong>
        <span class="sub">Each QR is tied to this server's tent IDs and secret. Codes printed
        from a test or local server will not work for guests. Rotate the production
        JWT secret before printing, because changing it later invalidates every printed code.</span>
      </div>
      <div id="qr-body">${spinner()}</div>`;

    const body = view.querySelector('#qr-body');
    try {
      const res = await Admin.tentCheckinQrs();
      const tents = res.data || [];
      if (!tents.length) {
        body.innerHTML = empty('No active tents', '!');
        return;
      }
      body.innerHTML = `<div class="qr-grid">${tents.map(cardHTML).join('')}</div>`;
    } catch (err) {
      body.innerHTML = errorBox(err.message || 'Could not load tent QR codes');
    }
  },
};

function cardHTML(t) {
  const ok = typeof t.qr_image === 'string' && t.qr_image.startsWith('data:image/png;base64,');
  return `
    <div class="qr-card">
      <div class="brand">ONE TENT</div>
      <div class="tent">${esc(t.tent_number)}</div>
      <div class="loc">${esc(t.location || '')}</div>
      ${ok ? `<img alt="Check-in QR for ${esc(t.tent_number)}" src="${t.qr_image}" />`
           : '<div class="sub">QR could not be generated</div>'}
      <div class="how">Open the One Tent app, go to your booking and tap<br/>
        <strong>Scan Tent QR to Check In</strong></div>
    </div>`;
}