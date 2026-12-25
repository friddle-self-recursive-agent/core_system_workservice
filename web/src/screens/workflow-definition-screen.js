import { displayButton, editDisplay, displayDescription } from './workflow-display.js';
import { esc, relAge } from '../core/format.js';
import { chip, chipGo, kv, emptyBox, screenHead, objRoute, objectBrowseRoute } from '../render/chips.js';
import { confirmModal, toast, htmlModal } from './modal.js';
import { t as tr } from '../core/i18n.js';
import { humanWord } from '../core/human-words.js';
import { loadYaml, dumpYaml } from '../render/md.js';
import { deleteNameMatches, refreshSnapshotOf } from './objects.js';
import { workflowStudioHtml, bindWorkflowStudio } from './workflow-config.js';
import { openDocChat } from './doc-chat.js';
import {
  phaseFilteredRuns, wfPhaseRunsHtml, paintPhaseTabsHtml, runChip,
  WF_ALIASES, wfApiRows, wfApiRuns, wfApiTasks, wfTaskIndex, wfTaskKey,
  bindWfNodeGraph, wfExecState, wfFlowNodesHtml, wfTasksHtml, wfRunsHtml, wfEditChips,
} from './workflow-parts.js';
import { wfTitleMetaHtml } from './issue125-ui.js';
import { wfEnabledOf, wfDeleteGuardOf, wfActiveRunsOf, wfApplyPayloadOf } from './workflow-manage.js';
import { wfFlowVerticalHtml } from './workflow-flow-vertical.js';
import { bindManualRun, wfDesignDocsHtml, wfManualRunBtnHtml } from './workflow-actions.js';
import { bindDesignFacet, designFacetCardHtml } from './design-facet.js';
import { runConfigEditorLink } from './run-config-preview.js';
import {
  wfDesignEditBtnHtml, wfDesignGateChipHtml, wfSchemeDeclHtml, bindWfDesignEdit,
} from './wf-design-edit.js';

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

export function detailScreen(el, ctx, name) {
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
      '<div class="rh-title">' + esc(wf.title || usedName) + '</div>' +
      (displayDescription(wf) ? '<p class="wf-description">' + esc(displayDescription(wf)) + '</p>' : '') +
      wfTitleMetaHtml(wf, usedName, execState, aliasNote, runs) +
      '<div class="dh-actions mt-25">' + (wf.specSource || wf.objects?.length ? displayButton('wf', usedName) : '') + wfEditChips(wf, usedName) + ' ' +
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
    detail.querySelector('[data-wf-display]')?.addEventListener('click', () =>
      editDisplay(ctx, wf, 'wf', () => detailScreen(el, ctx, name)));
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
    bindWorkflowStudio(el, ctx, wf, usedName, () => detailScreen(el, ctx, usedName), wfsRes?.data?.nodeUnits);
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
