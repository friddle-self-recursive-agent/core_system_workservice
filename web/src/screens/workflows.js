import { runProductionHtml } from './workflow-event-sources.js';
/* workflows.js —— 四屏路由入口（列表/详情/运行/render）。共享 helper 迁往 ./workflow-parts.js 原样 re-export；detailScreen 按源码锚测试契约留在本文件。 */
import { esc, trunc, relAge } from '../core/format.js';
import { runDisplayTitle, runManualBadge } from './run-title.js';
import { chip, chipGo, kv, emptyBox, screenHead, involvedRoute, objRoute, objectBrowseRoute } from '../render/chips.js';
import { confirmModal, toast, htmlModal } from './modal.js';
import { t as tr } from '../core/i18n.js';
import { humanWord } from '../core/human-words.js';
import { loadYaml, dumpYaml } from '../render/md.js';
import { deleteNameMatches, refreshSnapshotOf } from './objects.js';
import { workflowStudioHtml, bindWorkflowStudio } from './workflow-config.js';
import { openDocChat } from './doc-chat.js';
import { w6RunRoute } from './router.js';
import { runStatusWord, isApprovalGate } from './run-identity.js';
import { manualControlCardHtml, runRespawnLabel, planItemFromForm, planItemPreviewWords, planItemPreviewHtml, nodeParamsPreviewWords } from './run-control.js'; // #278 人工介入控制卡（#326 重构）
import { autoReleaseOf } from './run-status.js';
import { runDurationOf } from './run-trace.js';
import { parseSessionLog } from './session-log-view.js';
import { parseSessionTurns, sessionLogTurnsHtml } from './session-transcript.js';
import { bindSessionTranscript } from './session-transcript-interactions.js';
import { llmPanelHtml, bindLLMPanel } from './llmpanel.js';
import { wfServiceSpawnAnchor } from './workflow-drawer.js';
import { executionSourceText, relatedRelease, repairFollowups, runSummaryHtml, workflowNodesHtml } from './workflow-run-detail.js';
import {
  wfAnchorOfRoute, wfClock, wfElapsed, wfAttention, phaseGraphHtml, templatesSectionHtml,
  phaseFilteredRuns, wfPhaseRunsHtml, paintPhaseTabsHtml,
  RUN_CLS, REG_CLS, PH_CLS, isTerminalRun, runChip, phChip, wfDesignRoute,
  WF_ALIASES, SESSION_MATCH_WINDOW_MS, wfApiRows, wfApiRuns, wfApiTasks, wfTaskIndex,
  wfTaskKey, wfSessionAnchor, wfRealSession, wfHeadlessChip, wfSessionChip, wfNodeStats,
  wfNodeGraphHtml, bindWfNodeGraph, wfExecState, wfFlowNodesHtml, wfRunNodesHtml,
  wfTasksHtml, wfRunsHtml, wfEditChips, wfRunSpecNodes, wfNodesByPhase,
  wfNodeHistoryLinks, wfNodeDrawerHtml, wfRunNodesGraphHtml, wfNodeLLMPanelHtml,
} from './workflow-parts.js';
import { humanDurationOf, sortRunsDesc, filterRunsOf, wfTitleMetaHtml } from './issue125-ui.js';
import { copyLinkBtn } from '../core/trace.js';
const hashOf = () => (typeof location !== 'undefined' ? location.hash : '');
import { wfEnabledOf, wfDeleteGuardOf, wfActiveRunsOf, wfApplyPayloadOf } from './workflow-manage.js';
import { runGrantedInLedger } from './approvals-model.js';
import { wfTabNames, wfTabsHtml, wfPagerHtml, wfPageSlice, wfRunsQuery, wfRunRowHtml, wfRunningCount } from './workflow-runs-ui.js';
import { listScreen, deleteRunFlow } from './workflow-list-screen.js';
import { wfFlowVerticalHtml } from './workflow-flow-vertical.js';
import { bindManualRun, wfDesignDocsHtml, wfManualRunBtnHtml } from './workflow-actions.js';
import { bindDesignFacet, designFacetCardHtml } from './design-facet.js';
import { runConfigButton, runConfigEditorLink, openRunConfigPreview } from './run-config-preview.js';
/* #387：编辑设计按钮（approvalGate 鉴权）+ YAML 展示面收口（唯一 scheme 声明只读块）单源。 */
import {
  wfDesignEditBtnHtml, wfDesignGateChipHtml, wfSchemeDeclHtml, bindWfDesignEdit,
} from './wf-design-edit.js';
// 原导出面原样保留（main.js / events.js / 既有测试均从本文件 import）。
export {
  wfAnchorOfRoute, wfClock, wfElapsed, wfAttention, phaseGraphHtml, templatesSectionHtml,
  phaseFilteredRuns, wfPhaseRunsHtml, paintPhaseTabsHtml,
  wfTaskKey, wfSessionAnchor, wfRealSession, wfHeadlessChip,
  wfNodeGraphHtml, wfExecState, wfFlowNodesHtml, wfRunNodesHtml,
} from './workflow-parts.js';

/** #331 从 SessionLog 文档正文取「会话正文」：优先 spec.transcript（#312/#331 侧车解码的
 * prompt/response 原文），退回 spec.raw（宿主日志原文），全缺则显式 spec.transcriptNote
 * 纯函数——node 直测口径。 */
export function sessionLogTranscriptOf(yamlText) {
  const parsed = loadYaml(yamlText);
  const spec = (parsed && parsed.spec) || {};
  const body = String(spec.transcript || spec.raw || '').trim();
  if (body) return body;
  return String(spec.transcriptNote || '').trim();
}

/** 详情：真实三源现读 → 定义卡 + 节点图 + 骨架节点 + 任务 + 运行/节点会话。 */
let wfDetailSeq = 0;
async function recoverWorkflowDefinition(ctx, name) {
  const refs = (ctx.store.objects?.() || []).filter((row) => row.kind === 'Workflow' && row.name === name);
  const scope = refs.find((row) => row.scope === 'global')?.scope || refs[0]?.scope || 'global';
  try {
    const response = await ctx.api.object('Workflow', scope, name);
    if (!response?.ok || !response.data?.content) return null;
    const doc = loadYaml(response.data.content);
    if (doc?.kind !== 'Workflow' || !doc.spec) return null;
    return {
      name, title: doc.spec.title || doc.metadata?.title, spec: doc.spec, rawYaml: response.data.content,
      primaryScope: scope, primaryRv: response.data.resourceVersion, specSource: 'object', objects: [],
      phases: Array.isArray(doc.spec.phases) ? doc.spec.phases.map((phase) => typeof phase === 'string' ? phase : phase?.name || phase?.title).filter(Boolean) : [],
    };
  } catch { return null; }
}

