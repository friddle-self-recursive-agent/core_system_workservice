import { t as tr } from '../core/i18n.js';
import { authGeneration } from '../core/auth-navigation.js';
import { chatDraft } from './chat-drafts.js';

export function openingMessage(sid) {
  return sid ? chatDraft(sid).message || null : null;
}
export function takeOpeningDraft(sid) {
  if (!sid) return '';
  const draft = chatDraft(sid);
  const value = draft.next || '';
  delete draft.next;
  delete draft.message;
  return value;
}

function echo(ta, pending) {
  const box = ta.closest?.('[data-home-box]');
  if (!box) return;
  const view = box.ownerDocument.createElement('section');
  view.className = 'home-opening';
  view.innerHTML = '<div class="home-echo" dir="auto"></div><div role="status"></div>';
  view.firstElementChild.textContent = pending.label;
  view.lastElementChild.textContent = tr('初始化中…');
  box.before(view);
  box.parentElement.classList.add('home-initializing');
  ta.style.height = '';
  ta.focus();
  return () => {
    view.remove();
    box.parentElement?.classList.remove('home-initializing');
  };
}

// A pending first send survives route teardown. Reattach to the same send,
// never start a second create/send pair when home is mounted again.
export function resumeOpening(el, ta, ctx, lock) {
  const draft = chatDraft();
  if (draft.pending) {
    lock();
    draft.pending.restore = echo(ta, draft.pending);
    draft.pending.active = { el, ta, ctx };
  }
  if (draft.delivered) {
    const link = ta.ownerDocument.createElement('a');
    link.className = 'lk';
    link.href = '#/session/' + encodeURIComponent(draft.delivered.sid);
    link.textContent = tr('继续刚才的对话') + ' · ' + draft.delivered.label.slice(0, 80);
    link.onclick = () => { delete draft.delivered; };
    ta.closest('[data-home-box]').before(link);
  }
}

export function opening(el, ta, text, upload, ctx) {
  const draft = chatDraft();
  const generation = authGeneration();
  const pending = { active: { el, ta, ctx }, label: [text, ...(upload?.files || []).map(file => file.name)].filter(Boolean).join(' · ') };
  draft.pending = pending;
  delete draft.delivered;
  pending.restore = echo(ta, pending);
  if (pending.restore) ta.value = '';
  draft.text = '';
  function current() {
    const { ta, ctx } = pending.active;
    return generation === authGeneration() && !ctx.signal?.aborted && ta.isConnected !== false ? pending.active : null;
  }
  return {
    sid: draft.retry || '',
    current,
    fail(sid) {
      if (sid) draft.retry = sid;
      const active = current();
      delete draft.pending;
      draft.text = [text, active?.ta.value ?? draft.text].filter(Boolean).join('\n\n');
      if (!active || !pending.restore) return;
      pending.restore();
      active.ta.value = draft.text;
      active.ta.focus();
      active.ta.dispatchEvent(new active.ta.ownerDocument.defaultView.Event('input'));
    },
    finish(sid, requestId) {
      if (generation !== authGeneration()) return;
      const active = current();
      const dest = chatDraft(sid);
      dest.next = pending.restore ? active?.ta.value ?? draft.text : '';
      dest.message = upload ? null : { text, requestId: requestId || '', at: Date.now() };
      for (const key of Object.keys(draft)) delete draft[key];
      if (!active) draft.delivered = { sid, label: pending.label };
      else if (!pending.restore && active.ta.value.trim() === text) active.ta.value = '';
    },
  };
}
