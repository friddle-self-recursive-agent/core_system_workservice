/* workflow-node-report.js —— #152 run 节点类型化交互报告（R-ENG-7 行数收口拆分件）。
 * 同一纵向节点组件按执行单元类型给不同报告面：agent=执行报告+运行 session /
 * approval-gate=审批人+判决文档+判定时刻 / nodeExecute(connectops)=op 执行日志。
 * 映射声明化（WF_NODE_REPORT_RULES，新增类型只加一行）；数据全部来自既有真实投影
 * （history/events/objects/llmSnapshots），缺席显式空态，零编造。 */
import { esc, trunc, relAge } from '../core/format.js';
import { chipGo } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';

function kebabName(s) { return String(s || '').toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, ''); }
export const engineInnerDocName = (node, runNo) => 'inneragent-' + kebabName(node) + '-run' + Number(runNo || 0);

/* #273 落稿真值词形（与 internal/approvaldiff/runner.go slugKey/anchorSlug 同源对齐）：
 * inner agent 落稿名=inneragent-<node.Name>-<slugKey(run.Involved)>（run 形 -run<N> 仅 merge 用）；
 * doc-apply 计划项稿=inneragent-<node.Name>-<anchorSlug(involved,run)>-<slugKey(item.Key)>。
 * 前端推导两词形都给，在册校验只留真在册——词形缺席不冒充产物。 */

/** Go slugKey 同源：小写、保留 [a-z0-9.]、其余折叠单 '-'、40 字符闸、首尾 "-." 剔除、空=item。 */
export function slugKeyOf(k) {
  const s = String(k || '').trim();
  if (!s) return 'item';
  let out = '';
  for (const ch of s.toLowerCase()) {
    if (/[a-z0-9.]/.test(ch)) out += ch;
    else if (out && !out.endsWith('-')) out += '-';
    if (out.length >= 40) break;
  }
  out = out.replace(/^[-.]+|[-.]+$/g, '');
  return out || 'item';
}

/** Go anchorSlug 同源：小写、仅字母数字、其余折叠单 '-'、首尾 '-' 剔除、80 截断再剔；空=run<N>。 */
export function anchorSlugOf(involved, runNo) {
  const s = String(involved || '').trim();
  if (!s) return 'run' + Number(runNo || 0);
  let out = '';
  for (const ch of s.toLowerCase()) {
    if (/[a-z0-9]/.test(ch)) out += ch;
    else if (out && !out.endsWith('-')) out += '-';
  }
  out = out.replace(/^-+|-+$/g, '').slice(0, 80).replace(/^-+|-+$/g, '');
  return out || 'run' + Number(runNo || 0);
}

/** inner agent 锚命名落稿名（runInner 单点）：inneragent-<node 原词>-<slugKey(involved)>。 */
export function innerAgentAnchorDocName(node, involved) {
  return 'inneragent-' + String(node || '').trim() + '-' + slugKeyOf(involved);
}

/** doc-apply 计划项落稿名：inneragent-<node>-<anchorSlug>-<slugKey(itemKey)>。 */
export function innerAgentPlanItemDocName(node, involved, runNo, itemKey) {
  return 'inneragent-' + String(node || '').trim() + '-' + anchorSlugOf(involved, runNo) + '-' + slugKeyOf(itemKey);
}

/* #152 节点执行单元 → 类型化报告面（声明化映射：showSession/showLogs 同时决定证据层裁剪，
 * 新增 unit 类型只加一行规则；未命中=generic 通用面，不抛不猜）。 */
