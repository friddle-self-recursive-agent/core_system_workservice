import { mountWorkflowReports } from './workflow-reports.js';
import { actionBar, btn } from '../ui/kit.js';
import { createNodeInspector } from './workflow-node-inspector.js';
import { renderAssistant } from './workflow-receipt.js';
import { editDisplay } from './workflow-display.js';
import { requestHtml } from './one-shot.js';
import { runActionItems, performRunAction } from './run-actions.js';
import { readRunBugDoc, runBugDocHtml } from './workflow-bug-doc.js';
import { detailScreen } from './workflow-definition-screen.js';
import { esc, trunc, relAge } from '../core/format.js';
import { runDisplayTitle } from './run-title.js';
import { chip, chipGo, emptyBox, objRoute } from '../render/chips.js';
import { confirmModal, toast } from './modal.js';
import { t as tr } from '../core/i18n.js';
import { loadYaml } from '../render/md.js';
import { w6RunRoute, resolveNumberedRun } from './router.js';
import { runStatusWord, isApprovalGate, runChatLink } from './run-identity.js';
import { manualControlCardHtml, runRespawnLabel, planItemFromForm, planItemPreviewWords, planItemPreviewHtml, nodeParamsPreviewWords } from './run-control.js'; // #278 人工介入控制卡（#326 重构）
import { runDurationOf } from './run-trace.js';
import { parseSessionLog } from './session-log-view.js';
import { parseSessionTurns, sessionLogTurnsHtml } from './session-transcript.js';
import { bindSessionTranscript } from './session-transcript-interactions.js';
import { llmPanelHtml, bindLLMPanel } from './llmpanel.js';
import { wfServiceSpawnAnchor } from './workflow-drawer.js';
import { executionLocationHtml, executionSourceText, relatedRelease, repairFollowups, runSummaryHtml, workflowNodesHtml } from './workflow-run-detail.js';
import { isTerminalRun, wfApiRows } from './workflow-parts.js';
import { focusQuestionOrigin } from './question-origin.js';
import { runAcceptanceIndexHtml, runArtifactsHtml } from './run-acceptance-index.js';
import { planReportHtml, readPlanRunReport, readRunEvidenceDocs, reportHeading } from './plan-run-report.js';
const hashOf = () => (typeof location !== 'undefined' ? location.hash : '');
import { runGrantedInLedger } from './approvals-model.js';
import { listScreen, deleteRunFlow } from './workflow-list-screen.js';
import { openRunConfigPreview } from './run-config-preview.js';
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
  let originFocused = false;
  const earlierEvents = new Map();
  let nextEventPage;
  const runNo = Number(no);
  const stamp = hashOf();
  const reportPage = new URLSearchParams(stamp.split('?')[1]).get('tab') === 'acceptance';
  let reportHost, reportStatus;
  let planReport;
  let acceptanceDocs = [];
  let traceError = false;
  el.innerHTML = '<div class="view-inner run-detail" data-run-detail></div>';
  const shell = el.querySelector('[data-run-detail]');
  const inspector = createNodeInspector(shell, stamp, hydrateSection);
  const current = () => shell.isConnected && hashOf() === stamp;
  const back = btn('返回工作流', { route: 'wf/' + encodeURIComponent(name), variant: 'ghost' });
  shell.addEventListener('click', event => {
    if (!event.target.closest('[data-run-display]')) return;
    void editDisplay(ctx, run, 'run', change => {
      Object.assign(run, change);
      paint();
      void refreshFace();
    });
  });
  function showUnavailable(error) {
    shell.innerHTML = '<div class="run-detail-toolbar">' + back + '</div>' +
      emptyBox(tr('运行详情'), error) +
      '<button type="button" class="btn btn-secondary sm" data-run-refresh>' + esc(tr('重试')) + '</button>';
  }

  function approvalActions() {
    if (!isApprovalGate(run)) return '';
    if (runGrantedInLedger(ctx.store, run)) {
      return '<p class="small faint">' + esc(tr('已批准，等待引擎继续执行')) + '</p>';
    }
    return '<div class="run-node-actions">' +
      btn('查看审批详情', { route: 'approvals/' + encodeURIComponent(runNo) }) +
      '<button type="button" class="btn btn-primary sm" data-gate-act="grant">' + esc(tr('批准继续')) + '</button>' +
      '<button type="button" class="btn btn-ghost btn-danger sm" data-gate-act="reject">' + esc(tr('驳回终止')) + '</button></div>';
  }

  function showPublishedReports() {
    const slot = shell.querySelector('[data-published-slot]');
    if (slot && ctx.api?.request) {
      if (!reportHost || reportStatus !== run.status) {
        reportStatus = run.status;
        reportHost = document.createElement('section');
        slot.replaceWith(reportHost);
        void mountWorkflowReports(reportHost, ctx, runNo);
      } else slot.replaceWith(reportHost);
    }
  }

  function paint() {
    if (!current() || !run) return;
    // A poll must not collapse expanded messages or discard scroll positions in archived sessions.
    const transcripts = new Map([...shell.querySelectorAll('[data-run-transcript][data-loaded="true"]')]
      .map(item => [item.dataset.runTranscript, item]));
    const open = new Set([...shell.querySelectorAll('[data-run-section][open]')].map((row) => row.dataset.runSection));
    if (shell.querySelector('[data-kit-more][aria-expanded=true]')) return;
    const wf = String(run.workflow || name);
    const planRun = String(run.involved || '').startsWith('ChangePlan/');
    const backRun = '#/wf/' + encodeURIComponent(wf) + '/r/' + runNo;
    if (reportPage) {
      const plan = planRun && planReportHtml(planReport, true);
      const notice = !planRun || plan || traceError ? '' : planReport === undefined ?
        '<p>' + esc(tr('正在读取验收报告…')) + '</p>' :
        '<p>' + esc(tr('未找到与本次运行匹配的验收计划')) + '</p><button class="btn btn-secondary" data-run-refresh>' +
          esc(tr('重试')) + '</button>';
      shell.innerHTML = '<div class="run-detail-toolbar"><a href="' + esc(backRun) + '">' +
        esc(tr('返回运行')) + ' #' + runNo + '</a>' + runChatLink(run, runTrace) + '</div>' +
        '<div data-published-slot></div>' + notice +
        (plan ? plan + runArtifactsHtml(run, runTrace, acceptanceDocs) : runAcceptanceIndexHtml(run, runTrace, traceError, acceptanceDocs));
      showPublishedReports();
      for (const row of shell.querySelectorAll('[data-run-section]')) {
        if (open.has(row.dataset.runSection)) row.open = true;
      }
      const locate = shell.querySelector('[data-report-locate]');
      if (locate) {
        const dev = planReport.steps.find(s => s.kind === 'development');
        const target = reportHeading(shell, dev?.run);
        if (!target) locate.remove();
        else {
          locate.hidden = false;
          locate.addEventListener('click', () => {
            target.tabIndex = -1;
            target.focus({ preventScroll: true });
            target.scrollIntoView({ block: 'center' });
          });
        }
      }
      return;
    }
    const duration = runDurationOf(run);
    const control = manualControlCardHtml(run, tr);
    const sourceWorkflow = run.runRequest?.sourceWorkflow?.split('/').pop() || wf;
    const schemeTarget = { kind: 'Workflow', scope: run.workflowScope || 'global', name: wf };
    const config = (label, tab) => ({ label, attrs:'data-run-config="' + esc(JSON.stringify({ ...schemeTarget,tab })) + '"' });
    const menu = actionBar('run-actions', [
      ...runActionItems(run),
      {label:'验收报告',route:backRun.slice(2)+'?tab=acceptance'},
      (run.metrics || run.llmSnapshots?.length) && {label:'耗时与用量',route:'metrics/workflows?wf=' + encodeURIComponent(wf) + '&run=' + runNo},
      config('查看工作流配置','scheme'), config('设计文档','design'),
      {label:'编辑工作流配置',route:objRoute('Workflow',schemeTarget.scope,wf)+'/edit',attrs:'data-run-config-editor'},
      {label:'编辑名称和介绍',attrs:'data-nogo="1" data-run-display="' + runNo + '"'},
      isTerminalRun(run.status) && {label:'删除这条运行记录',variant:'danger',attrs:'data-wf-run-del="' + esc(no) + '" data-nogo="1"'},
    ]);
    const rawTitle = (run.titleSource !== 'manual' && runTrace?.bugDoc?.title) || runDisplayTitle(run);
    const autoTitle = run.titleSource !== 'manual' && (rawTitle === wf || rawTitle.startsWith(wf + '@'));
    const heading = autoTitle ? run.workflowTitle || wfDecl?.title || wfDecl?.spec?.title || tr('工作流运行') : rawTitle || tr('工作流运行');
    shell.innerHTML = '<div class="run-detail-toolbar">' + back + '<div class="run-detail-actions">' +
      menu +
      '</div></div>' +
      '<header class="run-detail-heading"><div><h1><span data-run-title="1" data-run="' + runNo + '">' +
      esc(trunc(heading, 110)) + '</span></h1><div class="run-detail-meta"><span class="mono">#' + runNo +
      '</span><span title="' + esc(wf) + '">' + esc(run.workflowTitle || wfDecl?.title || wf) + '</span>' +
      (run.replayOf > 0 ? '<a class="lk" href="#/wf/' + esc(encodeURIComponent(sourceWorkflow)) + '/r/' + Number(run.replayOf) + '">' +
        esc(tr('来源运行')) + ' #' + Number(run.replayOf) + '</a>' : '') +
      (run.startedAt ? '<time datetime="' + esc(run.startedAt) + '" title="' + esc(run.startedAt) + '">' +
        esc(relAge(run.startedAt) || run.startedAt) + '</time>' : '') +
      '<span>' + esc(duration.word) + '</span></div></div>' +
      '<div class="run-detail-status">' + chip(runStatusWord(run), run.status === 'failed' ? 'danger' : isTerminalRun(run.status) ? 'ok' : 'acc') +
      (fromArchive || run.archived ? chip(tr('归档'), 'mute') : '') + '</div></header>' +
      (run.description ? '<p class="wf-description">' + esc(run.description) + '</p>' : '') +
      '<div data-published-slot></div>' +
      requestHtml(run.runRequest) + executionLocationHtml(runTrace?.run?.execution || run.execution) +
      (planReportHtml(planReport) || runSummaryHtml(run, runTrace, children, releaseFollowup)) +
      runBugDocHtml(runTrace?.bugDoc) +
      workflowNodesHtml(run, runTrace && { ...runTrace,
        events: [...new Map([...(runTrace.events || []).map((e) => [e.eventId, e]), ...earlierEvents]).values()],
        eventNextUntil: nextEventPage ?? runTrace.eventNextUntil,
      }, wfDecl, children, ctx.store, control ? '<div data-run-control>' + control + '</div>' : '', approvalActions());
    showPublishedReports();
    for (const placeholder of shell.querySelectorAll('[data-run-transcript]')) {
      const previous = transcripts.get(placeholder.dataset.runTranscript);
      if (previous) {
        placeholder.replaceWith(previous);
        transcripts.delete(placeholder.dataset.runTranscript);
      }
    }
    for (const node of shell.querySelectorAll('[data-run-node-toggle]')) {
      if (nodeChoices.has(node.dataset.runNodeToggle)) node.open = nodeChoices.get(node.dataset.runNodeToggle);
    }
    for (const section of shell.querySelectorAll('[data-run-section]')) {
      if (open.has(section.dataset.runSection)) {
        section.open = true;
        if (!section.closest('[data-node-page]') || section.querySelector(':scope > [data-run-llm]')) void hydrateSection(section);
      }
    }
    inspector.restore();
    if (runTrace && !originFocused) originFocused = focusQuestionOrigin(shell, stamp, inspector.reveal);
    paintRunControlBox();
  }

  async function hydrateSection(section) {
    const panel = section.querySelector(':scope > [data-run-llm]');
    if (panel && !panel.hasChildNodes()) {
      const snaps = run.llmSnapshots.filter((s) => s.node === panel.dataset.runLlm);
      panel.innerHTML = llmPanelHtml(snaps);
      bindLLMPanel(panel, snaps, { key: runNo + ':' + section.dataset.runSection });
    }
    if (section.closest('[data-run-node][hidden], [data-node-page][hidden]')) return;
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
            } else {
              const raw = events.map((e) => e.text || e.message || e.involved || e.type).join('\n');
              const model = { raw };
              live.innerHTML = sessionLogTurnsHtml(parseSessionTurns(model), model, { renderAssistant });
            }
            bindSessionTranscript(live, ctx);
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
      own.innerHTML = sessionLogTurnsHtml(parseSessionTurns(body), body, { renderAssistant });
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
      if (!result?.ok || result.data?.run?.run !== runNo || result.data.run.workflow !== name) {
        if (reportPage && run) { traceError = true; planReport = null; paint(); }
        if (!run) showUnavailable(tr('运行留痕暂不可读'));
        return;
      }
      traceError = false;
      runTrace = { ...result.data, bugDoc: null };
      const snapshot = runTrace;
      void readRunBugDoc(ctx.api, snapshot).then(doc => {
        if (!doc || !current() || snapshot !== runTrace) return;
        snapshot.bugDoc = doc;
        paint();
      });
      // Optional failure and verification fields may disappear after a retry.
      if (run?.status !== runTrace.run.status) {
        run = null;
        planReport = undefined;
        acceptanceDocs = [];
      }
      run = { ...run, ...runTrace.run };
      paint();
      if (String(run.involved || '').startsWith('ChangePlan/')) {
        const model = await readPlanRunReport(ctx.api, snapshot).catch(() => null);
        if (!current() || snapshot !== runTrace) return;
        planReport = model;
        paint();
        if (reportPage && model?.verification?.trace?.run?.run === runNo) return;
      }
      if (reportPage) {
        const docs = await readRunEvidenceDocs(ctx.api, snapshot).catch(() => []);
        if (!current() || snapshot !== runTrace) return;
        acceptanceDocs = docs;
        paint();
        return;
      }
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
          if (fromList) wfDecl = { ...fromList, ...wfDecl, title:fromList.title || wfDecl.title };
        }
        paint();
      }
    } catch {
      if (current() && !run) showUnavailable(tr('运行留痕暂不可读'));
      else if (current() && reportPage && !planReport) { traceError = true; planReport = null; paint(); }
    } finally {
      refreshing = false;
    }
  }

  shell.addEventListener('toggle', (e) => {
    if (e.target.matches('[data-run-node-toggle]')) nodeChoices.set(e.target.dataset.runNodeToggle,e.target.open);
    if (e.target.open && e.target.matches('[data-run-section]') && !e.target.closest('[hidden]')) void hydrateSection(e.target);
  }, true);
  shell.addEventListener('click', async (e) => {
    if (e.target.closest('[data-report-download]') && planReport?.archive?.markdown) {
      const link = document.createElement('a');
      link.href = URL.createObjectURL(new Blob([planReport.archive.markdown], { type: 'text/markdown;charset=utf-8' }));
      link.download = 'ACCEPTANCE-' + planReport.verification.run + '.md';
      link.click();
      setTimeout(() => URL.revokeObjectURL(link.href), 1000);
      return;
    }
    const summary = e.target.closest('.run-node-heading');
    if (summary) nodeChoices.set(summary.parentElement.dataset.runNodeToggle, !summary.parentElement.open);
    const config = e.target.closest('[data-run-config]');
    if (config) {
      void openRunConfigPreview(ctx, config, run);
      return;
    }
    if (e.target.closest('[data-run-refresh]')) void refreshFace();
    const action = e.target.closest('[data-run-action]');
    if (action) {
      await performRunAction(action, run, ctx, refreshFace);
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
  let planTicks = 0;
  const timer = setInterval(() => {
    if (!current()) return clearInterval(timer);
    if (run && isTerminalRun(run.status)) {
      if (refreshing) return;
      if (!planReport || planReport.passed || planReport.failed ||
          !planReport.steps.some(s => s.state === 'Running')) return clearInterval(timer);
      if (++planTicks % 5 !== 0) return;
    }
    if (!document.hidden) void refreshFace();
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
  if (p.n != null && !p.name) return resolveNumberedRun(el, ctx, p.n);
  if (p.n != null && p.n !== '') w6RunRoute(el, ctx, p, runScreen);
  else if (p.name != null && p.name !== '') detailScreen(el, ctx, p.name);
  else listScreen(el, ctx);
}
