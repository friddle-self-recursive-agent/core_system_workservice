import { esc } from '../core/format.js';
import { getLocale, t } from '../core/i18n.js';

export const configPath = 'v1/user-system';
export const tx = (label) => esc(t(label));
export const accountPattern = /^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/;
export const fail = (label) => ({ ok: false, error: t(label) });

export function dateText(value) {
  const date = new Date(value);
  if (!value || !Number.isFinite(date.getTime())) return '—';
  return new Intl.DateTimeFormat(getLocale() === 'en' ? 'en' : 'zh-CN', {
    year: 'numeric', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit',
  }).format(date);
}

export function field(label, name, { type = 'text', value = '', required = false, autocomplete = '', hint = '' } = {}) {
  return '<label class="user-field"><span>' + tx(label) + '</span><input class="inp" name="' + esc(name) +
    '" type="' + esc(type) + '" value="' + esc(value) + '"' + (required ? ' required' : '') +
    (autocomplete ? ' autocomplete="' + esc(autocomplete) + '"' : '') +
    '>' + (hint ? '<small>' + tx(hint) + '</small>' : '') + '</label>';
}

export function select(label, name, options, value = '') {
  return '<label class="user-field"><span>' + tx(label) + '</span><select class="inp" name="' + esc(name) + '">' +
    options.map(([key, text, enabled = true]) => '<option value="' + esc(key) + '"' +
      (key === value ? ' selected' : '') + (enabled ? '' : ' disabled') + '>' + esc(text) + '</option>').join('') +
    '</select></label>';
}

export function button(label, primary = true) {
  return '<button class="btn' + (primary ? ' btn-primary' : '') + '" type="submit">' + tx(label) + '</button>';
}

export function link(path, label, primary = false) {
  return '<a class="btn' + (primary ? ' btn-primary' : '') + '" href="#/' + esc(path) + '">' + tx(label) + '</a>';
}

export function state(label, explanation = '') {
  return '<div class="user-state"><strong>' + tx(label) + '</strong>' +
    (explanation ? '<p>' + esc(explanation) + '</p>' : '') + '</div>';
}

export function panel(title, description, body, extra = '') {
  return '<section class="user-access-panel ' + extra + '"><header><h2>' + tx(title) + '</h2>' +
    (description ? '<p>' + esc(description) + '</p>' : '') + '</header><div class="user-panel-body">' + body + '</div></section>';
}

export function feedback() {
  return '<p class="user-feedback" data-user-feedback role="status" aria-live="polite"></p>';
}

export function message(root, text, error = false) {
  const node = root.querySelector('[data-user-feedback]');
  node.textContent = text || '';
  node.classList.toggle('is-error', error);
}

export function formAction(form, action) {
  if (!form) return;
  form.addEventListener('submit', async (event) => {
    event.preventDefault();
    const submit = form.querySelector('button[type="submit"]');
    if (submit.disabled) return;
    const values = new FormData(form);
    const controls = [...form.elements].filter((control) => !control.disabled);
    for (const control of controls) control.disabled = true;
    form.setAttribute('aria-busy', 'true');
    message(form, '');
    try {
      const reply = await action(values, form);
      if (reply && !reply.ok) message(form, String(reply.error || reply.status), true);
    } catch {
      message(form, t('操作失败，请重试'), true);
    } finally {
      for (const control of controls) control.disabled = false;
      form.removeAttribute('aria-busy');
    }
  });
}

export function renderReadError(el, reply, retry) {
  el.innerHTML = '<div class="user-inline-state">' +
    state('读取失败', String(reply.error || reply.status || '')) +
    '<button type="button" class="btn btn-secondary" data-user-retry>' + tx('重试') + '</button></div>';
  el.querySelector('[data-user-retry]').addEventListener('click', retry);
}

export function table(labels, rows) {
  return '<table class="user-access-table"><thead><tr>' +
    labels.map((label) => '<th scope="col">' + tx(label) + '</th>').join('') +
    '</tr></thead><tbody>' + rows.join('') + '</tbody></table>';
}

export function cell(label, html) {
  return '<td data-label="' + tx(label) + '">' + html + '</td>';
}
