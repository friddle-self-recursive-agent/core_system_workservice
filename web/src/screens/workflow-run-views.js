import { esc, trunc, relAge } from '../core/format.js';
import { isTerminalRunStatus, runStatusWord } from './run-identity.js';
import { chip, chipGo } from '../render/chips.js';
import { humanDurationOf, attnHumanOf } from './issue125-ui.js';
import { t as tr, getLocale } from '../core/i18n.js';
import { loadYaml } from '../render/md.js';
import { wfGraphHtml, bindWfGraphHover, WF_TERMINAL_STATUS } from './workflow-config.js';
import { templatesSectionHtmlOf } from './llmpanel-templates.js';
import { fmtDurationWords, runTokensTotalOf, fmtTokenNum, runDurationOf } from './run-trace.js';

/** 优先显示后端耗时。旧运行只在能计算实际起止时间时显示时长。 */
export function wfElapsed(run, { durationOnly = false } = {}) {
  const e = run && (run.totalElapsed || run.elapsed);
  if (e) return String(e);
  if (!run?.status) return '—';
  // 列表的状态列已解释等待原因，耗时栏只显示自开始经过的时间。
  if (durationOnly && run.status === 'suspended') {
    const start = Date.parse(String(run.startedAt || run.at || run.ts || ''));
    return fmtDurationWords(Date.now() - start) || '—';
  }
  const duration = runDurationOf(run);
  return duration.missing ? '—' : duration.word;
}
/** 关注报告命中（超阈值悬挂/单相位停留）——列表行与运行抽屉警示色。 */
export function wfAttention(run) {
  return Array.isArray(run && run.attentionReasons) && run.attentionReasons.length > 0;
}
export const RUN_CLS = { running: 'acc', done: 'ok', ok: 'ok', success: 'ok', converged: 'ok', failed: 'esc', error: 'esc', canceled: 'mute', paused: 'warn', queued: 'acc', pending: 'mute' };
/** 单次 run 终态判定（#398 单点：run-identity.isTerminalRunStatus 同源——本签名保留兼容）。 */
export function isTerminalRun(st) { return isTerminalRunStatus(st); }
export const REG_CLS = { running: 'acc', active: 'acc', suspended: 'warn', awaitingapproval: 'warn', failed: 'esc', error: 'esc', done: 'ok', ok: 'ok', idle: 'mute', registered: 'mute' };
export const PH_CLS = { awaitingapproval: 'warn', failed: 'esc', done: 'ok', executing: 'acc', running: 'acc' };

export function runChip(r) {
  const st = String((r && (r.status || r.state || r.phase)) || tr('未知'));
  return chip(runStatusWord({ ...r, status: st }), RUN_CLS[st] || 'mute');
}

export function phChip(ph) {
  const p = String(ph || '');
  return chip(p || '—', PH_CLS[p.toLowerCase()] || 'mute');
}

export function wfDesignRoute() {
  return 'designdoc/' + encodeURIComponent('core_design') + '/' + encodeURIComponent('concepts/workflow.md');
}

export function templatesSectionHtml(ctx) { return templatesSectionHtmlOf(ctx, { wfDesignRoute }); }

/* ── 工作流详情 v2（定义/以人为本可视化配置/节点/任务/节点会话） ── */
export const WF_ALIASES = {
  'bug-workflow': 'core-system-developer-loop',
  'bug-lifecycle': 'core-system-developer-loop',
  'core-workflow': 'core-system-developer-loop',
  'dev-delivery': 'core-system-developer-loop',
  'apply-workflow': 'default-task',
  'simple-shot': 'default-task',
  'watch-only': 'default-task',
};

export function wfApiRows(res) { return (res && res.ok && res.data && Array.isArray(res.data.workflows)) ? res.data.workflows : []; }
export function wfApiRuns(res) { return (res && res.ok && res.data && Array.isArray(res.data.runs)) ? res.data.runs : []; }
export function wfApiTasks(res) { return (res && res.ok && res.data && Array.isArray(res.data.tasks)) ? res.data.tasks : []; }
export function wfTaskIndex(tasks) {
  const m = new Map();
  for (const t of tasks) if (t && t.name) m.set(String(t.scope || 'global') + '/' + String(t.name), t);
  return m;
}
export function wfTaskKey(involved) {
  const m = /^Task\/([^/]+)\/([^/]+)/.exec(String(involved || ''));
  return m ? m[1] + '/' + m[2] : '';
}
export const SESSION_MATCH_WINDOW_MS = 10 * 60 * 1000;

