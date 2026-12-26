/* chat-mode-actions.js —— 模式切换卡片与模式面板里的预填动作。 */
import { CHAT, faces } from './chat-state.js';
import { refreshState, refreshTranscript } from './chat-stream.js';

export function modeDocOf(value) {
  if (value && typeof value === 'object') {
    if (value.ref) return modeDocOf(String(value.ref));
    if (value.repo && value.path) return modeDocOf('DesignDoc/' + String(value.repo) + '/' + String(value.path));
    return null;
  }
  const raw = String(value || '').trim();
  if (!raw.startsWith('DesignDoc/')) return null;
  const rest = raw.slice('DesignDoc/'.length);
  const cut = rest.indexOf('/');
  if (cut <= 0 || cut === rest.length - 1) return null;
  const repo = rest.slice(0, cut), path = rest.slice(cut + 1);
  if (/[\\\s]/.test(repo) || path.includes('..') || !path.endsWith('.md')) return null;
  return { repo, path, ref: 'DesignDoc/' + repo + '/' + path };
}

function documentTarget(source) {
  if (!source) return null;
  if (source.doc) return modeDocOf(source.doc);
  return modeDocOf(source.documentPreview || source);
}

function recentDocumentTarget() {
  const nodes = Array.isArray(CHAT.lastNodes) ? CHAT.lastNodes : [];
  for (let i = nodes.length - 1; i >= 0; i--) {
    const target = documentTarget(nodes[i]);
    if (target) return target;
  }
  return null;
}

export function modeEditRoute(target, sessionId) {
  if (!target || !target.repo || !target.path) return '';
  const query = new URLSearchParams({ from: 'session', ...(sessionId ? { session: String(sessionId) } : {}) });
  return 'designdoc/' + encodeURIComponent(target.repo) + '/' + encodeURIComponent(target.path) + '/edit?' + query.toString();
}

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
  const proposed = modeDocOf(attr('data-cc-mode-doc')) || recentDocumentTarget();
  void Promise.resolve(f.switchMode(CHAT.sessionId, value, reason, proposed)).then((r) => {
    if (!el.isConnected) return;
    if (!r || r.status !== 200) {
      const note = el.querySelector('[data-cc-note]');
      if (note) note.textContent = String((r && r.data && r.data.error) || '切换模式失败');
      return;
    }
    if (value === 'chat-edit') {
      const target = documentTarget(r.data || {}) || proposed;
      const route = target ? modeEditRoute(target, CHAT.sessionId) : 'designdoc';
      if (typeof ctx?.go === 'function') ctx.go(route);
      else if (typeof location !== 'undefined') location.hash = '#/' + route;
      return;
    }
    return refreshState(el, f).then(() => refreshTranscript(el, f));
  });
}
