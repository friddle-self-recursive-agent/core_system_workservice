import { chip } from '../render/chips.js';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { bindDesignLinks } from '../render/design-links.js';
import { bindDesignPreview, designPreviewHtml } from './design-preview.js';

const pageSize = 12;

export function designSection() {
  return `<details class="workspace-surface of-panel of-design" open>
    <summary>${esc(tr('设计文档'))}<small data-of-design-path></small></summary>
    <div data-of-design aria-busy="true">${esc(tr('读取中…'))}</div>
  </details>`;
}

export async function showDesign(host, api, ref, current) {
  const body = host.querySelector('[data-of-design]');
  const path = host.querySelector('[data-of-design-path]');
  let facet;
  try {
    facet = await api.schemeDesignFacet(ref.kind, ref.name, ref.scope || 'global');
  } catch { /* The editor and original remain usable if the design service is offline. */ }
  if (!current() || !body.isConnected) return;
  body.removeAttribute('aria-busy');
  const specific = facet?.data?.object?.designDoc;
  const doc = specific?.content ? specific : facet?.data?.design?.designDoc;
  if (!doc?.content) {
    body.innerHTML = designPreviewHtml(null) +
      `<button type="button" class="btn btn-ghost sm">${esc(tr('重试'))}</button>`;
    body.querySelector('button').onclick = () => {
      body.textContent = tr('读取中…');
      body.setAttribute('aria-busy', 'true');
      void showDesign(host, api, ref, current);
    };
    return;
  }
  path.textContent = [specific?.content ? '' : tr('通用设计说明'), doc.path].filter(Boolean).join(' · ');
  path.title = path.textContent;
  body.innerHTML = designPreviewHtml(doc, { showPath: false });
  bindDesignLinks(body, doc.repo, doc.path);
  bindDesignPreview(body);
}

// Keep line numbers independent of viewport wrapping. Full text and copy always
// use the original string, including indentation, comments and the final newline.
function linesOf(source) {
  const lines = source.split(/\r?\n/);
  if (!lines.at(-1)) lines.pop();
  return lines;
}

export function sourceSection(source, scheme) {
  const lines = linesOf(source);
  const total = Math.ceil(lines.length / pageSize);
  const title = esc(tr(scheme ? 'Scheme 原文' : '查看原文'));
  const options = Array.from({ length: total }, (_, i) =>
    `<option value="${i}">${i + 1} / ${total}</option>`).join('');
  return `<details class="workspace-surface of-panel of-original">
    <summary>${title}<small>${esc(tr('共 ') + lines.length + tr(' 行'))}</small></summary>
    <div class="of-tools">
      ${total > 1 ? `<div data-of-pager hidden>
        <button type="button" class="btn btn-ghost sm" data-of-prev disabled>${esc(tr('上一页'))}</button>
        <select aria-label="${esc(tr('跳转到页'))}">${options}</select>
        <button type="button" class="btn btn-ghost sm" data-of-next>${esc(tr('下一页'))}</button>
      </div><button type="button" class="btn btn-ghost sm" data-of-full>${esc(tr('分页查看'))}</button>` : ''}
      <button type="button" class="btn btn-ghost sm" data-of-copy>${esc(tr('复制原文'))}</button>
    </div>
    <pre tabindex="0" aria-label="${title}"><code>${esc(source)}</code></pre>
  </details>`;
}

export function bindSource(host, source) {
  const copy = host.querySelector('[data-of-copy]');
  let reset;
  copy.onclick = async () => {
    try {
      await navigator.clipboard.writeText(source);
      copy.textContent = tr('复制成功');
    } catch { copy.textContent = tr('复制失败'); }
    clearTimeout(reset);
    reset = setTimeout(() => { copy.textContent = tr('复制原文'); }, 1500);
  };
  const pager = host.querySelector('[data-of-pager]');
  if (!pager) return;
  const lines = linesOf(source);
  const prev = pager.querySelector('[data-of-prev]');
  const next = pager.querySelector('[data-of-next]');
  const select = pager.querySelector('select');
  const full = host.querySelector('[data-of-full]');
  const pre = host.querySelector('pre');
  function paint(page) {
    const start = page * pageSize;
    select.value = String(page);
    prev.disabled = page === 0;
    next.disabled = start + pageSize >= lines.length;
    full.textContent = pager.hidden ? tr('分页查看') : tr('查看全文');
    pre.querySelector('code').textContent = pager.hidden ? source : lines.slice(start, start + pageSize).join('\n');
  }
  prev.onclick = () => paint(Number(select.value) - 1);
  next.onclick = () => paint(Number(select.value) + 1);
  select.onchange = () => paint(Number(select.value));
  full.onclick = () => {
    pager.hidden = !pager.hidden;
    paint(Number(select.value));
  };
}

// A single row for empty records. Keep non-empty records and their actions inline.
export function recordSection(title, count, body, { empty, chain = false } = {}) {
  return `<section class="of-record"${chain ? ' data-obj-chain-panel' : ''}>
    <h3>${esc(title)}${count ? `<small>${esc(count)}</small>` : ''}</h3>
    <div class="of-record-body">${empty ? `<span class="faint">${esc(empty)}</span>` : body}</div>
  </section>`;
}

export function managedObjectStatusHtml(runtime) {
  const label = {
    active: '运行对象已加载',
    pending: '运行对象待加载',
    invalid: '运行对象声明无效',
    unavailable: '运行对象暂不可用',
  }[runtime?.state];
  if (!label) return '';
  const rev = runtime.resourceVersion ? ' · r' + runtime.resourceVersion : '';
  return '<div class="doc-meta-row" role="status">' +
    chip(tr(label) + rev, runtime.state === 'active' ? 'ok' : 'warn') + '</div>';
}
