/* workflows.js —— 四屏路由入口（列表/详情/运行/render）。共享 helper 迁往 ./workflow-parts.js 原样 re-export；detailScreen 按源码锚测试契约留在本文件。 */
import { esc, trunc, relAge } from '../core/format.js';
import { runDisplayTitle, runManualBadge } from './run-title.js';
import { chip, chipGo, kv, emptyBox, screenHead, involvedRoute } from '../render/chips.js';
import { confirmModal, toast, htmlModal } from './modal.js';
import { t as tr } from '../core/i18n.js';
import { humanWord } from '../core/human-words.js';
import { loadYaml, dumpYaml } from '../render/md.js';
import { deleteNameMatches, refreshSnapshotOf } from './objects.js';
import { workflowStudioHtml, bindWorkflowStudio } from './workflow-config.js';
import { openDocChat } from './doc-chat.js';
import { w6RunRoute } from './router.js';
import { runStatusWord, isApprovalGate, suspendDiagHtml } from './run-identity.js';
import { runApprovalSectionHtml } from './run-approval.js';
import { manualControlCardHtml, planItemFromForm, planItemPreviewWords, planItemPreviewHtml, nodeParamsPreviewWords } from './run-control.js'; // #278 人工介入控制卡（#326 重构）
import { runStatusChipHtml, autoReleaseOf, runNodeOverviewHtml } from './run-status.js'; // #326 状态一致+时间线
import {
  runTriggerTraceHtml, runRelationsGraphHtml, runRawSessionsHtml, extractSessionLogRaw,
  runStatsCardHtml,
} from './run-trace.js';
import {
  wfAnchorOfRoute, wfClock, wfElapsed, wfAttention, phaseGraphHtml, templatesSectionHtml,
  RUN_CLS, REG_CLS, PH_CLS, isTerminalRun, runChip, phChip, wfDesignRoute,
  WF_ALIASES, SESSION_MATCH_WINDOW_MS, wfApiRows, wfApiRuns, wfApiTasks, wfTaskIndex,
  wfTaskKey, wfSessionAnchor, wfRealSession, wfHeadlessChip, wfSessionChip, wfNodeStats,
  wfNodeGraphHtml, bindWfNodeGraph, wfExecState, wfFlowNodesHtml, wfRunNodesHtml,
  wfTasksHtml, wfRunsHtml, wfEditChips, wfRunSpecNodes, wfNodesByPhase,
  wfNodeHistoryLinks, wfNodeDrawerHtml, wfRunNodesGraphHtml, wfNodeLLMPanelHtml, wfTriggerPanelHtml, wfReportSessionHtml,
  wfRunStepsArtifactsHtml, wfNodeRawSessionRef,
} from './workflow-parts.js';
import { wfNodeDeclaredRefs } from './llmpanel-node.js';
import { llmPanelHtml, bindLLMPanel } from './llmpanel.js';
import { humanDurationOf, sortRunsDesc, filterRunsOf, wfTitleMetaHtml } from './issue125-ui.js';
import { wfDrawerPick, wfDrawerClick, wfServiceSpawnAnchor } from './workflow-drawer.js';
import { copyLinkBtn } from '../core/trace.js';
const hashOf = () => (typeof location !== 'undefined' ? location.hash : '');
import { wfEnabledOf, wfDeleteGuardOf, wfActiveRunsOf, wfApplyPayloadOf } from './workflow-manage.js';
import { runGrantedInLedger } from './approvals-model.js';
import { wfTabNames, wfTabsHtml, wfPagerHtml, wfPageSlice, wfRunsQuery, wfRunRowHtml, wfRunningCount } from './workflow-runs-ui.js';
import { listScreen, deleteRunFlow } from './workflow-list-screen.js';
import { wfFlowVerticalHtml } from './workflow-flow-vertical.js';
import { bindManualRun, wfDesignDocsHtml, wfManualRunBtnHtml } from './workflow-actions.js';
import { bindDesignFacet } from './design-facet.js';
/* #387：编辑设计按钮（approvalGate 鉴权）+ YAML 展示面收口（唯一 scheme 声明只读块）单源。 */
import {
  wfDesignEditBtnHtml, wfDesignGateChipHtml, wfSchemeDeclHtml, bindWfDesignEdit,
} from './wf-design-edit.js';
// 原导出面原样保留（main.js / events.js / 既有测试均从本文件 import）。
export {
  wfAnchorOfRoute, wfClock, wfElapsed, wfAttention, phaseGraphHtml, templatesSectionHtml,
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
function detailScreen(el, ctx, name) {
  const stamp = '#' + (++wfDetailSeq);
  el.setAttribute('data-wf-detail-stamp', stamp);
  el.innerHTML = '<div class="view-inner">' +
    screenHead(tr('工作流'), String(name), chipGo(tr('← 工作流'), 'workflows', 'mute', false)) +
    '<div data-wf-detail><div class="small faint">' + esc(tr('工作流现读中…（定义/运行/任务）')) + '</div></div></div>';
  (async () => {
    // #313 runs 读面下推：按本 workflow 名服务端过滤 + 瘦投影 + 反向分页（首屏 50 条，
    // 更早走「加载更早」before 页）——不再全库拉 8.4MB 前端自滤。别名 wf 首屏 0 条时
    // 用生效名补拉一次（store 行落的是生效名）。
    const fetchRunsPage = (wfName, before) => (ctx.api.workflowRunsPage
      ? ctx.api.workflowRunsPage({ workflow: String(wfName || name), limit: 50, before })
      : ctx.api.workflowRuns());
    const [wfsRes, runsRes, tasksRes, wfdRes, ddRes] = await Promise.all([
      ctx.api.workflows(), fetchRunsPage(name), ctx.api.tasks(),
      ctx.api.listObjects ? ctx.api.listObjects('WorkflowDesign', '') : Promise.resolve({ ok: false, status: 0 }),
      ctx.api.designDocs ? ctx.api.designDocs() : Promise.resolve({ ok: false, status: 0 }),
    ]);
    if (!el.isConnected || el.getAttribute('data-wf-detail-stamp') !== stamp) return;
    const rows = wfApiRows(wfsRes);
    let runsAll = wfApiRuns(runsRes);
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
    const usedName = wf ? String(wf.name) : String(alias || name);
    // #313 别名补拉：URL 名 ≠ store 行 workflow 名（历史别名）且首屏过滤空 → 按生效名再读一次。
    if (usedName !== String(name) && !runsAll.length && runsRes && runsRes.ok) {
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
    // #114 头部操作条：启用/停用（草稿改 spec.enabled → Apply）+ #387 编辑设计（approvalGate 鉴权）+ 删除（guard 收口）。
    const toggleBtn = '<button type="button" class="btn btn-chip sm" data-wf-toggle enabled="' + (enabled ? '1' : '0') + '" title="' +
      esc(tr('切换生效态：草稿改 spec.enabled → 保存（版本变化报冲突）')) + '">' +
      esc(enabled ? tr('停用') : tr('启用')) + '</button>';
    const wfSpec = (wf.spec && typeof wf.spec === 'object') ? wf.spec : {};
    const wfDesignRef = String(wfSpec.designRef || '');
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
      designEditBtn + ' ' + toggleBtn + ' ' + delBtn + ' ' +
      /* 手动触发（用户裁决功能）：timer 型免确认直触 / 事件型开选事件填参面板 */
      wfManualRunBtnHtml(wf) + '</div></div>' +
      '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('定义')) + '</span><span class="h-right">' +
      esc(tr('编辑走设计文档')) + '</span></div><div class="card-b">' + kv(kvRows) +
      /* #387 YAML 展示唯一面：只读折叠 scheme 声明（管理员手改入口降级收起在块内）。 */
      wfSchemeDeclHtml(wf.rawYaml) + '</div></div>' +
      wfDesignDocsHtml(usedName, (wfdRes && wfdRes.ok && wfdRes.data && Array.isArray(wfdRes.data.objects)) ? wfdRes.data.objects : [], repoDocs) +
      /* #277 验收 1：workflow 详情页直显设计分面卡（设计文档正文内嵌，非仅 chip 链接）。 */
      '<div data-wf-design-facet></div>' +
      '<h2 class="sec-title">' + esc(tr('相位表')) + '</h2><div class="card"><div class="card-h"><span class="h-title">' + esc(tr('相位表')) + '</span></div><div class="card-b">' + wfPhaseTableHtml(wf) + '</div></div>' +
      '<h2 class="sec-title">' + esc(tr('流程步骤')) + '</h2><div class="card"><div class="card-h"><span class="h-title">' + esc(tr('流程步骤')) + '</span></div><div class="card-b">' + wfFlowVerticalHtml(wf) + '</div></div>' +
      '<h2 class="sec-title">' + esc(tr('执行用到的连接')) + '</h2><div class="card"><div class="card-h"><span class="h-title">' + esc(tr('执行用到的连接')) + '</span></div><div class="card-b">' + wfFlowNodesHtml(wf, execState) + '</div></div>' +
      // R-UX-10 二次收紧（2026-11-28）：配置详情表单（studio A–F 节+YAML 手改）默认不展示——
      // DOM 整体挂隐藏位，「配置详情」按钮点击移入弹窗（绑定随节点保留，关闭归位）。
      '<div data-wf-studio-holder style="display:none">' + workflowStudioHtml(wf, usedName) + '</div>' +
      (tasksHtml || (runs.length ? '<div class="small faint">' + esc(tr('运行未关联 Task 对象（触发源=Proposal/Template/其他——见运行 involved）。')) + '</div>' : '')) +
      (runsHtml || '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('运行记录')) + '</span></div><div class="card-b"><div class="small faint">' +
        esc(tr('该 workflow 暂无运行记录——')) + (execState.state === 'unbound' ? esc(execState.note) : '') +
        '</div></div></div>') +
      /* #313 真分页「加载更早」：before 反向页追加（瘦投影词形一致），到最早=按钮不画。 */
      '<div data-wf-runs-more></div>';
    bindWfNodeGraph(el, runs, taskIdx, usedName, sessionRows);
    bindManualRun(el, ctx, wf, usedName);
    // #313 「加载更早」真分页：before=页尾最小 run 反向页，追加渲染（同瘦投影词形），
    // 按钮随 hasMore 消失——runs 列表不再是一刀 limit 全量。
    const paintRunsMore = () => {
      const moreBox = detail.querySelector('[data-wf-runs-more]');
      if (!moreBox) return;
      if (!runsHasMore || !runs.length) { moreBox.innerHTML = ''; return; }
      moreBox.innerHTML = '<div style="margin:8px 0"><button type="button" class="btn btn-ghost sm" data-wf-runs-older>' +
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
          // 就地整卡重画（wfRunsHtml 全量重渲——绑定随之重挂）。
          const cardH = Array.from(detail.querySelectorAll('h2.sec-title')).find((h) => h.textContent.indexOf(tr('运行记录')) === 0);
          if (cardH && cardH.nextElementSibling && cardH.nextElementSibling.classList.contains('card')) {
            cardH.nextElementSibling.outerHTML = wfRunsHtml(runs, taskIdx, sessionRows) || cardH.nextElementSibling.outerHTML;
            bindWfNodeGraph(el, runs, taskIdx, usedName, sessionRows);
          }
          paintRunsMore();
        } catch {
          if (el.isConnected && btn.isConnected) { btn.disabled = false; btn.textContent = tr('加载更早的运行'); }
        }
      });
    };
    paintRunsMore();
    void bindDesignFacet(ctx, el, 'Workflow', usedName); // #277：设计分面（设计态默认页/运行时态 tab）异步回填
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
function bindDocLinks(scopeEl, ctx) {
  scopeEl.querySelectorAll('[data-go]').forEach((n) => {
    n.addEventListener('click', () => ctx.go(n.getAttribute('data-go')));
  });
}
function runScreen(el, ctx, name, no, exactRun, fromArchive) {
  const runs = ctx.store.runs().filter((r) => String(r && (r.workflow || r.name || '')) === String(name));
  const run = exactRun || runs.find((r) => String(r.run != null ? r.run : (r.no != null ? r.no : '')) === String(no));
  if (!run) {
    el.innerHTML = '<div class="view-inner">' +
      '<div class="run-hero"><div class="rh-top">' + chipGo(tr('← ' + String(name)), 'wf/' + encodeURIComponent(String(name)), 'mute', false) + '</div>' +
      '<div class="rh-title">' + esc(String(name)) + ' <span class="rh-run">#' + esc(String(no)) + '</span></div></div>' +
      emptyBox(tr('运行记录不在册'), tr('暂无此运行记录（可能已归档）——正在回源运行留痕库读档…')) + '</div>';
    /* #303 P2-6 归档 run 深链回退读面：内存环未命中时回源单 run 全留痕读面
     *（后端 findRunForTrace 已回查 rt_run_records 持久表）——读档命中=整页重绘为归档 run；
     * 留痕库也未命中=保留本空态（诚实缺席，不装图）。 */
    const runNo0 = Number(no) || 0;
    if (runNo0 > 0 && ctx.api && typeof ctx.api.workflowRunTrace === 'function') {
      ctx.api.workflowRunTrace(runNo0).then((r) => {
        if (!el.isConnected || !r || !r.ok || !(r.data && r.data.run)) return;
        const rec = r.data.run;
        const archived = Object.assign({}, rec);
        archived.archived = true;
        runScreen(el, ctx, String(rec.workflow || name), String(runNo0), archived, true);
      }).catch(() => { /* 留痕读档失败=保留空态词形 */ });
    }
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
    /* #339 详情主标题=任务名（title 在=任务名+「已手动重命名」注记；wf+#run 降级小字；
     * 右键重命名锚）。 */
    '<div class="rh-title"><span data-run-title="1" data-run="' + esc(String(run.run != null ? run.run : no)) + '" title="' + esc(tr('右键可重命名')) + '">' +
    esc(trunc(runDisplayTitle(run), 40)) + '</span>' + runManualBadge(run) +
    ' <span class="small faint mono">' + esc(String(name)) + ' #' + esc(String(run.run != null ? run.run : no)) + '</span>' +
    runStatusChipHtml(run, tr) + (fromArchive || run.archived ? ' ' + chip(tr('归档读档'), 'mute') : '') + '</div>' +
    '<div class="rh-meta">' +
    (startedAt ? '<span>' + esc(tr('开始于')) + ' ' + esc(relAge(startedAt) || String(startedAt)) + '</span>' : '') +
    (run.error ? '<span class="rh-err">' + esc(trunc(String(run.error), 120)) + '</span>' : '') +
    (st === 'suspended' && (canGate || grantedInLedger) ? '<span class="ref-chip"' + (canGate ? ' data-go="' + esc(approvalRoute) + '"' : '') + '>' + esc(tr(canGate ? '去审批 →' : '已批准（ApprovalGranted 在账）——等待引擎续跑')) + '</span>' : '') +
    '</div>' +
    /* 2026-12-02 用户令「运行时也可以删除」：详情页删除入口（终态才给；在途不渲染）。
     * #303 P1-1 收口：红色破坏性动作不再裸露在标题下——收进「…」操作菜单，
     * 点开才可见；执行仍走 deleteRunFlow（输入 run 号逐字确认）。 */
    (isTerminalRun(run.status || run.state || run.phase)
      ? '<div class="dh-actions" style="margin-top:10px;position:relative">' +
        '<button class="btn btn-ghost sm" data-wf-run-menu aria-haspopup="true" aria-expanded="false" title="' +
        esc(tr('本条运行记录的操作')) + '">…</button>' +
        '<div data-wf-run-menu-pop style="display:none;position:absolute;z-index:20;top:calc(100% + 4px);left:0;' +
        'background:var(--ds-bg,#fff);border:1px solid rgba(0,0,0,.15);border-radius:8px;padding:8px;box-shadow:0 6px 18px rgba(0,0,0,.12)">' +
        '<button class="btn btn-ghost btn-danger sm" data-wf-run-del="' + esc(String(run.run != null ? run.run : no)) + '" data-nogo="1">' +
        esc(tr('删除这条运行记录')) + '</button></div></div>'
      : '') +
    (canGate
      ? '<div class="dh-actions" style="margin-top:10px">' +
        '<button class="btn btn-primary sm" data-gate-act="grant">' + esc(tr('批准继续')) + '</button> ' +
        '<button class="btn btn-ghost btn-danger sm" data-gate-act="reject">' + esc(tr('驳回终止')) + '</button> ' +
        '<span class="small faint mono">' + esc(tr('批闸锚：')) + esc(gateAnchor) + '</span></div>'
      : '') +
    '</div>' +
    /* 2026-12-05 #276 触发溯源（为什么触发） */
    '<div data-run-trigger-trace></div>' +
    /* #282 run 运行统计卡（时长 + token 消耗——缺席=「无记录」不是 0） */
    '<div data-run-stats></div>' +
    /* #278 人工介入控制卡（手动继续/重派节点 + 修改下一步——挂起 run 才渲染） */
    '<div data-run-control></div>' +
    /* 2026-12-02 用户令：审批常驻区（不再只在 suspended+闸 时冒一个 chip）——已批/已驳/无闸都有话说。 */
    runApprovalSectionHtml(run, ctx.store, tr) +
    /* #147 单画布工作台（默认）：节点+产物 chip+状态一画布，滚轮缩放/拖拽平移；
     * 列表视图兜底（无鼠标/aria）；#80 三层抽屉复用 wfNodeDrawerHtml 不改语义。 */
    '<h2 class="sec-title">' + esc(tr("流程步骤与产物")) + "</h2><div class=\"card\"><div class=\"card-h\"><span class=\"h-title\">" + esc(tr("流程步骤与产物")) + "</span></div><div class=\"card-b\" data-run-steps-art><div class=\"small faint\">" + esc(tr("现读中…")) + "</div></div></div>" +
    /* #303 P3-7 子链产物摘要（父 run 视图聚合 fanout 子 run 产物——trace 注水后懒取回填） */
    '<div data-run-sub-arts></div>' +
    /* #276 关联图（Commit · Issue · 文档）+ 原始会话对话（Raw Transcript） */
    '<div data-run-relations></div>' +
    '<div data-run-raw-sessions></div>' +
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
  /* #303 P1-1 「…」操作菜单开合（点外收起；删除项点击仍走全局 deleteRunFlow 委托）。 */
  const menuBtn = el.querySelector('[data-wf-run-menu]');
  const menuPop = el.querySelector('[data-wf-run-menu-pop]');
  if (menuBtn && menuPop) {
    const closeMenu = () => { menuPop.style.display = 'none'; menuBtn.setAttribute('aria-expanded', 'false'); };
    menuBtn.addEventListener('click', (ev) => {
      ev.stopPropagation();
      const open = menuPop.style.display !== 'none';
      menuPop.style.display = open ? 'none' : 'block';
      menuBtn.setAttribute('aria-expanded', open ? 'false' : 'true');
    });
    if (typeof document !== 'undefined') document.addEventListener('click', (ev) => {
      if (!menuPop.contains(ev.target) && ev.target !== menuBtn) closeMenu();
    }, { once: false });
  }
  /* #303 P3-7 父 run 聚合子链产物摘要：逐子 run 懒取 trace（≤8 个，读失败=该行诚实缺席），
   * 每子 run 一行——run 深链 chip + 产物 chips（kind/name 直连文档读面）。 */
  const hydrateSubRunArts = () => {
    const box = el.querySelector('[data-run-sub-arts]');
    if (!box || !el.isConnected) return;
    const subs = Array.isArray(run.subRuns) ? run.subRuns : [];
    if (!subs.length) { box.innerHTML = ''; return; }
    box.innerHTML = '<div class="card" style="margin-bottom:16px"><div class="card-h"><span class="h-title">' +
      esc(tr('子链产物摘要')) + '</span><span class="h-right"><span class="small faint">' +
      esc(tr('子 run 产物在各自运行里落稿——此处逐条聚合')) + '</span></span></div>' +
      '<div class="card-b" data-sub-arts-body><div class="small faint">' + esc(tr('子 run 产物现读中…')) + '</div></div></div>';
    const body = box.querySelector('[data-sub-arts-body]');
    if (!body) return;
    const cap = subs.slice(0, 8);
    Promise.all(cap.map((s) => {
      const srNo = Number(s && (s.run != null ? s.run : (s.Run != null ? s.Run : 0))) || 0;
      if (!(srNo > 0) || !(ctx.api && typeof ctx.api.workflowRunTrace === 'function')) return Promise.resolve({ s, srNo, arts: [] });
      return ctx.api.workflowRunTrace(srNo).then((r) => ({
        s, srNo, wf: String((r && r.data && r.data.run && r.data.run.workflow) || run.workflow || ''),
        st: String((s && (s.status || s.Status)) || ''),
        key: String((s && (s.itemKey || s.ItemKey)) || ''),
        arts: ((r && r.data && r.data.run && r.data.run.nodeArtifacts) || []),
      })).catch(() => ({ s, srNo, arts: [], missed: true }));
    })).then((rows) => {
      if (!el.isConnected) return;
      body.innerHTML = rows.map((row) => {
        const label = '#' + String(row.srNo) + (row.key ? ' (' + row.key + ')' : '') + (row.st ? ' · ' + row.st : '');
        const link = row.wf
          ? chipGo(label, 'wf/' + encodeURIComponent(row.wf) + '/r/' + encodeURIComponent(String(row.srNo)),
            row.st === 'converged' ? 'ok' : (row.st === 'failed' ? 'danger' : 'mute'), true)
          : '<span class="chip tiny mute mono">' + esc(label) + '</span>';
        const artsHtml = (row.arts || []).length
          ? row.arts.map((d) => chipGo(String(d.kind || '') + '/' + trunc(String(d.name || ''), 36),
            'doc/' + encodeURIComponent(String(d.kind || '')) + '/' + encodeURIComponent(String(d.scope || 'global')) + '/' + encodeURIComponent(String(d.name || '')),
            d.role === 'defer' ? 'warn' : 'acc', true, String(d.kind || '') + '/' + String(d.scope || 'global') + '/' + String(d.name || ''))).join(' ')
          : '<span class="small faint">' + esc(row.missed ? tr('产物读取失败') : tr('暂无产物')) + '</span>';
        return '<div class="wfv-node" style="display:flex;flex-wrap:wrap;align-items:center;gap:6px;border:1px solid rgba(0,0,0,.08);border-radius:8px;padding:6px 8px;margin-bottom:6px">' +
          '<span class="chip tiny mute">' + esc(tr('子 run')) + '</span>' + link +
          '<span style="display:flex;flex-wrap:wrap;gap:6px;margin-left:auto">' + artsHtml + '</span></div>';
      }).join('');
    }).catch(() => { /* 聚合失败=保留现读中词形，不装空 */ });
  };
  let wfDecl = null;       // 详情面 wf 行懒取（spec.phases/transitions 富声明兜底源）
  let runTrace = null;     // #276 单 run 全留痕读面（GET /v1/workflows/runs/{run}/trace）
  const paintTraceCards = () => {
    const tEl = el.querySelector('[data-run-trigger-trace]');
    if (tEl) tEl.innerHTML = runTriggerTraceHtml(run, runTrace, tr);
    // #282 统计卡随 trace 现读重绘（llmSnapshots 全量在 run 载荷即出首绘）。
    const statsEl = el.querySelector('[data-run-stats]');
    if (statsEl) statsEl.innerHTML = runStatsCardHtml(run, tr);
    paintRunControlBox();
    const rEl = el.querySelector('[data-run-relations]');
    if (rEl) rEl.innerHTML = runRelationsGraphHtml(run, runTrace, ctx.store.objects(), tr);
    const rsEl = el.querySelector('[data-run-raw-sessions]');
    if (rsEl) {
      rsEl.innerHTML = runRawSessionsHtml(run, runTrace, tr);
      rsEl.querySelectorAll('[data-raw-sess-toggle]').forEach((btn) => {
        btn.addEventListener('click', async () => {
          const docName = btn.getAttribute('data-raw-sess-toggle');
          const docScope = btn.getAttribute('data-raw-sess-scope') || 'global';
          const box = rsEl.querySelector('[data-raw-sess-body="' + CSS.escape(docName) + '"]');
          if (!box) return;
          if (box.style.display !== 'none') {
            box.style.display = 'none';
            btn.textContent = tr('展开原始对话');
            return;
          }
          box.style.display = 'block';
          btn.textContent = tr('收起原始对话');
          if (box.getAttribute('data-loaded') === '1') return;
          box.innerHTML = '<div class="small faint">' + esc(tr('原始会话对话现读中…')) + '</div>';
          try {
            const res = ctx.api && ctx.api.object ? await ctx.api.object('SessionLog', docScope, docName) : null;
            if (!box.isConnected) return;
            const rawYaml = (res && res.ok && res.data && (res.data.content || res.data.raw)) || '';
            const rawText = sessionLogTranscriptOf(rawYaml) || extractSessionLogRaw(rawYaml);
            box.setAttribute('data-loaded', '1');
            box.innerHTML = rawText
              ? '<pre class="mono small" style="white-space:pre-wrap;max-height:480px;overflow:auto;padding:8px;border-radius:6px;background:rgba(0,0,0,.04);margin:0">' + esc(rawText) + '</pre>'
              : '<div class="small faint">' + esc(tr('原始会话内容为空或读取失败。')) + '</div>';
          } catch {
            if (box.isConnected) box.innerHTML = '<div class="small faint">' + esc(tr('原始会话读取失败。')) + '</div>';
          }
        });
      });
    }
  };
  /* 2026-12-05 用户令：运行画布删除——节点导航只走「流程步骤与产物」竖列，点击行展开抽屉看该节点报告 */
  const lineEl = el.querySelector('[data-run-steps-art]');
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
      const stepsEl0 = el.querySelector('[data-run-steps-art]');
      if (stepsEl0) stepsEl0.innerHTML = '<div class="small faint">' + esc(tr('该运行未声明节点链。')) + '</div>';
      paintNow(); return;
    }
    const objects = ctx.store.objects();
    const stepsEl = el.querySelector('[data-run-steps-art]');
    if (stepsEl) {
      /* #326 P1-6：横向节点时间线（到达亮/未达灰/失败红/挂起黄）置顶；竖列只铺到达/当前节点。 */
      stepsEl.innerHTML = runNodeOverviewHtml(run, sel.nodes, tr) +
        wfRunStepsArtifactsHtml(run, sel.nodes, links, objects, runTrace, ctx.store) +
        '<div data-run-node-drawer>' +
        wfNodeDrawerHtml(run, sel.nodes.find((n) => n.key === sel.key) || sel.nodes[0], links, objects,
          { events: ctx.store.events() }) + '</div>'; // #152 类型化报告：每节点点击行下展示该节点报告抽屉
      stepsEl.querySelectorAll('[data-rn-node]').forEach((n) => {
        n.addEventListener('click', () => {
          const key = n.getAttribute('data-rn-node');
          sel.key = key; sel.pinned = true;
          paintLine();
        });
      });
    }
    el.querySelectorAll('[data-rn-node]').forEach((n) => {
      n.addEventListener('click', () => {
        Object.assign(sel, wfDrawerClick(sel, n.getAttribute('data-rn-node')));
        paintLine(); hydrateNodeLayers();
      });
    });
    paintNow(); hydrateNodeLayers();
  };

  /* 三层注水（②只读会话 ③日志——①文档锚已在抽屉静态渲染）：
   * transcript 走 chatFaces
   * 日志=窗口事件按 involved/type 过滤（事件缺席=空态，不造日志行）。 */
  const faces = (typeof window !== 'undefined' && window.__CC && window.__CC.chatFaces) || null;
  const hydrateNodeLayers = async () => {
    const node = sel.nodes.find((n) => n.key === sel.key);
    if (!node) return;
    const links = wfNodeHistoryLinks(run, wfNodesByPhase(sel.nodes));
    // #148 执行期锚现读：service 拉起投影按 run+node 取锚（转录可读）+宿主日志路径（缺席兜底）。
    // 读失败=锚缺席诚实空态；history 锚（退出后回填）仍作次级来源。
    let spawnAnchor = { sid: '', logPath: '', status: '' };
    if (ctx.api.serviceSpawns) {
      try {
        spawnAnchor = wfServiceSpawnAnchor(await ctx.api.serviceSpawns(), run.run, node.key);
      } catch { /* service-spawns 面缺席/读失败=锚缺席 */ }
    }
    const sid = spawnAnchor.sid || links.sessionOf.get(node.key) || (node.phase === run.phase ? String(run.sessionId || '') : '');
    const reportSess = el.querySelector('[data-rn-report-session="' + CSS.escape(node.key) + '"]'); if (reportSess) reportSess.innerHTML = wfReportSessionHtml(sid, spawnAnchor.logPath); // #152 报告面回填
    // #331 会话落稿锚：service 会话（含 pid:/inner: 等非 session-* 锚）正文在 SessionLog artifact——
    // 「只读会话」面消费它，不再恒显「本节点未拉起会话」。
    const rawRef = wfNodeRawSessionRef(run, node);
    const renderArtifact = async () => {
      const docName = String((rawRef && rawRef.docName) || '');
      if (!docName || !ctx.api || !ctx.api.object) return false;
      sessBox.innerHTML = '<div class="small faint">' + esc(tr('会话正文现读中…')) + '</div>';
      try {
        const res = await ctx.api.object(String(rawRef.docKind || 'SessionLog'), String(rawRef.docScope || 'global'), docName);
        if (!sessBox.isConnected) return true;
        const rawYaml = (res && res.ok && res.data && (res.data.content || res.data.raw)) || '';
        const text = sessionLogTranscriptOf(rawYaml);
        // 截断+全文入口（正文可能 500KB——抽屉只铺前 4KB，完整对话从「打开会话全文」进）。
        const MAX = 4096;
        const clip = text.length > MAX ? text.slice(0, MAX) + '\n…（已截断，完整正文从会话全文入口进）' : text;
        const fullLink = chipGo(tr('打开会话全文'), 'doc/' + encodeURIComponent(String(rawRef.docKind || 'SessionLog')) +
          '/' + encodeURIComponent(String(rawRef.docScope || 'global')) + '/' + encodeURIComponent(docName), 'mute', true);
        sessBox.innerHTML = (clip
          ? '<div class="w5run-transcript" data-rn-transcript="' + esc(node.key) + '" data-rn-source="sessionlog">' +
            '<pre class="mono small" style="white-space:pre-wrap;max-height:320px;overflow:auto;padding:8px;border-radius:6px;background:rgba(0,0,0,.04);margin:0">' + esc(clip) + '</pre></div>'
          : '<div class="small faint">' + esc(tr('会话正文为空或未捕获——不编造对话。')) + '</div>') +
          '<div style="margin-top:4px">' + fullLink + '</div>';
      } catch {
        if (sessBox.isConnected) sessBox.innerHTML = '<div class="small faint">' + esc(tr('会话正文读取失败。')) + '</div>';
      }
      return true;
    };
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
          // #331 活体转录读不到正文时（宿主通道缺席/旧代 run），回落 SessionLog artifact。
          if (!evs.length && rawRef) await renderArtifact();
        } catch {
          if (sessBox.isConnected) sessBox.innerHTML = '<div class="small faint">' + esc(tr('会话转录读取失败，未记录。')) + '</div>';
          if (rawRef) await renderArtifact();
        }
      } else if (rawRef) {
        // #331 service 会话落稿面（pid/inner 等非 session-* 锚的服务会话正文）。
        await renderArtifact();
      } else if (spawnAnchor.logPath) {
        // #148 兜底：锚登记失败但宿主日志在场——显式示缺口与路径。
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
        trans.slice(0, 30).map((x) => {
          const at = String((x && (x.at || x.ts || x.time)) || '');
          const from = String((x && (x.from || x.fromPhase)) || '—');
          const to = String((x && (x.to || x.toPhase || x.phase)) || '—');
          const on = String((x && x.on) || '');
          const actor = String((x && x.actor) || '');
          const note = String((x && x.note) || '');
          return '<div class="tl-row"><div class="tl-dot"></div><div class="tl-main"><b>' + esc(from) + ' → ' + esc(to) + '</b>' +
            (on ? ' <span class="chip tiny mute mono">' + esc(on) + '</span>' : '') +
            (actor ? ' <span class="small mono faint">' + esc(actor) + '</span>' : '') +
            (note ? '<div class="mr-sub small">' + esc(trunc(note, 120)) + '</div>' : '') +
            '</div>' +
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
  /* #278 人工介入控制卡渲染+动作接线（随 run 现势重绘；提交→留痕→runs 面重注水）。 */
  const paintRunControlBox = () => {
    const cEl = el.querySelector('[data-run-control]');
    if (!cEl) return;
    cEl.innerHTML = manualControlCardHtml(run, tr);
    cEl.querySelectorAll('[data-run-manual]').forEach((btn) => {
      btn.addEventListener('click', async () => {
        const action = btn.getAttribute('data-run-manual');
        const runNoC = Number(run.run != null ? run.run : no) || 0;
        if (!runNoC) return;
        const word = action === 'skip' ? tr('手动继续（跳过等待）') : tr('重派本节点 session');
        const confirmed = await confirmModal({
          title: word,
          body: esc(word + tr('？——动作走引擎既有通路落痕（history on=manual-resume + 介入点），不旁路状态机。')),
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
        toast(esc(tr('已受理——history 已落 manual-resume 留痕行。')), 'accent');
        refreshFace();
        ctx.api.workflowRunTrace(runNoC).then((trc) => {
          if (trc && trc.ok && trc.data && trc.data.run && Array.isArray(trc.data.run.interventions)) {
            run.interventions = trc.data.run.interventions;
            paintTraceCards();
          }
        }).catch(() => { /* 介入点懒取失败不阻塞 */ });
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
  paintTraceCards(); paintTrigger(); paintLine(); paintNow(); paintTl();
  /* #276 单 run 全留痕现读注水（含历史环外 run、人工介入、raw session、commit/issue 关联图）。 */
  if (ctx.api && typeof ctx.api.workflowRunTrace === 'function') {
    ctx.api.workflowRunTrace(no).then((r) => {
      if (!el.isConnected || !r || !r.ok || !r.data) return;
      runTrace = r.data;
      if (r.data.run) {
        if (Array.isArray(r.data.run.history)) run.history = r.data.run.history;
        if (Array.isArray(r.data.run.interventions)) run.interventions = r.data.run.interventions;
        if (Array.isArray(r.data.run.nodeArtifacts)) run.nodeArtifacts = r.data.run.nodeArtifacts;
        if (Array.isArray(r.data.run.rawSessions)) run.rawSessions = r.data.run.rawSessions;
        if (r.data.run.relations) run.relations = r.data.run.relations;
        if (r.data.run.failureReason) run.failureReason = r.data.run.failureReason;
        if (r.data.run.failureEvidence) run.failureEvidence = r.data.run.failureEvidence;
        if (r.data.run.deliveryStatus) run.deliveryStatus = r.data.run.deliveryStatus;
        if (Array.isArray(r.data.run.subRuns)) run.subRuns = r.data.run.subRuns; // #303 P3-7 聚合子链产物用
      }
      paintTraceCards(); paintLine(); paintTl();
      hydrateSubRunArts();
    }).catch(() => { /* 留痕懒取失败不阻塞主视图 */ });
  }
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
  /* runs face 现读重注水（phases/phase/status/involved/transitions——字段缺席=保留原值不编造）。
   * #338：按号下推现读（run=<n> 瘦词面行级响应），不再拉全量列表 bootstrap——重载荷
   * （history/llmSnapshots 等）由上方 workflowRunTrace 单 run 面注水，列表词形不重复扛。 */
  const refreshFace = () => (ctx.api.workflowRunsPage
    ? ctx.api.workflowRunsPage({ run: no, limit: 5 })
    : ctx.api.workflowRuns()).then((r) => {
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
    run.interventions = Array.isArray(full.interventions) ? full.interventions : run.interventions;
    run.nodeArtifacts = Array.isArray(full.nodeArtifacts) ? full.nodeArtifacts : run.nodeArtifacts;
    run.rawSessions = Array.isArray(full.rawSessions) ? full.rawSessions : run.rawSessions;
    run.relations = full.relations || run.relations;
    const sessionBox = el.querySelector('[data-run-session]');
    if (sessionBox) sessionBox.innerHTML = wfSessionChip(run.sessionId);
    const nodeBox = el.querySelector('[data-run-node-sessions]');
    if (nodeBox && wfTaskKey(run.involved)) nodeBox.innerHTML = wfRunNodesHtml(run, nodeTask, nodeSessionRows);
    paintTraceCards(); paintTrigger(); paintLine(); paintNow(); paintTl();
  });
  refreshFace();
  /* #326 P0-2 状态一致：挂起 run 每 3s 轻刷 runs 读面——grant-memory 自动放行后
   * 详情/卡片 3s 内翻「已自动放行 · 续行中」，不残留人工介入观感。run 离开挂起态/页面卸载即停。 */
  if (typeof setInterval === 'function') {
    const pollTimer = setInterval(() => {
      if (!el.isConnected || String(run.status || '') !== 'suspended') { clearInterval(pollTimer); return; }
      Promise.resolve(refreshFace()).catch(() => { /* 读面抖动=下一拍再试 */ });
    }, 3000);
    if (typeof document !== 'undefined') document.addEventListener('visibilitychange', () => {
      if (document.hidden) clearInterval(pollTimer);
    }, { once: true });
  }
  /* 批闸动作（hero 按钮——confirmModal 写明副作用；失败=显式 toast ；成功=runs 面重注水+快照重读。
   * 2026-11-28 弹窗裁决——style.md §3.3：原生 confirm/alert 禁用） */
  el.querySelectorAll('[data-gate-act]').forEach((btn) => {
    btn.addEventListener('click', async () => {
      const grant = btn.getAttribute('data-gate-act') === 'grant';
      const confirmed = await confirmModal({
        title: grant ? tr('批准继续') : tr('驳回终止'),
        body: esc(grant
          ? tr('确认批准继续？') + gateAnchor + tr('——批准后这条运行会从当前等待点继续往下执行。')
          : tr('确认驳回终止？') + gateAnchor + tr('——驳回后这条运行会立即终止并标记为失败，不能恢复。')),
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
    // #458 语法糖：按创建人 role 预填候选（纯 UI——机制层无创建人概念，落库走标准 apply
    // 超面被人审拦；预填只收敛敲错面，不放大任何授权）。
    '<div class="small faint" data-wfc-roles></div>' +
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
  const rolesEl = modal.querySelector('[data-wfc-roles]');
  const close = () => modal.remove();
  yamlTa.value = wfCreateTemplate('');
  nameInp.addEventListener('input', () => {
    const n = String(nameInp.value || '').trim();
    if (n) yamlTa.value = wfCreateTemplate(n);
  });
  modal.querySelector('[data-wfc-mask]').addEventListener('click', close);
  modal.querySelector('[data-wfc="cancel"]').addEventListener('click', close);
  // #458 语法糖半边：登录态 me 的 roles → 候选提示行（只读展示不注入 YAML——候选作用=
  // 提醒创建人自己的授权边界；声明照写，超面 apply 人审拦）。me 缺席/未登录=行隐藏。
  if (rolesEl && ctx && ctx.api && ctx.api.usersMe) {
    ctx.api.usersMe().then((r) => {
      const roles = r && r.ok && r.data && Array.isArray(r.data.roles) ? r.data.roles : [];
      if (roles.length) rolesEl.textContent = tr('你的 role 候选：') + roles.join('、') + tr('（预填提示——落库走标准 apply，超面被人审拦）');
    }).catch(() => { /* 未登录=不提示（诚实缺席） */ });
  }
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
      openWfCreateModal(ctx, () => { if (typeof location !== 'undefined') location.reload(); });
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
