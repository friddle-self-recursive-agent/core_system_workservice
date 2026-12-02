/* workflows.js —— 四屏路由入口（列表/详情/运行/render）。共享 helper 迁往 ./workflow-parts.js 原样 re-export；detailScreen 按源码锚测试契约留在本文件。 */
import { esc, trunc, relAge } from '../core/format.js';
import { chip, chipGo, kv, emptyBox, screenHead, involvedRoute } from '../render/chips.js';
import { confirmModal, toast, htmlModal } from './modal.js';
import { t as tr } from '../core/i18n.js';
import { loadYaml, dumpYaml } from '../render/md.js';
import { deleteNameMatches, refreshSnapshotOf } from './objects.js';
import { workflowStudioHtml, bindWorkflowStudio } from './workflow-config.js';
import { openDocChat } from './doc-chat.js';
import { w6RunRoute } from './router.js';
import { runStatusWord, isApprovalGate, suspendDiagHtml } from './run-identity.js';
import {
  wfAnchorOfRoute, wfClock, wfElapsed, wfAttention, phaseGraphHtml, templatesSectionHtml,
  RUN_CLS, REG_CLS, PH_CLS, isTerminalRun, runChip, phChip, wfDesignRoute,
  WF_ALIASES, SESSION_MATCH_WINDOW_MS, wfApiRows, wfApiRuns, wfApiTasks, wfTaskIndex,
  wfTaskKey, wfSessionAnchor, wfRealSession, wfHeadlessChip, wfSessionChip, wfNodeStats,
  wfNodeGraphHtml, bindWfNodeGraph, wfExecState, wfFlowNodesHtml, wfRunNodesHtml,
  wfTasksHtml, wfRunsHtml, wfEditChips, wfRunSpecNodes, wfNodesByPhase,
  wfNodeHistoryLinks, wfNodeDrawerHtml, wfRunNodesGraphHtml, wfNodeLLMPanelHtml, wfTriggerPanelHtml, wfReportSessionHtml,
} from './workflow-parts.js';
import { wfNodeDeclaredRefs } from './llmpanel-node.js';
import { llmPanelHtml, bindLLMPanel } from './llmpanel.js';
import { humanDurationOf, sortRunsDesc, filterRunsOf, wfTitleMetaHtml } from './issue125-ui.js';
import { wfDrawerPick, wfDrawerClick, wfServiceSpawnAnchor } from './workflow-drawer.js';
import { runCanvasModel, runCanvasHtml, bindRunCanvas } from './run-canvas.js';
import { copyLinkBtn } from '../core/trace.js';
const hashOf = () => (typeof location !== 'undefined' ? location.hash : '');
import { wfEnabledOf, wfDeleteGuardOf, wfActiveRunsOf, wfApplyPayloadOf } from './workflow-manage.js';
import { runGrantedInLedger } from './approvals.js';
import { wfTabNames, wfTabsHtml, wfPagerHtml, wfPageSlice, wfRunsQuery, wfRunRowHtml, wfRunningCount } from './workflow-runs-ui.js';
// 原导出面原样保留（main.js / events.js / 既有测试均从本文件 import）。
export {
  wfAnchorOfRoute, wfClock, wfElapsed, wfAttention, phaseGraphHtml, templatesSectionHtml,
  wfTaskKey, wfSessionAnchor, wfRealSession, wfHeadlessChip,
  wfNodeGraphHtml, wfExecState, wfFlowNodesHtml, wfRunNodesHtml,
} from './workflow-parts.js';
/** 列表三区（§19.3）：在册注册表（GET /v1/workflows 现读）∪ 运行记录（GET /v1/workflows/runs
 * 现读+快照 runs 聚合并显去重）∪ 模板三卡。快照不带 workflows 键=旧假空态根因——此处全部走活体面。 */
