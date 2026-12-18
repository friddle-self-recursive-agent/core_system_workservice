import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { loadYaml, renderMarkdown, splitFrontmatter } from '../render/md.js';

export function designPreviewHtml(doc, { showPath = true, reader = false } = {}) {
  if (!doc?.content) return '<p class="small faint">' + esc(tr('设计文档暂不可读')) + '</p>';
  const { body, fm } = splitFrontmatter(doc.content);
  const isRule = reader && (doc.docType || loadYaml(fm)?.docType) === 'Rule';
  const label = [doc.readOnly || doc.source === 'builtin' ? tr('随 cored 发布 · 只读') : '',
    [doc.repo, doc.path].filter(Boolean).join('/')].filter(Boolean).join(' · ');
  return '<article class="run-config-document' + (reader ? ' design-doc-prose markdown-body' : '') +
    (isRule ? ' design-rule-doc' : '') + '">' +
    (showPath && label ? '<div class="run-config-path">' + esc(label) + '</div>' : '') +
    renderMarkdown(body, undefined, { codeBlocks: true }) + '</article>';
}

async function copyCode(source) {
  try {
    await navigator.clipboard.writeText(source.textContent);
    return true;
  } catch {
    const selection = window.getSelection();
    if (!selection) return false;
    const savedRanges = Array.from({ length: selection.rangeCount }, (_, i) => selection.getRangeAt(i));
    const range = document.createRange();
    range.selectNodeContents(source);
    selection.removeAllRanges();
    selection.addRange(range);
    try {
      return document.execCommand('copy');
    } catch {
      return false;
    } finally {
      selection.removeAllRanges();
      for (const saved of savedRanges) selection.addRange(saved);
    }
  }
}

export function bindDesignPreview(host, selector = '.run-config-document .md-code-block') {
  host.querySelectorAll(selector).forEach((block) => {
    const wrap = block.querySelector('.md-code-wrap');
    const copy = block.querySelector('.md-code-copy');
    const source = block.querySelector('pre code');
    if (!wrap || !copy || !source) return;
    wrap.setAttribute('aria-pressed', String(block.classList.contains('wrap')));
    wrap.addEventListener('click', () => wrap.setAttribute('aria-pressed', String(block.classList.toggle('wrap'))));
    let reset;
    copy.addEventListener('click', async () => {
      copy.textContent = await copyCode(source) ? tr('复制成功') : tr('复制失败');
      clearTimeout(reset);
      reset = setTimeout(() => { copy.textContent = tr('复制'); }, 1250);
    });
  });
}