export const WF_NODE_REPORT_FACES = {
  agent: { key: 'agent', label: '执行报告', showSession: true, showLogs: true },
  approval: { key: 'approval', label: '审批判决', showSession: false, showLogs: false },
  nodeExecute: { key: 'nodeExecute', label: '执行日志', showSession: false, showLogs: true },
  generic: { key: 'generic', label: '节点报告', showSession: true, showLogs: true },
};
const UNIT_FACE = {
  agent: 'agent', llm: 'agent', approval: 'approval', approve: 'approval', gate: 'approval',
  connectops: 'nodeExecute', ops: 'nodeExecute', nodeexecute: 'nodeExecute',
};
export const WF_NODE_REPORT_RULES = [
  { face: 'approval', test: (n) => UNIT_FACE[n.unit] === 'approval' },
  { face: 'agent', test: (n) => UNIT_FACE[n.unit] === 'agent' },
  { face: 'nodeExecute', test: (n) => UNIT_FACE[n.unit] === 'nodeExecute' },
  // unit 缺席/未登记时才看 name/phase/executor 兜底（有明确 unit 的节点不被名字误分类）。
  { face: 'approval', test: (n) => !n.unit && (String(n.phase).toLowerCase() === 'awaitingapproval' ||
    /approval[-_ ]?gate|approve[-_ ]?gate/.test(String(n.name).toLowerCase())) },
  { face: 'agent', test: (n) => !n.unit && String(n.executor).toLowerCase() === 'inner' },
  { face: 'nodeExecute', test: (n) => !n.unit && /^(repo-)?push|release|deploy/.test(String(n.name).toLowerCase()) },
];
/** 节点报告面判别（纯函数）：声明规则顺序命中；agent 判据先于 judge 词形说明见规则表。 */
export function wfNodeReportFace(node) {
  const n = node || {};
  const norm = { unit: String(n.unit || '').toLowerCase(), name: String(n.name || n.key || ''), phase: String(n.phase || ''), executor: String(n.executor || '') };
  const hit = WF_NODE_REPORT_RULES.find((r) => r.test(norm));
  return WF_NODE_REPORT_FACES[hit ? hit.face : 'generic'];
}

/** 审批族事件（新→旧；定向 run 号优先，缺 run 号才退化为 Workflow 锚同锚匹配）。 */
export function wfApprovalEventOf(run, events) {
  const list = Array.isArray(events) ? events : [];
  const no = String(run && run.run != null ? run.run : '');
  const anchor = 'Workflow/' + String((run && run.owner) || 'global') + '/' + String((run && (run.workflow || run.name)) || '');
  const family = ['ApprovalNeeded', 'ApprovalGranted', 'ApprovalRejected'];
  let byAnchor = null;
  for (const e of list) {
    if (!e || !family.includes(String(e.type || ''))) continue;
    const eno = String(e.run != null ? e.run : (e.targetRun != null ? e.targetRun : ''));
    if (no && eno) { if (eno === no) return e; continue; }
    if (!byAnchor && anchor && String(e.involved || '').indexOf(anchor) >= 0) byAnchor = e;
  }
  return byAnchor;
}

/** 节点相关回执行（history 行按相位/节点名命中，带 Note 或执行族 on）——真实投影，缺席空数组。 */
export function wfNodeHistoryRows(run, node) {
  const ph = String((node && node.phase) || '');
  const name = String((node && node.name) || '');
  return (Array.isArray(run && run.history) ? run.history : []).filter((h) => {
    if (!h) return false;
    const hit = (ph && (String(h.to) === ph || String(h.from) === ph)) ||
      (name && (String(h.to) === name || String(h.from) === name));
    return hit && (h.note || /^(connectops|nodeExecute|inner|service|Approval)/.test(String(h.on || '')));
  });
}

function sessionChipHtml(sid) {
  const s = String(sid || '');
  if (!/^session[-_]/i.test(s)) {
    return '<span class="small faint">' + esc(tr('运行 session 锚缺席——agent 未拉起会话或旧代 run 未记录（不编造转录）。')) + '</span>';
  }
  return chipGo(tr('运行 session ') + trunc(s, 28), 'session/' + encodeURIComponent(s), 'acc', true, tr('实时转录（只读）'));
}
/** agent 报告面运行 session 回填（runScreen 注水单点）：真 session 深链 → 宿主日志路径 → 诚实缺席。 */
export function wfReportSessionHtml(sid, logPath) {
  const s = String(sid || '');
  if (/^session[-_]/i.test(s)) return chipGo(tr('运行 session ') + trunc(s, 28), 'session/' + encodeURIComponent(s), 'acc', true, tr('实时转录（只读）'));
  return String(logPath || '')
    ? '<span class="small faint">' + esc(tr('会话锚缺席（宿主日志 ') + logPath + tr('）。')) + '</span>'
    : sessionChipHtml('');
}

