import { displayButton } from './workflow-display.js';
import { catalogLabel } from './workflow-catalog.js';
import { runActionsHtml } from './run-actions.js';
import { phaseLabel, runChatLink } from './run-identity.js';
/* workflow-runs-ui.js —— #154 运行记录一层 workflow tab + 真分页器（纯函数，node 直测）。
 * 从 workflows.js 拆出（R-ENG-7 #55 ≤800 行纪律）；形态：tab=名称+运行中徽标、「全部」恢复不过滤、
 * 分页器=上一页/下一页+计数形态+每页 25/50 可选。 */

import { esc, trunc, relAge } from '../core/format.js';
import { runDisplayTitle } from './run-title.js';
import { chip, chipGo, involvedRoute } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';
import { wfAttention, phChip, runChip, wfElapsed, isTerminalRun } from './workflow-parts.js';
import { humanDurationOf, attnHumanOf } from './issue125-ui.js';

/** merged runs → 去重 workflow 名单（稳定排序）。 */
export function wfTabNames(merged) {
  return Array.from(new Set((Array.isArray(merged) ? merged : [])
    .map((r) => String((r && (r.workflow || r.name)) || ''))
    .filter(Boolean))).sort();
}

/** 一层 workflow tab HTML（纯函数）：首项「全部」+ 各 workflow（运行中计数徽标）。 */
/** 左栏 workflow 清单（2026-12-01 用户令「运行记录中左右：左是 workflow，右是 run」）：
 * 竖排 rail——点条目=切换右侧 run 表（data-wf-tab 沿用既有委托，零新事件通路）。 */
export function wfTabsHtml(names, filter, runningOf, countOf, titleOf = name => name) {
  const run = typeof runningOf === 'function' ? runningOf : () => 0;
  const cnt = typeof countOf === 'function' ? countOf : () => 0;
  const item = (name, label, on) => {
    const r = name ? run(name) : 0;
    const c = cnt(name);
    return '<button type="button" role="tab" aria-selected="' + on + '" class="wf-rail-item' + (on ? ' on' : '') +
      '" data-wf-tab="' + esc(name) + '" data-wf-label="' + esc(label) + '">' +
      '<span class="wf-rail-name" title="' + esc(name || label) + '">' + esc(label) + (r ? ' <span class="chip warn tiny">' + tr('运行中 ') + r + '</span>' : '') + '</span>' +
      '<span class="wf-rail-count">' + c + '</span></button>';
  };
  const list = (Array.isArray(names) ? names : []);
  const rail = '<div class="wf-rail" role="tablist" aria-label="' + esc(tr('工作流清单')) + '">' +
    item('', tr('全部'), !filter) +
    list.map((n) => item(n, titleOf(n) || n, filter === n)).join('') + '</div>';
  return '<div class="wf-picker"><input type="search" class="inp" data-wf-find placeholder="' +
    esc(tr('按名称或标识查找')) + '" aria-label="' + esc(tr('搜索工作流')) + '">' + rail +
    '<div class="small faint" role="status" data-wf-no-match hidden>' + esc(tr('没有匹配的工作流')) + '</div></div>';
}

/** 真分页器 HTML（纯函数）：上一页/下一页 + 第 x/y 页·共 N 条 + 每页 25/50 可选。 */
export function wfPagerHtml(page, pages, total, size, filter) {
  const p = Math.max(1, Number(page) || 1);
  const pg = Math.max(1, Number(pages) || 1);
  const z = Number(size) || 25;
  return '<div class="wf-pager mt-2 d-flex gap-2 align-items-center flex-wrap">' +
    '<button type="button" class="btn btn-secondary sm" data-wf-page="prev"' + (p <= 1 ? ' disabled' : '') + '>' + esc(tr('上一页')) + '</button>' +
    '<button type="button" class="btn btn-secondary sm" data-wf-page="next"' + (p >= pg ? ' disabled' : '') + '>' + esc(tr('下一页')) + '</button>' +
    '<span class="small faint">' + esc(tr('第 ') + p + tr(' / ') + pg + tr(' 页 · 共 ') + (Number(total) || 0) + tr(' 条') +
      (filter ? tr('（已按 ') + filter + tr(' 过滤）') : '')) + '</span>' +
    '<label class="small faint d-flex align-items-center gap-1">' + esc(tr('每页')) + '<select class="inp kx-height-26px py-0 w-auto" data-wf-size >' +
    [25, 50].map((v) => '<option value="' + v + '"' + (z === v ? ' selected' : '') + '>' + v + '</option>').join('') +
    '</select></label></div>';
}

