// ── Settings ─────────────────────────────────────────────────────────────────
// A small, fixed set of app-wide settings (support contact info, maintenance
// mode, booking policy) — read publicly by the Flutter app at GET /settings,
// written only here.
import { Admin } from '../api.js';
import { esc, spinner, errorBox, toastOk, toastErr } from '../ui.js';

export default {
  async render(view) {
    view.innerHTML = `<div class="card">${spinner()}</div>`;

    let values;
    try {
      const res = await Admin.settings();
      values = res.data || {};
    } catch (err) {
      view.querySelector('.card').innerHTML = errorBox(err.message || 'Failed to load settings');
      return;
    }

    view.innerHTML = `
      <div class="card" style="max-width: 640px">
        <h3 style="margin-top:0">Support contact</h3>
        <div class="field-row">
          <label class="field"><span>Support phone</span>
            <input id="s-phone" value="${esc(values.support_phone)}" placeholder="+91 98765 43210" /></label>
          <label class="field"><span>Support email</span>
            <input id="s-email" value="${esc(values.support_email)}" placeholder="support@kumbhcapsule.com" /></label>
        </div>
        <label class="field"><span>WhatsApp number</span>
          <input id="s-whatsapp" value="${esc(values.whatsapp_number)}" placeholder="+91 98765 43210" /></label>

        <h3>Booking policy</h3>
        <label class="field"><span>Minimum days in advance a guest must book</span>
          <input id="s-min-days" type="number" min="0" step="1" value="${esc(values.min_advance_booking_days || '0')}" /></label>

        <h3>Maintenance mode</h3>
        <label class="field-checkbox">
          <input id="s-maintenance" type="checkbox" ${values.maintenance_mode === 'true' ? 'checked' : ''} />
          <span>Show a maintenance screen in the app instead of normal browsing</span>
        </label>
        <label class="field"><span>Maintenance message</span>
          <textarea id="s-maintenance-msg">${esc(values.maintenance_message)}</textarea></label>

        <div id="s-error" class="login-error hidden"></div>
        <button class="btn btn-primary" id="s-save" style="margin-top: 12px;">Save settings</button>
      </div>`;

    view.querySelector('#s-save').onclick = () => save(view);
  },
};

async function save(view) {
  const errBox = view.querySelector('#s-error');
  errBox.classList.add('hidden');

  const payload = {
    support_phone: view.querySelector('#s-phone').value.trim(),
    support_email: view.querySelector('#s-email').value.trim(),
    whatsapp_number: view.querySelector('#s-whatsapp').value.trim(),
    min_advance_booking_days: view.querySelector('#s-min-days').value.trim() || '0',
    maintenance_mode: view.querySelector('#s-maintenance').checked ? 'true' : 'false',
    maintenance_message: view.querySelector('#s-maintenance-msg').value.trim(),
  };

  const btn = view.querySelector('#s-save');
  btn.disabled = true;
  btn.textContent = 'Saving…';
  try {
    await Admin.updateSettings(payload);
    toastOk('Settings saved');
  } catch (err) {
    errBox.textContent = err.message || 'Could not save settings';
    errBox.classList.remove('hidden');
    toastErr(err.message || 'Could not save settings');
  } finally {
    btn.disabled = false;
    btn.textContent = 'Save settings';
  }
}