function approvalByWord(run, ev) {
  const src = String(ev && ev.source || '').toLowerCase();
  if (src === 'human' || src === 'console') return tr('console-operator（人工）');
  if (src === 'agent' || src === 'auto' || src === 'workflow-engine' || /auto|agent/.test(src)) return tr('自动审批（mode=agent）');
  const mode = String(run && run.approvalMode || '').toLowerCase();
  if (!ev && (mode === 'agent' || mode === 'auto')) return tr('自动审批（mode=agent）');
  return src ? String(ev.source) : tr('未登记');
}

function executionRowsHtml(rows, key) {
  if (!rows.length) {
    return '<div class="small faint" data-rn-exec="' + esc(key) + '">' +
      esc(tr('窗口内无该节点执行日志——未生成/未登记；命令/输出尾行/退出码以宿主日志为准，不编造。')) + '</div>';
  }
  return '<pre class="w5run-exec-log mono small" data-rn-exec="' + esc(key) + '" style="white-space:pre-wrap;margin:4px 0;max-height:180px;overflow:auto">' +
    rows.map((h) => '[' + (h.at ? relAge(h.at) || String(h.at) : '—') + '] ' + String(h.on || '') +
      (h.note ? ' :: ' + String(h.note) : '')).join('\n') + '</pre>';
}

/** 类型化报告体（纯函数）：agent=执行报告+运行 session / approval=审批人+判决文档 /
 * nodeExecute=op 执行日志（history 回执行原文 + 事件账窗口）。facts={events,history?} 全可选；
 * 缺席=诚实空态。 */
