import { btn as kitButton } from '../ui/kit.js';
import { t as tr } from '../core/i18n.js';
import { esc } from '../core/format.js';

export function loginActions(st) {
  const logins = Array.isArray(st.codexLogins) ? st.codexLogins : [];
  const loginLinks = logins.map(entry => {
    const href = String(entry?.url || '');
    if (!/^https:\/\/(?:auth\.openai\.com|chatgpt\.com)\//i.test(href)) return '';
    return '<a class="btn btn-chip sm" target="_blank" rel="noopener noreferrer" href="' + esc(href) + '">' +
      esc(tr('通过 OAuth 授权') + ' #' + entry.run) + '</a>';
  }).join('');
  const inputSecrets = Array.isArray(st.inputSecrets) ? st.inputSecrets : [];
  const inputButton = inputSecrets.length > 0
    ? kitButton(logins.some(x => x.apiKey) ? '输入 Codex API key' : '录入凭据', {variant:'chip',attrs:'data-cc-input-secret'}) : '';
  return loginLinks + inputButton;
}

let loginRefresh = null;
export function pollLogin(st, waiting, mode, refresh) {
  clearTimeout(loginRefresh);
  if (st.codexLogins?.length || (waiting && !mode?.ok)) {
    loginRefresh = setTimeout(() => {
      refresh();
    }, 4000);
  }
  if (r.data.source) applySessionSource(el, r.data.source);
}
