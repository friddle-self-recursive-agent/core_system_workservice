import { wfAttention, isTerminalRun, runChip, wfDesignRoute, wfSessionChip } from './workflow-run-views.js';
import { esc, trunc, relAge, fmtTimeS } from '../core/format.js';
import { chip, chipGo, objRoute, tagRoute } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';
import { htmlModal } from './modal.js';
import { WF_TERMINAL_STATUS } from './workflow-config.js';
import { wfNodeDeclaredRefs } from './llmpanel-node.js';
import { wfArtifactsByOp, artifactsInRegistry, wfNodeExternalArtifacts, wfRunScopedArtifacts, runtimeArtifactChip } from './wf-artifacts.js';
import { runInterventionsOf, wfRunInterventionRowsHtml, runNodeArtifactsOf, runNodeNoteHtml, runNodeStateBadge, runNodeDurationsOf, fmtDurationWords, runBindVerdictsHtml, runVerifyEvidenceHtml } from './run-trace.js';
// #152 类型化报告面（拆分件；本文件 re-export 保持既有 import 面）。
import { WF_NODE_REPORT_FACES, wfNodeReportFace, wfNodeReportHtml, engineInnerDocName, innerAgentAnchorDocName, wfNodeLLMPanelHtml, LAYER_ATTRS, wfReportSessionHtml } from './workflow-node-report.js';
export { WF_NODE_REPORT_FACES, wfNodeReportFace, wfNodeReportHtml, engineInnerDocName, innerAgentAnchorDocName, wfNodeLLMPanelHtml, LAYER_ATTRS, wfReportSessionHtml };
export function wfAnchorOfRoute(route) {
  const r = String(route || '');
  if (!r) return '';
  if (r.startsWith('workflows/')) return r.slice('workflows/'.length);
  if (/-workflow$/.test(r)) return 'core-workflow';
  return '';
}
/* ── #31 run 时间轴词形（投影 totalElapsed 优先，缺席用 startedAt 相对时间兜底）── */
/** RFC3339Nano → HH:MM:SS（纳秒截到毫秒，兼容 JS Date 解析）。 */
export function wfClock(at) {
  return fmtTimeS(String(at || '').replace(/\.(\d{3})\d+(Z|[+-]\d\d:\d\d)$/, '.$1$2'));
}
/** 相位停留词形（投影 phaseElapsed 优先）。 */
function wfPhaseDwell(run, phase) {
  const rows = Array.isArray(run && run.phaseElapsed) ? run.phaseElapsed : [];
  const hit = rows.find((x) => x && String(x.phase) === String(phase));
  return hit ? String(hit.elapsed || '') : '';
}

/* ── #80 run 详情重构：节点对齐编辑声明（spec.nodes 富声明优先） ──
 * runScreen 节点链不再画 run.phases 一维词链——优先消费 run.nodes / spec.phases 富节点
 * 声明（name/phase/title/unit 与 wfGraphHtml 6e433f9 同形），相位=分组层、节点=声明单元；
 * 富声明缺席（builtin 源）回退 run.phases 词链（诚实降级不编造节点细节）。 */

/** run 节点声明解析（单点）：富节点 [{name,phase,title,unit,op,service,connector,outputs,refDocs,refRules,refTags,entryEvents,provider,executor}]
 * 原样保序；标量词链=退化为 {phase 词} 节点。终态词 Failed 不占节点位（#25 同款）。 */
export function wfRunSpecNodes(run, wf) {
  const src = (Array.isArray(run && run.nodes) && run.nodes.length ? run.nodes : null)
    || (Array.isArray(wf && wf.spec && wf.spec.phases) && wf.spec.phases.length ? wf.spec.phases : null)
    || (Array.isArray(wf && wf.phases) && wf.phases.length ? wf.phases : null);
  const rows = [];
  (Array.isArray(src) ? src : []).forEach((n, i) => {
    if (typeof n === 'string') {
      const ph = n.trim();
      if (!ph || WF_TERMINAL_STATUS.has(ph)) return;
      rows.push({ key: ph, name: ph, phase: ph, title: '', unit: '' });
      return;
    }
    if (!n || typeof n !== 'object') return;
    const name = String(n.name || '');
    const phase = String(n.phase || n.name || '');
    if (!phase || WF_TERMINAL_STATUS.has(phase) || WF_TERMINAL_STATUS.has(name)) return;
    let key = name || (phase + '#' + i);
    while (rows.some((x) => x.key === key)) key = key + '#';
    rows.push({
      key, name: name || phase, phase, title: String(n.title || ''),
      unit: String(n.unit || ''), op: String(n.op || ''), service: String(n.service || ''),
      connector: String(n.connector || ''), provider: String(n.provider || ''),
      nodeExecute: String(n.nodeExecute || ''), prerequisiteRef: String(n.prerequisiteRef || ''),
      workflow: String(n.workflow || ''), agentRef: String(n.agentRef || ''),
      executor: String(n.executor || ''), entry: Array.isArray(n.entryEvents) && n.entryEvents.length > 0,
      outputs: Array.isArray(n.outputs) ? n.outputs.map(String) : [],
      contextFields: n.contextFields || n.contextPassing?.fields || [],
      refDocs: Array.isArray(n.refDocs) ? n.refDocs.map(String) : [],
      refRules: Array.isArray(n.refRules) ? n.refRules.map(String) : [],
      refTags: Array.isArray(n.refTags) ? n.refTags.map(String) : [],
      entryEvents: Array.isArray(n.entryEvents) ? n.entryEvents.map(String) : [],
    });
  });
  // #87 终态相位（声明表最后相位）补链尾：run.nodes 截断/子链落点缺席时补一个占位节点
  // （仅相位词+终态标题，不编造 op/service/文档锚）；声明表无相位=不补（诚实降级）。
  const decl = (Array.isArray(wf && wf.spec && wf.spec.phases) && wf.spec.phases.length ? wf.spec.phases
    : (Array.isArray(wf && wf.phases) ? wf.phases : []));
  if (decl.length && rows.length) {
    const last = decl[decl.length - 1];
    const tp = String((last && typeof last === 'object' && (last.phase || last.name)) || last || '').trim();
    if (tp && !WF_TERMINAL_STATUS.has(tp) && !rows.some((x) => x.phase === tp)) {
      let key = tp;
      while (rows.some((x) => x.key === key)) key = key + '#';
      rows.push({ key, name: tp, phase: tp, title: tr('终态'), unit: '' });
    }
  }
  return rows;
}

/** 相位→节点 key 分组（保声明顺序；节点相位缺词=入「单节点」组）。 */
export function wfNodesByPhase(nodes) {
  const groups = [];
  const byName = new Map();
  for (const n of (Array.isArray(nodes) ? nodes : [])) {
    const ph = n.phase || tr('单节点');
    let g = byName.get(ph);
    if (!g) { g = { phase: ph, nodes: [] }; byName.set(ph, g); groups.push(g); }
    g.nodes.push(n);
  }
  return groups;
}

/** history→节点 key 关联（相位词命中组内任一节点；from/to 同组计一次）。
 * 返回 {hit:Set<key>, lastAt:Map<key,at>, sessionOf:Map<key,sid>}——三种缺席皆空。 */