export function wfNodeReportHtml(run, node, links, objects, facts) {
  const face = wfNodeReportFace(node);
  const f = facts || {};
  const events = Array.isArray(f.events) ? f.events : [];
  const reg = Array.isArray(objects) ? objects : [];
  const no = Number(run && (run.run != null ? run.run : (run.no != null ? run.no : 0))) || 0;
  const g = (links && links.sessionOf instanceof Map) ? links.sessionOf.get(node.key) : '';
  const sid = g || (String(node.phase || '') === String((run && run.phase) || '') ? String((run && run.sessionId) || '') : '');
  const hrows = wfNodeHistoryRows(run, node);
  let body = '';
  if (face.key === 'agent') {
    const snaps = (Array.isArray(run && run.llmSnapshots) ? run.llmSnapshots : [])
      .filter((x) => x && (String(x.node || '') === String(node.key) || (node.name && String(x.node || '') === String(node.name))));
    const notes = hrows.filter((h) => h.note).slice(-3).reverse();
    body = '<div class="small" style="line-height:1.7">' +
      esc(tr('执行单元：agent') + (node.op ? ' · ' + String(node.op) : '')) + '</div>' +
      '<div style="margin-top:4px" data-rn-report-session="' + esc(node.key) + '">' + sessionChipHtml(sid) + '</div>' +
      '<div class="small" style="margin-top:6px">' + esc(tr('执行报告（回执行留痕，人话摘要）')) + '</div>' +
      (notes.length
        ? notes.map((h) => '<div class="small mono" style="margin-top:2px">' +
          esc(trunc(String(h.note || ''), 220)) + '</div>').join('')
        : '<div class="small faint">' + esc(tr('本节点未留回执行摘要——只读转录与事件账为准，不编造小结。')) + '</div>') +
      '<div class="small faint" style="margin-top:4px">' + esc(snaps.length
        ? tr('LLM 调用快照 ') + snaps.length + tr(' 条（prompt/上下文/refs 见下方透明面板）。')
        : tr('本节点未留 LLM 调用快照——只读转录与事件账为准，不编造小结。')) + '</div>';
  } else if (face.key === 'approval') {
    const ev = wfApprovalEventOf(run, events);
    const stWord = ev ? ({ ApprovalGranted: tr('已批准'), ApprovalRejected: tr('已驳回'), ApprovalNeeded: tr('待审批') }[String(ev.type)] || String(ev.type)) : tr('审批记录尚未投影');
    const docName = engineInnerDocName('approval', no);
    const doc = reg.find((o) => o && o.kind === 'DocumentDiff' && String(o.name) === docName);
    body = '<div class="small" style="line-height:1.7">' + esc(tr('判决：') + stWord) + ' · ' +
      esc(tr('审批人：') + approvalByWord(run, ev)) +
      (ev && (ev.ts || ev.at) ? ' · ' + esc(tr('判定时刻 ') + String(ev.ts || ev.at).slice(0, 19)) : '') + '</div>' +
      '<div style="margin-top:4px">' + (doc
        ? chipGo('DocumentDiff/' + trunc(docName, 36), 'doc/DocumentDiff/' + encodeURIComponent(doc.scope || 'global') + '/' + encodeURIComponent(docName), 'acc', true, tr('判决文档'))
        : '<span class="small faint">' + esc(tr('判决文档 ') + docName + tr(' 不在册——未生成或未登记（不表示已有判决）。')) + '</span>') + '</div>' +
      (ev ? '' : '<div class="small faint" style="margin-top:4px">' + esc(tr('窗口内无本 run 的审批族事件——批准/驳回动作以审批屏为准。')) + '</div>');
  } else if (face.key === 'nodeExecute') {
    const rows = hrows.filter((h) => /^(connectops|nodeExecute)/.test(String(h.on || '')) || h.note).slice(-5);
    const last = rows[rows.length - 1];
    const st = last
      ? (/-error$|-timeout$/.test(String(last.on || '')) ? tr('失败') : (/-resume$/.test(String(last.on || '')) ? tr('成功') : tr('进行中')))
      : (String(run && run.status || '') === 'suspended' && String(run && run.suspendWhy || '') === 'connectops' ? tr('进行中') : tr('未记录'));
    body = '<div class="small" style="line-height:1.7">' +
      esc(tr('op 调用：') + [node.connector, node.op].filter(Boolean).join('/')) + ' · ' + esc(tr('结果：') + st) + '</div>' +
      executionRowsHtml(rows, node.key) +
      '<div class="small faint" style="margin-top:4px">' + esc(tr('以上为回执行原文（history.note：op 结果摘要/错误/退出码表述）；未投影字段不编造，完整命令日志见宿主日志。')) + '</div>';
  } else {
    body = '<div class="small faint">' + esc(tr('未声明执行单元类型——按通用节点展示下方文档/会话/日志证据，不编造类型化报告。')) + '</div>';
  }
  return '<div class="w5run-report" data-rn-report="' + esc(face.key) + '" style="margin:6px 0 0">' +
    '<div class="panel-h">' + esc(tr('报告 · ') + tr(face.label)) + '</div>' + body + '</div>';
}

// 节点 LLM 透明面板骨架（#201——注水器按 data-rn-llm 锚回填；过滤/归一在 llmpanel-node.js）。
export function wfNodeLLMPanelHtml(run, node, declaredRefs) {
  return '<div' + LAYER_ATTRS + ' data-rn-llm="' + esc(node.key) + '" data-rn-declared=\'' +
    esc(JSON.stringify(declaredRefs || [])) + '\'>' +
    '<div class="panel-h">' + esc(tr('LLM 透明面板（prompt/上下文/refs）')) + '</div>' +
    '<div data-rn-llm-body><div class="small faint">' + esc(tr('快照现读中…')) + '</div></div></div>';
}
export const LAYER_ATTRS = ' class="w5run-layer" style="border-top:1px dashed rgba(0,0,0,.08);padding-top:8px;margin-top:8px"'; // 抽屉四层分隔样式
