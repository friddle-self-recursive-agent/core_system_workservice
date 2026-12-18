import { t as tr } from '../core/i18n.js';

// One in-memory handoff. Never store chat drafts in browser storage.
let draft;
export function takeOpeningDraft(sid) {
  if (!sid || sid !== draft?.sid) return '';
  const value = draft.value;
  draft = undefined;
  return value;
}

const retry = new WeakMap();
export function opening(ta, text) {
  const box = ta.closest?.('[data-home-box]');
  const view = box?.ownerDocument.createElement('section');
  if (view) {
    view.className = 'home-opening';
    view.innerHTML = '<div class="home-echo" dir="auto"></div><div role="status"></div>';
    view.firstElementChild.textContent = text;
    view.lastElementChild.textContent = tr('初始化中…');
    box.before(view);
    box.parentElement.classList.add('home-initializing');
    ta.value = '';
    ta.style.height = '';
    ta.focus();
  }
  return {
    sid: retry.get(ta) || '',
    fail(sid) {
      if (sid) retry.set(ta, sid);
      if (!view) return;
      // Preserve both the failed message and any text composed while waiting.
      ta.value = text + (ta.value ? '\n\n' + ta.value : '');
      view.remove();
      box.parentElement?.classList.remove('home-initializing');
      ta.focus();
    },
    finish(sid) {
      retry.delete(ta);
      if (view) draft = { sid, value: ta.value };
      else if (ta.value.trim() === text) ta.value = '';
    },
  };
}