export function wfNodeHistoryLinks(run, groups) {
  const hit = new Set(); const lastAt = new Map(); const sessionOf = new Map();
  const hist = Array.isArray(run && run.history) ? run.history : [];
  for (const h of hist) {
    if (!h) continue;
    const to = String(h.to || ''); const from = String(h.from || '');
    for (const g of groups) {
      const keys = g.nodes.map((n) => n.key);
      if (g.phase === to) keys.forEach((k) => hit.add(k));
      else if (from && g.phase === from) { /* from 侧不计 visited */ }
    }
    if (to && !lastAt.has(to)) lastAt.set(to, String(h.at || ''));
    const sid = String(h.sessionId || '');
    if (sid && to) {
      for (const g of groups) {
        if (g.phase === to) g.nodes.forEach((n) => { if (!sessionOf.has(n.key)) sessionOf.set(n.key, sid); });
      }
    }
  }
  return { hit, lastAt, sessionOf };
}

/** 节点结果文档锚（单点）：声明 outputs/refDocs ∪ #64/#69 相位词形推导。返回
 * [{kind, scope, name, from}]（from='声明'|'推导'——声明前、推导后，同名去重保首个）。 */
export function wfNodeDocAnchors(run, node) {
  const out = [];
  const push = (kind, scope, name, from) => {
    const k = String(kind || '').trim(); const n = String(name || '').trim();
    if (!k || !n) return;
    if (out.some((x) => x.kind === k && x.name === n)) return;
    out.push({ kind: k, scope: String(scope || 'global'), name: n, from });
  };
  (Array.isArray(node && node.outputs) ? node.outputs : []).forEach((d) => push(d, 'global', d, tr('声明')));
  (Array.isArray(node && node.refDocs) ? node.refDocs : []).forEach((d) => {
    const m = /^([A-Za-z][A-Za-z0-9]*)\/([^/\s]+)\/([^/\s]+)$/.exec(String(d || '').trim());
    if (m) push(m[1], m[2], m[3], tr('声明'));
    else push(d, 'global', d, tr('声明'));
  });
  const runNo = Number(run && (run.run != null ? run.run : (run.no != null ? run.no : 0))) || 0;
  const wfName = String((run && (run.workflow || run.name)) || '');
  const phase = String((node && node.phase) || '');
  const nodeName = String((node && node.name) || '').trim();
  const derived = [];
  if (/^planning$/i.test(phase)) derived.push(['WorkflowPlan', engineWorkflowPlanName(runNo)], ['PlanDoc', planDocName(wfName, runNo)], ['WorkflowPlan', workflowPlanName(wfName, runNo)]);
  // #273 inner agent 落稿真值词形：引擎单点 inneragent-<node>-<slugKey(run.involved)>（runner.go
  // runInner），-run<N> 词形仅 merge-results 用——两词形都推导，在册校验只留真在册。
  if (nodeName && node && (node.executor === 'inner' || node.op)) {
    derived.push(['DocumentDiff', engineInnerDocName(nodeName, runNo)]);
    const inv = String((run && run.involved) || '').trim();
    if (inv) derived.push(['DocumentDiff', innerAgentAnchorDocName(nodeName, inv)]);
  }
  if (/^reporting$/i.test(phase)) derived.push(['DocumentDiff', engineInnerDocName('merge-results', runNo)], ['DocumentDiff', verdictDocBaseName(wfName) + '-run' + runNo],
    ['DocumentDiff', verdictDocBaseName(wfName)], ['AcceptanceDoc', acceptanceDocName(wfName, runNo)]);
  if (/^verifying$/i.test(phase)) derived.push(['AcceptanceDoc', acceptanceDocName(wfName, runNo)]);
  for (const [kind, name] of wfArtifactsByOp(run, node)) derived.push([kind, name]); // 产物锚（wf-artifacts.js，R-ENG-7 闸）
  for (const [kind, name] of derived) push(kind, 'global', name, tr('推导'));
  return out;
}

/** #113 产物锚在册校验：推导名缺席即弃；objects 非数组=旧口径不误删。 */
export function wfNodeDocAnchorsInRegistry(run, node, objects) {
  return artifactsInRegistry(wfNodeDocAnchors(run, node), run, objects); // 在册校验+本 run 兜底（wf-artifacts.js）
}

/** 文档名基词（同一套词形跨函数复用——verdict 同款 kebab 化；输入空=空串）。 */
function kebabName(s) { return String(s || '').toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, ''); }
export function verdictDocBaseName(wfName) { return 'docdiff-' + kebabName(wfName); }
export function planDocName(wfName, runNo) { return 'plandoc-' + kebabName(wfName) + '-r' + Number(runNo || 0); }
export function workflowPlanName(wfName, runNo) { return 'workflowplan-' + kebabName(wfName) + '-r' + Number(runNo || 0); }
export function acceptanceDocName(wfName, runNo) { return 'acceptancedoc-' + kebabName(wfName) + '-r' + Number(runNo || 0); }
export const engineWorkflowPlanName = (runNo) => 'plan-run' + Number(runNo || 0); // #146 runner.go 同源

/** 触发声明收敛行（#80 ③）：spec.triggers.events.types → 范围（数量）+ demo 词（≤4）
 * + tag 锚；全量事件去事件流屏。types 缺席=诚实空态（logSource.events 兜底——不编造）。 */
export function wfTriggerSummary(wf) {
  const spec = (wf && wf.spec) || {};
  const tg = spec.triggers || {};
  const types = (Array.isArray(tg.events && tg.events.types) && tg.events.types.length ? tg.events.types
    : (Array.isArray(spec.logSource && spec.logSource.events) ? spec.logSource.events : [])).map(String).filter(Boolean);
  const minLevel = String((tg.events && tg.events.minLevel) || (spec.logSource && spec.logSource.minLevel) || '');
  const timer = tg.timer || (spec.logSource && spec.logSource.timer) || {};
  const entryPoints = (Array.isArray(spec.entryPoints) ? spec.entryPoints : [])
    .filter((e) => e && e.enabled !== false);
  const docTypes = entryPoints.flatMap((e) => (Array.isArray(e.docTypes) ? e.docTypes.map(String) : []));
  const out = { types, demo: types.slice(0, TRIGGER_DEMO_MAX), minLevel, timer: timer || null, entryPoints, docTypes };
  out.note = types.length
    ? tr('共 {n} 类触发事件——这里只给范围和样例；完整清单去事件管控看。').replace('{n}', String(types.length))
    : tr('未声明触发事件类型。');
  return out;
}
export const TRIGGER_DEMO_MAX = 4;

/** 内部事件类型 → 人话标签（trigger 面只给人话，不铺内部事件词；未登记=通用「触发样例」）。 */
const TRIGGER_LABELS = {
  BugReport: tr('缺陷上报'), MetricThreshold: tr('指标越界'), ExternalChanged: tr('外部变化'),
  ReconcileTick: tr('定时巡检'), LoopRequested: tr('循环请求'), SystemChannel: tr('系统变更'),
  ApprovalGranted: tr('审批通过'), ApprovalRejected: tr('审批驳回'),
};
export function wfTriggerLabel(type) {
  return TRIGGER_LABELS[String(type || '')] || tr('触发样例');
}

