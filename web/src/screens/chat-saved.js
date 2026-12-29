import { draftsForChat } from '../core/session-draft.js';
import { t as tr } from '../core/i18n.js';
import { htmlModal } from './modal.js';
import { CHAT } from './chat-state.js';
import { modeLabel } from './chat-interaction.js';

const sameObject = (a, b) => a.kind === b.kind && a.scope === b.scope && a.name === b.name;

export function savedChatDrafts() {
  const rows = draftsForChat(CHAT.ctx?.store?.drafts?.(), CHAT.sessionId);
  // A new save can precede the next snapshot. Keep its reference only.
  const recent = CHAT.artifact;
  if (recent && recent.sessionId === CHAT.sessionId && !rows.some(d => sameObject(d, recent))) rows.unshift(recent);
  return rows;
}

// Fetch content on demand and check the live writer and session again.
// A later edit can reuse an object key after the chat snapshot was taken.
export function openSavedChatDrafts() {
  const rows = savedChatDrafts();
  if (!rows.length) return;
  const sid = CHAT.sessionId;
  const node = document.createElement('div');
  const select = document.createElement('select');
  select.className = 'form-select';
  select.setAttribute('aria-label', tr('本会话草稿'));
  rows.forEach((d, i) => {
    const option = document.createElement('option');
    option.value = String(i);
    option.textContent = modeLabel(d.kind) + ' · ' + d.scope + '/' + d.name;
    select.append(option);
  });
  const body = document.createElement('pre');
  body.className = 'chat-saved-content';
  node.append(select, body);
  let seq = 0;
  async function show() {
    const turn = ++seq;
    const d = rows[select.selectedIndex];
    body.textContent = tr('正在读取草稿…');
    const result = await CHAT.ctx.api.draft(d.kind, d.name, d.scope).catch(() => null);
    if (turn !== seq || sid !== CHAT.sessionId) return;
    const current = result?.ok && draftsForChat([result.data], sid)[0];
    body.textContent = current && sameObject(current, d) ? current.content : tr('无法载入会话草稿');
  }
  select.addEventListener('change', show);
  void htmlModal({ title: tr('本会话草稿'), wide: true, node });
  void show();
}
