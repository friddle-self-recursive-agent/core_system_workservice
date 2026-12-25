import { esc, trunc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { nodeKey, formatClock } from './chat-nodes.js';

/** 工具行（D5/D6/D7）：details 五态 data-state + 专名标题|已调用 X + 关键参数摘要 + meta 计数
 * + 状态词（运行中 shimmer/失败+退出码徽标/已结束）+ 展开体（meta.lines 行号预览+args+结果）。 */
export function toolHtml(n) {
  const st = n.state || 'ok';
  const clock = formatClock(n.time);
  let stateHtml = '';
  if (st === 'running') stateHtml = '<span class="chat-tool-run">' + esc(tr('运行中')) + '</span>';
  else if (st === 'error') {
    stateHtml = '<span class="chat-tool-err">' + esc(tr('失败')) + '</span>';
    const code = Number(n.meta && n.meta.exitCode);
    if (n.meta && Number.isFinite(code) && code !== 0) {
      stateHtml += '<span class="chat-tool-exit">' + esc(tr('退出码 {code}').replace('{code}', String(n.meta.exitCode))) + '</span>';
    } else if (n.meta && typeof n.meta.signal === 'string' && n.meta.signal) {
      stateHtml += '<span class="chat-tool-exit">' + esc(tr('信号 {signal}').replace('{signal}', n.meta.signal)) + '</span>';
    }
  } else if (st === 'stopped') stateHtml = '<span class="chat-tool-stop">' + esc(tr('已结束')) + '</span>';
  const head = '<summary><span class="ex-chev" aria-hidden="true">▸</span>' +
    (n.title
      ? '<span class="chat-tool-title">' + esc(n.title) + '</span>'
      : '<span class="chat-tool-verb">' + esc(tr('已调用')) + '</span> <span class="chat-tool-name">' + esc(n.name) + '</span>') +
    (n.summary ? '<span class="chat-tool-arg">' + esc(n.summary) + '</span>' : '') +
    (n.metaLine ? '<span class="chat-tool-metaline">' + esc(n.metaLine) + '</span>' : '') +
    ' ' + stateHtml + '</summary>';
  const linesPrev = (n.meta && Array.isArray(n.meta.lines) && n.meta.lines.length)
    ? '<div class="chat-tool-lines">' + n.meta.lines.slice(0, 24).map((l) =>
      '<span class="chat-tool-ln">' + esc(String((l && l.number) != null ? l.number : '')) + '</span>' +
      '<span class="chat-tool-lt">' + esc(String((l && l.text) != null ? l.text : '')) + '</span>').join('') + '</div>'
    : '';
  const errLine = (n.error && (n.error.name || n.error.code))
    ? '\n' + tr('失败原因：') + [n.error.name, n.error.code].filter(Boolean).join('/')
    : '';
  const detail = linesPrev +
    '<div class="chat-tool-io">' + esc(trunc(String(n.args || ''), 800)) +
    (n.result ? '\n' + tr('──── 结果 ────') + '\n' + esc(trunc(String(n.result), 1200)) : '') +
    esc(errLine) + '</div>';
  return '<details class="chat-fold chat-tool" data-node="' + esc(nodeKey(n)) + '" data-state="' + esc(st) + '"' + (clock ? ' title="' + esc(clock) + '"' : '') + '>' +
    head + '<div class="ex-body">' + detail + '</div></details>';
}

/* ---------- R-UX-11 §3 工具行同因聚合（D8） ---------- */

/** 可折叠工具行判据（纯函数）：kind=tool 且 state=ok（成功工具才收——失败/运行中恒单列）。 */
export function isFoldableTool(n) {
  return !!(n && n.kind === 'tool' && (n.state || 'ok') === 'ok');
}

/** 连续成功工具行分组（纯函数）：相邻连续段聚合；返回 [{aggregate, items}]。 */
export function groupToolRuns(nodes) {
  const list = Array.isArray(nodes) ? nodes : [];
  const out = [];
  let cur = null;
  for (const n of list) {
    if (isFoldableTool(n)) {
      if (!cur || cur.items[0].turn !== n.turn) { cur = { aggregate: true, items: [] }; out.push(cur); }
      cur.items.push(n);
    } else {
      cur = null;
      out.push({ aggregate: false, items: [n] });
    }
  }
  return out;
}

/** 首条调用标识这一组，流式追加结果时保持用户的开合选择。 */
export function toolRunGroupHtml(group) {
  const items = group?.items || [];
  if (items.length < 2) return '';
  const counts = new Map();
  for (const item of items) {
    const name = item.title || item.name || tr('工具');
    counts.set(name, (counts.get(name) || 0) + 1);
  }
  const labels = [...counts].sort((a, b) => b[1] - a[1]).map(([name, count]) => count > 1 ? name + ' ×' + count : name);
  const preview = labels.slice(0, 4).join(' · ') + (labels.length > 4 ? ' …' : '');
  return '<details class="chat-fold chat-tool-agg" data-agg="toolrun" data-tools="calls-' + esc(nodeKey(items[0])) + '">' +
    '<summary><span class="chat-tool-count">' + esc(tr('{n} 次工具调用').replace('{n}', String(items.length))) + '</span>' +
    '<span class="chat-tool-preview">' + esc(preview) + '</span>' +
    '<svg class="chat-tool-chevron" viewBox="0 0 16 16" width="14" height="14" aria-hidden="true">' +
    '<path d="m4 6 4 4 4-4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" fill="none"/></svg></summary>' +
    '<div class="chat-tool-items">' + items.map(toolHtml).join('') + '</div></details>';
}
