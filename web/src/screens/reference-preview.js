import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { createDialog, showDialog } from '../library/dialog.js';
import { objRoute } from '../render/chips.js';
import { loadYaml, splitFrontmatter } from '../render/md.js';
import { designDocRoute, withDesignOrigin } from './design-navigation.js';
import { bindDesignPreview, designPreviewHtml } from './design-preview.js';

// Keep the repository distinct from the file path, even for cross-repository refs.
export function referenceTarget(value, repo, filters = null) {
  const raw = String(value || '').trim().split('#')[0].replace(/^(core|self):\/\//, '$1/');
  if (!raw || /[\\:?%\x00-\x1f]/.test(raw)) return null;
  const parts = raw.split('/');
  if (parts.some(p => !p || p === '.' || p === '..' || p === '.git')) return null;
  if (raw.endsWith('.md')) {
    const explicit = parts[0] === 'DesignDoc';
    if (explicit) parts.shift();
    const named = explicit || (parts.length > 1 && [repo, 'core', 'self', 'cored-builtin'].includes(parts[0]));
    const source = named ? parts.shift() : repo;
    const path = parts.join('/');
    if (!source || !path || !/^[\w.-]+$/.test(source)) return null;
    return { kind: 'DesignDoc', scope: source, name: path, key: 'DesignDoc/' + source + '/' + path,
      route: withDesignOrigin(designDocRoute({ repo: source, path }), filters) };
  }
  if (parts.length < 3 || parts[0] === 'DesignDoc' || !/^[A-Z][A-Za-z0-9]*$/.test(parts[0]) || /\s/.test(raw)) return null;
  const kind = parts.shift(), name = parts.pop(), scope = parts.join('/');
  return { kind, scope, name, key: raw, route: objRoute(kind, scope, name) };
}

export function referenceLink(target, note = '') {
  const label = target.name.split('/').at(-1);
  return `<a class="document-ref" href="#/${esc(target.route)}" title="${esc(target.key)}" data-preview-ref="${esc(target.key)}" aria-haspopup="dialog"><span>${esc(label)}</span>${note ? `<small>${esc(note)}</small>` : ''}</a>`;
}

function displayTitle(target, data) {
  const { fm, body } = splitFrontmatter(data.content);
  const tree = loadYaml(fm || (target.kind === 'DesignDoc' ? '' : data.content));
  const heading = /^#\s+(.+)$/m.exec(body)?.[1];
  return [data.title, tree?.metadata?.title, tree?.spec?.title, tree?.title, heading, target.name.split('/').at(-1)]
    .find(value => typeof value === 'string' && value.trim()).trim();
}

async function showPreview(anchor, load) {
  const target = referenceTarget(anchor.dataset.previewRef);
  if (!target) return;
  const dialog = createDialog({
    wide: true, title: anchor.querySelector('span').textContent,
    headerActions: `<a class="btn btn-chip sm" data-ref-detail href="${esc(anchor.getAttribute('href'))}">${esc(tr('查看详情'))}</a>
      <button type="button" class="btn btn-ghost sm" data-ref-close>${esc(tr('关闭'))}</button>`,
    body: `<div class="small faint ref-address">${esc(target.key)}</div><div data-ref-content role="status">${esc(tr('读取中…'))}</div>`,
  });
  dialog.classList.add('reference-preview');
  const close = await showDialog(dialog, { initialFocus: '[data-ref-close]' });
  if (!close) return;
  dialog.querySelector('[data-ref-close]').onclick = close;
  dialog.querySelector('[data-ref-detail]').onclick = event => { if (!event.metaKey && !event.ctrlKey) close(); };
  const doc = await load(target);
  if (!dialog.isConnected) return;
  const body = dialog.querySelector('[data-ref-content]');
  if (!doc) {
    body.textContent = tr('无法预览此引用，请在详情页检查地址或读取权限。');
    return;
  }
  dialog.querySelector('.modal-title').textContent = doc.title;
  const markdown = target.kind === 'DesignDoc' || splitFrontmatter(doc.content).fm;
  if (markdown) {
    body.innerHTML = designPreviewHtml(doc, { showPath: false, reader: true });
    const h1 = body.querySelector('article > h1:first-child');
    if (h1?.nextElementSibling && h1.textContent.trim() === doc.title) h1.remove();
    bindDesignPreview(body);
  } else {
    body.innerHTML = '<pre tabindex="0">' + esc(doc.content) + '</pre>';
  }
}

// Requests are shared only within this view. Bound title reads so a long
// document cannot start a request per reference at the same instant.
export function bindReferencePreviews(host, ctx) {
  if (!host) return;
  const cache = new Map();
  const load = target => {
    if (!cache.has(target.key)) {
      cache.set(target.key, (async () => {
        try {
          const result = target.kind === 'DesignDoc'
            ? await ctx.api.designDoc(target.scope, target.name, ctx.signal)
            : await ctx.api.object(target.kind, target.scope, target.name, { signal: ctx.signal });
          if (!result?.ok || typeof result.data?.content !== 'string' || !result.data.content.trim()) return null;
          return { title: displayTitle(target, result.data), content: result.data.content };
        } catch { return null; }
      })());
    }
    return cache.get(target.key);
  };
  const links = [...host.querySelectorAll('a[data-preview-ref]')];
  for (const a of links) {
    a.onclick = event => {
      if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button > 0) return;
      event.preventDefault();
      event.stopPropagation();
      void showPreview(a, load);
    };
  }
  async function readTitles() {
    while (links.length && !ctx.signal?.aborted) {
      const a = links.shift();
      const target = referenceTarget(a.dataset.previewRef);
      if (!target || !a.isConnected) continue;
      const doc = await load(target);
      if (doc && a.isConnected && !ctx.signal?.aborted) a.querySelector('span').textContent = doc.title;
    }
  }
  return Promise.all(Array.from({ length: Math.min(links.length, 4) }, readTitles));
}
