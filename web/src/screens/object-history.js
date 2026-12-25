import { esc, relAge } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { chip } from '../render/chips.js';

export function docHistoryRowsHtml(rows) {
  if (!Array.isArray(rows) || !rows.length) return '<p class="small faint">' + esc(tr('暂无历史记录')) + '</p>';
  return rows.slice(0, 40).map(({ rev, at, appliedAt, fieldManager, bytes }) => {
    const time = at || appliedAt || '';
    return '<div class="mini-row"><div class="mr-main"><div><b class="mono">r' + esc(rev ?? '?') + '</b> ' +
      chip(fieldManager || '—', 'mute') + ' ' + chip(bytes == null ? '—' : bytes + ' B', 'mute') + '</div>' +
      (time ? '<time class="mr-sub small faint" datetime="' + esc(time) + '">' + esc(relAge(time)) + '</time>' : '') +
      '</div><button type="button" class="btn btn-ghost sm" data-rev-peek="' + esc(rev) + '">' +
      esc(tr('查看快照')) + '</button></div>';
  }).join('');
}

export function bindObjectHistory(el, ctx, ref) {
  const history = el.querySelector('[data-object-history]');
  if (!history || !ctx.api.docHistory || !ctx.api.revContent) return;
  const list = history.querySelector('[data-object-history-list]');
  const preview = history.querySelector('[data-object-history-preview]');
  let active = 0;
  history.addEventListener('toggle', async () => {
    if (!history.open || list.children.length) return;
    list.textContent = tr('读取中…');
    const result = await ctx.api.docHistory(ref.kind, ref.scope, ref.name);
    if (!history.isConnected || ctx.signal?.aborted) return;
    list.innerHTML = result?.ok ? docHistoryRowsHtml(result.data?.history || result.data?.rows) :
      '<p class="small faint">' + esc(tr('版本记录暂不可读')) + '</p>';
  });
  list.addEventListener('click', async (event) => {
    const button = event.target.closest('[data-rev-peek]');
    if (!button) return;
    const revision = button.dataset.revPeek;
    const request = ++active;
    preview.textContent = tr('读取中…');
    const result = await ctx.api.revContent(ref.kind, ref.scope, ref.name, revision);
    if (request !== active || !history.isConnected || ctx.signal?.aborted) return;
    preview.innerHTML = result?.ok
      ? '<pre class="mono md-raw-pre" aria-label="r' + esc(revision) + '">' + esc(result.data?.content || '') + '</pre>'
      : '<p class="small faint">' + esc(tr('版本快照暂不可读')) + '</p>';
  });
}