/** 真实会话锚+来源：history 节点会话 → run 运行会话 → Task journal 任务会话。
 * 旧 task.agentSession=taskId 不当 session；时刻最近匹配避免多次重跑全挂最新会话。 */
export function wfSessionAnchor(run, task, sessionRows, hist = null) {
  const hs = String((hist && hist.sessionId) || '');
  if (/^session[-_]/i.test(hs)) return { sid: hs, label: tr('节点会话') };
  const direct = String((run && run.sessionId) || '');
  if (/^session[-_]/i.test(direct)) return { sid: direct, label: tr('运行会话') };
  const key = wfTaskKey(run && run.involved);
  const candidates = (Array.isArray(sessionRows) ? sessionRows : [])
    .filter((x) => x && x.taskId === key && /^session[-_]/i.test(String(x.sessionId || '')));
  if (!candidates.length) return { sid: '', label: tr('任务会话') };
  const started = Date.parse(String((run && (run.startedAt || run.at || run.ts)) || ''));
  if (!Number.isFinite(started)) {
    // 无 run 时刻：仅当 Task 只有一个真实会话时可无歧义回退；多候选=不猜。
    return candidates.length === 1 ? { sid: String(candidates[0].sessionId), label: tr('任务会话') } : { sid: '', label: tr('任务会话') };
  }
  const ranked = candidates.map((x) => ({
    x,
    d: Number.isFinite(Number(x.startedAt)) ? Math.abs(Number(x.startedAt) - started) : Number.POSITIVE_INFINITY,
  })).sort((a, b) => a.d - b.d);
  // 任务卡与 run 起始时刻超过 10m=不是该次运行的真实会话（宁缺勿滥，避免多次重跑全挂最新会话）。
  if (!ranked.length || ranked[0].d > SESSION_MATCH_WINDOW_MS) return { sid: '', label: tr('任务会话') };
  return { sid: String(ranked[0].x.sessionId), label: tr('任务会话') };
}

export function wfRealSession(run, task, sessionRows) {
  return wfSessionAnchor(run, task, sessionRows).sid;
}

/** run→session 透明下钻（#51）：真实 session-* 锚除人会话屏外，再给一枚「下钻」入口进
 * headless 执行会话视图（复用 chat 渲染管线，呈现问人通知+审批双默认工具）。 */
export function wfHeadlessChip(sid) {
  const s = String(sid || '');
  if (!/^session[-_]/i.test(s)) return '';
  return chipGo(tr('下钻会话'), 'headless/' + encodeURIComponent(s), 'llm', true,
    tr('Headless 执行会话（对话与行为过程）'));
}

/** 会话锚 chip：只认真实 session-*（dsh 会话 id）→ 会话屏；taskId/agent 引用不当会话。 */
export function wfSessionChip(sid, label) {
  const s = String(sid || '');
  if (!s) return '<span class="small faint">' + esc(tr('会话未记录')) + '</span>';
  const isSession = /^session[-_]/i.test(s);
  if (!isSession) {
    return '<span class="small faint">' +
      esc((label ? tr(label) + ' ' : '') + tr('任务锚（非 sessionId）') + ' ' + trunc(s, 24)) + '</span>';
  }
  return chipGo((label ? tr(label) + ' ' : '') + trunc(s, 24), 'session/' + encodeURIComponent(s), 'acc', true, s) +
    ' ' + wfHeadlessChip(s);
}

/** 节点聚合（当前相位/到过次数）——只按 spec.phases 相位词统计。
 * run 终态词（Failed）不属相位链（workflow.md 规则 14 / F-04）：不计入任何相位节点，
 * 另以「failed ×N」徽标出链展示（#25）。 */
export function wfNodeStats(runs, phases) {
  const stats = new Map();
  for (const p of phases) stats.set(p, { cur: 0, visited: 0 });
  for (const r of runs) {
    const cur = String(r.phase || '');
    if (stats.has(cur)) stats.get(cur).cur++;
    const seen = new Set((Array.isArray(r.history) ? r.history : []).map((h) => String((h && h.to) || '')));
    for (const p of seen) if (stats.has(p)) stats.get(p).visited++;
  }
  return stats;
}