/* ── #80 runScreen 节点链/抽屉渲染（纯函数——node 单测机械直测口径） ── */

// #353 节点判词/输入面侧车面（拆分件单点——workflow-node-verdicts.js；此处 re-export 保持既有 import 面）。
import { wfNodeVerdictsHtml, wfNodeBriefingRef, wfNodeRawSessionRefClean, fmtVerdictBytes } from './workflow-node-verdicts.js';
export { wfNodeVerdictsHtml, wfNodeBriefingRef };

/** #331 节点对应的 service 会话落稿锚（run.rawSessions[]）：会话锚是 pid:/inner: 等非
 * session-* 词形时，「只读会话」面板不再恒空——消费该 artifact 显示会话正文。
 * 匹配按 node.key 优先、node.name 兜底（RawSessionRef.Node 由 cored 落 spawnRec.Node）；缺席=null。
 * #353：briefing 输入面侧车（run<N>-<node>-briefing 词形）不充当会话实录锚——走独立 briefing 面。 */
export function wfNodeRawSessionRef(run, node) {
  return wfNodeRawSessionRefClean(run, node);
}

/** 节点抽屉体（单点）：#152 类型化报告面 + 证据层（文档锚/会话/日志按类型裁剪，各自诚实空态）。
 * 会话/日志由 runScreen 注水器按 data 锚回填；此处渲染骨架与「现读中」词形。 */
export function wfNodeDrawerHtml(run, node, links, objects, facts) {
  const rawRef = wfNodeRawSessionRef(run, node); // #331 会话落稿锚（service/agent 会话正文来源）
  const g = (() => {
    const fromLinks = (links && links.sessionOf instanceof Map) ? links.sessionOf.get(node.key) : '';
    return fromLinks || (rawRef && String(rawRef.sessionId || '')) || (String(node.phase || '') === String(run && run.phase || '')
      ? String((run && run.sessionId) || '') : '');
  })();
  const at = (links && links.lastAt instanceof Map) ? links.lastAt.get(node.key) : '';
  const unitLine = [node.unit, node.op, node.service, node.connector, node.provider, node.executor]
    .filter(Boolean).map((x) => chip(x, 'mute')).join(' ');
  const anchorLine = g
    ? wfSessionChip(g, tr('节点会话'))
    : (rawRef && rawRef.docName
      ? chipGo(tr('会话记录') + ' ' + trunc(String(rawRef.docName), 28),
        'doc/' + encodeURIComponent(String(rawRef.docKind || 'SessionLog')) + '/' +
        encodeURIComponent(String(rawRef.docScope || 'global')) + '/' +
        encodeURIComponent(String(rawRef.docName)), 'acc', true)
      : wfSessionChip('', tr('节点会话')));
  const docs = wfNodeDocAnchorsInRegistry(run, node, objects); // #113 在册校验；缺席推导名
  const ext = wfNodeExternalArtifacts(run, node).map((x) =>
    '<a class="chip acc tiny" href="' + esc(x.url) + '" target="_blank" rel="noopener" title="' +
    esc(x.url) + '">' + esc(x.label) + '</a>').join(' ');
  const docsHtml = (docs.length || ext)
    ? ext + ' ' + docs.map((d) => chipGo(d.kind + '/' + trunc(d.name, 40),
      'doc/' + encodeURIComponent(d.kind) + '/' + encodeURIComponent(d.scope) + '/' + encodeURIComponent(d.name),
      d.from === tr('声明') ? 'acc' : 'mute', true, d.kind + '/' + d.scope + '/' + d.name +
      (d.from === tr('推导') ? tr('（按相位推导）') : '')) + runtimeArtifactChip(d.name, d.cleaned === true || d.tombstone === true, tr)).join(' ')
    : '<div class="small faint">' + esc(tr('暂无产出文档')) + '</div>';
  const sessHtml = /^session[-_]/i.test(String(g || ''))
    ? '<div data-rn-sess="' + esc(node.key) + '"><div class="small faint">' + esc(tr('会话转录现读中…')) + '</div></div>'
    : rawRef
      // #331：service 节点执行过即消费 SessionLog artifact（不再恒显「本节点未启动会话」）。
      ? '<div data-rn-sess="' + esc(node.key) + '"><div class="small faint">' + esc(tr('会话正文现读中…')) + '</div></div>'
      : '<div class="small faint">' + esc(tr('本节点未启动会话')) + '</div>';
  const logsHtml = '<div data-rn-logs="' + esc(node.key) + '"><div class="small faint">' + esc(tr('该节点日志现读中…')) + '</div></div>';
  const face = wfNodeReportFace(node);
  const layer = LAYER_ATTRS;
  // #353 节点终态判词层（run.nodeVerdicts 按 node 匹配——判词与因由直接在节点卡可读）。
  const verdictsHtml = wfNodeVerdictsHtml(run, node);
  // #373 节点轨迹因由（note 原文，含 #285 run 链接化）收进展开全文区——节点行不再堆砌。
  let drawerNote = '';
  {
    const hist = Array.isArray(run && run.history) ? run.history : [];
    for (let i = hist.length - 1; i >= 0; i--) {
      const h = hist[i];
      if (h && h.note && (String(h.to || '') === String(node.phase || '') || String(h.from || '') === String(node.phase || ''))) {
        drawerNote = String(h.note);
        break;
      }
    }
  }
  const drawerNoteHtml = drawerNote
    ? '<div' + layer + '><div class="panel-h">' + esc(tr('执行因由（最近轨迹 note 原文）')) + '</div>' +
      (drawerNote.length <= 60
        ? '<div class="small faint">' + runNodeNoteHtml(drawerNote, run && run.workflow, tr) + '</div>'
        : '<details class="ex-block"><summary class="small faint clickable"  title="' + esc(tr('点开查看完整原因')) + '">' + esc(trunc(drawerNote, 60)) + '</summary>' +
          '<div class="small faint kx-max-width-520px kx-line-height-1-6 kx-margin-top-2px">' + runNodeNoteHtml(drawerNote, run && run.workflow, tr) + '</div></details>') +
      '</div>'
    : '';
  // #353 briefing 输入面侧车锚（派发会话输入全文——SessionLog 深链即可展开审计）。
  const briefRef = wfNodeBriefingRef(run, node);
  const briefHtml = briefRef && briefRef.docName
    ? '<div' + layer + '><div class="panel-h">' + esc(tr('④ 输入面（briefing/上下文包全文）')) + '</div>' +
      '<div class="mb-1">' + chipGo(tr('输入面留档') + ' ' + trunc(String(briefRef.docName), 30),
        'doc/' + encodeURIComponent(String(briefRef.docKind || 'SessionLog')) + '/' +
        encodeURIComponent(String(briefRef.docScope || 'global')) + '/' +
        encodeURIComponent(String(briefRef.docName)), 'acc', true, tr('派发会话当时的 briefing/contextPack/job 全文——决策基于什么输入可审计（#353）')) +
      (briefRef.bytes ? '<span class="small faint mono"> ' + esc(fmtVerdictBytes(briefRef.bytes)) + '</span>' : '') + '</div></div>'
    : '';
  return '<div class="card w5run-drawer mt-3" data-rn-drawer="' + esc(node.key) + '">' +
    '<div class="card-h"><span class="h-title mono">' + esc(node.name) + '</span>' +
    '<span class="h-right">' + chip(node.phase, 'mute') + (at ? '<span class="small faint mono">' + esc(relAge(at) || wfClock(at)) + '</span>' : '') + '</span></div>' +
    '<div class="card-b">' +
    (node.title ? '<div class="small mb-2">' + esc(node.title) + '</div>' : '') +
    // #373 详情卡默认摘要（结论=判词 + 关键产物一行）；执行日志原文/会话/透明面板默认折叠，
    // 「展开全文」才铺——issue-feedback 详情一次全铺十来块的词形退役。
    '<details class="ex-block" data-rn-drawer-full><summary class="ex-sum small faint clickable">' +
    esc(tr('通道与执行详情（op/会话/日志原文/LLM 透明面板——点开查看）')) + '</summary><div class="ex-body">' +
    (unitLine ? '<div class="mb-2">' + unitLine + '</div>' : '') +
    wfNodeReportHtml(run, node, links, objects, facts) +
    drawerNoteHtml +
    (face.showSession ? '<div' + layer + '><div class="panel-h">' + esc(tr('② 只读会话')) + '</div>' +
      '<div class="mb-1">' + anchorLine + '</div>' + sessHtml + '</div>' : '') +
    (face.showLogs ? '<div' + layer + '><div class="panel-h">' + esc(tr('③ 日志')) + '</div>' + logsHtml + '</div>' : '') +
    briefHtml +
    wfNodeLLMPanelHtml(run, node, wfNodeDeclaredRefs(node)) +
    '</div></details>' +
    verdictsHtml +
    '<div' + layer + '><div class="panel-h">' + esc(tr('① 结果文档（关键产物）')) + '</div><div class="w5run-docs d-flex flex-wrap gap-2">' + docsHtml + '</div></div>' +
    '</div></div>';
}
/** runScreen 节点链（spec.nodes 对齐）：分组头=相位（visit 徽标）、组内=声明节点盒
 * （name/title/unit；声明走位/已走过徽标）。富声明缺席=run.phases 词链回退。 */