function detailScreen(el, ctx, name) {
  const stamp = '#' + (++wfDetailSeq);
  el.setAttribute('data-wf-detail-stamp', stamp);
  el.innerHTML = '<div class="view-inner workspace-page">' +
    screenHead(tr('工作流'), String(name), chipGo(tr('← 工作流'), 'workflows', 'mute', false) +
      chipGo(tr('查看指标'), 'metrics/workflows?wf=' + encodeURIComponent(name), 'acc', false)) +
    '<div data-wf-detail><div class="small faint">' + esc(tr('工作流现读中…（定义/运行/任务）')) + '</div></div></div>';
  (async () => {
    // #313 runs 读面下推：按本 workflow 名服务端过滤 + 瘦投影 + 反向分页（首屏 50 条，
    // 更早走「加载更早」before 页）——不再全库拉 8.4MB 前端自滤。别名 wf 首屏 0 条时
    // 用生效名补拉一次（store 行落的是生效名）。
    const fetchRunsPage = (wfName, before) => (ctx.api.workflowRunsPage
      ? ctx.api.workflowRunsPage({ workflow: String(wfName || name), limit: 50, before })
      : ctx.api.workflowRuns());
    const [wfsRes, runsRes, tasksRes, wfdRes, ddRes] = (await Promise.allSettled([
      ctx.api.workflows(), fetchRunsPage(name), ctx.api.tasks?.(),
      ctx.api.listObjects ? ctx.api.listObjects('WorkflowDesign', '') : Promise.resolve({ ok: false, status: 0 }),
      ctx.api.designDocs ? ctx.api.designDocs() : Promise.resolve({ ok: false, status: 0 }),
    ])).map((response) => response.value);
    if (!el.isConnected || el.getAttribute('data-wf-detail-stamp') !== stamp) return;
    const rows = wfApiRows(wfsRes);
    let runsAll = runsRes?.ok ? wfApiRuns(runsRes) : (ctx.store.runs?.() || []);
    let runsNext = Number(runsRes && runsRes.data && runsRes.data.next) || 0;
    // hasMore 判别器：before 页显式带 hasMore；尾窗升序页无该键→按「满页≈可能还有」判。
    const runsHasMoreOf = (res) => !!(res && res.data && (res.data.hasMore === true ||
      (res.data.hasMore !== false && Array.isArray(res.data.runs) && res.data.runs.length >= 50)));
    let runsHasMore = runsHasMoreOf(runsRes);
    const taskIdx = wfTaskIndex(wfApiTasks(tasksRes));
    const serverAliases = (wfsRes && wfsRes.ok && wfsRes.data && wfsRes.data.aliases) || {};
    // 引擎挂接态现读（/v1/workflows aggregate 投影 CORE_SYSTEM_CONNECTOPS_RUN=on）——
    // 执行面三值判定的门输入；缺席/on 之外=false。
    const engineOn = !!(wfsRes && wfsRes.ok && wfsRes.data && wfsRes.data.connectopsRun === true);
    const alias = serverAliases[String(name)] || WF_ALIASES[String(name)];
    let wf = rows.find((x) => String(x && x.name) === String(name));
    if (!wf && alias) wf = rows.find((x) => String(x && x.name) === String(alias));
    if (!wf) wf = await recoverWorkflowDefinition(ctx, String(alias || name));
    const usedName = wf ? String(wf.name) : String(alias || name);
    // #313 别名补拉：URL 名 ≠ store 行 workflow 名（历史别名）且首屏过滤空 → 按生效名再读一次。
    if (usedName !== String(name) && !runsAll.some((run) => run.workflow === usedName || run.workflow === String(name))) {
      try {
        const r2 = await fetchRunsPage(usedName);
        if (el.isConnected && r2 && r2.ok) {
          runsAll = wfApiRuns(r2);
          runsNext = Number(r2.data && r2.data.next) || 0;
          runsHasMore = runsHasMoreOf(r2);
        }
      } catch { /* 补拉失败=保持首屏结果，不阻塞页面 */ }
    }
    const runs = runsAll.filter((r) => String(r && r.workflow) === usedName || String(r && r.workflow) === String(name))
      .sort((a, b) => (Number(b.run) || 0) - (Number(a.run) || 0));
    // proposal judge-run-visibility：仅判定 run 默认可见性（meta 随 runs 载荷根 judgeOnly 投影；
    // collapse=true（default-hidden/未配置）时本页运行列表默认收起仅判定运行——toggle 本会话
    // 内有效；default-visible=完整列表零翻转）。before「加载更早」页同词形随行刷新。
    let wfJudge = { collapse: false, mode: '', show: false };
    const judgeMetaOf = (res) => {
      const jo = res && res.ok && res.data && res.data.judgeOnly;
      return (jo && typeof jo === 'object') ? { collapse: jo.collapse === true, mode: String(jo.mode || ''), show: wfJudge.show } : wfJudge;
    };
    wfJudge = judgeMetaOf(runsRes);
    const judgeHiddenOf = () => wfJudge.collapse ? runs.filter((r) => r && r.judgeOnly).length : 0;
    const runsVisible = () => {
      const h = judgeHiddenOf();
      return (h && !wfJudge.show) ? runs.filter((r) => !(r && r.judgeOnly)) : runs;
    };
    /* 相位过滤 tab（2026-12-17 用户令）：#/workflows?wf=<name> 详情页运行记录区按相位过滤。
     * 纯函数在 workflow-parts.js（phaseFilterState/phaseFilteredRuns/phaseTabsHtml）——本屏只持
     * 过滤状态与重画胶水。选择仅本会话内有效（不写路由——刷新归位）。 */
    let phaseFilter = '';
    const phaseRunsVisible = () => phaseFilteredRuns(runsVisible(), phaseFilter);
    if (!el.isConnected || el.getAttribute('data-wf-detail-stamp') !== stamp) return;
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
    if (!wf && !runs.length && (!wfsRes?.ok || wfsRes.data?.refreshing || !runsRes?.ok)) {
      detail.innerHTML = emptyBox(tr('暂时无法读取工作流'), tr('请重新读取工作流和运行记录。'),
        '<button type="button" class="btn btn-chip sm" data-wf-detail-retry>' + esc(tr('重试')) + '</button>');
      detail.querySelector('[data-wf-detail-retry]')?.addEventListener('click', () => detailScreen(el, ctx, name));
      return;
    }
    if (!wf && runs.length) wf = { name, specSource: '', phases: [], objects: [] };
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
    // #114 头部操作条：启用/停用（草稿改 spec.enabled → Apply）+ #387 编辑设计（approvalGate 鉴权）+ 删除（guard 收口）。
    const toggleBtn = '<button type="button" class="btn btn-chip sm" data-wf-toggle enabled="' + (enabled ? '1' : '0') + '" title="' +
      esc(tr('切换生效态：草稿改 spec.enabled → 保存（版本变化报冲突）')) + '">' +
      esc(enabled ? tr('停用') : tr('启用')) + '</button>';
    const wfSpec = (wf.spec && typeof wf.spec === 'object') ? wf.spec : {};
    const wfDesignRef = String(wfSpec.designRef || '');
    const scope = wf.primaryScope || wf.scope || 'global';
    const schemeEdit = wf.rawYaml ? runConfigEditorLink({ kind: 'Workflow', scope, name: usedName }, tr('编辑 Workflow Scheme'), true) : '';
    const repoDocs = (ddRes && ddRes.ok && ddRes.data && Array.isArray(ddRes.data.docs)) ? ddRes.data.docs : [];
    // #387：编辑设计=设计文档编辑页（对话修改+diff+人审 Apply）；human 档 approvalGate 确认在绑定层。
    const designEditBtn = wfDesignEditBtnHtml(usedName, wfDesignRef, wfSpec) + ' ' + wfDesignGateChipHtml(wfSpec);
    const delBtn = guard.deletable
      ? '<button type="button" class="btn btn-ghost btn-danger sm" data-wf-delete title="' +
        esc(tr('删除此 workflow（需输入对象名二次确认）')) + '">' + esc(tr('删除')) + '</button>'
      : '<span class="chip warn tiny" title="' + esc(guard.reason) + '">' +
        esc(guard.reason && guard.reason.indexOf(tr('历史名称')) === 0 ? tr('历史名称（只读）') : tr('内置核心工作流不可删除')) + '</span>';
    // 概览 kv（复用既有 kv 渲染）
    const kvRows = [
      [tr('来源'), chip(String(wf.specSource || '—'), wf.specSource === 'builtin' ? 'acc' : (wf.specSource === 'object' ? 'ok' : 'mute'))],
      [tr('执行面'), chip(humanWord(execState.state), execState.state === 'bound' ? 'ok' : 'warn') +
        (execState.connector ? ' ' + chipGo(execState.connector, exec.connectorScope ? objRoute('ConnectorOps', exec.connectorScope, execState.connector) : objectBrowseRoute({ format: 'connection', q: execState.connector }), 'mute', true, tr('ConnectorOps')) : '')],
      [tr('骨架'), exec.skeleton ? chip(tr('在册'), 'ok') : chip(tr('缺席'), 'mute')], // 可选落地说明——不作绑定判据
      [tr('运行'), chip(tr('环内 ') + runs.length + ' / 累计 ' + String(wf.runsTotal != null ? wf.runsTotal : '—'), runs.length ? 'acc' : 'mute') +
        (wf.runs24h != null ? ' ' + chip('24h ' + String(wf.runs24h), 'mute') : '')],
      [tr('最新'), latest ? runChip(latest) + ' ' + chip('run #' + String(latest.run), 'mono') + ' ' + esc(relAge(latest.startedAt) || '') : '—'],
      [tr('生效'), wf.effective ? chip(String(wf.effective.scope || '') + ' · ' + (wf.effective.enabled ? tr('启用') : tr('停用')), wf.effective.enabled ? 'ok' : 'mute')
        : chip(enabled ? tr('启用') : tr('停用'), enabled ? 'ok' : 'mute')],
    ];
    const phaseRunsHtml = () => wfPhaseRunsHtml({
      runs: phaseRunsVisible(), phaseFilter, taskIdx, sessionRows,
      wf, execState, tr, esc,
      runsFallback: wfRunsHtml, emptyBoxHtml: (text) => '<div class="card"><div class="card-b"><div class="small faint">' + esc(text) + '</div></div></div>',
    });
    const tasksHtml = wfTasksHtml(runs, taskIdx, sessionRows);
    detail.innerHTML =
      '<div class="run-hero">' +
      '<div class="rh-title">' + esc(usedName) + '</div>' +
      wfTitleMetaHtml(wf, usedName, execState, aliasNote, runs) +
      '<div class="dh-actions mt-25">' + wfEditChips(wf, usedName) + ' ' +
      designEditBtn + ' ' + toggleBtn + ' ' + delBtn + ' ' +
      /* 手动触发（用户裁决功能）：timer 型免确认直触 / 事件型开选事件填参面板 */
      wfManualRunBtnHtml(wf) + '</div></div>' +
      '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('定义')) + '</span><span class="h-right">' +
      schemeEdit + '</span></div><div class="card-b">' + kv(kvRows) +
      /* #387 YAML 展示唯一面：只读折叠 scheme 声明（管理员手改入口降级收起在块内）。 */
      wfSchemeDeclHtml(wf.rawYaml) + '</div></div>' +
      wfDesignDocsHtml(usedName, (wfdRes && wfdRes.ok && wfdRes.data && Array.isArray(wfdRes.data.objects)) ? wfdRes.data.objects : [], repoDocs) +
      /* #277 验收 1：workflow 详情页直显设计分面卡（设计文档正文内嵌，非仅 chip 链接）。 */
      '<details class="wf-scheme-decl" data-wf-design-facet><summary>' + esc(tr('查看设计文档与字段模板')) +
      '</summary>' + designFacetCardHtml('Workflow', usedName) + '</details>' +
      '<h2 class="sec-title">' + esc(tr('相位表')) + '</h2><div class="card"><div class="card-h"><span class="h-title">' + esc(tr('相位表')) + '</span></div><div class="card-b">' + wfPhaseTableHtml(wf) + '</div></div>' +
      '<h2 class="sec-title">' + esc(tr('流程步骤')) + '</h2><div class="card"><div class="card-h"><span class="h-title">' + esc(tr('流程步骤')) + '</span></div><div class="card-b">' + wfFlowVerticalHtml(wf) + '</div></div>' +
      '<h2 class="sec-title">' + esc(tr('执行用到的连接')) + '</h2><div class="card"><div class="card-h"><span class="h-title">' + esc(tr('执行用到的连接')) + '</span></div><div class="card-b">' + wfFlowNodesHtml(wf, execState) + '</div></div>' +
      // R-UX-10 二次收紧（2026-11-28）：配置详情表单（studio A–F 节+YAML 手改）默认不展示——
      // DOM 整体挂隐藏位，「配置详情」按钮点击移入弹窗（绑定随节点保留，关闭归位）。
      '<div class="d-none" data-wf-studio-holder >' + workflowStudioHtml(wf, usedName) + '</div>' +
      (tasksHtml || (runs.length ? '<div class="small faint">' + esc(tr('运行未关联 Task 对象（触发源=Proposal/Template/其他——见运行 involved）。')) + '</div>' : '')) +
      '<div data-wf-judge-strip></div>' +
      '<div data-wf-phase-tabs></div>' +
      (phaseRunsHtml() || '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('运行记录')) + '</span></div><div class="card-b"><div class="small faint">' +
        esc(tr('该 workflow 暂无运行记录——')) + (execState.state === 'unbound' ? esc(execState.note) : '') +
        '</div></div></div>') +
      /* #313 真分页「加载更早」：before 反向页追加（瘦投影词形一致），到最早=按钮不画。 */
      '<div data-wf-runs-more></div>';
    bindWfNodeGraph(el, runs, taskIdx, usedName, sessionRows);
    bindManualRun(el, ctx, wf, usedName);
    /* proposal judge-run-visibility：仅判定运行收起/展开条（strip 独立于运行卡——卡片
     * 「加载更早」重画不吞按钮；toggle 本会话内有效，默认行为归 scheme 声明面）。 */
    /* 相位 tab 条 + 运行卡整卡重画（tab 点击/judge 切换/加载更早共用一条重画通路）。
     * 主体在 workflow-parts.js paintPhaseTabsHtml/paintPhaseRunsCard——本屏只传 DOM 锚与重绑。 */
    const paintRunsCard = () => {
      const tabs = detail.querySelector('[data-wf-phase-tabs]');
      const cardH = Array.from(detail.querySelectorAll('h2.sec-title')).find((h2) => h2.textContent.indexOf(tr('运行记录')) === 0);
      if (!tabs || !cardH || !cardH.nextElementSibling) return;
      paintPhaseTabsHtml(tabs, {
        runs: runsVisible(), wf, phaseFilter, tr, esc,
        onClick: (name) => { phaseFilter = name; paintRunsCard(); },
      });
      let node = cardH.nextElementSibling;
      if (node.hasAttribute && node.hasAttribute('data-wf-phase-tabs')) node = node.nextElementSibling;
      if (node) node.outerHTML = phaseRunsHtml();
      paintJudgeStrip();
      bindWfNodeGraph(el, phaseRunsVisible(), taskIdx, usedName, sessionRows);
    };
    const paintJudgeRuns = () => {
      paintRunsCard();
    };
    const paintJudgeStrip = () => {
      const strip = detail.querySelector('[data-wf-judge-strip]');
      if (!strip) return;
      const h = judgeHiddenOf();
      if (!wfJudge.collapse || !h) { strip.innerHTML = ''; return; }
      strip.innerHTML = '<div class="mb-1 d-flex gap-2 align-items-center flex-wrap">' +
        '<button type="button" class="btn btn-chip sm" data-wf-show-judge>' +
        esc(wfJudge.show ? tr('收起仅判定运行') : tr('显示仅判定运行（') + h + tr(' 条）')) + '</button>' +
        '<span class="small faint">' + esc(tr('仅判定=judge 判「不动手」即收敛的事件父运行；默认行为由 scheme runGovernance.judgeOnlyVisibility 声明。')) + '</span></div>';
      strip.querySelector('[data-wf-show-judge]').addEventListener('click', () => {
        wfJudge.show = !wfJudge.show;
        paintJudgeRuns();
      });
    };
    paintJudgeStrip();
    // #313 「加载更早」真分页：before=页尾最小 run 反向页，追加渲染（同瘦投影词形），
    // 按钮随 hasMore 消失——runs 列表不再是一刀 limit 全量。
    const paintRunsMore = () => {
      const moreBox = detail.querySelector('[data-wf-runs-more]');
      if (!moreBox) return;
      if (!runsHasMore || !runs.length) { moreBox.innerHTML = ''; return; }
      moreBox.innerHTML = '<div class="my-2"><button type="button" class="btn btn-ghost sm" data-wf-runs-older>' +
        esc(tr('加载更早的运行')) + '</button> <span class="small faint">' +
        esc(tr('已载 ') + runs.length + tr(' 条——点击翻更早一页（服务端分页）。')) + '</span></div>';
      const btn = moreBox.querySelector('[data-wf-runs-older]');
      if (btn) btn.addEventListener('click', async () => {
        btn.disabled = true;
        btn.textContent = tr('读取中…');
        try {
          const r = await fetchRunsPage(usedName, runsNext);
          if (!el.isConnected) return;
          if (!r || !r.ok) {
            btn.disabled = false;
            btn.textContent = tr('加载更早的运行');
            return;
          }
          const older = wfApiRuns(r).filter((x) => String(x && x.workflow) === usedName || String(x && x.workflow) === String(name));
          const known = new Set(runs.map((x) => Number(x && x.run)));
          for (const x of older) if (!known.has(Number(x && x.run))) runs.push(x);
          runs.sort((a, b) => (Number(b.run) || 0) - (Number(a.run) || 0));
          runsNext = Number(r.data && r.data.next) || 0;
          runsHasMore = runsHasMoreOf(r);
          wfJudge = judgeMetaOf(r); // judge-run-visibility：before 页可见性元数据随行刷新
          // 就地整卡重画（wfRunsHtml 全量重渲——绑定随之重挂）。
          const cardH = Array.from(detail.querySelectorAll('h2.sec-title')).find((h) => h.textContent.indexOf(tr('运行记录')) === 0);
          if (cardH && cardH.nextElementSibling && cardH.nextElementSibling.classList.contains('card')) {
            cardH.nextElementSibling.outerHTML = wfRunsHtml(runsVisible(), taskIdx, sessionRows) || cardH.nextElementSibling.outerHTML;
            bindWfNodeGraph(el, runsVisible(), taskIdx, usedName, sessionRows);
            paintJudgeStrip();
          }
          paintRunsMore();
        } catch {
          if (el.isConnected && btn.isConnected) { btn.disabled = false; btn.textContent = tr('加载更早的运行'); }
        }
      });
    };
    paintRunsMore();
    void bindDesignFacet(ctx, el, 'Workflow', usedName, scope); // #277：设计分面（设计态默认页/运行时态 tab）异步回填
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
    // #114：YAML 手改=管理员降级入口（#387 唯一展示在上方只读折叠 scheme 声明里，常规编辑走设计文档）。
    const openYamlEditor = () => {
      const raw = String(wf.rawYaml || '');
      if (!raw) { toast(tr('此 workflow 无 YAML 原文（纯内置声明——请先在编辑设计里落一份设计文档）'), 'error'); return; }
      const form = document.createElement('div');
      form.innerHTML = '<div class="d-grid gap-2">' +
        '<div class="small faint">' + esc(tr('声明原文可全量手改；保存按读到的版本 r') + String(Number(wf.primaryRv) || 0) +
        tr(' 提交——版本变化报冲突，不覆盖别人改动。')) + '</div>' +
        '<textarea class="inp mono kx-width-100 kx-font-size-12px kx-line-height-1-5 kx-resize-vertical kx-white-space-pre" data-wf-yaml-edit rows="20" spellcheck="false" ' +
        '>' + esc(raw) + '</textarea>' +
        '<div class="d-flex align-items-center gap-2">' +
        '<button type="button" class="btn btn-primary sm" data-wf-yaml-save>' + esc(tr('保存')) + '</button>' +
        '<span class="small faint" data-wf-yaml-msg></span></div></div>';
      const msg = form.querySelector('[data-wf-yaml-msg]');
      form.querySelector('[data-wf-yaml-save]').addEventListener('click', async () => {
        const ta2 = form.querySelector('[data-wf-yaml-edit]');
        const text = ta2 ? ta2.value : '';
        msg.textContent = tr('正在保存…');
        const r = await ctx.api.apply(wfApplyPayloadOf(wf, usedName, text));
        if (!r.ok) {
          // 校验失败原样回显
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
    el.querySelectorAll('[data-wf-yaml-btn]').forEach((b) => b.addEventListener('click', openYamlEditor));
    void bindWfDesignEdit(el, ctx, { name: usedName, designRef: wfDesignRef, spec: wfSpec, docs: repoDocs });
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
      if (!raw) { toast(tr('此 workflow 无 YAML 原文可改（纯内置声明）——请先点「编辑设计」落设计文档'), 'error'); return; }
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
        initialFocus: '[data-wf-del-input]',
        title: tr('删除 workflow'),
        confirmText: tr('删除'),
        danger: true,
        body: '<div class="lh-17">' + esc(tr('将永久删除 Workflow/')) + '<b>' + esc(scope + '/' + usedName) + '</b>' +
          esc(tr('（含版本历史留痕）。此操作不可撤销；请输入对象名确认：')) + '</div>' +
          '<input class="inp mono w-100 mt-25" data-wf-del-input  placeholder="' + esc(usedName) + '" />' +
          (activeRuns.length
            ? '<div class="small kx-margin-top-10px kx-color-var-ds-warning-b45309">' +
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
        designAck: true, // #316：Workflow=design-first 闸 kind——对话改稿确认词随 apply 上行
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
 *    恒渲染纯文本 chip ；title 注明「溯源锚」。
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
function runScreen(el, ctx, name, no, exactRun, fromArchive) {
  let run = exactRun || ctx.store.runs().find((row) => String(row.workflow) === String(name) && String(row.run) === String(no));
  let runTrace = null;
  let wfDecl = null;
  let refreshing = false;
  let releaseFollowup = null;
  let readingFollowups = false;
  const children = new Map();
  const fetchingChildren = new Set();
  const lazy = new Map();
  const nodeChoices = new Map();
  const earlierEvents = new Map();
  let nextEventPage;
  const runNo = Number(no);
  const stamp = hashOf();
  el.innerHTML = '<div class="view-inner run-detail" data-run-detail></div>';
  const shell = el.querySelector('[data-run-detail]');
  const current = () => shell.isConnected && hashOf() === stamp;
  const back = chipGo(tr('返回工作流'), 'wf/' + encodeURIComponent(name), 'mute');
  function showUnavailable(error) {
    shell.innerHTML = '<div class="run-detail-toolbar">' + back + '</div>' +
      emptyBox(tr('运行详情'), error) +
      '<button type="button" class="btn" data-run-refresh>' + esc(tr('重试')) + '</button>';
  }

  function approvalActions() {
    if (!isApprovalGate(run)) return '';
    if (runGrantedInLedger(ctx.store, run)) {
      return '<p class="small faint">' + esc(tr('已批准，等待引擎继续执行')) + '</p>';
    }
    return '<div class="run-node-actions">' +
      chipGo(tr('查看审批详情'), 'approvals/' + encodeURIComponent(runNo), 'warn') +
      '<button type="button" class="btn btn-primary sm" data-gate-act="grant">' + esc(tr('批准继续')) + '</button>' +
      '<button type="button" class="btn btn-ghost btn-danger sm" data-gate-act="reject">' + esc(tr('驳回终止')) + '</button></div>';
  }

  let replaying = false;
  function paint() {
    if (!current() || !run) return;
    const open = new Set([...shell.querySelectorAll('[data-run-section][open]')].map((row) => row.dataset.runSection));
    if (shell.querySelector('[data-wf-run-menu]')?.getAttribute('aria-expanded') === 'true') return;
    const wf = String(run.workflow || name);
    const duration = runDurationOf(run);
    const control = manualControlCardHtml(run, tr);
    const schemeTarget = { kind: 'Workflow', scope: run.workflowScope || 'global', name: wf };
    const deleteAction = isTerminalRun(run.status)
      ? '<button type="button" class="btn btn-ghost btn-danger sm" data-wf-run-del="' + esc(no) +
        '" data-nogo="1">' + esc(tr('删除这条运行记录')) + '</button>' : '';
    const menu = '<div class="run-menu"><button type="button" class="btn btn-ghost sm" data-wf-run-menu aria-expanded="false" aria-controls="run-actions">' +
      esc(tr('更多操作')) + '</button><div data-wf-run-menu-pop hidden id="run-actions">' +
      runConfigButton(tr('查看工作流配置'), { ...schemeTarget, tab: 'scheme' }) +
      runConfigButton(tr('设计文档'), { ...schemeTarget, tab: 'design' }) +
      runConfigEditorLink(schemeTarget, tr('编辑工作流配置')) + deleteAction + '</div></div>';
    const rawTitle = runDisplayTitle(run);
    const autoTitle = run.titleSource !== 'manual' && (rawTitle === wf || rawTitle.startsWith(wf + '@'));
    const heading = autoTitle ? wfDecl?.spec?.title || wfDecl?.title || tr('工作流运行') : rawTitle || tr('工作流运行');
    shell.innerHTML = '<div class="run-detail-toolbar">' + back + '<div class="run-detail-actions">' +
      (run.metrics || run.llmSnapshots?.length ? chipGo(tr('耗时与用量'), 'metrics/workflows?wf=' +
        encodeURIComponent(wf) + '&run=' + runNo, 'mute') : '') + menu +
      (run.status === 'failed' ? '<button type="button" class="btn btn-primary sm" data-run-replay' +
        (replaying ? ' disabled' : '') + '>' + esc(tr(replaying ? '正在重新触发…' : '重新触发')) + '</button>' : '') +
      '</div></div>' +
      '<header class="run-detail-heading"><div><h1><span data-run-title="1" data-run="' + runNo + '">' +
      esc(trunc(heading, 110)) + '</span></h1><div class="run-detail-meta"><span class="mono">#' + runNo +
      '</span><span title="' + esc(rawTitle) + '">' + esc(wf) + '</span>' +
      (run.startedAt ? '<time datetime="' + esc(run.startedAt) + '" title="' + esc(run.startedAt) + '">' +
        esc(relAge(run.startedAt) || run.startedAt) + '</time>' : '') +
      '<span>' + esc(duration.word) + '</span></div></div>' +
      '<div class="run-detail-status">' + chip(runStatusWord(run), run.status === 'failed' ? 'danger' : isTerminalRun(run.status) ? 'ok' : 'acc') +
      (fromArchive || run.archived ? chip(tr('归档'), 'mute') : '') + '</div></header>' +
      runProductionHtml(run, runTrace) +
      runSummaryHtml(run, runTrace, children, releaseFollowup) +
      workflowNodesHtml(run, runTrace && { ...runTrace,
        events: [...new Map([...(runTrace.events || []).map((e) => [e.eventId, e]), ...earlierEvents]).values()],
        eventNextUntil: nextEventPage ?? runTrace.eventNextUntil,
      }, wfDecl, children, ctx.store, control ? '<div data-run-control>' + control + '</div>' : '', approvalActions());
    for (const node of shell.querySelectorAll('[data-run-node-toggle]')) {
      if (nodeChoices.has(node.dataset.runNodeToggle)) node.open = nodeChoices.get(node.dataset.runNodeToggle);
    }
    for (const section of shell.querySelectorAll('[data-run-section]')) {
      if (open.has(section.dataset.runSection)) {
        section.open = true;
        void hydrateSection(section);
      }
    }
    paintRunControlBox();
  }

  async function hydrateSection(section) {
    const panel = section.querySelector(':scope > [data-run-llm]');
    if (panel && !panel.hasChildNodes()) {
      const snaps = run.llmSnapshots.filter((s) => s.node === panel.dataset.runLlm);
      panel.innerHTML = llmPanelHtml(snaps);
      bindLLMPanel(panel, snaps);
    }
    const live = section.querySelector(':scope > [data-run-live-session]');
    if (live && !live.dataset.loaded) {
      live.dataset.loaded = 'true';
      try {
        const anchor = JSON.parse(live.dataset.runLiveSession);
        const spawn = anchor.node && ctx.api.serviceSpawns
          ? wfServiceSpawnAnchor(await ctx.api.serviceSpawns(), runNo, anchor.node) : {};
        const sid = spawn.sid || anchor.session;
        const faces = window.__CC?.chatFaces;
        if (/^session[-_]/i.test(sid || '') && faces?.transcript) {
          const response = await faces.transcript(sid, 60);
          if (!live.isConnected || !current()) return;
          if (response?.data?.events?.length) {
            const { renderHeadlessTranscript } = await import('./headless_chat.js');
            if (!live.isConnected || !current()) return;
            const events = response.data.events;
            const { html } = renderHeadlessTranscript(events);
            if (html) {
              live.innerHTML = '<div class="sesslog-turns">' + html + '</div>';
              bindSessionTranscript(live, ctx);
            } else {
              const raw = events.map((e) => e.text || e.message || e.involved || e.type).join('\n');
              const model = { raw };
              live.innerHTML = sessionLogTurnsHtml(parseSessionTurns(model), model);
            }
          }
        } else if (spawn.logPath) {
          live.textContent = tr('宿主日志') + ' · ' + spawn.logPath;
        }
      } catch { /* The persisted session is still available when the live channel is unavailable. */ }
    }
    const own = section.querySelector(':scope > [data-run-source], :scope > [data-run-transcript]');
    if (!own || own.dataset.loaded) return;
    const source = own.dataset.runSource;
    const anchor = source || own.dataset.runTranscript;
    const target = JSON.parse(anchor);
    if (!lazy.has(anchor)) {
      lazy.set(anchor, (async () => {
        const response = source && target.revision
          ? await ctx.api.revContent('NodeExecuteOps', target.scope, target.name, target.revision)
          : await ctx.api.object(source ? 'NodeExecuteOps' : target.kind, target.scope, target.name);
        if (!response?.ok) return null;
        const content = response.data?.content || '';
        return source ? executionSourceText(content) : parseSessionLog(content, target);
      })().catch(() => null));
    }
    own.dataset.loaded = 'pending';
    own.textContent = tr('读取中…');
    const body = await lazy.get(anchor);
    if (!own.isConnected || !current()) return;
    if (body == null) {
      own.textContent = tr(source ? '执行声明暂不可读' : '原始会话暂不可读');
      lazy.delete(anchor);
      delete own.dataset.loaded;
      return;
    }
    own.dataset.loaded = 'true';
    if (!source) {
      own.innerHTML = sessionLogTurnsHtml(parseSessionTurns(body), body);
      bindSessionTranscript(own, ctx);
      return;
    }
    const pre = document.createElement('pre');
    pre.className = 'mono run-raw-text';
    pre.textContent = body || tr('暂无已归档的正文');
    own.replaceChildren(pre);
  }

  function readChildren() {
    for (const item of run.subRuns || []) {
      const id = Number(item.run);
      if (!id || fetchingChildren.has(id) || (children.has(id) && isTerminalRun(children.get(id).run.status))) continue;
      fetchingChildren.add(id);
      ctx.api.workflowRunTrace(id).then((r) => {
        if (!current() || !r?.ok || !r.data?.run) return;
        children.set(id, r.data);
        paint();
      }).catch(() => {}).finally(() => fetchingChildren.delete(id));
    }
  }

  async function readReleaseFollowup() {
    if (run.status !== 'failed' || releaseFollowup || readingFollowups) return;
    const refs = repairFollowups(runTrace, run.run).sort((a, b) => b.run - a.run);
    readingFollowups = true;
    try {
      for (const ref of refs) {
        const response = await ctx.api.workflowRunTrace(ref.run).catch(() => null);
        if (!current()) return;
        if (response?.ok && relatedRelease(run, runTrace, response.data)) {
          releaseFollowup = response.data;
          paint();
          return;
        }
      }
    } finally {
      readingFollowups = false;
    }
  }

  async function refreshFace() {
    if (!current() || refreshing) return;
    refreshing = true;
    try {
      const result = await ctx.api.workflowRunTrace(runNo);
      if (!current()) return;
      if (!result?.ok || !result.data?.run) {
        if (!run) showUnavailable(tr('运行留痕暂不可读'));
        return;
      }
      runTrace = result.data;
      run = { ...run, ...runTrace.run };
      paint();
      readChildren();
      void readReleaseFollowup();
      if (!wfDecl) {
        wfDecl = {};
        const response = await ctx.api.object('Workflow', run.workflowScope || 'global', run.workflow);
        if (!current()) return;
        if (response?.ok) wfDecl = loadYaml(response.data?.content) || {};
        if (!(wfDecl.spec?.title || wfDecl.title) || (!run.nodes?.length && !wfDecl.spec?.phases?.length)) {
          const listed = await ctx.api.workflows();
          if (!current()) return;
          const fromList = wfApiRows(listed).find((item) => item.name === run.workflow);
          if (fromList) wfDecl = { ...fromList, ...wfDecl };
        }
        paint();
      }
    } catch {
      if (current() && !run) showUnavailable(tr('运行留痕暂不可读'));
    } finally {
      refreshing = false;
    }
  }

  shell.addEventListener('toggle', (e) => {
    if (e.target.open && e.target.matches('[data-run-section]')) void hydrateSection(e.target);
  }, true);
  shell.addEventListener('click', async (e) => {
    const summary = e.target.closest('.run-node-heading');
    if (summary) nodeChoices.set(summary.parentElement.dataset.runNodeToggle, !summary.parentElement.open);
    const config = e.target.closest('[data-run-config]');
    if (config) {
      shell.querySelector('[data-wf-run-menu]')?.setAttribute('aria-expanded', 'false');
      const pop = shell.querySelector('[data-wf-run-menu-pop]');
      if (pop) pop.hidden = true;
      void openRunConfigPreview(ctx, config, run);
      return;
    }
    if (e.target.closest('[data-run-refresh]')) void refreshFace();
    if (e.target.closest('[data-run-replay]') && run?.status === 'failed' && !replaying) {
      replaying = true;
      paint();
      try {
        const wf = String(run.workflow || name);
        const res = await ctx.api.triggerWorkflow(wf, { replayRun: Number(runNo) });
        if (!current()) return;
        const next = res?.data?.run;
        if (res?.ok && next > 0) {
          ctx.go('wf/' + encodeURIComponent(wf) + '/r/' + next);
          return;
        }
        toast(esc(tr('重新触发失败') + ' · ' + (res?.error || res?.status || '')), 'error');
      } finally {
        replaying = false;
        paint();
      }
      return;
    }
    const more = e.target.closest('[data-run-more-events]');
    if (more) {
      more.disabled = true;
      try {
        const result = await ctx.api.workflowRunTrace(runNo, more.dataset.runMoreEvents);
        if (current() && result?.ok) {
          for (const event of result.data.events || []) earlierEvents.set(event.eventId, event);
          nextEventPage = result.data.eventNextUntil || '';
          paint();
        } else if (current()) {
          toast(esc(tr('早期事件暂不可读')), 'error');
        }
      } finally {
        more.disabled = false;
      }
    }
    const menu = e.target.closest('[data-wf-run-menu]');
    if (menu) {
      const open = menu.getAttribute('aria-expanded') !== 'true';
      menu.setAttribute('aria-expanded', String(open));
      shell.querySelector('[data-wf-run-menu-pop]').hidden = !open;
    }
    const btn = e.target.closest('[data-gate-act]');
    if (!btn || !run || !isApprovalGate(run)) return;
    const grant = btn.dataset.gateAct === 'grant';
    const confirmed = await confirmModal({
      title: tr(grant ? '批准继续' : '驳回终止'),
      body: esc(tr(grant ? '批准后运行继续执行。' : '驳回后本次运行终止。')),
      confirmText: tr(grant ? '批准' : '驳回'), danger: !grant,
    });
    if (!confirmed || !current()) return;
    btn.disabled = true;
    const target = { run: runNo };
    const result = await ctx.api.eventPub({
      type: grant ? 'ApprovalGranted' : 'ApprovalRejected',
      involved: 'Workflow/' + String(run.workflowScope || 'global') + '/' + run.workflow,
      ...target, dedupKey: 'console-' + (grant ? 'grant' : 'reject') + '-run' + runNo,
    });
    if (!result?.ok) {
      btn.disabled = false;
      toast(esc(tr('审批未受理') + ' · ' + String(result?.error || result?.status || '')), 'error');
      return;
    }
    void refreshFace();
    void ctx.api.snapshot().then((s) => { if (s.ok) ctx.store.init(s.data); });
  });
  const controller = new AbortController();
  window.addEventListener('hashchange', () => controller.abort(), { once: true });
  document.addEventListener('keydown', (e) => {
    if (!current()) return;
    if (e.key === 'Escape' && shell.querySelector('[data-wf-run-menu][aria-expanded=true]')) {
      shell.querySelector('[data-wf-run-menu]').setAttribute('aria-expanded', 'false');
      shell.querySelector('[data-wf-run-menu-pop]').hidden = true;
    }
  }, { signal: controller.signal });

  const paintRunControlBox = () => {
    const cEl = shell.querySelector('[data-run-control]');
    if (!cEl) return;
    cEl.querySelectorAll('[data-run-manual]').forEach((btn) => {
      btn.addEventListener('click', async () => {
        const action = btn.getAttribute('data-run-manual');
        const runNoC = Number(run.run != null ? run.run : no) || 0;
        if (!runNoC) return;
        const word = action === 'skip' ? tr('手动继续（跳过等待）') : runRespawnLabel(run, tr);
        const confirmed = await confirmModal({
          title: word,
          body: esc(tr('操作会记录在运行历史中。')),
          confirmText: tr('确认'),
        });
        if (!confirmed) return;
        btn.disabled = true;
        const r = await ctx.api.runManualResume(runNoC, { action, note: 'console run 视图' });
        if (!r.ok) {
          btn.disabled = false;
          toast(esc(tr('动作未受理（') + String(r.error || r.status) + tr('）——run 保持原态，因由见回执。')), 'error');
          return;
        }
        toast(esc(tr('已提交')), 'accent');
        void refreshFace();

      });
    });
    /* #326 P0：结构化表单提交前 diff 预览 + 确认弹窗（危险动作不裸奔）。 */
    const planSaveBtn = cEl.querySelector('[data-plan-save]');
    if (planSaveBtn) planSaveBtn.addEventListener('click', async () => {
      const runNoC = Number(run.run != null ? run.run : no) || 0;
      if (!runNoC) return;
      const { key, item } = planItemFromForm(cEl);
      if (!key) { toast(esc(tr('计划项编号未填——请先填编号再保存。')), 'error'); return; }
      const rows = planItemPreviewWords(run.planItem || null, item);
      if (!rows) { toast(esc(tr('没有需要保存的修改——标题或涉及对象至少填一项。')), 'error'); return; }
      const confirmed = await confirmModal({
        title: tr('保存计划项'),
        body: planItemPreviewHtml(rows, tr),
        confirmText: tr('确认保存'),
      });
      if (!confirmed) return;
      planSaveBtn.disabled = true;
      const r = await ctx.api.runPlanItem(runNoC, { key, item, note: 'console run 视图' });
      planSaveBtn.disabled = false;
      if (!r.ok) {
        toast(esc(tr('保存未受理（') + String(r.error || r.status) + tr('）——计划项整项替换，请核对编号。')), 'error');
        return;
      }
      toast(esc(tr('已保存——变更随介入点留了记录，可追溯。')), 'accent');
    });
    const npSaveBtn = cEl.querySelector('[data-np-save]');
    if (npSaveBtn) npSaveBtn.addEventListener('click', async () => {
      const runNoC = Number(run.run != null ? run.run : no) || 0;
      if (!runNoC) return;
      const phase = ((cEl.querySelector('[data-np-phase]') || {}).value || '').trim();
      const note = ((cEl.querySelector('[data-np-note]') || {}).value || '').trim();
      const raw = (cEl.querySelector('[data-np-params]') || {}).value || '';
      let extra = {};
      let bad = false;
      try { extra = raw.trim() ? JSON.parse(raw) : {}; } catch { bad = true; }
      if (bad) { toast(esc(tr('其他参数不是合法 JSON——请修正或留空。')), 'error'); return; }
      const params = Object.assign({}, extra);
      if (note) params.briefNote = note;
      const pv = nodeParamsPreviewWords(phase, params);
      if (pv.error) { toast(esc(tr(pv.error)), 'error'); return; }
      const confirmed = await confirmModal({
        title: tr('保存节点执行参数'),
        body: planItemPreviewHtml(pv.rows, tr),
        confirmText: tr('确认保存'),
      });
      if (!confirmed) return;
      npSaveBtn.disabled = true;
      const r = await ctx.api.runNodeParams(runNoC, { phase, params, note: 'console run 视图' });
      npSaveBtn.disabled = false;
      if (!r.ok) {
        toast(esc(tr('保存未受理（') + String(r.error || r.status) + tr('）——请核对阶段名。')), 'error');
        return;
      }
      toast(esc(tr('已保存——变更随介入点留了记录，可追溯。')), 'accent');
    });
  };

  if (run) paint();
  else showUnavailable(tr('正在读取运行留痕…'));
  void refreshFace();
  const timer = setInterval(() => {
    if (!current() || (run && isTerminalRun(run.status))) clearInterval(timer);
    else if (!document.hidden) void refreshFace();
  }, 3000);
}

async function startWorkflowAuthoring(ctx) {
  const reply = await ctx.api.request('v1/chat/sessions', { method: 'POST', body: { workflowCreation: true } });
  const id = reply?.data?.sessionId;
  if (!reply?.ok || !id) {
    toast(esc(reply?.data?.error || tr('无法启动工作流创建会话')), 'error');
    return;
  }
  location.hash = '#/session/' + encodeURIComponent(id);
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
       * 详情页按钮走本委托；运行表行内按钮就地绑（行有 data-go，须先拦冒泡）。 */
      const rd = ev.target && ev.target.closest ? ev.target.closest('[data-wf-run-del]') : null;
      if (rd) {
        ev.preventDefault();
        deleteRunFlow(String(rd.getAttribute('data-wf-run-del') || ''), ctx);
        return;
      }
      const btn = ev.target && ev.target.closest ? ev.target.closest('[data-wf-create]') : null;
      if (!btn) return;
      ev.preventDefault();
      if (btn.disabled) return;
      btn.disabled = true;
      void startWorkflowAuthoring(ctx)
        .catch((err) => toast(esc(String(err?.message || err)), 'error'))
        .finally(() => { btn.disabled = false; });
    });
  }
  const p = ctx.params || {};
  if (p.n != null && p.n !== '') w6RunRoute(el, ctx, p, runScreen);
  else if (p.name != null && p.name !== '') detailScreen(el, ctx, p.name);
  else listScreen(el, ctx);
}


/** 相位表内嵌（2026-12-05 用户令「相位表没开」）：恒出——聚合投影 wf.phases（引擎声明权威）
 * 逐相位一行，不依赖 rawYaml 可解析性；declOf 可解析时由流程步骤承载分叉细节，本表只做相位链。 */
function wfPhaseTableHtml(wf) {
  const phases = (wf && Array.isArray(wf.phases)) ? wf.phases : [];
  if (!phases.length) return '<div class="small faint">' + esc(tr('声明未投影相位。')) + '</div>';
  return '<div class="wfv">' + phases.map(function (p, i) {
    return '<div class="wfv-node"><span class="wfv-seq">' + (i + 1) + '.</span>' +
      '<span class="wfv-dot"></span>' +
      '<span class="wfv-name mono">' + esc(String(p)) + '</span></div>';
  }).join('') + '</div>';
}