/** 节点图（2026-11-28 用户裁决「workflow 页面展示一致强调的是图。因为肯定有交叉出口」：
 * 线性链退役——声明原文可解析即走 wfGraphHtml 真图（分叉边带判断词标签——advance/判断词
 * 交叉出口一图可见）；rawYaml 缺席（纯 builtin 无原文）回退线性链。
 * 2026-11-28 #25：Failed 是 run 终态词（状态词≠相位词，规则 14/F-04），不占相位链节点位——
 * 只按 spec.phases 相位词渲染链，终态以「failed ×N」徽标出链展示，计数不跨词域混算。#108：maxRetryLoops→loop 标签（缺省2）。 */
export function wfNodeGraphHtml(wf, runs) {
  const phases = (Array.isArray(wf && wf.phases) ? wf.phases : []).map(String)
    .filter((p) => !WF_TERMINAL_STATUS.has(p));
  const failed = runs.filter((r) => String(r.status || r.state || '') === 'failed').length;
  const terminalBadge = failed
    ? '<div class="wf-terminal-badge mt-15"><span class="chip danger tiny" title="' +
      esc(tr('run 终态统计——状态词不占相位链节点')) + '">' + esc(tr('落终态 failed ×' + failed)) + '</span></div>'
    : '';
  if (!phases.length) return '<div class="small faint">' + esc(tr('该 workflow 未声明相位链。')) + '</div>' + terminalBadge;
  // 分叉图优先（声明原文=transitions 真相源——rawYaml 在场才可解析）。
  const raw = String(wf && wf.rawYaml || '');
  if (raw) {
    try {
      const doc = loadYaml(raw) || {};
      const phasesRaw = Array.isArray(doc && doc.spec && doc.spec.phases) ? doc.spec.phases : [];
      const transitions = Array.isArray(doc && doc.spec && doc.spec.transitions) ? doc.spec.transitions : [];
      if (transitions.length) {
        const phasesRich = phasesRaw.map((n) => (typeof n === 'string' ? { name: n, phase: n } : n))
          .filter((n) => n && (n.phase || n.name) && !WF_TERMINAL_STATUS.has(String(n.phase || n.name)));
        // wfGraphHtml 已把触及终态词的迁移边出链（Failed 不生成链上/侧轨节点）；#108 maxRetryLoops→loop 标签。
        const graph = wfGraphHtml(phasesRich, transitions, { maxRetryLoops: Math.max(2, Number(doc?.spec?.verification?.maxRetryLoops) || 2) });
        if (graph) {
          return '<div class="small faint mb-2">' +
            esc(tr('相位图——交叉出口=按条件分叉的箭头（箭头上写明判断依据；判断结果决定流程走向，未匹配到条件时按默认路径继续）。')) + '</div>' +
            '<div class="wf-graph-scroll kx-padding-bottom-4px"  tabindex="0">' + graph + '</div>' +
            terminalBadge +
            '<div class="small faint">' + esc(tr('图可左右滚动看完出口节点；点击节点看运行与真实会话。')) + '</div>' +
            '<div data-wf-node-drawer class="wf-node-drawer"></div>';
        }
      }
    } catch { /* 原文不可解析=回退线性链 */ }
  }
  const stats = wfNodeStats(runs, phases);
  const body = phases.map((p) => {
    const s = stats.get(p) || { cur: 0, visited: 0 };
    const cls = 'pg-node' + (s.cur ? ' active' : '') + (s.visited ? ' done' : '');
    return '<div class="' + cls + '" data-wf-node="' + esc(p) + '" role="button">' +
      '<div class="pg-dot"></div><div class="pg-name">' + esc(p) + '</div>' +
      (s.cur ? '<span class="chip acc tiny">' + esc(tr('当前') + ' ' + s.cur) + '</span>' : '') +
      (s.visited ? '<span class="chip mute tiny">' + esc(tr('到过') + ' ' + s.visited) + '</span>' : '') +
      '</div>';
  }).join('<span class="pg-edge">→</span>');
  return '<div class="wf-graph-scroll" tabindex="0"><div class="pg-wrap">' + body + '</div></div>' +
    terminalBadge +
    '<div class="small faint">' + esc(tr('点击节点：到达该节点的运行/任务与真实会话锚。图过宽可左右滚动。')) + '</div>' +
    '<div data-wf-node-drawer class="wf-node-drawer"></div>';
}

