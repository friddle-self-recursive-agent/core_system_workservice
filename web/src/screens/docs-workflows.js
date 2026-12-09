/* docs-workflows.js —— 文档库「工作流」维（#312 用户双点第二项）。
 *
 * 用户原话：「文档库的分类/类型过滤没有 workflow 入口，想看有哪些核心的 workflow 无处可看
 * （workflow 是 kind 非 docType，天然不在文档列表）。而 /v1/workflows 明明有 13 个在册。」
 *
 * 于是文档库加第二维 tab：文档（默认，#311 四维过滤不动）| 工作流——列在册 workflows
 * （名称/最新 run/状态/最近终态时间），点击下钻 #/wf/<name>；核心 workflow 置顶标记。
 *
 * 零 DOM、零网络：行投影/排序/HTML 全是纯函数，node 直测走这里；数据面 ctx.api.workflows()
 * 由 misc.js docsScreen 接线（快照缓存 + 现读重绘，失败=诚实空态不装成功）。
 */

import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';

/** 核心 workflows（置顶标记，按此序排；issue #312 点名四面）。 */
export const CORE_DOCS_WORKFLOWS = Object.freeze([
  'core-system-developer-loop',
  'builtin-devops-core',
  'gh-issue-trigger',
  'workflow-session-analysis',
]);

/** 维 tab 词形：文档=默认（#311 四维过滤原样）；workflows=工作流维。 */
export function docsViewTabsHtml(view) {
  const cur = view === 'workflows' ? 'workflows' : 'docs';
  const tab = (v, label) => '<span class="fchip' + (cur === v ? ' on' : '') + '" data-docs-view="' + v + '">' + esc(label) + '</span>';
  return '<div class="docs-filter-row" data-docs-view-row>' +
    '<span class="small faint docs-filter-label">' + esc(tr('维度')) + '</span>' +
    tab('docs', tr('文档')) + tab('workflows', tr('工作流')) + '</div>';
}

/** /v1/workflows 响应 → 行投影（纯函数）：{name,run,phase,status,startedAt,core}；坏响应=空数组。
 * 兼容三层词形：裸数组 / {workflows:[]} / api.request 包装 {ok,data:{workflows:[]}}。 */
export function docsWorkflowRows(res) {
  let list = res;
  if (res && !Array.isArray(res) && Array.isArray(res.workflows)) list = res.workflows;
  else if (res && res.data && Array.isArray(res.data.workflows)) list = res.data.workflows;
  else if (Array.isArray(res && res.data)) list = res.data;
  if (!Array.isArray(list)) return [];
  const out = [];
  for (const w of list) {
    const name = String((w && w.name) || '').trim();
    if (!name) continue;
    const latest = (w && w.latest) || null;
    out.push({
      name,
      run: latest && latest.run != null ? Number(latest.run) : null,
      phase: String((latest && latest.phase) || ''),
      status: String((latest && latest.status) || ''),
      startedAt: String((latest && latest.startedAt) || ''),
      core: CORE_DOCS_WORKFLOWS.indexOf(name) >= 0,
    });
  }
  return out;
}

/** 排序：核心 workflow 置顶（CORE_DOCS_WORKFLOWS 声明序），其余按名称字母序。 */
export function sortDocsWorkflowRows(rows) {
  const list = Array.isArray(rows) ? rows.slice() : [];
  return list.sort((a, b) => {
    const ia = CORE_DOCS_WORKFLOWS.indexOf(a.name), ib = CORE_DOCS_WORKFLOWS.indexOf(b.name);
    const ca = ia < 0 ? CORE_DOCS_WORKFLOWS.length : ia;
    const cb = ib < 0 ? CORE_DOCS_WORKFLOWS.length : ib;
    return ca - cb || (a.name < b.name ? -1 : a.name > b.name ? 1 : 0);
  });
}

/** 状态 chip 词形：converged=acc、suspended/running=warn、failed/error=esc、其余=mute。 */
export function workflowStatusChip(status) {
  const s = String(status || '').toLowerCase();
  const tone = s === 'converged' || s === 'completed' ? 'acc'
    : s === 'failed' || s === 'error' ? 'esc'
      : s ? 'warn' : 'mute';
  return '<span class="chip ' + tone + ' tiny">' + esc(s || tr('无 run')) + '</span>';
}

/** 工作流清单 HTML：每行名称/最新 run/状态/startedAt，整行 data-go 下钻 #/wf/<name>。
 * 空态诚实二分：res 缺席=现读中/读失败；rows 空=真无在册 workflow。 */
export function docsWorkflowListHtml(rows, opts) {
  const list = sortDocsWorkflowRows(rows);
  const loaded = !!(opts && opts.loaded);
  if (!list.length) {
    return '<div class="small faint" data-docs-wf-empty>' + (loaded
      ? esc(tr('在册 workflow 为空——scheme 未登记任何 workflow。'))
      : esc(tr('在册 workflows 现读中（或读失败）——重试看「重读」按钮。'))) + '</div>';
  }
  const coreCount = list.filter((r) => r.core).length;
  const body = list.map((r) => {
    const runNo = r.run != null ? '#' + r.run : '—';
    const phase = r.phase || '—';
    const at = r.startedAt ? String(r.startedAt).replace('T', ' ').slice(0, 19) : '—';
    const core = r.core ? ' <span class="chip acc tiny" data-docs-wf-core title="' + esc(tr('核心 workflow（置顶）')) + '">' + esc(tr('核心')) + '</span>' : '';
    return '<div class="mini-row click" data-docs-wf="' + esc(r.name) + '" data-go="wf/' + esc(r.name) + '" style="cursor:pointer">' +
      '<div class="mr-main"><div><b>' + esc(r.name) + '</b>' + core + '</div>' +
      '<div class="mr-sub small mono">' + esc(tr('最新 run ')) + esc(runNo) + ' · ' + esc(phase) + ' · ' + esc(at) + '</div></div>' +
      '<span class="ws-chip">' + workflowStatusChip(r.status) + '</span></div>';
  }).join('');
  return '<div data-docs-wf-list>' +
    '<div class="small faint" style="padding:2px 14px">' + esc(tr('在册 ')) + list.length + esc(tr(' 个 workflow（核心置顶 ')) + coreCount + esc(tr(' 个）——点行下钻 #/wf/')) + '<name>。</div>' +
    body + '</div>';
}