export function wfRunNodesGraphHtml(run, nodes, links) {
  const groups = wfNodesByPhase(nodes);
  if (!groups.length) return '';
  const cur = String(run && run.phase || '');
  const visited = new Set((Array.isArray(run && run.history) ? run.history : [])
    .map((h) => String((h && h.to) || '')).filter(Boolean));
  const st = String(run && run.status || '');
  const isTerminal = isTerminalRun(st);
  const groupHtml = (g, gi) => {
    const seq = gi + 1; // #87 连续阶段序号（同相位多节点归并一层，组内节点不另编号）
    const hasCur = g.nodes.some((n) => n.phase === cur);
    const gVisited = visited.has(g.phase);
    const headCls = hasCur ? ' active' : (gVisited ? ' done' : '');
    return '<div class="w5run-group' + headCls + ' kx-border-1px-solid-rgba-0-0-0-08 kx-border-radius-10px kx-padding-8px-10px kx-min-width-150px" data-rn-seq="' + seq + '">' +
      '<div class="w5run-ph kx-display-flex kx-align-items-center kx-gap-6px kx-font-weight-600 kx-font-size-13px kx-margin-bottom-6px"' + (hasCur && !isTerminal ? ' data-rn-active="1"' : '') +
      ' >' +
      '<span class="w5run-seq">' + seq + '.</span>' +
      '<span class="w5run-ph-dot' + (hasCur && !isTerminal ? ' active' : (gVisited ? ' done' : '')) + '"></span>' + esc(g.phase) +
      (['done', 'converged', 'ok', 'success'].includes(st) && hasCur ? '<span class="pg-terminal-mark">' + esc(tr('（终态）')) + '</span>' : '') +
      (hasCur && !isTerminal ? ' ' + chip(st || tr('进行中'), 'acc') : '') +
      (gVisited && !(hasCur && !isTerminal) ? ' ' + chip(tr('已走过'), 'ok') : '') +
      '</div>' +
      '<div class="w5run-group-nodes d-flex flex-column gap-2">' + g.nodes.map((n) => {
        const hit = links && links.hit instanceof Set && links.hit.has(n.key);
        const nodeCur = hasCur && cur === g.phase;
        return '<div class="w5run-node' + (nodeCur && !isTerminal ? ' active' : '') + (hit && !(nodeCur && !isTerminal) ? ' done' : '') +
          '" data-rn-node="' + esc(n.key) + '" role="button" title="' + esc((n.title || n.name) + ' · ' + n.phase) +
          '">' +
          '<div class="w5run-node-name mono kx-font-size-12px kx-font-weight-600">' + esc(trunc(n.name, 30)) + '</div>' +
          (n.title ? '<div class="w5run-node-title kx-font-size-11px kx-opacity-7">' + esc(trunc(n.title, 44)) + '</div>' : '') +
          (n.unit ? '<span class="chip mute tiny">' + esc(n.unit) + '</span>' : '') +
          (n.entry ? '<span class="chip acc tiny">' + esc(tr('入口')) + '</span>' : '') +
          '</div>';      }).join('') + '</div></div>' +
      (gi < groups.length - 1 ? '<div class="w5run-link kx-align-self-center kx-opacity-4 kx-font-size-15px">→</div>' : '');
  };
  return '<div class="w5run-flow kx-display-flex kx-align-items-stretch kx-gap-10px kx-flex-wrap-wrap kx-overflow-x-auto kx-padding-bottom-4px">' + groups.map(groupHtml).join('') + '</div>' +
    '<div class="small faint">' + esc(tr('点节点展开三层：结果文档、只读会话、日志。')) + '</div>' +
    '<div data-rn-drawers></div>';
}

/** 触发区收敛卡（#80 ③）：demo 词 + 范围 + tag/入口锚 + 完整事件深链；types 缺席=诚实空态。 */
export function wfTriggerPanelHtml(wf) {
  const s = wfTriggerSummary(wf);
  const demoHtml = s.demo.length
    ? s.demo.map((x) => chipGo(wfTriggerLabel(x), 'events?type=' + encodeURIComponent(x), 'mute', true,
      tr('看这一类触发的完整事件清单'))).join(' ')
    : '';
  const docTags = (s.docTypes || []).slice(0, 6)
    .map((d) => chipGo(String(d), tagRoute(String(d)), 'topic', true, tr('按 tag 过滤文档'))).join(' ');
  const entries = (s.entryPoints || []).map((e) => {
    const ph = String(e.phase || e.node || '');
    const evs = (Array.isArray(e.events) ? e.events : []).slice(0, 3).map((x) => wfTriggerLabel(x)).join('、');
    return '<div class="small">' + esc(ph || '—') + '：' + esc(evs || tr('无入口事件声明')) + '</div>';
  }).join('');
  const timerHtml = s.timer && (s.timer.enabled != null ? Boolean(s.timer.enabled) : Boolean(s.timer.resync || s.timer.interval || s.timer.cron))
    ? '<div class="small">' + esc(tr('定时')) + '：' + esc(String(s.timer.cron || s.timer.interval || s.timer.resync || '')) + '</div>'
    : '';
  return '<div class="card w5run-trigger"><div class="card-h"><span class="h-title">' + esc(tr('触发')) + '</span>' +
    '<span class="h-right">' + (s.types.length ? chip(tr('范围 ') + s.types.length + tr(' 类'), 'mute') : '') + '</span></div>' +
    '<div class="card-b">' +
    '<div class="small faint mb-2">' + esc(s.note) + '</div>' +
    (demoHtml ? '<div class="mb-2">' + demoHtml + '</div>' : '') +
    (docTags ? '<div class="mb-2">' + esc(tr('文档入口 tag')) + '：' + docTags + '</div>' : '') +
    (entries ? '<div class="mb-1">' + esc(tr('多入口')) + '：</div>' + entries : '') +
    timerHtml +
    '<div class="small faint">' + esc(tr('完整事件清单在事件管控页，不在这里铺开。')) + '</div>' +
    '</div></div>';
}