export function bindWfNodeGraph(el, runs, taskIdx, wfName, sessionRows = []) { bindWfGraphHover(el);  // #108 节点 hover → 相关边高亮
  el.querySelectorAll('[data-wf-node],[data-graph-node]').forEach((n) => {
    n.addEventListener('click', () => {
      const ph = String(n.getAttribute('data-wf-node') || n.getAttribute('data-graph-node') || '');
      const drawer = el.querySelector('[data-wf-node-drawer]');
      if (!drawer) return;
      const hits = runs.filter((r) => String(r.phase || '') === ph ||
        (Array.isArray(r.history) ? r.history : []).some((h) => String((h && h.to) || '') === ph || String((h && h.from) || '') === ph));
      const rows = hits.length ? hits.map((r) => {
        const no = r.run != null ? r.run : (r.no != null ? r.no : '');
        const task = taskIdx.get(wfTaskKey(r.involved));
        const hist = (Array.isArray(r.history) ? r.history : []).find((h) => String((h && h.to) || '') === ph || String((h && h.from) || '') === ph);
        const anchor = wfSessionAnchor(r, task, sessionRows, hist);
        return '<div class="mini-row"><div class="mr-main"><div><b class="mono">run #' + esc(String(no)) + '</b> ' + runChip(r) + '</div>' +
          '<div class="mr-sub small">' + esc(task ? String(task.title || task.name || '') : String(r.involved || '—')) + '</div></div>' +
          '<div class="mr-side">' + wfSessionChip(anchor.sid, anchor.label) + ' ' +
          chipGo(tr('运行'), 'wf/' + encodeURIComponent(wfName) + '/r/' + encodeURIComponent(String(no)), 'mute', true) + '</div></div>';
      }).join('') : '<div class="small faint">' + esc(tr('暂无运行到达该节点。')) + '</div>';
      drawer.innerHTML = '<div class="card"><div class="card-h"><span class="h-title">' + esc(ph) + '</span>' +
        '<span class="h-right">' + esc(tr('到达') + ' ' + hits.length) + '</span></div><div class="card-b">' + rows + '</div></div>';
    });
  });
}

/** #21 R-UX-3：裸配置项/「挂接门」是工程词，不入界面。词典键保持原样（EN 不漏译），
 * 只在渲染期把该短语换成人话；中英各一词，未命中即原样返回（零编造）。 */
function humanEngineGate(text) {
  const en = getLocale() === 'en';
  return String(text)
    .replace(/且引擎挂接门已开（CORE_SYSTEM_CONNECTOPS_RUN=on）|engine hook gate open \(CORE_SYSTEM_CONNECTOPS_RUN=on\)/g,
      en ? 'engine hook is connected' : '且引擎已接入')
    .replace(/但引擎挂接门未开（CORE_SYSTEM_CONNECTOPS_RUN≠on）|but engine hook gate is off \(CORE_SYSTEM_CONNECTOPS_RUN≠on\)/g,
      en ? 'but engine hook is not connected' : '但引擎尚未接入');
}

/**
 * 执行面状态判定（同源单点：详情头部徽标/kv、执行节点段、空运行说明共用一词形）。
 * 三值：bound=connector ops 已声明且引擎已挂接；
 *      partial=已声明但引擎尚未挂接（声明在册，暂不实际拉起）；
 *      unbound=无任何 connector ops 声明。
 * 骨架文档缺席≠执行面未绑定——骨架只是可选落地说明，不作绑定判据（#21）。
 * engineOn 缺席/on 之外一律 partial。
 */
export function wfExecState(wf, engineOn) {
  const exec = (wf && wf.execution) || {};
  const connector = String(exec.connector || '');
  const declared = exec.state === 'bound' && !!connector; // connector/ops 已声明=可执行
  const state = !declared ? 'unbound' : (engineOn === true ? 'bound' : 'partial');
  const note = state === 'bound'
    ? humanEngineGate(tr('执行面 bound——connector ops 已声明且引擎挂接门已开（CORE_SYSTEM_CONNECTOPS_RUN=on），节点可执行。'))
    : state === 'partial'
      ? humanEngineGate(tr('执行面 partial——connector ops 已声明，但引擎挂接门未开（CORE_SYSTEM_CONNECTOPS_RUN≠on）；声明在册，暂不实际拉起。'))
      : tr('执行面未绑定——无任何 connector ops 声明，任务不会启动 run。');
  return { state, connector, note };
}

