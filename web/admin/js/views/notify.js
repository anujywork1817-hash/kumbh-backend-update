// ── Push notification composer ──────────────────────────────────────────────
// Send an ad-hoc push (+ matching in-app notification) either to one guest by
// email or to every guest with a device registered. No history list here —
// every send this makes already shows up in the Audit Log.
import { Admin } from '../api.js';
import { esc, toastOk, toastErr } from '../ui.js';

const TYPES = [
  { value: 'announcement', label: 'General announcement' },
  { value: 'news', label: 'News' },
  { value: 'event', label: 'Event / snan reminder' },
  { value: 'wishlist', label: 'Wishlist' },
  { value: 'payment', label: 'Payment' },
  { value: 'booking', label: 'Booking' },
];

export default {
  async render(view) {
    view.innerHTML = `
      <div class="card" style="max-width: 640px">
        <label class="field"><span>Send to</span>
          <select id="n-target">
            <option value="all">Every guest with the app installed</option>
            <option value="one">One guest, by email</option>
          </select></label>
        <label class="field hidden" id="n-email-row"><span>Guest email</span>
          <input id="n-email" type="email" placeholder="guest@example.com" /></label>
        <div class="field-row">
          <label class="field"><span>Title</span>
            <input id="n-title" placeholder="Snan reminder 🙏" /></label>
          <label class="field"><span>Type</span>
            <select id="n-type">
              ${TYPES.map((t) => `<option value="${t.value}">${esc(t.label)}</option>`).join('')}
            </select></label>
        </div>
        <label class="field"><span>Message</span>
          <textarea id="n-body" placeholder="Mauni Amavasya snan begins at 4 AM tomorrow — plan your arrival early."></textarea></label>
        <div id="n-error" class="login-error hidden"></div>
        <div id="n-ok" class="hidden" style="color: var(--green); font-size: 13px; margin-top: 4px;">
          ✓ Sent</div>
        <button class="btn btn-primary" id="n-send" style="margin-top: 12px;">Send notification</button>
      </div>`;

    const targetSel = view.querySelector('#n-target');
    const emailRow = view.querySelector('#n-email-row');
    targetSel.onchange = () => emailRow.classList.toggle('hidden', targetSel.value !== 'one');

    view.querySelector('#n-send').onclick = () => send(view);
  },
};

async function send(view) {
  const errBox = view.querySelector('#n-error');
  const okBox = view.querySelector('#n-ok');
  errBox.classList.add('hidden');
  okBox.classList.add('hidden');

  const target = view.querySelector('#n-target').value;
  const email = view.querySelector('#n-email').value.trim();
  const title = view.querySelector('#n-title').value.trim();
  const body = view.querySelector('#n-body').value.trim();
  const type = view.querySelector('#n-type').value;

  if (!title) return showError(errBox, 'Title is required.');
  if (!body) return showError(errBox, 'Message is required.');
  if (target === 'one' && !email) return showError(errBox, 'Enter the guest’s email.');

  const payload = { title, body, type };
  if (target === 'one') payload.target_email = email;

  const btn = view.querySelector('#n-send');
  btn.disabled = true;
  btn.textContent = 'Sending…';
  try {
    await Admin.sendBroadcast(payload);
    toastOk(target === 'one' ? 'Notification sent' : 'Broadcast started');
    okBox.classList.remove('hidden');
    view.querySelector('#n-title').value = '';
    view.querySelector('#n-body').value = '';
  } catch (err) {
    showError(errBox, err.message || 'Could not send notification');
    toastErr(err.message || 'Could not send notification');
  } finally {
    btn.disabled = false;
    btn.textContent = 'Send notification';
  }
}

function showError(box, msg) {
  box.textContent = msg;
  box.classList.remove('hidden');
}