/** 分页切片（纯函数）：page 越界收敛至末页；返回 {rows, page, pages}。 */
export function wfPageSlice(rows, page, size) {
  const all = Array.isArray(rows) ? rows : [];
  const pages = Math.max(1, Math.ceil(all.length / (Number(size) || 25)));
  const p = Math.min(pages, Math.max(1, Number(page) || 1));
  const start = (p - 1) * (Number(size) || 25);
  return { rows: all.slice(start, start + (Number(size) || 25)), page: p, pages };
}

/** 分页/过滤态 → URL 查询串形态（默认态=空串，深链可回放）。 */
export function wfRunsQuery(filter, page, size) {
  const qp = new URLSearchParams();
  if (filter) qp.set('wf', String(filter));
  if ((Number(page) || 1) > 1) qp.set('page', String(Number(page)));
  if (Number(size) !== 25 && size) qp.set('size', String(size));
  const q = qp.toString();
  return q ? '?' + q : '';
}

/** #244 失败行证据（纯函数）：原因人话 + 可展开的结构化派发证据（connector/op/params/
 * 原始 HTTP 错误）。data-nogo=点展开不触发整行跳转；空证据=只显示原因，不编造。 */
export function wfFailureHtml(r) {
  const reason = String((r && r.failureReason) || '');
  const evidence = String((r && r.failureEvidence) || '');
  if (!reason && !evidence) return '';
  const phase = String((r && r.failurePhase) || '');
  const head = reason
    ? '<div class="small wf-fail-reason">' + esc(tr('失败原因：') + (phase ? phase + ' · ' : '') + reason) + '</div>'
    : '';
  const ev = evidence
    ? '<details class="wf-fail-ev" data-wf-fail-evidence="1" data-nogo="1">' +
      '<summary class="small">' + esc(tr('失败证据')) + '</summary>' +
      '<pre class="small mono kx-white-space-pre-wrap kx-word-break-break-all kx-margin-4px-0-0 kx-max-height-220px kx-overflow-auto">' +
      esc(evidence) + '</pre></details>'
    : '';
  return '<div class="wf-fail">' + head + ev + '</div>';
}

