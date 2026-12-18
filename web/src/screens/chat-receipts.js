import { CHAT } from './chat-state.js';
import { t as tr } from '../core/i18n.js';

// An old message or a different request with identical text is not a receipt.
export function reconcileReceipts(el, sid, incoming, autoGrow, syncSendState) {
  if (sid !== CHAT.sessionId) return;
  for (const event of incoming) {
    if (event?.type !== 'user/message') continue;
    const id = event.data?.requestId;
    const body = (Array.isArray(event.data?.content) ? event.data.content : []).filter((b) => b?.type === 'text').map((b) => b.text).join('\n');
    const matches = (p) => p.sid === sid && (id ? p.requestId === id
      : !p.upload && Number(event.seq) > p.afterSeq && p.text === body);
    const pending = CHAT.pending.find(matches);
    if (pending) {
      pending.received = true;
      CHAT.pending = CHAT.pending.filter((p) => p !== pending);
      continue;
    }
    const failed = CHAT.failed?.find((p) => p.uncertain && matches(p));
    if (!failed) continue;
    CHAT.failed = CHAT.failed.filter((p) => p !== failed);
    const ta = el.querySelector('[data-cc-text]');
    if (ta && failed.restored && ta.value === failed.text) { ta.value = ''; autoGrow(ta); }
    const note = el.querySelector('[data-cc-note]');
    if (note && note.textContent === failed.note) note.textContent = tr('已送达，处理结果请查看会话。');
    syncSendState(el);
  }
}
