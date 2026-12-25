import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { createDialog, showDialog } from '../library/dialog.js';

// Limit suggestions to links rendered in the current document. A partial
// long name can suggest a file, but never grants access to its contents.
export function relatedDocuments(links, repo, path, intent) {
  const targets = new Map();
  const words = intent.toLowerCase().match(/[a-z][a-z0-9_-]*/g) || [];
  function mentioned(name) {
    const label = name.trim().toLowerCase();
    if (label.length < 2 || label.length > 64) return false;
    if (!/^[a-z][a-z0-9_-]*$/.test(label)) return intent.toLowerCase().includes(label);
    if (words.includes(label)) return true;
    // Tolerate up to two missing letters in long, explicitly linked names.
    return words.some(word => {
      if (word.length < 6 || word.length >= label.length || label.length - word.length > 2) return false;
      let index = 0;
      for (const char of label) if (char === word[index]) index++;
      return index === word.length;
    });
  }
  for (const link of links) {
    const href = link.getAttribute('href') || '';
    if (!href.startsWith('#/')) {
      try {
        if (new URL(href,location.href).origin !== location.origin) continue;
      } catch { continue; }
    }
    const match = /#\/designdoc\/([^/?#]+)\/([^?#]+)$/.exec(href.split('?')[0]);
    if (!match) continue;
    try {
      if (decodeURIComponent(match[1]) !== repo) continue;
      const name = decodeURIComponent(match[2]);
      if (name === path || !validDocumentPath(name)) continue;
      const label = link.textContent.replace(/↗\s*$/, '').trim();
      if (intent.includes(name) || mentioned(label)) targets.set(name, label || name);
    } catch { /* Ignore a malformed Markdown link. */ }
  }
  return [...targets].map(([path, label]) => ({path, label}));
}

// Dependency closure candidates: the links named in the intent plus every
// document the server reports as pointing at this one (impact view). A changed
// document is usually referenced by dependants that have to stay consistent.
export function mergeRelatedCandidates(links, impact, repo, path, intent) {
  const out = relatedDocuments(links, repo, path, intent);
  const seen = new Set([path, ...out.map(c => c.path)]);
  for (const row of impact?.documents || []) {
    const name = row?.path;
    if (!validDocumentPath(name) || seen.has(name)) continue;
    seen.add(name);
    out.push({ path: name, label: name });
  }
  return out;
}

export function validDocumentPath(path) {
  return typeof path === 'string' && path.endsWith('.md') && !/[\\\r\n\0]/.test(path) &&
    !path.split('/').some(k => ['', '.', '..', '.git'].includes(k));
}

export async function chooseDocuments(files) {
  const dialog = createDialog({
    title: tr('一起修改关联文档？'),
    body: '<p>' + esc(tr('勾选的文档将与当前原文一起发送，保存前可逐份对比。')) + '</p>' +
      files.map(({path,label}, i) => '<label class="dc-candidate"><input type="checkbox" checked value="' + i + '">' +
        '<span>' + esc(label) + '<small>' + esc(path) + '</small></span></label>').join(''),
    footer: '<button type="button" class="btn btn-ghost" data-cancel>' + esc(tr('取消')) + '</button>' +
      '<button type="button" class="btn btn-secondary" data-current>' + esc(tr('仅当前文档')) + '</button>' +
      '<button type="button" class="btn btn-primary" data-link>' + esc(tr('关联并发送')) + '</button>',
  });
  let picked = null, finish;
  const result = new Promise(resolve => { finish = resolve; });
  const close = await showDialog(dialog,{ initialFocus:'[data-current]', onClose:() => finish(picked) });
  if (!close) return null;
  dialog.querySelector('[data-cancel]').onclick = close;
  dialog.querySelector('[data-current]').onclick = () => { picked = []; close(); };
  dialog.querySelector('[data-link]').onclick = () => {
    picked = Array.from(dialog.querySelectorAll('input:checked'), input => files[Number(input.value)].path);
    close();
  };
  return result;
}
