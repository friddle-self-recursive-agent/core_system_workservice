/* chat-mode-actions.js —— 模式切换卡片与模式面板里的预填动作。 */
import { CHAT, faces } from './chat-state.js';
import { refreshState, refreshTranscript } from './chat-stream.js';

export function dispatchModeAction(el, ctx, action, value, attr) {
  if (action === 'mode-prompt') {
    const ta = el.querySelector('[data-cc-text]');
    if (ta) {
      ta.value = value;
      ta.dispatchEvent(new ta.ownerDocument.defaultView.Event('input', { bubbles: true }));
      ta.focus();
    }
    return;
  }
  if (action !== 'mode-switch') return;
  const f = faces();
  if (!f || typeof f.switchMode !== 'function' || !CHAT.sessionId) return;
  const reason = attr('data-cc-mode-reason');
  void Promise.resolve(f.switchMode(CHAT.sessionId, value, reason)).then((r) => {
    if (!el.isConnected) return;
    if (!r || r.status !== 200) {
      const note = el.querySelector('[data-cc-note]');
      if (note) note.textContent = String((r && r.data && r.data.error) || '切换模式失败');
      return;
    }
    return refreshState(el, f).then(() => refreshTranscript(el, f));
  });
}