/** #154 运行行 HTML（纯函数）：attention 行内语义色标注 + 行尾原因人话一句（不独立横幅）。 */
export function wfRunRowHtml(r, workflowLabel) {
  const wf = String((r && (r.workflow || r.name)) || '');
  const no = r && (r.run != null ? r.run : (r.no != null ? r.no : ''));
  if (!wf && (no == null || no === '')) return '';
  const started = r && (r.startedAt || r.at || r.ts);
  const invChips = runChatLink(r) || String((r && r.involved) || '').split(',').map((x) => x.trim()).filter(Boolean).slice(0, 3).map((x) => {
    const rt = involvedRoute(x);
    const chars=Array.from(x);
    const label=chars.length>32 ? '…'+chars.slice(-31).join('') : x;
    const tag=rt ? chipGo(label, rt, 'mute', true, tr('去对象工作台') + ' · ' + x)
      : chip(label, 'mute', true, 'title="' + esc(x) + '"');
    // Isolate the readable text from the right-to-left overflow container.
    return tag.slice(0,tag.indexOf('>')+1)+'<bdi dir="ltr">'+esc(label)+'</bdi></span>';
  }).join(' ');
  const go = wf && no != null && no !== '' ? 'wf/' + encodeURIComponent(wf) + '/r/' + encodeURIComponent(String(no)) : '';
  const attn = wfAttention(r) && Array.isArray(r.attentionReasons) ? r.attentionReasons.map(attnHumanOf).join('；') : '';
  /* #339 任务名列主文案（title 在=任务名，wf+#run 降级小字；缺席=workflow@target 回退；
   * 带 data-run-title 锚——右键重命名全屏可用）。 */
  const titleCell = r && String(r.title || '').trim()
    ? '<div data-run-title="1" data-run="' + esc(String(no)) + '" title="' + esc(tr('右键可重命名')) + '">' + esc(String(r.title)) + '</div>' +
      '<div class="small faint mono">' + esc((catalogLabel(r.catalog) || workflowLabel || wf) + ' #' + String(no)) + '</div>'
    : '<div title="' + esc(runDisplayTitle(r) || wf) + '">' + esc(workflowLabel || wf || runDisplayTitle(r) || '—') + '</div>';
  return '<tr' + (attn ? ' class="wf-attn clickable" title="' + esc(attn) + '"' : '') + (go ? ' data-go="' + esc(go) + '" ' : '') + '>' +
    '<td class="mono small">#' + esc(String(no != null && no !== '' ? no : '—')) + '</td>' +
    '<td class="small">' + (go ? '<a class="wf-run-link" href="#/' + esc(go) + '">' + titleCell + '</a>' : titleCell) +
    (r.description ? '<div class="wf-description small faint">' + esc(r.description) + '</div>' : '') +
    '<div class="small faint">'+esc([r.scope,r.system!==r.scope?r.system:'',r.type,r.triggerSeq?'#'+r.triggerSeq:''].filter(Boolean).join(' · '))+'</div>' + runActionsHtml(r) + '</td>' +
    '<td>' + runChip(r) +
    /* proposal judge-run-visibility：仅判定行徽标（judgeOnly 证据随服务端行投影；仅判定的
     * 事件父运行在收起态默认隐藏——本徽标只在「显示仅判定运行」展开态出现）。 */
    (r && r.judgeOnly ? ' ' + chip(tr('仅判定'), 'mute') : '') + '</td>' +
    '<td data-label="' + esc(tr('耗时')) + '" class="small mono' + (wfAttention(r) ? ' wf-attn-txt' : '') + '">' + esc(humanDurationOf(r && (r.totalElapsed || r.elapsed)) || wfElapsed(r, { durationOnly: true })) + '</td>' +
    '<td title="' + esc(r?.phase || '') + '">' + (r?.phase ? chip(phaseLabel(r.phase), 'mute') : phChip('')) + '</td>' +
    '<td data-label="' + esc(tr('开始')) + '" class="small mono">' + esc(relAge(started) || (started ? String(started).slice(0, 16) : '—')) + '</td>' +
    '<td class="small"><div class="wf-run-related"><div class="wf-run-refs">' +
    (invChips || '<span class="faint">—</span>') + '</div><div class="wf-run-tools">' +
    (go ? '<a class="btn btn-ghost sm" data-nogo="1" href="#/' + esc(go) + '?tab=acceptance">' + esc(tr('验收报告')) + '</a>' : '') +
    (no ? displayButton('run', no, true) : '') +
    /* 2026-12-02 用户令「运行时也可以删除」：单条删除入口收在「涉及」列尾（不新增列——
     * 新增列会把 8 列挤成竖排）。终态才给；在途=灰色留白，与后端 409 同源判据。 */
    (no != null && no !== '' && isTerminalRun(r && (r.status || r.state || r.phase))
      ? ' <button type="button" class="btn btn-ghost sm kx-padding-0-6px kx-line-height-1-4" data-wf-run-del="' + esc(String(no)) + '" data-nogo="1"' +
        '  title="' + esc(tr('删除这条运行记录（不可恢复；事件账本不动）')) +
        '" aria-label="' + esc(tr('删除这条运行记录')) + '">✕</button>'
      : ' <span class="faint small" title="' + esc(tr('在途 run 不能删——等它收敛或失败')) + '">—</span>') +
    '</div></div>' +
    (attn ? '<div class="small faint">' + esc(trunc(attn, 60)) + '</div>' : '') +
    wfFailureHtml(r) + '</td></tr>';
}

/** workflow 维度运行中计数（纯函数）：tab 徽标用。 */
export function wfRunningCount(merged, name) {
  return (Array.isArray(merged) ? merged : []).filter((r) =>
    String((r && (r.workflow || r.name)) || '') === String(name) && (r.activeExecution ?? ((r.status || r.state) === 'running' ||
      ((r.status || r.state) === 'suspended' && ['agent-cli','connectops','inner-agent'].includes(r.suspendWhy))))).length;
}