/** ConnectorOps 执行节点（真实 executionFlow 骨架节点投影；缺席=无落地说明节点，≠未绑定）。 */
export function wfFlowNodesHtml(wf, execState) {
  const nodes = wf && Array.isArray(wf.executionFlow) ? wf.executionFlow : [];
  const st = execState || wfExecState(wf); // 缺省回退同源判定（调用方不各自推词形）
  if (!nodes.length) {
    return '<div class="small faint">' + esc(st.note) + ' ' +
      esc(tr('骨架落地说明节点缺席（可选说明，不作绑定判据）；当前节点=相位链。')) + '</div>';
  }
  return '<div class="wf-flow">' + nodes.map((n) =>
    '<div class="wf-flow-node"><div class="wf-flow-name mono">' + esc(String(n.name || '—')) + '</div>' +
    '<div class="small">' + esc(String(n.title || '')) + '</div>' +
    '<div class="small faint">' + esc([n.unit, n.op, n.connector, n.provider].filter(Boolean).join(' · ')) +
    '</div></div>').join('') + '</div>';
}
/** 单 run 的逐节点会话表（history→run→task 三级锚；空=未记录）。 */
export function wfRunNodesHtml(run, task, sessionRows = []) {
  const phases = (Array.isArray(run.phases) && run.phases.length ? run.phases : [run.phase || tr('单节点')]).map(String);
  const byTo = new Map();
  for (const h of (Array.isArray(run.history) ? run.history : [])) {
    if (h && h.to) byTo.set(String(h.to), h);
  }
  const cur = String(run.phase || '');
  const rows = phases.map((p) => {
    const h = byTo.get(p);
    const state = p === cur ? tr('当前') : (h ? tr('已走过') : tr('未到达'));
    const anchor = wfSessionAnchor(run, task, sessionRows, h);
    // 未到达节点没有会话；到了的节点优先 history/run，缺省才显示 Task 会话（节点未单独记录）。
    const sessionHtml = (p === cur || h)
      ? wfSessionChip(anchor.sid, anchor.label)
      : '<span class="small faint">' + esc(tr('无会话（未到达）')) + '</span>';
    return '<div class="mini-row wf-node-row"><div class="mr-main"><div><b class="mono">' + esc(p) + '</b> ' +
      chip(state, p === cur ? 'acc' : (h ? 'ok' : 'mute')) + '</div>' +
      '<div class="mr-sub small mono">' + esc(h ? String(h.on || '') : '') + '</div></div>' +
      '<div class="mr-side">' + sessionHtml +
      (h && h.at ? '<span class="w-ev-time mono">' + esc(relAge(h.at) || '') + '</span>' : '') +
      '</div></div>';
  }).join('');
  return '<div class="small faint">' +
    esc(tr('节点会话锚=history.sessionId → run.sessionId → Task journal 反查（空=未记录，不编造；旧 task.agentSession=taskId 不当 session）。')) +
    '</div>' + rows;
}
/** 任务列表（运行 involved=Task/* 的真实关联；标题/phase/会话取 Task 对象）。 */
export function wfTasksHtml(runs, taskIdx, sessionRows = []) {
  const seen = new Map();
  for (const r of runs) {
    const key = wfTaskKey(r.involved);
    if (!key) continue;
    if (!seen.has(key)) seen.set(key, { key, task: taskIdx.get(key), runs: [] });
    seen.get(key).runs.push(r);
  }
  if (!seen.size) return '';
  const rows = [...seen.values()].map((x) => {
    const t = x.task;
    const title = t ? String(t.title || t.name || x.key) : x.key;
    const ph = t ? String(t.phase || '') : '';
    const taskSessions = (Array.isArray(sessionRows) ? sessionRows : [])
      .filter((r) => r && r.taskId === x.key && /^session[-_]/i.test(String(r.sessionId || '')))
      .sort((a, b) => (Number(b.updatedAt) || 0) - (Number(a.updatedAt) || 0));
    const latest = taskSessions[0] || null;
    const sid = latest ? String(latest.sessionId) : (/^session[-_]/i.test(String((t && t.agentSession) || '')) ? String(t.agentSession) : '');
    const sessionHtml = wfSessionChip(sid, '任务会话') +
      (taskSessions.length > 1 ? '<span class="small faint">' +
        esc(tr('共 {n} 个真实会话').replace('{n}', String(taskSessions.length))) + '</span>' : '');
    return '<div class="mini-row"><div class="mr-main"><div><b>' + esc(trunc(title, 64)) + '</b> ' +
      (ph ? chip(ph, PH_CLS[ph.toLowerCase()] || 'mute') : '') + '</div>' +
      '<div class="mr-sub small mono">Task/' + esc(x.key) + ' · ' + esc(tr('runs') + ' ' + x.runs.length) + '</div></div>' +
      '<div class="mr-side">' + sessionHtml + ' ' +
      chipGo(tr('任务'), 'task/' + encodeURIComponent(x.key), 'mute', true) + '</div></div>';
  }).join('');
  return '<h2 class="sec-title">' + esc(tr('任务')) + '</h2><div class="card">' + rows + '</div>';
}