/** #87 相位链拓扑（父/子 phases 顺序拼接去重 + 终态落链）：
 *  run.phases 是声明节点按「父链∪子链」顺序拼接的平坦词数组（同相位词多节点=重复编号），
 *  此处按相位词去重保首次出现——「层内多节点不新增层」（6e433f9/#80 同款）。
 *  终态相位=声明表最后相位（Feedback 等）；run.phases 截断缺席时补链尾（不编造节点细节）。
 *  Failed 是状态词（#25），WF_TERMINAL_STATUS 命中一律不出链上节点——徽标仍由调用方出。
 *  返回 [{phase, terminal}]，terminal=true 表示声明表末相位补链落点。 */
export function wfPhaseChain(phases, cur, declared, status) {
  const seen = new Set();
  const rows = [];
  const push = (raw, terminal) => {
    const p = String(raw == null ? '' : raw).trim();
    if (!p || seen.has(p) || WF_TERMINAL_STATUS.has(p)) return;
    seen.add(p);
    rows.push({ phase: p, terminal: Boolean(terminal) });
  };
  for (const p of (Array.isArray(phases) ? phases : [])) push(p, false);
  const words = (Array.isArray(declared) ? declared : [])
    .map((x) => String((x && typeof x === 'object' && (x.phase || x.name)) || x || '').trim()).filter(Boolean);
  const terminalWord = words.length ? words[words.length - 1] : '';
  if (terminalWord) {
    const hit = rows.find((x) => x.phase === terminalWord);
    if (hit) hit.terminal = true; // 已在 run.phases 中=也要标终态，不重复建节点
    else push(terminalWord, true);
  } else if (isTerminalRun(status)) {
    const hit = cur && rows.find((x) => x.phase === cur);
    if (hit) hit.terminal = true;
    else push(cur, true); // 声明缺席：run 终态相位兜底落链
  }
  return rows;
}

/** 声明表取数（单点）：run 随行声明优先 → ctx.store.workflows() 按 workflow 名兜底。
 * 富节点对象取 .phase/.name，标量词直接取词——缺席=空数组（诚实降级不编造终态）。 */
function wfDeclaredPhases(run, ctx) {
  const own = run && (run.declaredPhases || (run.spec && run.spec.phases));
  if (Array.isArray(own) && own.length) return own;
  const rows = ctx && ctx.store && typeof ctx.store.workflows === 'function' ? ctx.store.workflows() : [];
  const hit = (Array.isArray(rows) ? rows : []).find((w) => String(w && w.name) === String(run && run.workflow));
  if (!hit) return [];
  if (Array.isArray(hit.spec && hit.spec.phases) && hit.spec.phases.length) return hit.spec.phases;
  return Array.isArray(hit.phases) ? hit.phases : [];
}

/** 相位管线节点图（节点标色按 run.history 运行轨迹；#31 边标转移时间；#87 去重拓扑+阶段序号） */
export function phaseGraphHtml(run, ctx) {
  const st = String(run.status || '');
  const cur = String(run.phase || '');
  // #87 父/子拼接词数组按相位词去重保序，末相位（声明表）补链尾；编号=去重后阶段序号。
  const chain = wfPhaseChain(Array.isArray(run.phases) ? run.phases : [], cur, wfDeclaredPhases(run, ctx), st);
  const phases = chain.map((x) => x.phase);
  // 已走过节点集=history 轨迹 to 词集（含收束行——Reporting 计入）；静态表不再当轨迹源。
  const visited = new Set((Array.isArray(run.history) ? run.history : [])
    .map((h) => String((h && h.to) || '')).filter(Boolean));
  const isTerminal = st === 'done' || st === 'converged';
  const hist = Array.isArray(run.history) ? run.history : [];
  // 每条边的转移时间取该 from→to 的最后一条 history 行（历史数据已有，纯投影展示）。
  const edgeAt = (from, to) => {
    for (let i = hist.length - 1; i >= 0; i--) {
      const h = hist[i];
      if (h && String(h.from) === String(from) && String(h.to) === String(to) && h.at) return String(h.at);
    }
    return '';
  };
  const edgeHtml = (from, to) => {
    const at = edgeAt(from, to);
    // #150 纵向 TB：↓ 主流向；同相位重复迁移=回边 ↺
    const back = String(from) === String(to);
    return '<span class="pg-edge">' + (back ? '↺' : '↓') + (at
      ? '<span class="pg-edge-time" title="' + esc(at) + '">' + esc(wfClock(at)) + '</span>'
      : '') + '</span>';
  };
  const nodeHtml = (p, i) => {
    const terminal = Boolean(chain[i] && chain[i].terminal);
    const active = p === cur && !isTerminal && !terminal;
    const done = visited.has(p) && (p !== cur || isTerminal);
    const cls = 'pg-node' + (active ? ' active' : '') + (done ? ' done' : '') + (terminal ? ' pg-terminal' : '') +
      (p === 'Failed' ? ' fail' : '') + (wfAttention(run) && (p === cur || done) ? ' warn' : '');
    const dwell = wfPhaseDwell(run, p);
    const title = dwell ? ' title="' + esc(tr('停留 ') + dwell) + '"' : '';
    const seq = i + 1; // 连续阶段序号（去重后，零重复编号）
    return '<div class="' + cls + '" data-pg-node="' + esc(p) + '" data-pg-seq="' + seq + '"' + title + '>' +
      '<span class="pg-seq">' + seq + '.</span><div class="pg-dot"></div>' +
      '<div class="pg-name">' + esc(p) +
      (terminal ? '<span class="pg-terminal-mark">' + esc(tr('（终态）')) + '</span>' : '') + '</div>' +
      (active ? chip(st || tr('进行中'), 'acc') : '') + '</div>';
  };
  const body = phases.length
    ? chain.map((x, i) => nodeHtml(x.phase, i) + (i < chain.length - 1 ? edgeHtml(x.phase, chain[i + 1].phase) : '')).join('')
    : '<div class="pg-node active" data-pg-seq="1"><span class="pg-seq">1.</span><div class="pg-dot"></div>' +
      '<div class="pg-name">' + esc(cur || tr('单节点（声明未含相位表）')) + '</div>' + runChip(run) + '</div>';
  return '<div class="pg-wrap">' + body + '</div>' +
    '<div class="small faint">' +
    esc(tr('按阶段序号查看该相位事件与涉及文档；同相位多节点按一层归并，节点标题=相位停留，箭头时间=该边最近一次迁移时刻。')) +
    '</div>' +
    ''; // #150：抽屉位退役——节点详情改轻弹窗
}