function listScreen(el, ctx) {
  const qp = new URLSearchParams((hashOf().split('?')[1]) || '');
  const state = { rows: [], attention: [], filter: qp.get('wf') || '', q: '', err: '', page: Math.max(1, Number(qp.get('page')) || 1), size: Number(qp.get('size')) === 50 ? 50 : 25 };
  const snapRuns = ctx.store.runs().slice(0, 8); // 快照聚合 recent（并显去重——缺键=空数组不装假）
  const paintRuns = () => {
    const slot = el.querySelector('[data-wf-runs]');
    if (!slot) return;
    const seen = new Set();
    const merged = [];
    for (const r of state.rows.concat(snapRuns)) {
      const k = String((r && (r.workflow || r.name)) || '') + '#' + String(r && (r.run != null ? r.run : (r.no != null ? r.no : '')));
      if (seen.has(k)) continue;
      seen.add(k);
      merged.push(r);
    }
    const wfNames = wfTabNames(merged);
    const runningOf = (name) => wfRunningCount(merged, name);
    const all = sortRunsDesc(filterRunsOf(merged, state.filter, state.q));
    const sliced = wfPageSlice(all, state.page, state.size);
    state.page = sliced.page;
    const pages = sliced.pages;
    const shown = sliced.rows;
    const syncUrl = () => {
      if (typeof history === 'undefined' || !history.replaceState) return;
      history.replaceState(null, '', hashOf().split('?')[0] + wfRunsQuery(state.filter, state.page, state.size));
    };
    const pager = wfPagerHtml(state.page, pages, all.length, state.size, state.filter);
    // 2026-12-01 用户令「运行记录中左右：左是 workflow，右是 run」——左 rail + 右表（R-UX-11 主轴双栏）。
    const countOf = (n) => (n ? all.filter((r) => String((r && (r.workflow || r.name)) || '') === String(n)).length : all.length);
    slot.innerHTML = '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('运行记录')) + '</span></div><div class="card-b">' +
      '<div class="wf-runs-split" style="display:flex;gap:12px;align-items:flex-start">' +
      '<div class="wf-runs-side" style="flex:0 0 210px;min-width:170px">' + wfTabsHtml(wfNames, state.filter, runningOf, countOf) + '</div>' +
      '<div class="wf-runs-main" style="flex:1 1 auto;min-width:0;overflow-x:auto">' +
      '<div style="margin:0 0 6px;display:flex;gap:8px;align-items:center;flex-wrap:wrap">' +
      chip(all.length + tr(' 条运行记录'), 'mute') +
      '<input class="inp" data-wf-q value="' + esc(state.q) + '" placeholder="' + esc(tr('搜索运行：工作流 / 对象 / 状态')) +
      '" aria-label="' + esc(tr('搜索运行')) + '" style="max-width:260px;height:28px" />' +
      (state.filter ? chipGo(tr('清除过滤：') + state.filter, 'workflows', 'warn', true, tr('清除过滤并回全表')) : '') +
      '</div>' +
      (state.err ? '<div class="small faint" style="margin-bottom:6px">' + esc(tr('运行记录暂不可读（')) + esc(state.err) + esc(tr('）——下表仅概览行。')) + '</div>' : '') +
      (shown.length
        ? '<table class="tbl"><thead><tr><th>#</th><th>' + esc(tr('工作流')) + '</th><th>' + esc(tr('相位')) + '</th><th>' + esc(tr('状态')) + '</th><th>' + esc(tr('开始')) + '</th><th>' + esc(tr('耗时')) + '</th><th>' + esc(tr('涉及')) + '</th><th></th></tr></thead><tbody>' +
          shown.map(wfRunRowHtml).join('') + '</tbody></table>' +
          '<div class="small faint" style="margin-top:6px">' + esc(tr('点一行看这次执行的详情；涉及的对象可点开查看。异常行橙色标注+原因随行显示。')) + '</div>'
        : '<div class="small faint">' + esc(state.filter ? tr('该 workflow 窗口内暂无运行行。') : tr('暂无运行记录。'))) +
      pager +
      '</div></div></div></div>';
    syncUrl();
    slot.querySelectorAll('[data-wf-tab]').forEach((b) => b.addEventListener('click', () => {
      state.filter = String(b.dataset.wfTab || '');
      state.page = 1;
      paintRuns();
    }));
    slot.querySelectorAll('[data-wf-page]').forEach((b) => b.addEventListener('click', () => {
      state.page = Math.min(pages, Math.max(1, b.dataset.wfPage === 'next' ? state.page + 1 : state.page - 1));
      paintRuns();
    }));
    const sizeSel = slot.querySelector('[data-wf-size]');
    if (sizeSel) sizeSel.addEventListener('change', () => {
      state.size = Number(sizeSel.value) || 25;
      state.page = 1;
      paintRuns();
    });
  };
  el.innerHTML = '<div class="view-inner">' +
    screenHead(tr('工作流'), tr('系统怎么干活：可复用的工作流程、每次执行记录、常用模板'),
      chipGo(tr('设计文档'), wfDesignRoute(), 'mute', true, tr('workflow.md §9b'))) +
    '<h2 class="sec-title">' + esc(tr('在册工作流')) + ' ' +
      '<button class="btn btn-primary sm" data-wf-create style="margin-left:8px">' + esc(tr('新建 workflow')) + '</button>' +
      '</h2>' +
    '<div data-wf-reg><div class="card"><div class="card-h"><span class="h-title">' + esc(tr('工作流清单')) + '</span></div><div class="card-b"><div class="small faint">' + esc(tr('正在读取注册表…')) + '</div></div></div></div>' +
    '<h2 class="sec-title" style="margin-top:18px">' + esc(tr('运行记录')) + '</h2>' +
    '<div data-wf-runs><div class="card"><div class="card-h"><span class="h-title">' + esc(tr('运行记录')) + '</span></div><div class="card-b"><div class="small faint">' + esc(tr('正在读取运行记录…')) + '</div></div></div></div>' +
    '<h2 class="sec-title" style="margin-top:18px">' + esc(tr('模板')) + '</h2>' +
    templatesSectionHtml(ctx) +
    '</div>';
  // 运行搜索（委托：重绘后输入控件仍在——保持焦点与光标位置，不打断连续输入）。
  el.addEventListener('input', (ev) => {
    const n = ev && ev.target;
    if (!n || typeof n.getAttribute !== 'function' || n.getAttribute('data-wf-q') === null) return;
    state.q = String(n.value || '');
    paintRuns();
    const again = el.querySelector('[data-wf-q]');
    if (again && typeof again.focus === 'function') {
      again.focus();
      if (typeof again.setSelectionRange === 'function') again.setSelectionRange(state.q.length, state.q.length);
    }
  });
  paintRuns();
  /* 注册表现读（活体面——不再读快照 workflows 键） */
  (async () => {
    const stamp = typeof location !== 'undefined' ? location.hash : '';
    const slot = el.querySelector('[data-wf-reg]');
    const r = await ctx.api.workflows();
    if (!slot || !slot.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
    if (!r.ok) {
      slot.innerHTML = '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('工作流清单')) + '</span></div><div class="card-b"><div class="small faint">' + esc(tr('工作流清单暂不可读（')) + esc(String(r.error || r.status)) + esc(tr('），请刷新重试。')) + '</div></div></div>';
      return;
    }
    const data = r.data && typeof r.data === 'object' ? r.data : {};
    const allRows = Array.isArray(data.workflows) ? data.workflows : [];
    /* 2026-12-02 用户令「删掉 sybran 开头的 workflow」实证：清单里混进了只在 run/service
     * 历史里出现过的名字（specSource 空 + 无 objects），它们不是对象、删不掉也会误导。
     * 在册清单只列有定义的行；其余按「历史名」折叠成一行说明（不进表格）。 */
    const histOnly = (w) => {
      const src = String((w && w.specSource) || '');
      const objs = (w && w.objects) || [];
      return src === '' && (!Array.isArray(objs) || objs.length === 0);
    };
    const rows = allRows.filter((w) => !histOnly(w));
    const histNames = allRows.filter(histOnly).map((w) => String((w && w.name) || '')).filter(Boolean);
    if (!rows.length) {
      slot.innerHTML = '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('工作流清单')) + '</span></div><div class="card-b"><div class="small faint">' + esc(tr('暂无在册工作流。')) + '</div></div></div>';
      return;
    }
    slot.innerHTML = '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('工作流清单')) + '</span></div><div class="card-b" style="overflow-x:auto">' +
      chip(rows.length + tr(' 条在册'), 'acc') + ' ' +
      (histNames.length
        ? chip(tr('另有 ') + histNames.length + tr(' 个历史名（仅存在于运行记录）：'), 'warn') + ' ' +
          histNames.map((n) => '<button class="btn btn-ghost btn-danger sm" data-wf-hist-del="' + esc(n) +
            '" title="' + esc(tr('真删该名下的运行时历史（不可恢复）')) + '">' + esc(n) + ' ✕</button>').join(' ')
        : '') + ' ' +
      (data.scanCapped ? chip(tr('扫描截断（窗口内 ') + String(data.scanned != null ? data.scanned : '?') + tr(' 条）'), 'warn') : '') +
      '<table class="tbl" style="margin-top:8px"><thead><tr><th>' + esc(tr('名称')) + '</th><th>' + esc(tr('状态')) + '</th><th>' + esc(tr('连接')) + '</th><th>' + esc(tr('最近')) + '</th></tr></thead><tbody>' +
      rows.map((w) => {
        const name = String((w && w.name) || '');
        const ex = (w && w.execution) || {};
        const exState = String(ex.state || '');
        const connTxt = String(ex.connector || '') + (ex.connectorScope ? '/' + String(ex.connectorScope) : '');
        const connCell = connTxt
          ? chipGo(connTxt, 'connectors', 'mute', true, tr('连接层——查看绑定 connector'))
          : '<span class="faint">—</span>';
        const latest = w && w.latest;
        const latestTxt = typeof latest === 'string' ? latest : String((latest && (latest.summary || latest.note || latest.status || latest.state)) || '');
        // 2026-12-01 用户令「点应该是跳转详情页，不是过滤。过滤在下面进行过滤」：
        // 清单行整行=进 workflow 详情（data-go 统一委托）；过滤只由下方运行记录的 tab 承担。
        const detailRoute = name ? 'wf/' + encodeURIComponent(name) : '';
        return '<tr' + (detailRoute ? ' data-go="' + esc(detailRoute) + '" style="cursor:pointer"' : '') +
          ' title="' + esc(tr('点整行进 workflow 详情（运行记录里按 tab 过滤）')) + '">' +
          '<td class="mono small">' + (name ? '<span class="lk">' + esc(name) + '</span>' : '—') + '</td>' +
          '<td>' + chip(exState || '—', REG_CLS[exState.toLowerCase()] || 'mute') + '</td>' +
          '<td class="mono small">' + connCell + '</td>' +
          '<td class="small">' + esc(trunc(latestTxt || '—', 60)) + '</td>' +
          '</tr>';
      }).join('') + '</tbody></table></div></div>';
  })();
  /* 运行记录现读（GET /v1/workflows/runs 全窗口——失败=快照聚合行仍并显，不装假） */
  (async () => {
    const stamp = typeof location !== 'undefined' ? location.hash : '';
    const r = await ctx.api.workflowRuns();
    if (!el.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
    if (!r.ok) {
      state.err = String(r.error || r.status);
    } else {
      const data = r.data && typeof r.data === 'object' ? r.data : {};
      state.rows = Array.isArray(data.runs) ? data.runs : [];
      state.attention = Array.isArray(data.attention) ? data.attention : [];
    }
    paintRuns();
  })();
}
/** 详情：真实三源现读 → 定义卡 + 节点图 + 骨架节点 + 任务 + 运行/节点会话。 */
let wfDetailSeq = 0;
function detailScreen(el, ctx, name) {
  const stamp = '#' + (++wfDetailSeq);
  el.setAttribute('data-wf-detail-stamp', stamp);
  el.innerHTML = '<div class="view-inner">' +
    screenHead(tr('工作流'), String(name), chipGo(tr('← 工作流'), 'workflows', 'mute', false)) +
    '<div data-wf-detail><div class="small faint">' + esc(tr('工作流现读中…（定义/运行/任务）')) + '</div></div></div>';
  (async () => {
    const [wfsRes, runsRes, tasksRes] = await Promise.all([
      ctx.api.workflows(), ctx.api.workflowRuns(), ctx.api.tasks(),
    ]);
    if (!el.isConnected || el.getAttribute('data-wf-detail-stamp') !== stamp) return;
    const rows = wfApiRows(wfsRes);
    const runsAll = wfApiRuns(runsRes);
    const taskIdx = wfTaskIndex(wfApiTasks(tasksRes));
    const serverAliases = (wfsRes && wfsRes.ok && wfsRes.data && wfsRes.data.aliases) || {};
    // 引擎挂接态现读（/v1/workflows aggregate 投影 CORE_SYSTEM_CONNECTOPS_RUN=on）——
    // 执行面三值判定的门输入；缺席/on 之外=false（诚实降级，不冒充已挂接）。
    const engineOn = !!(wfsRes && wfsRes.ok && wfsRes.data && wfsRes.data.connectopsRun === true);
    const alias = serverAliases[String(name)] || WF_ALIASES[String(name)];
    let wf = rows.find((x) => String(x && x.name) === String(name));
    if (!wf && alias) wf = rows.find((x) => String(x && x.name) === String(alias));
    const usedName = wf ? String(wf.name) : String(alias || name);
    const runs = runsAll.filter((r) => String(r && r.workflow) === usedName || String(r && r.workflow) === String(name))
      .sort((a, b) => (Number(b.run) || 0) - (Number(a.run) || 0));
    let sessionRows = [];
    const taskIds = [...new Set(runs.map((r) => wfTaskKey(r.involved)).filter(Boolean))];
    if (taskIds.length && ctx.api.taskSessions) {
      try {
        const sr = await ctx.api.taskSessions(taskIds);
        if (sr && sr.ok && Array.isArray(sr.data && sr.data.items)) sessionRows = sr.data.items;
      } catch { /* 映射缺席=会话未记录，不编造 */ }
    }
    if (!el.isConnected || el.getAttribute('data-wf-detail-stamp') !== stamp) return;
    const detail = el.querySelector('[data-wf-detail]');
    if (!detail) return;
    if (!rows.length && !runs.length) {
      detail.innerHTML = emptyBox(tr('工作流面暂不可读'),
        tr('工作流程和执行记录都读不到——') + ' ' +
        chipGo(tr('重试'), 'wf/' + encodeURIComponent(String(name)), 'acc', true));
      return;
    }
    if (!wf) {
      const similar = rows.filter((x) => String(x.name || '').toLowerCase().includes(String(name).toLowerCase().split('-')[0]))
        .slice(0, 8);
      detail.innerHTML = emptyBox(tr('工作流不在册'), tr('暂无此工作流（可能已下线或名称有误）。')) +
        (similar.length ? '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('相近工作流')) + '</span></div><div class="card-b">' +
          similar.map((x) => chipGo(String(x.name), 'wf/' + encodeURIComponent(String(x.name)), 'mute', true)).join(' ') + '</div></div>' : '');
      return;
    }
    const latest = wf.latest || null;
    const exec = wf.execution || {};
    const execState = wfExecState(wf, engineOn); // 三值状态同源单点（头部/段落/空运行说明共用）
    // #114 生效态/可删性/在途 run（纯函数单点——头部开关与删除链同源）
    const enabled = wfEnabledOf(wf);
    const guard = wfDeleteGuardOf(wf);
    const activeRuns = wfActiveRunsOf(runs);
    const aliasNote = String(name) !== usedName
      ? chip(tr('名称兼容') + '：' + String(name) + ' → ' + usedName, 'mute') : '';
    // #114 头部操作条：启用/停用（草稿改 spec.enabled → Apply）+ YAML 声明（可编辑）+ 删除（guard 收口）。
    const toggleBtn = '<button type="button" class="btn btn-chip sm" data-wf-toggle enabled="' + (enabled ? '1' : '0') + '" title="' +
      esc(tr('切换生效态：草稿改 spec.enabled → 保存（版本变化报冲突）')) + '">' +
      esc(enabled ? tr('停用') : tr('启用')) + '</button>';
    const yamlBtn = (String(wf.rawYaml || '') || String(wf.specSource || '') === 'object')
      ? '<button type="button" class="btn btn-chip sm" data-wf-yaml-btn>' + esc(tr('YAML 声明')) + '</button>' : '';
    const delBtn = guard.deletable
      ? '<button type="button" class="btn btn-ghost btn-danger sm" data-wf-delete title="' +
        esc(tr('删除此 workflow（需输入对象名二次确认）')) + '">' + esc(tr('删除')) + '</button>'
      : '<span class="chip warn tiny" title="' + esc(guard.reason) + '">' +
        esc(guard.reason && guard.reason.indexOf(tr('历史名称')) === 0 ? tr('历史名称（只读）') : tr('内置核心工作流不可删除')) + '</span>';
    // 概览 kv（复用既有 kv 渲染）
    const kvRows = [
      [tr('来源'), chip(String(wf.specSource || '—'), wf.specSource === 'builtin' ? 'acc' : (wf.specSource === 'object' ? 'ok' : 'mute'))],
      [tr('执行面'), chip(execState.state, execState.state === 'bound' ? 'ok' : 'warn') +
        (execState.connector ? ' ' + chipGo(execState.connector, 'connectors', 'mute', true, tr('ConnectorOps')) : '')],
      [tr('骨架'), exec.skeleton ? chip(tr('在册'), 'ok') : chip(tr('缺席'), 'mute')], // 可选落地说明——不作绑定判据
      [tr('运行'), chip(tr('环内 ') + runs.length + ' / 累计 ' + String(wf.runsTotal != null ? wf.runsTotal : '—'), runs.length ? 'acc' : 'mute') +
        (wf.runs24h != null ? ' ' + chip('24h ' + String(wf.runs24h), 'mute') : '')],
      [tr('最新'), latest ? runChip(latest) + ' ' + chip('run #' + String(latest.run), 'mono') + ' ' + esc(relAge(latest.startedAt) || '') : '—'],
      [tr('生效'), wf.effective ? chip(String(wf.effective.scope || '') + ' · ' + (wf.effective.enabled ? tr('启用') : tr('停用')), wf.effective.enabled ? 'ok' : 'mute')
        : chip(enabled ? tr('启用') : tr('停用'), enabled ? 'ok' : 'mute')],
    ];
    const runsHtml = wfRunsHtml(runs, taskIdx, sessionRows);
    const tasksHtml = wfTasksHtml(runs, taskIdx, sessionRows);
    detail.innerHTML =
      '<div class="run-hero">' +
      '<div class="rh-title">' + esc(usedName) + '</div>' +
      wfTitleMetaHtml(wf, usedName, execState, aliasNote, runs) +
      '<div class="dh-actions" style="margin-top:10px">' + wfEditChips(wf, usedName) + ' ' +
      toggleBtn + ' ' + yamlBtn + ' ' + delBtn + '</div></div>' +
      '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('定义')) + '</span><span class="h-right">' +
      // R-UX-10 2026-11-28：YAML 声明=弹窗按需（人不主动看 scheme——fixed 卡退役为按钮）。
      (String(wf.rawYaml || '') ? '<button type="button" class="btn btn-chip sm" data-wf-yaml-btn2>' + esc(tr('YAML 声明')) + '</button>' : '') +
      '</span></div><div class="card-b">' + kv(kvRows) + '</div></div>' +
      '<h2 class="sec-title">' + esc(tr('流程步骤')) + '</h2><div class="card"><div class="card-h"><span class="h-title">' + esc(tr('流程步骤')) + '</span></div><div class="card-b">' + wfNodeGraphHtml(wf, runs) + '</div></div>' +
      '<h2 class="sec-title">' + esc(tr('执行用到的连接')) + '</h2><div class="card"><div class="card-h"><span class="h-title">' + esc(tr('执行用到的连接')) + '</span></div><div class="card-b">' + wfFlowNodesHtml(wf, execState) + '</div></div>' +
      // R-UX-10 二次收紧（2026-11-28）：配置详情表单（studio A–F 节+YAML 手改）默认不展示——
      // DOM 整体挂隐藏位，「配置详情」按钮点击移入弹窗（绑定随节点保留，关闭归位）。
      '<div data-wf-studio-holder style="display:none">' + workflowStudioHtml(wf, usedName) + '</div>' +
      (tasksHtml || (runs.length ? '<div class="small faint">' + esc(tr('运行未关联 Task 对象（触发源=Proposal/Template/其他——见运行 involved）。')) + '</div>' : '')) +
      (runsHtml || '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('运行记录')) + '</span></div><div class="card-b"><div class="small faint">' +
        esc(tr('该 workflow 暂无运行记录——')) + (execState.state === 'unbound' ? esc(execState.note) : '') +
        '</div></div></div>');
    bindWfNodeGraph(el, runs, taskIdx, usedName, sessionRows);
    const copyBtn = detail.querySelector('[data-wf-copy-link]');
    if (copyBtn) copyBtn.addEventListener('click', async () => {
      const base = (typeof location !== 'undefined' && location && location.origin) ? location.origin : '';
      const link = base + '#/wf/' + encodeURIComponent(String(copyBtn.getAttribute('data-wf-copy-link') || usedName));
      try {
        if (typeof navigator !== 'undefined' && navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
          await navigator.clipboard.writeText(link);
        } else {
          const ta = document.createElement('textarea');
          ta.value = link; document.body.appendChild(ta); ta.select();
          document.execCommand('copy'); ta.remove();
        }
        toast(tr('链接已复制'), 'accent');
      } catch { toast(tr('复制失败，请手动复制地址栏链接'), 'error'); }
    });
    bindWorkflowStudio(el, ctx, wf, usedName, () => detailScreen(el, ctx, usedName));
    // #114：YAML 声明=可编辑弹窗（rawYaml 原文 textarea → 保存=草稿落 Apply——rv 乐观锁；
    // 校验失败=后端显式报错原样回显，不落库不装成功）。校验权威=写路径 scheme 准入闸。
    const openYamlEditor = () => {
      const raw = String(wf.rawYaml || '');
      if (!raw) { toast(tr('此 workflow 无 YAML 原文（纯内置声明——先在配置详情或对话修改中落一份文档对象）'), 'error'); return; }
      const form = document.createElement('div');
      form.innerHTML = '<div style="display:grid;gap:8px">' +
        '<div class="small faint">' + esc(tr('声明原文可全量手改；保存按读到的版本 r') + String(Number(wf.primaryRv) || 0) +
        tr(' 提交——版本变化报冲突，不覆盖别人改动。')) + '</div>' +
        '<textarea class="inp mono" data-wf-yaml-edit rows="20" spellcheck="false" ' +
        'style="width:100%;font-size:12px;line-height:1.5;resize:vertical;white-space:pre">' + esc(raw) + '</textarea>' +
        '<div style="display:flex;gap:8px;align-items:center">' +
        '<button type="button" class="btn btn-primary sm" data-wf-yaml-save>' + esc(tr('保存')) + '</button>' +
        '<span class="small faint" data-wf-yaml-msg></span></div></div>';
      const msg = form.querySelector('[data-wf-yaml-msg]');
      form.querySelector('[data-wf-yaml-save]').addEventListener('click', async () => {
        const ta2 = form.querySelector('[data-wf-yaml-edit]');
        const text = ta2 ? ta2.value : '';
        msg.textContent = tr('正在保存…');
        const r = await ctx.api.apply(wfApplyPayloadOf(wf, usedName, text));
        if (!r.ok) {
          // 校验失败原样回显（scheme 准入闸 400 直达作者——不落库不装成功）
          msg.textContent = tr('保存失败：') + String(r.error || r.status) +
            (r.status === 409 ? tr('——版本冲突：请关闭弹窗重进现读最新版再改。') : '');
          return;
        }
        msg.textContent = tr('已生效（rv=') + String((r.data && r.data.rv) != null ? r.data.rv : '?') + tr('）。');
        await refreshSnapshotOf(ctx);
        toast(tr('YAML 声明已生效'), 'accent');
        detailScreen(el, ctx, usedName);
        const x = document.querySelector('.chat-modal [data-cc-modal-x]');
        if (x) x.click();
      });
      htmlModal({ title: tr('YAML 声明 · ') + usedName, wide: true, node: form });
    };
    el.querySelectorAll('[data-wf-yaml-btn], [data-wf-yaml-btn2]').forEach((b) => b.addEventListener('click', openYamlEditor));
    // #114：启用/停用开关（草稿改 spec.enabled → Apply——停用=引擎不受理新触发，在途 run 不受开关作用）。
    const toggleBtnEl = el.querySelector('[data-wf-toggle]');
    if (toggleBtnEl) toggleBtnEl.addEventListener('click', async () => {
      const toEnabled = toggleBtnEl.getAttribute('enabled') !== '1';
      const yes = await confirmModal({
        title: toEnabled ? tr('启用 workflow') : tr('停用 workflow'),
        confirmText: toEnabled ? tr('启用') : tr('停用'),
        body: esc(toEnabled
          ? tr('确认启用？草稿改 spec.enabled=true → 保存生效——引擎恢复受理新触发。')
          : tr('确认停用？草稿改 spec.enabled=false → 保存生效——停用后不再受理新触发（在途 run 不受开关作用，照常收尾）。')),
      });
      if (!yes) return;
      const raw = String(wf.rawYaml || '');
      if (!raw) { toast(tr('此 workflow 无 YAML 原文可改（纯内置声明）——请在配置详情或对话修改中落一份文档对象'), 'error'); return; }
      let text;
      try {
        const doc = loadYaml(raw);
        if (!doc || typeof doc !== 'object') throw new Error('empty');
        doc.spec = (doc.spec && typeof doc.spec === 'object') ? doc.spec : {};
        doc.spec.enabled = toEnabled;
        text = dumpYaml(doc);
        if (!text) throw new Error('dump');
      } catch {
        toast(tr('声明原文不可解析——开关未执行；请先在 YAML 声明弹窗手工改 spec.enabled'), 'error');
        return;
      }
      toggleBtnEl.disabled = true;
      toggleBtnEl.textContent = tr('保存中…');
      const r = await ctx.api.apply(wfApplyPayloadOf(wf, usedName, text));
      if (!r.ok) {
        toggleBtnEl.disabled = false;
        toggleBtnEl.textContent = toEnabled ? tr('启用') : tr('停用');
        toast(tr('保存失败：') + esc(String(r.error || r.status)), 'error');
        return;
      }
      await refreshSnapshotOf(ctx);
      toast(tr('已生效：') + (toEnabled ? tr('workflow 已启用') : tr('workflow 已停用')) + tr('（引擎下一拍按新生效态受理）'), 'accent');
      detailScreen(el, ctx, usedName);
    });
    // #114：删除（guard 收口：undeletable 显式不可删；在途 run 显式警告；对象名逐字二次确认 + expectRV）。
    const delBtnEl = el.querySelector('[data-wf-delete]');
    if (delBtnEl) delBtnEl.addEventListener('click', async () => {
      const scope = String(wf.primaryScope || wf.scope || 'global');
      const rv = Number(wf.primaryRv != null ? wf.primaryRv : (wf.resourceVersion || 0)) || 0;
      let typed = '';
      const confirmP = confirmModal({
        title: tr('删除 workflow'),
        confirmText: tr('删除'),
        danger: true,
        body: '<div style="line-height:1.7">' + esc(tr('将永久删除 Workflow/')) + '<b>' + esc(scope + '/' + usedName) + '</b>' +
          esc(tr('（含版本历史留痕）。此操作不可撤销；请输入对象名确认：')) + '</div>' +
          '<input class="inp mono" data-wf-del-input style="width:100%;margin-top:10px" placeholder="' + esc(usedName) + '" />' +
          (activeRuns.length
            ? '<div class="small" style="margin-top:10px;color:var(--ds-warning,#b45309)">' +
              esc(tr('警告：该 workflow 还有 ') + activeRuns.length + tr(' 条在途 run（suspended/running）——建议先停用并等待收尾，再删除。')) + '</div>'
            : ''),
      });
      const input = document.querySelector('.chat-modal [data-wf-del-input]');
      const okBtn = document.querySelector('.chat-modal [data-cc-modal-ok]');
      if (input && okBtn) {
        okBtn.disabled = true;
        input.addEventListener('input', () => { typed = input.value; okBtn.disabled = !deleteNameMatches(typed, usedName); });
        input.focus();
      }
      if (!await confirmP) return;
      if (!deleteNameMatches(typed, usedName)) { toast(tr('对象名未逐字匹配——删除未执行。'), 'error'); return; }
      delBtnEl.disabled = true;
      delBtnEl.textContent = tr('删除中…');
      const r = await ctx.api.deleteObject('Workflow', scope, usedName, rv,
        { fieldManager: 'console:workflow-delete', reasonRef: 'workflow-page-delete:' + usedName });
      if (!r.ok) {
        delBtnEl.disabled = false;
        delBtnEl.textContent = tr('删除');
        toast(tr('删除失败：') + esc(String(r.error || r.status)) +
          (Number(r.status) === 403 ? tr('（内置核心工作流不可删除）') : ''), 'error');
        return;
      }
      await refreshSnapshotOf(ctx);
      toast(tr('已删除 Workflow/') + esc(scope + '/' + usedName), 'accent');
      ctx.go('workflows');
    });
    // 配置详情=studio 移动式弹窗（手改最后手段——表单/YAML 手填都在弹窗内，默认不占页面）。
    const cfgBtn = el.querySelector('[data-wf-config-btn]');
    const studioHolder = el.querySelector('[data-wf-studio-holder]');
    if (cfgBtn && studioHolder) cfgBtn.addEventListener('click', () => {
      const studio = studioHolder.querySelector('[data-wf-studio]');
      if (!studio) { toast(tr('配置详情缺席（该 workflow 无可配置 studio）'), 'error'); return; }
      htmlModal({ title: tr('配置详情 · ') + usedName, wide: true, node: studio, holder: studioHolder });
    });
    // 对话修改=主通路（R-UX-10 二次裁决：不跳转——原地嵌入面板，rawYaml 为基准，Apply 走对象 rv 锁）。
    const chatBtn = el.querySelector('[data-wf-chatfix]');
    if (chatBtn) chatBtn.addEventListener('click', () => {
      openDocChat({
        title: tr('对话修改 · Workflow/') + usedName,
        refKey: 'obj|Workflow|' + String(wf.scope || 'global') + '|' + usedName,
        ref: { kind: 'Workflow', scope: String(wf.scope || 'global'), name: usedName, rv: Number(wf.resourceVersion) || 0 },
        current: String(wf.rawYaml || ''),
        ctx,
        onApplied: () => detailScreen(el, ctx, usedName),
      });
    });
  })().catch((e) => {
    if (!el.isConnected || el.getAttribute('data-wf-detail-stamp') !== stamp) return;
    const detail = el.querySelector('[data-wf-detail]');
    if (detail) detail.innerHTML = '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('运行详情')) + '</span></div><div class="card-b"><div class="small faint">' +
      esc(tr('工作流现读失败：') + String((e && e.message) || e)) + '</div></div></div>';
  });
}
/** 运行独立页（#/wf/:name/r/:n）——人视角布局：
 *  hero（名+run+状态+时间+审批动作锚）→ 真连线 stepper（视觉中心）→ 双栏（当前相位卡 | 事件时间线）。
 *  空态全部内联弱化（不裸句挂底）。 */
/** 区内 ref-chip 的 data-go 点击（runScreen 局部——不走全仓委托）。 */
/** 涉及锚→chip HTML（纯函数，零 DOM）。链接纪律（#142 假 tab 同族：不造不可达链接）：
 * ① 只有 objKinds（当前快照在册 kind）才造 obj 链接——Repository/Task 等引擎溯源伪锚不在册，造了必空；
 * ② 名字带 '#' 的锚（Repository/global/<repo>#<n>）是 run/issue 溯源词形，且 '#' 会截断 hash 路由——
 *    恒渲染纯文本 chip 不冒充可点；title 注明「溯源锚」。
 * 返回值恒为字符串（空 involved=''）。tr 可选（缺省原词）。 */
export function involvedRefsHtml(involved, objKinds, tr) {
  const t = tr || ((k) => k);
  return String(involved || '').split(',').map((x) => x.trim()).filter((x) => x.split('/').length >= 3)
    .map((x) => {
      const p2 = x.split('/');
      const linkable = objKinds && objKinds.has(p2[0]) && !x.includes('#');
      return linkable
        ? '<span class="ref-chip" data-go="obj/' + esc(p2[0]) + '/' + esc(p2[1]) + '/' + esc(p2[2]) + '">' + esc(x) + '</span>'
        : '<span class="ref-chip" title="' + esc(t('溯源锚（非在册对象，不可跳转）')) + '">' + esc(x) + '</span>';
    }).join(' ');
}
function bindDocLinks(scopeEl, ctx) {
  scopeEl.querySelectorAll('[data-go]').forEach((n) => {
    n.addEventListener('click', () => ctx.go(n.getAttribute('data-go')));
  });
}
function runScreen(el, ctx, name, no, exactRun) {
  const runs = ctx.store.runs().filter((r) => String(r && (r.workflow || r.name || '')) === String(name));
  const run = exactRun || runs.find((r) => String(r.run != null ? r.run : (r.no != null ? r.no : '')) === String(no));
  if (!run) {
    el.innerHTML = '<div class="view-inner">' +
      '<div class="run-hero"><div class="rh-top">' + chipGo(tr('← ' + String(name)), 'wf/' + encodeURIComponent(String(name)), 'mute', false) + '</div>' +
      '<div class="rh-title">' + esc(String(name)) + ' <span class="rh-run">#' + esc(String(no)) + '</span></div></div>' +
      emptyBox(tr('运行记录不在册'), tr('暂无此运行记录（可能已归档）。')) + '</div>';
    return;
  }
  let st = String(run.status || '');
  let stCls = st === 'suspended' ? 'warn' : (RUN_CLS[st] || 'mute');
  const startedAt = run.startedAt || run.at || run.ts;
  const gateWord = runStatusWord(run);
  /* #168 去审批带 run 一等锚：chip → approvals/<runNo>，审批屏解析 run 号选中本 run 卡（不落回同锚旧 run）。 */
  const runNo = String(run.run != null ? run.run : no);
  const approvalRoute = 'approvals/' + encodeURIComponent(runNo);
  /* 批闸（§19 R3——run 恢复唯一人工通路=对 Workflow 锚发布 ApprovalGranted/ApprovalRejected；
   * scope=run.owner||'global'；无闸锚词形不显示按钮=诚实）。 */
  const grantedInLedger = runGrantedInLedger(ctx.store, run), canGate = isApprovalGate(run) && !grantedInLedger;
  const gateAnchor = 'Workflow/' + String(run.owner || 'global') + '/' + String(run.workflow || name);
  el.innerHTML = '<div class="view-inner">' +
    /* hero */
    '<div class="run-hero">' +
    '<div class="rh-top">' + chipGo(tr('← ' + String(name)), 'wf/' + encodeURIComponent(String(name)), 'mute', false) + '</div>' +
    '<div class="rh-title">' + esc(String(name)) + ' <span class="rh-run">#' + esc(String(run.run != null ? run.run : no)) + '</span>' +
    chip(st || tr('未知'), stCls) + '</div>' +
    '<div class="rh-meta">' +
    (startedAt ? '<span>' + esc(tr('开始于')) + ' ' + esc(relAge(startedAt) || String(startedAt)) + '</span>' : '') +
    (run.error ? '<span class="rh-err">' + esc(trunc(String(run.error), 120)) + '</span>' : '') +
    (st === 'suspended' && (canGate || grantedInLedger) ? '<span class="ref-chip"' + (canGate ? ' data-go="' + esc(approvalRoute) + '"' : '') + '>' + esc(tr(canGate ? '去审批 →' : '已批准（ApprovalGranted 在账）——等待引擎续跑')) + '</span>' : '') +
    '</div>' +
    /* 2026-12-02 用户令「运行时也可以删除」：详情页单条删除（终态才给；在途只显示说明）。 */
    (isTerminalRun(run)
      ? '<div class="dh-actions" style="margin-top:10px">' +
        '<button class="btn btn-ghost btn-danger sm" data-wf-run-del="' + esc(String(run.run != null ? run.run : no)) + '" data-nogo="1">' +
        esc(tr('删除这条运行记录')) + '</button> ' +
        '<span class="small faint">' + esc(tr('真删运行时投影（不可恢复）；事件账本不动。')) + '</span></div>'
      : '') +
    (canGate
      ? '<div class="dh-actions" style="margin-top:10px">' +
        '<button class="btn btn-primary sm" data-gate-act="grant">' + esc(tr('批准继续')) + '</button> ' +
        '<button class="btn btn-ghost btn-danger sm" data-gate-act="reject">' + esc(tr('驳回终止')) + '</button> ' +
        '<span class="small faint mono">' + esc(tr('批闸锚：')) + esc(gateAnchor) + '</span></div>'
      : '') +
    '</div>' +
    /* #147 单画布工作台（默认）：节点+产物 chip+状态一画布，滚轮缩放/拖拽平移；
     * 列表视图兜底（无鼠标/aria）；#80 三层抽屉复用 wfNodeDrawerHtml 不改语义。 */
    '<div class="w5run-flowwrap" data-step-line></div>' +
    '<div class="w5run-triggerrow" data-run-trigger><div class="small faint">' + esc(tr('触发范围现读中…')) + '</div></div>' +
    '<div class="card" style="margin-bottom:16px"><div class="card-h"><span class="h-title">' + esc(tr('会话')) + '</span></div>' +
    '<div class="card-b" data-run-session>' + wfSessionChip(run.sessionId) + '</div></div>' +
    '<div class="card" style="margin-bottom:16px"><div class="card-h"><span class="h-title">' + esc(tr('节点会话')) + '</span></div>' +
    '<div class="card-b" data-run-node-sessions><div class="small faint">' + esc(tr('节点会话现读中…')) + '</div></div></div>' +
    /* 双栏：当前相位 | 事件时间线 */
    '<div class="run-cols">' +
    '<div class="run-col"><div class="panel-h">' + esc(tr('当前相位')) + '</div><div data-run-now></div></div>' +
    '<div class="run-col"><div class="panel-h">' + esc(tr('事件时间线')) + '</div><div data-run-tl></div></div>' +
    '</div>' +
    '<div class="foot-note">' + esc(tr('流程按声明阶段推进；' + gateWord + '。')) + '</div>' +
    '</div>';
  /* #147 画布渲染+三层抽屉（#80 节点对齐 spec.nodes：分组头=相位、组内=声明节点；
   * 声明缺席=run.phases 词链回退（零编造节点细节）。runs face 现读注水后重绘全序列。 */
  const sel = { key: '', pinned: false, nodes: [] };
  let wfDecl = null;       // 详情面 wf 行懒取（spec.phases/transitions 富声明兜底源）
  const lineEl = el.querySelector('[data-step-line]');
  const specNodes = () => wfRunSpecNodes(run, wfDecl);
  const declTransitions = () => {
    const s = wfDecl && wfDecl.spec;
    return (s && Array.isArray(s.transitions) && s.transitions)
      || (wfDecl && Array.isArray(wfDecl.transitions) ? wfDecl.transitions : []);
  };
  const paintLine = () => {
    sel.nodes = specNodes();
    const links = wfNodeHistoryLinks(run, wfNodesByPhase(sel.nodes));
    // #113：选中最先只跟随当前相位；一旦用户点选=pinned，重绘/现读刷新不再覆盖（抽屉真切换）。
    Object.assign(sel, wfDrawerPick(sel, sel.nodes, run));
    if (!sel.nodes.length) {
      // 声明与相位投影双缺席=只给状态行（不画空链不装图）
      lineEl.innerHTML = '<div class="small faint">' + esc(tr('该运行未声明节点链——只有当前状态：')) + ' ' +
        esc(String(run.phase || '—')) + '</div>';
      paintNow(); return;
    }
    const objects = ctx.store.objects();
    const model = runCanvasModel(run, sel.nodes, links, objects, { transitions: declTransitions() });
    lineEl.innerHTML = runCanvasHtml(model) +
      wfNodeDrawerHtml(run, sel.nodes.find((n) => n.key === sel.key) || sel.nodes[0], links, ctx.store.objects(),
        { events: ctx.store.events() }); // #152 类型化报告：审批判决/执行日志读同一事件账与 history 投影
    bindRunCanvas(lineEl.querySelector('[data-rc-root]'), ctx);
    el.querySelectorAll('[data-rn-node]').forEach((n) => {
      n.addEventListener('click', () => {
        Object.assign(sel, wfDrawerClick(sel, n.getAttribute('data-rn-node')));
        paintLine(); hydrateNodeLayers();
      });
    });
    paintNow(); hydrateNodeLayers();
  };

  /* 三层注水（②只读会话 ③日志——①文档锚已在抽屉静态渲染）：
   * transcript 走 chatFaces（宿主注入；缺席=诚实词形不冒充）；
   * 日志=窗口事件按 involved/type 过滤（事件缺席=空态，不造日志行）。 */
  const faces = (typeof window !== 'undefined' && window.__CC && window.__CC.chatFaces) || null;
  const hydrateNodeLayers = async () => {
    const node = sel.nodes.find((n) => n.key === sel.key);
    if (!node) return;
    const links = wfNodeHistoryLinks(run, wfNodesByPhase(sel.nodes));
    // #148 执行期锚现读：service 拉起投影按 run+node 取锚（转录可读）+宿主日志路径（缺席兜底）。
    // 读失败=锚缺席诚实空态，不冒充已拉起；history 锚（退出后回填）仍作次级来源。
    let spawnAnchor = { sid: '', logPath: '', status: '' };
    if (ctx.api.serviceSpawns) {
      try {
        spawnAnchor = wfServiceSpawnAnchor(await ctx.api.serviceSpawns(), run.run, node.key);
      } catch { /* service-spawns 面缺席/读失败=锚缺席，不冒充 */ }
    }
    const sid = spawnAnchor.sid || links.sessionOf.get(node.key) || (node.phase === run.phase ? String(run.sessionId || '') : '');
    const reportSess = el.querySelector('[data-rn-report-session="' + CSS.escape(node.key) + '"]'); if (reportSess) reportSess.innerHTML = wfReportSessionHtml(sid, spawnAnchor.logPath); // #152 报告面回填
    const sessBox = el.querySelector('[data-rn-sess="' + CSS.escape(node.key) + '"]'); if (sessBox) {
      if (/^session[-_]/i.test(sid) && faces && typeof faces.transcript === 'function') {
        sessBox.innerHTML = '<div class="small faint">' + esc(tr('会话转录现读中…')) + '</div>';
        try {
          const r = await faces.transcript(sid, 60);
          if (!sessBox.isConnected) return;
          const evs = (r && r.ok && r.data && Array.isArray(r.data.events)) ? r.data.events
            : ((r && r.status === 200 && r.data && Array.isArray(r.data.events)) ? r.data.events : []);
          // #148 执行中/已退出词形随拉起投影状态（执行中=最新行持续可读，退出=完整只读回放）。
          const stage = spawnAnchor.status === 'spawned' ? '<div class="small faint">' + esc(tr('执行中 · 实时转录')) + '</div>'
            : (spawnAnchor.status ? '<div class="small faint">' + esc(tr('会话已退出 · 完整只读')) + '</div>' : '');
          sessBox.innerHTML = evs.length
            ? '<div class="w5run-transcript" data-rn-transcript="' + esc(node.key) + '" data-rn-sid="' + esc(sid) + '">' +
              stage + evs.map((e) => '<div class="tl-row"><div class="tl-dot"></div><div class="tl-main"><b>' +
                esc(String(e.type || '')) + '</b><div class="mr-sub small mono">' + esc(trunc(String(e.involved || e.text || '—'), 56)) +
                '</div></div><div class="tl-time mono">' + esc(relAge(e.ts || e.at) || '') + '</div></div>').join('') +
              '<div class="small faint" style="margin-top:4px">' + esc(tr('只读摘录（最近 ') + evs.length + tr(' 行）——完整对话从会话锚进。')) + '</div></div>'
            : stage + '<div class="small faint">' + esc(tr('该会话暂无转录——不编造对话。')) + '</div>';
        } catch {
          if (sessBox.isConnected) sessBox.innerHTML = '<div class="small faint">' + esc(tr('会话转录读取失败，未记录。')) + '</div>';
        }
      } else if (spawnAnchor.logPath) {
        // #148 兜底：锚登记失败但宿主日志在场——显式示缺口与路径，不冒充「未拉起」。
        sessBox.innerHTML = '<div class="small faint">' +
          esc(tr('会话锚缺席（宿主日志 ') + spawnAnchor.logPath + tr('）。')) + '</div>';
      } else if (!/^session[-_]/i.test(sid)) {
        sessBox.innerHTML = '<div class="small faint">' + esc(tr('本节点未拉起会话（agent/service 节点执行时才记录）。')) + '</div>';
      }
    }
    const logsBox = el.querySelector('[data-rn-logs="' + CSS.escape(node.key) + '"]');
    if (logsBox) {
      const evs = ctx.store.events().filter((e) => {
        const hay = JSON.stringify([e.dedupKey, e.involved, e.type]);
        const key = String(node.key || ''); const ph = String(node.phase || '');
        // #113：按节点锚（key/相位）过滤，不再拿 workflow 全量事件冒充该节点日志；无命中=诚实空态。
        return (key && hay.includes(key)) || (ph && hay.includes(ph));
      }).slice(0, 10);
      logsBox.innerHTML = evs.length
        ? evs.map((e) => {
          const eid = e && (e.id != null ? e.id : (e.eventId != null ? e.eventId : ''));
          const goAttr = eid !== '' ? ' data-go="event/' + encodeURIComponent(String(eid)) + '" role="link" style="cursor:pointer"' : '';
          return '<div class="mini-row"' + goAttr + '><div class="mr-main"><b>' + esc(String(e.type || '')) + '</b>' +
            '<div class="mr-sub small mono">' + esc(trunc(String(e.involved || '—'), 56)) + '</div></div>' +
            '<span class="small faint">' + esc(relAge(e.ts) || '') + '</span></div>';
        }).join('')
        : '<div class="small faint">' + esc(tr('窗口内无该节点日志。')) + '</div>';
    }
    // #201 透明面板注水：run 载荷 llmSnapshots（缺席=「旧代 run 未留快照」显式注记）。
    const llmBox = el.querySelector('[data-rn-llm="' + CSS.escape(node.key) + '"]');
    if (llmBox) {
      const declared = (() => {
        try { return JSON.parse(llmBox.getAttribute('data-rn-declared') || '[]'); } catch { return []; }
      })();
      const snaps = (Array.isArray(run.llmSnapshots) ? run.llmSnapshots : [])
        .filter((s) => s && (String(s.node || '') === node.key ||
          (node.name && String(s.node || '') === String(node.name))));
      const body = llmBox.querySelector('[data-rn-llm-body]');
      if (body) {
        body.innerHTML = llmPanelHtml(snaps, { declaredRefs: declared });
        bindLLMPanel(body, snaps, { declaredRefs: declared });
      }
    }
  };

  /* 触发收敛卡（spec.triggers——详情 wf 行懒取后回填；缺席=诚实空态） */
  const paintTrigger = () => {
    const box = el.querySelector('[data-run-trigger]');
    if (box) box.innerHTML = wfTriggerPanelHtml(wfDecl || {});
  };

  /* 当前相位卡+事件时间线 */
  const nowEl = el.querySelector('[data-run-now]');
  const tlEl = el.querySelector('[data-run-tl]');
  const paintNow = () => {
    const node = sel.nodes.find((n) => n.key === sel.key);
    const ph = node ? node.phase : (String(run.phase || '') || tr('单节点'));
    const isCur = ph === run.phase;
    const involved = String(run.involved || '');
    const objKinds = new Set(((ctx && ctx.store && ctx.store.objects()) || []).map((o) => o && o.kind));
    const refs = involvedRefsHtml(involved, objKinds, tr);
    nowEl.innerHTML =
      '<div class="now-ph">' + esc(ph) + (isCur ? chip(gateWord || st || tr('进行中'), stCls) : '') + '</div>' +
      '<div class="small faint">' + esc(isCur
        ? (isTerminalRun(st) ? tr('该相位已收束——单次运行结束') : tr('进行中——状态实时刷新'))
        : tr('历史相位——按运行轨迹回放')) + '</div>' +
      (refs ? '<div class="now-refs">' + esc(tr('涉及')) + '：' + refs + '</div>' : '') +
      (isCur && st === 'suspended' ? '<div class="now-act">' + (grantedInLedger
        ? '<span class="small faint">' + esc(tr('已批准（ApprovalGranted 在账）——不再显示待审批动作，等待引擎续跑。')) + '</span>'
        : (canGate ? '<span class="ref-chip" data-go="' + esc(approvalRoute) + '">' + esc(tr('去处理这条审批')) + '</span>'
          : suspendDiagHtml(run))) + '</div>' : '');
    bindDocLinks(nowEl, ctx);
  };
  const paintTl = () => {
    /* F-04：时间线=history 运行轨迹（真实迁移行含时刻）；静态 transitions 不再当事件时间线展示
     *（轨迹缺席=不画不编造）。下方仍为归档窗口事件链。 */
    const trans = Array.isArray(run.history) ? run.history.filter(Boolean) : [];
    const transHtml = trans.length
      ? '<div class="small faint" style="margin-bottom:6px">' + esc(tr('阶段推进记录：')) + '</div><div class="tl" style="margin-bottom:10px">' +
        trans.slice(0, 20).map((x) => {
          const at = String((x && (x.at || x.ts || x.time)) || '');
          const from = String((x && (x.from || x.fromPhase)) || '—');
          const to = String((x && (x.to || x.toPhase || x.phase)) || '—');
          return '<div class="tl-row"><div class="tl-dot"></div><div class="tl-main"><b>' + esc(from) + ' → ' + esc(to) + '</b></div>' +
            '<div class="tl-time mono">' + esc(relAge(at) || (at ? at.slice(0, 16) : '')) + '</div></div>';
        }).join('') + '</div>'
      : '';
    const evs = ctx.store.events().filter((e) => {
      const hay = JSON.stringify([e.dedupKey, e.involved, e.type]);
      return hay.includes(String(run.workflow || '')) || hay.includes(String(run.phase || ''));
    }).slice(0, 12);
    tlEl.innerHTML = transHtml + (evs.length
      ? '<div class="tl">' + evs.map((e) => {
        const eid = e && (e.id != null ? e.id : (e.eventId != null ? e.eventId : ''));
        const goAttr = eid !== '' ? ' data-go="event/' + encodeURIComponent(String(eid)) + '" role="link" style="cursor:pointer"' : '';
        return '<div class="tl-row"' + goAttr + '><div class="tl-dot"></div><div class="tl-main"><b>' + esc(String(e.type || '')) + '</b>' +
          '<div class="mr-sub small mono">' + esc(trunc(String(e.involved || '—'), 56)) + '</div></div>' +
          '<div class="tl-time">' + esc(relAge(e.ts) || '') + '</div></div>';
      }).join('') + '</div>'
      : '<div class="tl-empty">' + esc(tr('暂无相关事件——流程推进时此处实时更新。')) + '</div>');
  };
  paintTrigger(); paintLine(); paintNow(); paintTl();
  /* 详情 wf 行懒取（spec.triggers/spec.phases 富声明兜底源——runs face 不带声明细节；
   * 读失败=懒取词形保留，不阻塞 run 主面）。 */
  if (ctx.api.workflows) {
    ctx.api.workflows().then((r) => {
      if (!el.isConnected || !r || !r.ok) return;
      const rows = wfApiRows(r);
      const hit = rows.find((x) => String(x && x.name) === String(name)) || null;
      if (hit) { wfDecl = hit; paintTrigger(); paintLine(); }
    }).catch(() => { /* 声明懒取失败不挡 run 面 */ });
  }
  /* 节点会话：Task 列表 + journal taskId 反查（真实 session-*）；读失败=会话未记录，不编造。 */
  let nodeSessionRows = [];
  let nodeTask = null;
  const hydrateNodeSessions = async () => {
    const box = el.querySelector('[data-run-node-sessions]');
    if (!box || !el.isConnected) return;
    const key = wfTaskKey(run.involved);
    if (!key) { box.innerHTML = '<div class="small faint">' + esc(tr('该运行未关联 Task 对象——节点会话未记录。')) + '</div>'; return; }
    try {
      const [tasksRes, sessionsRes] = await Promise.all([
        ctx.api.tasks(),
        ctx.api.taskSessions ? ctx.api.taskSessions([key]) : Promise.resolve({ ok: false }),
      ]);
      if (!el.isConnected) return;
      const tasks = wfApiTasks(tasksRes);
      nodeTask = tasks.find((t) => String(t.scope || 'global') + '/' + String(t.name || '') === key) || null;
      nodeSessionRows = sessionsRes && sessionsRes.ok && Array.isArray(sessionsRes.data && sessionsRes.data.items) ? sessionsRes.data.items : [];
      box.innerHTML = wfRunNodesHtml(run, nodeTask, nodeSessionRows);
      const topAnchor = wfSessionAnchor(run, nodeTask, nodeSessionRows);
      const sessionBox = el.querySelector('[data-run-session]');
      if (sessionBox) sessionBox.innerHTML = wfSessionChip(topAnchor.sid, topAnchor.label);
    } catch {
      if (el.isConnected) box.innerHTML = '<div class="small faint">' + esc(tr('节点会话读取失败，未记录。')) + '</div>';
    }
  };
  hydrateNodeSessions();
  /* runs face 现读重注水（phases/phase/status/involved/transitions——字段缺席=保留原值不编造） */
  const refreshFace = () => ctx.api.workflowRuns().then((r) => {
    if (!r.ok || !el.isConnected) return;
    const arr = Array.isArray(r.data && r.data.runs) ? r.data.runs : (Array.isArray(r.data) ? r.data : []);
    const full = arr.find((x) => String(x && (x.run != null ? x.run : '')) === String(no));
    if (!full) return;
    run.phases = Array.isArray(full.phases) ? full.phases : run.phases;
    run.phase = full.phase || run.phase;
    run.status = full.status || run.status;
    st = String(run.status || '');
    stCls = st === 'suspended' ? 'warn' : (RUN_CLS[st] || 'mute');
    run.sessionId = full.sessionId || run.sessionId;
    run.involved = full.involved || run.involved;
    run.transitions = Array.isArray(full.transitions) ? full.transitions : run.transitions;
    run.history = Array.isArray(full.history) ? full.history : run.history;
    run.nodes = Array.isArray(full.nodes) ? full.nodes : run.nodes;
    run.llmSnapshots = Array.isArray(full.llmSnapshots) ? full.llmSnapshots : run.llmSnapshots;
    const sessionBox = el.querySelector('[data-run-session]');
    if (sessionBox) sessionBox.innerHTML = wfSessionChip(run.sessionId);
    const nodeBox = el.querySelector('[data-run-node-sessions]');
    if (nodeBox && wfTaskKey(run.involved)) nodeBox.innerHTML = wfRunNodesHtml(run, nodeTask, nodeSessionRows);
    paintTrigger(); paintLine(); paintNow(); paintTl();
  });
  refreshFace();
  /* 批闸动作（hero 按钮——confirmModal 写明副作用；失败=显式 toast 不装成功；成功=runs 面重注水+快照重读。
   * 2026-11-28 弹窗裁决——style.md §3.3：原生 confirm/alert 禁用） */
  el.querySelectorAll('[data-gate-act]').forEach((btn) => {
    btn.addEventListener('click', async () => {
      const grant = btn.getAttribute('data-gate-act') === 'grant';
      const confirmed = await confirmModal({
        title: grant ? tr('批准继续') : tr('驳回终止'),
        body: esc(grant
          ? tr('确认批准继续？发布 ApprovalGranted（') + gateAnchor + tr('）——run 沿声明相位序列续行。')
          : tr('确认驳回终止？发布 ApprovalRejected（') + gateAnchor + tr('）——run 将进入终态 Failed（不可恢复）。')),
        confirmText: grant ? tr('批准') : tr('驳回'),
        danger: !grant,
      });
      if (!confirmed) return;
      btn.disabled = true;
      btn.textContent = tr('发布中…');
      const runNo = Number(no) || 0;
      // #168(4) 幂等：run 号+判定词稳定 dedup 键（总线同键窗口与事件账双兜底，重复点击不重复发事件）。
      const dedup = 'console-' + (grant ? 'grant' : 'reject') + '-run' + (runNo > 0 ? runNo : gateAnchor);
      const r = await ctx.api.eventPub({ type: grant ? 'ApprovalGranted' : 'ApprovalRejected', involved: gateAnchor, ...(runNo > 0 ? { run: runNo } : {}), dedupKey: dedup });
      if (!r.ok) {
        btn.disabled = false;
        btn.textContent = grant ? tr('批准继续') : tr('驳回终止');
        toast(esc(tr('事件发布失败（') + String(r.error || r.status) + tr('）——run 仍挂原相位，未装成功。')), 'error');
        return;
      }
      refreshFace();
      ctx.api.snapshot().then((s) => { if (s.ok) ctx.store.init(s.data); });
    });
  });
}

/** 新建 workflow（2026-12-02 用户令「能删除能创建；页面上不能创建也是 bug」）：
 * 弹窗给 name + YAML 模板，提交走 POST /v1/apply（kind=Workflow；主体头由 api 层带），
 * 成功后重载。模板只给最小骨架（相位/迁移留空=未声明，enabled=false 先停用）。 */
function wfCreateTemplate(name) {
  return 'apiVersion: core/v1\nkind: Workflow\nmetadata:\n  name: ' + (name || 'my-workflow') + '\n' +
    '  scope: global\nspec:\n  enabled: false\n  undeletable: false\n' +
    '  # 触发：事件 / 定时（声明式，engine 按 scheme.dispatch 路由）\n' +
    '  triggers:\n    events: {types: []}\n' +
    '  # 相位与迁移留空=未声明（先建对象，再用「编辑定义」补全）\n  phases: []\n  transitions: []\n';
}

function openWfCreateModal(ctx, onDone) {
  const modal = document.createElement('div');
  modal.className = 'chat-modal';
  modal.setAttribute('data-cc-modal', '1');
  modal.innerHTML = '<div class="chat-modal-mask" data-wfc-mask></div>' +
    '<div class="chat-modal-panel" style="width:760px;max-width:calc(100vw - 48px)">' +
    '<div class="chat-modal-head"><div class="chat-modal-title">' + esc(tr('新建 workflow')) + '</div></div>' +
    '<div class="chat-modal-body" style="max-height:70vh;overflow:auto;display:flex;flex-direction:column;gap:8px">' +
    '<div class="small faint">' + esc(tr('对象名（字母/数字/-/_；创建后不可改名）')) + '</div>' +
    '<input class="inp" data-wfc-name placeholder="my-workflow" />' +
    '<div class="small faint">' + esc(tr('YAML 定义（Apply 前可改；enabled=false=先停用）')) + '</div>' +
    '<textarea data-wfc-yaml style="width:100%;min-height:260px;font-family:ui-monospace,monospace;font-size:12px;line-height:1.5"></textarea>' +
    '<div class="small" data-wfc-err style="color:var(--danger)"></div>' +
    '</div>' +
    '<div style="display:flex;justify-content:flex-end;gap:8px;padding:12px 16px 16px">' +
    '<button type="button" class="btn btn-secondary sm" data-wfc="cancel">' + esc(tr('取消')) + '</button>' +
    '<button type="button" class="btn btn-primary sm" data-wfc="ok">' + esc(tr('创建（Apply）')) + '</button>' +
    '</div></div>';
  const host = (typeof document !== 'undefined' && document.querySelector('.cc-app')) || document.body;
  host.appendChild(modal);
  const nameInp = modal.querySelector('[data-wfc-name]');
  const yamlTa = modal.querySelector('[data-wfc-yaml]');
  const errEl = modal.querySelector('[data-wfc-err]');
  const close = () => modal.remove();
  yamlTa.value = wfCreateTemplate('');
  nameInp.addEventListener('input', () => {
    const n = String(nameInp.value || '').trim();
    if (n) yamlTa.value = wfCreateTemplate(n);
  });
  modal.querySelector('[data-wfc-mask]').addEventListener('click', close);
  modal.querySelector('[data-wfc="cancel"]').addEventListener('click', close);
  modal.querySelector('[data-wfc="ok"]').addEventListener('click', async () => {
    const name = String(nameInp.value || '').trim();
    const content = String(yamlTa.value || '');
    if (!/^[a-z0-9][a-z0-9._-]{1,62}$/i.test(name)) { errEl.textContent = tr('对象名不合法'); return; }
    if (!content.trim()) { errEl.textContent = tr('YAML 不能为空'); return; }
    errEl.textContent = '';
    const r = await ctx.api.apply({ kind: 'Workflow', scope: 'global', name, content, fieldManager: 'console:create' });
    if (!r || !r.ok) {
      errEl.textContent = tr('创建失败：') + String((r && (r.error || r.status)) || '?');
      return;
    }
    close();
    if (typeof onDone === 'function') onDone(name);
  });
}

export function render(el, ctx) {
  // 新建 workflow：document 级一次性委托（弹窗跨屏存活；重绘不重复挂）
  if (typeof document !== 'undefined' && !window.__wfCreateBound) {
    window.__wfCreateBound = true;
    document.addEventListener('click', (ev) => {
      const hd = ev.target && ev.target.closest ? ev.target.closest('[data-wf-hist-del]') : null;
      if (hd) {
        ev.preventDefault();
        const name = String(hd.getAttribute('data-wf-hist-del') || '');
        if (!name) return;
        (async () => {
          const ok = await confirmModal({
            title: tr('清理历史（不可恢复）'),
            body: esc(tr('将真删「')) + '<b class="mono">' + esc(name) + '</b>' + esc(tr('」名下的运行时历史投影（run/service 拉起/派单记录）。事件账本不动，但运行时列表里会彻底消失。')) ,
            confirmText: tr('确认删除'),
            danger: true,
          });
          if (!ok) return;
          const r = await ctx.api.purgeWorkflowHistory(name);
          if (!r || !r.ok) {
            toast(esc(tr('清理失败：') + String((r && (r.error || r.status)) || '?')), 'error');
            return;
          }
          const d = r.data || {};
          toast(esc(tr('已清理 ') + name + tr('：run ') + String(d.purged || 0) + tr(' 条 / service ') +
            String(d.spawns || 0) + tr(' 条 / 派单 ') + String(d.dispatches || 0) + tr(' 条')), 'accent');
          if (typeof location !== 'undefined') location.reload();
        })();
        return;
      }
      /* 2026-12-02 用户令「运行时也可以删除」：删单条运行记录（真删，不可恢复）。
       * 二次确认 + 后端在途闸（409 原样上屏）——成功 toast 行数后重绘。 */
      const rd = ev.target && ev.target.closest ? ev.target.closest('[data-wf-run-del]') : null;
      if (rd) {
        ev.preventDefault();
        const runNo = String(rd.getAttribute('data-wf-run-del') || '');
        if (!runNo) return;
        (async () => {
          const ok = await confirmModal({
            title: tr('删除运行记录（不可恢复）'),
            body: esc(tr('将真删运行记录 ')) + '<b class="mono">#' + esc(runNo) + '</b>' +
              esc(tr('（运行时投影 + 该 run 的 service 拉起行）。事件账本不动；在途 run 不能删。')),
            confirmText: tr('确认删除'),
            danger: true,
          });
          if (!ok) return;
          const r = await ctx.api.deleteRun(runNo);
          if (!r || !r.ok) {
            toast(esc(tr('删除失败：') + String((r && (r.error || r.status)) || '?')), 'error');
            return;
          }
          const d = r.data || {};
          toast(esc(tr('已删除 run #') + runNo + tr('：投影 ') + String(d.purged || 0) + tr(' 条 / service ') +
            String(d.spawns || 0) + tr(' 条')), 'accent');
          if (typeof location !== 'undefined') location.reload();
        })();
        return;
      }
      const btn = ev.target && ev.target.closest ? ev.target.closest('[data-wf-create]') : null;
      if (!btn) return;
      ev.preventDefault();
      openWfCreateModal(ctx, () => { if (typeof location !== 'undefined') location.reload(); });
    });
  }
  const p = ctx.params || {};
  if (p.n != null && p.n !== '') w6RunRoute(el, ctx, p, runScreen);
  else if (p.name != null && p.name !== '') detailScreen(el, ctx, p.name);
  else listScreen(el, ctx);
}