/** 运行/任务行（details 展开=逐节点会话）。 */
export function wfRunsHtml(runs, taskIdx, sessionRows = []) {
  if (!runs.length) return '';
  return '<h2 class="sec-title">' + esc(tr('运行记录')) + '</h2><div class="card">' + runs.map((r, i) => {
    const no = r.run != null ? r.run : (r.no != null ? r.no : i + 1);
    const task = taskIdx.get(wfTaskKey(r.involved));
    const anchor = wfSessionAnchor(r, task, sessionRows);
    const attn = wfAttention(r);
    const elapsed = humanDurationOf(r && (r.totalElapsed || r.elapsed)) || wfElapsed(r);
    const sus = r && r.suspendedFor ? String(r.suspendedFor) : '';
    // #282 挂起等待时长口径：suspended 且后端无 suspendedFor 投影时，用 runDurationOf 的「已挂起 Xm」词形。
    const susWord = (String(r && r.status || '') === 'suspended' && !sus) ? runDurationOf(r).word : '';
    // #282 列表 token 列：llmSnapshots 求和（usageTotal 同口径）；缺席=「无记录」不是 0。
    const tok = runTokensTotalOf(r);
    const tokChip = tok
      ? '<span class="chip tiny llm mono" title="' + esc(tr('token 消耗（llmSnapshots 求和：入/出/缓读/缓写）')) + '">' +
        esc('tok ' + fmtTokenNum(tok.total)) + '</span>'
      : '<span class="chip tiny mute mono" title="' + esc(tr('该运行未记录 token 用量')) + '">—</span>';
    return '<details class="ex-block wf-run' + (attn ? ' wf-attn' : '') + (r && r.judgeOnly ? ' wf-run-judge' : '') + '"' +
      (attn && Array.isArray(r.attentionReasons) && r.attentionReasons.length
        ? ' title="' + esc(tr('关注：') + r.attentionReasons.map(attnHumanOf).join('；')) + '"' : '') +
      '><summary class="ex-sum wf-run-sum">' +
      '<span class="ex-chev">▶</span><b class="mono">run #' + esc(String(no)) + '</b> ' + runChip(r) +
      /* proposal judge-run-visibility：仅判定行徽标（展开态可见；收起态默认整行隐藏）。 */
      (r && r.judgeOnly ? ' ' + chip(tr('仅判定'), 'mute') : '') +
      chip(elapsed === '—' ? tr('耗时未记录') : tr('耗时 ') + elapsed, attn ? 'warn' : 'mute') +
      tokChip +
      (sus ? chip(tr('悬挂 ') + sus, 'warn') : (susWord && susWord !== '无记录' ? chip(susWord, 'warn') : '')) +
      '<span class="small wf-run-title">' + esc(task ? String(task.title || task.name || '') : String(r.involved || '—')) + '</span>' +
      '<span class="wf-run-side">' + wfSessionChip(anchor.sid, anchor.label) +
      '<span class="w-ev-time mono">' + esc(relAge(r.startedAt || r.at || r.ts) || '—') + '</span>' +
      chipGo(tr('运行详情'), 'wf/' + encodeURIComponent(String(r.workflow || '')) + '/r/' + encodeURIComponent(String(no)), 'mute', true) +
      '</span></summary><div class="ex-body">' + (attn && Array.isArray(r.attentionReasons)
        ? '<div class="wf-attn-banner small mb-2">' + esc(tr('关注：') + r.attentionReasons.map(attnHumanOf).join('；')) + '</div>' : '') +
        wfRunNodesHtml(r, task, sessionRows) + '</div></details>';
  }).join('') + '</div>';
}