export function bindPhaseGraph(el, ctx, run) {
  el.querySelectorAll('[data-pg-node]').forEach((n) => {
    n.addEventListener('click', () => {
      const ph = String(n.getAttribute('data-pg-node') || '');
      // #150：节点点击=轻弹窗（textarea 纯文本简述+右上「详细编辑」跳会话编辑）
      const isCur = String(run.phase || '') === ph;
      const dwell = wfPhaseDwell(run, ph);
      const visited = (Array.isArray(run.history) ? run.history : []).some((h) => String(h && h.to || '') === ph);
      const evs = (ctx.store.events() || []).filter((e) => {
        const hay = JSON.stringify([e.dedupKey, e.involved, e.type]);
        return String(e.type || '').includes(ph) || (isCur && hay.includes(String(run.workflow || '')));
      }).slice(0, 5);
      const lines = [];
      lines.push(tr('相位：') + ph);
      lines.push(tr('状态：') + (isCur ? tr('当前所在相位（') + String(run.status || tr('进行中')) + tr('）') : visited ? tr('已经过') : tr('未到达')));
      if (dwell) lines.push(tr('本相位停留：') + dwell);
      if (evs.length) lines.push(tr('窗口内相关事件：') + evs.map((e) => String(e.type || '')).join('、'));
      if (run.run != null) lines.push(tr('所属 run：#') + String(run.run) + tr('（') + String(run.workflow || '') + tr('）'));
      const brief = lines.join('\n');
      const node = document.createElement('div');
      node.innerHTML =
        '<div class="d-flex justify-content-between align-items-center gap-2 mb-2">' +
        '<b>' + esc(ph) + '</b>' +
        '<button type="button" class="btn btn-secondary sm" data-pg-edit="' + esc(String(run.workflow || '')) + '">' + esc(tr('详细编辑')) + '</button></div>' +
        '<textarea class="inp w-100" data-pg-brief rows="6" readonly >' + esc(brief) + '</textarea>';
      node.querySelector('[data-pg-edit]').addEventListener('click', () => {
        const wf = node.querySelector('[data-pg-edit]').dataset.pgEdit;
        const modal = document.querySelector('[data-cc-modal]');
        if (modal) modal.remove();
        if (wf && typeof location !== 'undefined') location.hash = '#/obj/Workflow/global/' + encodeURIComponent(wf);
      });
      htmlModal({ title: tr('相位简述'), node, holder: document.createElement('div') }).then(() => { node.hidden = true; });
    });
  });
}

/** 编辑入口：object 源=编辑器；builtin 源=设计文档/scheme（高敏，不伪造表单）。 */
export function wfEditActions(wf, name) {
  const chat = { label: '对话修改', attrs: 'data-wf-chatfix="' + esc(String(name)) + '"',
    title: tr('发起对话修改（LLM 改文档→Apply——主通路）') };
  if (wf?.specSource === 'object') {
    return [
      chat,
      { label: '配置详情（管理员）', attrs: 'data-wf-config-btn', more: true,
        title: tr('管理员手改入口（表单/YAML；常规编辑请点「编辑设计」走设计文档）') },
      { label: '对象工作台', route: objRoute('Workflow', wf.primaryScope || wf.scope || 'global', name), more: true },
    ];
  }
  return [
    chat,
    { label: '编辑定义（workflow.md）', route: wfDesignRoute(), title: tr('设计文档工作台'), more: true },
    { label: '相位表（scheme）', route: 'designdoc/core_design/' + encodeURIComponent('core/scheme.yaml'), more: true },
  ];
}

/* #114 re-export（R-ENG-7；实现单点在 ./workflow-manage.js） */
export { wfEnabledOf, wfDeleteGuardOf, wfActiveRunsOf, wfApplyPayloadOf } from './workflow-manage.js';

/** #373 节点处理人归类（流程步骤区按处理人分组的单点词形）：
 * 处理人=connectops 系/agent 系/workflow 系/gate 系/service 系（用户裁决顺序），
 * 判据=node 声明面的 unit/executor/op/service/connector/name 词形（数据驱动，缺席=workflow 系）。
 * 纯函数 node --test 直测。 */
export function wfNodeHandlerOf(node) {
  const hay = [node && node.unit, node && node.executor, node && node.op, node && node.service,
    node && node.connector, node && node.name]
    .map((x) => String(x || '').toLowerCase()).join(' ');
  if (/(^|[^a-z])(gate|approval)/.test(hay)) return 'gate';
  if (/connectops|connector|github|(^|[^a-z])gh[-_ ]|issue[-_ ]?(list|comment|fetch|feedback)/.test(hay)) return 'connectops';
  if (/(^|[^a-z])agent|inneragent|(^|[^a-z])llm/.test(hay)) return 'agent';
  if (/(^|[^a-z])service|session|(^|[^a-z])cli/.test(hay)) return 'service';
  return 'workflow';
}

/** #373 处理人组序（用户裁决：connectops 系/agent 系/workflow 系/gate 系/service 系；其余垫底）。 */
export const WF_NODE_HANDLER_ORDER = ['connectops', 'agent', 'workflow', 'gate', 'service'];

/** 运行视图·流程步骤与产物（2026-12-05 用户令 + #276 全留痕 + #373 收窄重排）：
 * 流程步骤区**按处理人分组排序**（组头=处理人，组内=声明/执行序）；节点行收窄为一行式
 * （≤5 元素：名称/状态/自耗时/自身产物/详情），相位与通道词进详情抽屉；
 * 外链产物（GitHub 回评）只在 run 级出一次——不再逐节点复读；
 * 人工介入点（审批/驳回/代批/授权记忆/答复）作为独立一等节点行（主体+时间+内容）紧随展示。 */
export function wfRunStepsArtifactsHtml(run, nodes, links, objects, trace, store) {
  const hit = (links && links.hit instanceof Set) ? links.hit : new Set();
  const hist = Array.isArray(run && run.history) ? run.history : [];
  // #285 产物单点映射：显式 node→相位唯一→名称唯一，未定位落 run 级一次呈现（不再全节点复读）。
  const located = runNodeArtifactsOf(run, nodes, trace);
  // #285 节点自耗时（history 自耗时口径）与「已走过」集分离——时长缺席=不出徽标不冒 0。
  const durations = runNodeDurationsOf(run, nodes);
  // #326 P1 空态收敛：未到达节点折叠为一行汇总——首屏只有到达/当前节点占行。
  const cur = String(run && run.phase || '');
  const visitedPhases = new Set(hist.map((h) => String((h && h.to) || '')).filter(Boolean));
  const reachedOf = (n) => String(n.phase || '') === cur || visitedPhases.has(String(n.phase || ''));
  const nodeList = Array.isArray(nodes) ? nodes : [];
  // #352：每节点只取自身在册/显式产物；run 级产物 sweep 不再并入节点行（此前九节点复读同一张判决稿）。
  const docsOfNode = new Map();
  for (const n of nodeList) {
    const arr = wfNodeDocAnchorsInRegistry(run, n, objects).slice();
    for (const ed of (located.ofNode.get(String(n.key)) || [])) {
      if (!arr.some((d) => d.kind === ed.kind && d.name === ed.name)) arr.push(ed);
    }
    docsOfNode.set(String(n.key), arr);
  }
  // #352 运行时临时产物生命周期 chip（inneragent-* → 30d 清理；显式 tombstone → 已过期清理）。
  const docChipOf = (d, cls) => {
    const cleaned = d.cleaned === true || d.tombstone === true;
    const core = cleaned
      ? chip(d.kind + '/' + trunc(d.name, 36), 'mute')
      : chipGo(d.kind + '/' + trunc(d.name, 36),
        'doc/' + encodeURIComponent(d.kind) + '/' + encodeURIComponent(d.scope || 'global') + '/' + encodeURIComponent(d.name),
        cls, true, d.kind + '/' + (d.scope || 'global') + '/' + d.name);
    return core + runtimeArtifactChip(d.name, cleaned, tr);
  };
  const rowOf = (n) => {
    const docs = docsOfNode.get(String(n.key)) || [];
    // #373：外链产物（GitHub 回评）只在 run 级出一次——节点行不再复读（r/29708 五节点各挂一条实证）。
    const docsHtml = docs.length
      ? docs.map((d) => docChipOf(d, d.role === 'defer' ? 'warn' : (d.from === tr('声明') ? 'mute' : 'acc'))).join(' ')
      : '';
    // 节点异常词形（错误轨迹行）——并入标题提示，不占行元素。
    let noteText = '';
    let hasErr = false;
    for (let i = hist.length - 1; i >= 0; i--) {
      const h = hist[i];
      if (!h) continue;
      if (String(h.to || '') !== String(n.phase || '') && String(h.from || '') !== String(n.phase || '')) continue;
      if (/error|timeout|fatal/i.test(String(h.on || ''))) hasErr = true;
      if (!noteText && h.note) noteText = String(h.note);
    }
    const durMs = durations.get(String(n.key)) || 0;
    const badge = runNodeStateBadge(run, n, hit);
    // #373 一行式 ≤5 元素：①名称 ②状态徽标 ③自耗时（如有）④自身产物 chips（如有）⑤详情按钮；
    // 相位/通道词/决策因由（note）全部进详情抽屉——行一眼可读，异常词形并入状态徽标（⚠ 前缀）。
    const stateHtml = hasErr && !badge
      ? '<span class="chip tiny danger" title="' + esc(tr('该节点轨迹有 error/timeout 行——详情见抽屉')) + '">⚠ ' + esc(tr('异常')) + '</span>'
      : (badge ? '<span title="' + esc(noteText ? trunc(noteText, 120) : '') + '">' + badge + '</span>' : '');
    return '<div class="wfv-node kx-display-flex kx-flex-wrap-wrap kx-align-items-center kx-gap-6px kx-border-1px-solid-rgba-0-0-0-08 kx-border-radius-8px kx-padding-6px-8px kx-margin-bottom-6px">' +
      '<span class="wfv-name mono fw-600">' + esc(trunc(n.name, 30)) + '</span>' +
      stateHtml +
      (durMs ? '<span class="chip tiny mute" title="' + esc(tr('本节点自耗时（history 相邻轨迹差）')) + '">' + esc(fmtDurationWords(durMs)) + '</span>' : '') +
      (docsHtml ? '<span class="d-flex flex-wrap gap-2">' + docsHtml + '</span>' : '') +
      '<span class="d-flex flex-wrap gap-2 ml-auto">' +
      '<button type="button" class="btn btn-ghost sm" data-rn-node="' + esc(n.key) + '">' + esc(tr('详情')) + '</button></span>' +
      '</div>';
  };
  // #373：到达/当前节点**按处理人分组排序**——组头=处理人（connectops/agent/workflow/gate/service），
  // 组内保持声明/执行序；组头带节点数徽标。未到达节点仍折叠为一行汇总（不进分组）。
  // #326 P1：到达/当前节点整行铺开；未到达节点折叠为一行汇总（点开看紧凑名单，不配「详情」按钮）。
  // #352：判定只认节点自身在册/显式产物——此前 sweep 把 run 级产物塞给每个节点，导致未走节点
  // 全量铺开；sweep 移出节点行后，无真产物的未走节点正确折叠为一行。
  const hasArtsOf = (n) => (docsOfNode.get(String(n.key)) || []).length > 0;
  const reachedNodes = nodeList.filter((n) => reachedOf(n) || hasArtsOf(n));
  const unreachedNodes = nodeList.filter((n) => !reachedOf(n) && !hasArtsOf(n));
  const grouped = new Map();
  for (const n of reachedNodes) {
    const h = wfNodeHandlerOf(n);
    if (!grouped.has(h)) grouped.set(h, []);
    grouped.get(h).push(n);
  }
  const groupNames = WF_NODE_HANDLER_ORDER.filter((h) => grouped.has(h))
    .concat([...grouped.keys()].filter((h) => !WF_NODE_HANDLER_ORDER.includes(h)));
  const handlerLabel = (h) => ({ connectops: tr('connectops 系'), agent: tr('agent 系'), workflow: tr('workflow 系'), gate: tr('gate 系'), service: tr('service 系') }[h] || h);
  const rows = groupNames.map((h) => {
    const list = grouped.get(h) || [];
    if (groupNames.length === 1 && h === 'workflow' && list.length === reachedNodes.length) {
      return reachedNodes.map(rowOf).join(''); // 全部同组=不画组头（无信息量）
    }
    return '<div class="mb-2" data-run-handler-group="' + esc(h) + '">' +
      '<div class="panel-h d-flex align-items-center gap-2">' + esc(handlerLabel(h)) +
      chip(String(list.length), 'mute') + '</div>' + list.map(rowOf).join('') + '</div>';
  }).join('');
  const unreachedHtml = unreachedNodes.length
    ? '<details class="ex-block kx-margin-4px-0-8px" data-run-unreached-block ><summary class="ex-sum small faint clickable">' +
      esc(tr('') + unreachedNodes.length + tr(' 个未到达的节点') + tr('——按声明顺序等待，尚未开始执行（点开查看）')) + '</summary>' +
      '<div class="ex-body small faint kx-line-height-2">' +
      unreachedNodes.map((n) => esc(String(n.name || n.key || '')) + ' <span class="mono">' + esc(String(n.phase || '')) + '</span>').join('<br>') +
      '</div></details>'
    : '';
  // #285/#352 未定位产物 + run 级产物**一次**呈现：节点行已挂的 no 复读；run 级审批 diff 只出一张卡。
  const nodeShown = new Set();
  for (const arr of docsOfNode.values()) for (const d of arr) nodeShown.add(d.kind + '/' + d.name);
  const runLevel = [];
  for (const d of [...located.unlocated, ...wfRunScopedArtifacts(run, objects)
    .map(([kind, scope, name]) => ({ kind, scope, name, from: '本 run 产物' }))]) {
    const sig = d.kind + '/' + d.name;
    if (nodeShown.has(sig) || runLevel.some((x) => x.kind === d.kind && x.name === d.name)) continue;
    runLevel.push(d);
  }
  const unHtml = runLevel.length
    ? '<div class="wfv-node kit-dropzone" data-run-level-artifacts >' +
      '<span class="chip tiny mute">' + esc(tr('run 级产物（未定位到单一节点）')) + '</span>' +
      '<span class="d-flex flex-wrap gap-2">' + runLevel.map((d) =>
        docChipOf(d, d.role === 'defer' ? 'warn' : 'acc')).join(' ') + '</span></div>'
    : '';
  // #373：外链产物（GitHub issue 回评）只在 run 级「关联产物」区出**一次**（去重不复读；
  // 仓名经 runIssueAnchorOf 单点解析——无可靠锚不出坏链，involved 末段=workflow 名不猜仓）。
  const extArts = [];
  for (const n of nodeList) {
    for (const x of wfNodeExternalArtifacts(run, n)) {
      if (!extArts.some((y) => y.url === x.url)) extArts.push(x);
    }
  }
  const extHtml = extArts.length
    ? '<div class="wfv-node kit-dropzone" data-run-external-artifacts >' +
      '<span class="chip tiny mute">' + esc(tr('外链产物（GitHub）')) + '</span>' +
      '<span class="d-flex flex-wrap gap-2">' + extArts.map((x) =>
        '<a class="chip acc tiny" href="' + esc(x.url) + '" target="_blank" rel="noopener" title="' +
        esc(x.url) + '">' + esc(x.label) + '</a>').join(' ') + '</span></div>'
    : '';
  const ivs = runInterventionsOf(run, store, trace);
  const ivHtml = ivs.length
    ? '<div class="mt-2" data-run-interventions-nodes >' + wfRunInterventionRowsHtml(ivs, tr) + '</div>'
    : '';
  // #285 bind/defer 判决行（judge:bind→needs-friddle 项给人工裁决入口深链 approvals/<runNo>）。
  const bindHtml = runBindVerdictsHtml(run, trace, tr);
  // #353 P2 验收证据结构化面板（verify.findings 逐条 pass/fail——绿时证据面不再为空）。
  const verifyHtml = runVerifyEvidenceHtml(run, tr);
  return (rows || (nodeList.length ? '' : '<div class="small faint">' + esc(tr('该运行未声明节点链。')) + '</div>')) + unreachedHtml + unHtml + extHtml + verifyHtml + ivHtml + bindHtml;
}

/* ─────────────── 相位过滤 tab（2026-12-17 用户令——#/workflows?wf=<name> 运行记录区）───────────────
 * 类型化纯函数（node 直测）：tab 集=「全部」+ 声明相位序（wf.phases）∪ run 实际出现相位；
 * phaseFilter=''=全部。验收纪律（R-ENG-7/拆分闸）：主屏只留薄胶水，逻辑在此文件。 */

// phaseFilteredRuns 相位过滤后的 run 视图（phaseFilter=''=不过滤）。
export function phaseFilteredRuns(runs, phaseFilter) {
  if (!phaseFilter) return runs;
  return (runs || []).filter((r) => String(r && r.phase || '') === phaseFilter);
}

// phaseTabList tab 集：声明相位序（wf.phases）∪ run 实际出现相位（新增相位追加在尾）。
export function phaseTabList(runs, wf) {
  const decl = Array.isArray(wf && wf.phases) ? wf.phases : [];
  const seen = new Set();
  const out = [];
  for (const p of decl) {
    const name = String(p || '').trim();
    if (name && !seen.has(name)) { seen.add(name); out.push(name); }
  }
  for (const r of runs || []) {
    const name = String(r && r.phase || '').trim();
    if (name && !seen.has(name)) { seen.add(name); out.push(name); }
  }
  return out;
}

// wfPhaseRunsHtml 过滤后的运行卡 html（空态=相位语境文案；调用方注入 tr/esc/runsFallback）。
export function wfPhaseRunsHtml(deps) {
  const { runs, phaseFilter, taskIdx, sessionRows, tr, runsFallback } = deps;
  const list = runs || [];
  if (list.length) return runsFallback(list, taskIdx, sessionRows);
  const note = phaseFilter ? (tr ? tr('该相位暂无运行——切其它相位或选「全部」。') : '') : (tr ? tr('该 workflow 暂无运行记录——') : '');
  return (deps.emptyBoxHtml ? deps.emptyBoxHtml(note) : '<div class="card"><div class="card-b"><div class="small faint">' + note + '</div></div></div>');
}

// paintPhaseTabsHtml 相位 tab 条渲染 + 点击绑定（tab 点击回调 onClick(name)——name=''=全部）。
export function paintPhaseTabsHtml(tabsEl, deps) {
  const { runs, wf, phaseFilter, tr, esc, onClick } = deps;
  if (!tabsEl) return;
  const counts = new Map();
  for (const r of runs || []) {
    const name = String(r && r.phase || '').trim();
    if (!name) continue;
    counts.set(name, (counts.get(name) || 0) + 1);
  }
  const tabNames = phaseTabList(runs, wf);
  const T = tr || ((x) => x);
  const E = esc || ((x) => x);
  let html = '<div class="mb-1 d-flex gap-2 align-items-center flex-wrap" data-phase-tabbar>' +
    '<button type="button" class="btn btn-secondary sm" aria-pressed="' + !phaseFilter + '" data-phase-tab="">' +
    E(T('全部') + '（' + String((runs || []).length) + '）') + '</button>';
  for (const name of tabNames) {
    const n = counts.get(name) || 0;
    const active = phaseFilter === name;
    html += '<button type="button" class="btn btn-secondary sm" aria-pressed="' + active + '"' +
      (n ? '' : ' disabled') + ' data-phase-tab="' + E(name) + '">' + E(name + '（' + String(n) + '）') + '</button>';
  }
  html += '</div>';
  tabsEl.innerHTML = html;
  for (const btn of tabsEl.querySelectorAll('[data-phase-tab]')) {
    if (btn.disabled) continue;
    btn.addEventListener('click', () => {
      const name = btn.getAttribute('data-phase-tab') || '';
      if (typeof onClick === 'function') onClick(name);
    });
  }
}

export {
  wfElapsed, wfAttention, RUN_CLS, isTerminalRun, REG_CLS,
  PH_CLS, runChip, phChip, wfDesignRoute, templatesSectionHtml,
  WF_ALIASES, wfApiRows, wfApiRuns, wfApiTasks, wfTaskIndex,
  wfTaskKey, SESSION_MATCH_WINDOW_MS, wfSessionAnchor, wfRealSession, wfHeadlessChip,
  wfSessionChip, wfNodeStats, wfNodeGraphHtml, bindWfNodeGraph, wfExecState,
  wfFlowNodesHtml, wfRunNodesHtml, wfTasksHtml, wfRunsHtml,
} from './workflow-run-views.js';
