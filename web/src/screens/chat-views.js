import { referenceLinks } from './mention-adapters.js';
import { receiptHtml, intentHtml } from './chat-results.js';
/* chat-views.js —— 转录节点 → HTML 形态（2026-11-27 D 批：chat.js 行数红线拆分）。
 * 上游形态依据同 chat-nodes.js（chat-ds.md 对账表）：触发行卡=D1/注入行=D2/轮汇总=D3/
 * 待办=D4/工具五态+专名+meta=D5-7/用量 pill=D10/思考对齐=D12/时钟=D13。
 * 纯函数零 DOM（node 单测机械直测）；一切动态文本过 esc——零原文直插。 */

import { esc, trunc, fmtNum } from '../core/format.js';
import { chip } from '../render/chips.js';
import { linkifyRefs } from '../render/refs.js';
import { renderMarkdown } from '../render/md.js';
import { jsonOutputHtml } from '../render/json-output.js';
import { t as tr } from '../core/i18n.js';
import { nodeKey, turnTailOf, todoModel, usageTotal, usageDetail, formatClock, stepGroupsOf, commandLineOf, isCommandNode } from './chat-nodes.js';
import { extractRefs } from './chat-refs.js';
import { humanWord } from '../core/human-words.js';
import { messageFilesHtml } from './chat-files.js';

/* ---------- #292：消息正文裸键值枚举行 → 人话要素行 ---------- */

/** 要素键 → 中文标签（未登记键=保留原名，零编造）。 */
const FACT_KEYS = {
  status: '状态', executionStatus: '执行状态', phase: '阶段', state: '状态',
  trigger: '触发', kind: '类型', executionPhase: '执行阶段', runStatus: '运行状态',
};

/** 机读枚举词判定：全大写+下划线（DISPATCH_PACKAGE_READY 形态）。 */
const isEnumValue = (v) => /^[A-Z][A-Z0-9_]{2,}$/.test(String(v || '').trim());

/** 正文文本 → 人话文本（纯函数）：形如 `key: ENUM_VALUE` 的整行转为「**标签**：人话（原名）」
 * 要素行；枚举值必过 human-words 词典（未登记=原样回退），普通文本行零改动。 */
export function humanizeEnumLines(text) {
  const s = String(text == null ? '' : text);
  return s.replace(/^([ \t]*)([A-Za-z][A-Za-z0-9_]*)([ \t]*):[ \t]*([^\s].*?)[ \t]*$/gm,
    (full, ind, key, mid, val) => {
      if (!isEnumValue(val)) return full;
      const label = FACT_KEYS[key] || key;
      const human = humanWord(val);
      return ind + '**' + label + '**：' + (human !== val ? human + '（' + val + '）' : val);
    });
}

/* 触发/注入行卡图标（上游 TRIGGER_ICONS 词族——最小内联线形 SVG 14px，stroke 随 CSS）。 */
const N_ICONS = {
  job: '<rect x="2" y="3.5" width="12" height="2.2" rx="1.1"/><rect x="2" y="7.4" width="8.5" height="2.2" rx="1.1"/><rect x="2" y="11.3" width="5.5" height="2.2" rx="1.1"/>',
  plugin: '<rect x="3" y="3" width="10" height="10" rx="2.5"/><path d="M8 6.2v3.6M6.2 8h3.6"/>',
  schedule: '<circle cx="8" cy="8" r="5.5"/><path d="M8 5.2V8l2 1.6"/>',
  subagent: '<circle cx="5.6" cy="5.8" r="2.1"/><path d="M2.4 13c.5-2.4 1.8-3.4 3.2-3.4s2.7 1 3.2 3.4"/><circle cx="11" cy="6.6" r="1.7"/><path d="M10.4 9.7c1.6.4 2.5 1.5 2.9 3.3"/>',
  goal: '<circle cx="8" cy="8" r="5.5"/><circle cx="8" cy="8" r="2.2"/>',
  agent: '<path d="M2.5 8 13.5 3 11 13 8 9.5 2.5 8z"/><path d="M8 9.5 13.5 3"/>',
  team: '<circle cx="5.6" cy="5.8" r="2.1"/><path d="M2.4 13c.5-2.4 1.8-3.4 3.2-3.4s2.7 1 3.2 3.4"/><circle cx="11" cy="6.6" r="1.7"/><path d="M10.4 9.7c1.6.4 2.5 1.5 2.9 3.3"/>',
  github: '<circle cx="4.5" cy="4" r="1.7"/><circle cx="4.5" cy="12" r="1.7"/><circle cx="11.5" cy="8" r="1.7"/><path d="M4.5 5.7v4.6M6.2 8h3.6"/>',
  webhook: '<circle cx="8" cy="8" r="5.5"/><path d="M2.5 8h11M8 2.5c2.6 2.6 2.6 8.4 0 11-2.6-2.6-2.6-8.4 0-11"/>',
  retry: '<path d="M3 8a5 5 0 1 1 1.5 3.5"/><path d="M3 12.5V8.5h4"/>',
  inject: '<rect x="2.5" y="5.5" width="11" height="8" rx="2"/><path d="M8 2v5M6 5l2 2 2-2"/>',
  recall: '<path d="M5 2.5h6a1 1 0 0 1 1 1V14l-4-2.6L4 14V3.5a1 1 0 0 1 1-1z"/>',
};

function noticeIcon(id) {
  return '<svg class="chat-n-ico" viewBox="0 0 16 16" aria-hidden="true">' + (N_ICONS[id] || N_ICONS.inject) + '</svg>';
}

function clockAttr(n) {
  const c = formatClock(n.time);
  return c ? ' title="' + esc(c) + '"' : '';
}

/** 触发行卡/注入行（D1/D2）：details 折叠——head=图标+标题+·+producer+·+摘要+右时间+chevron；
 * 展开体=轮触发说明行（waking）+全文。 */
export function noticeHtml(n, names) {
  const head = '<summary>' + noticeIcon(n.trigger && n.trigger.id) +
    '<span class="chat-n-title">' + esc(n.title) + '</span>' +
    (n.producer ? '<span class="chat-n-sep">·</span><span class="chat-n-producer mono">' + esc(n.producer) + '</span>' : '') +
    (n.summary ? '<span class="chat-n-sep">·</span><span class="chat-n-summary">' + esc(n.summary) + '</span>' : '') +
    (n.time ? '<time class="chat-n-time">' + esc(formatClock(n.time)) + '</time>' : '') +
    '<span class="ex-chev">▸</span></summary>';
  const body = '<div class="ex-body">' +
    (n.waking ? '<div class="chat-n-exp">' + esc(tr('这条通知触发了本轮回复。')) + '</div>' : '') +
    '<div class="chat-n-text">' + (n.text ? linkifyRefs(n.text, names) : '<span class="faint">…</span>') + '</div></div>';
  return '<details class="chat-notice' + (n.waking ? ' chat-trigger' : '') + '" data-node="' + esc(nodeKey(n)) + '"' + clockAttr(n) + '>' +
    head + body + '</details>';
}

/** 思考折叠（D12 对齐：标题「思考」+ 收起首行预览剥 **；展开=reasoning 全文）。 */
export function reasoningFold(reasoning, names) {
  const preview = String(reasoning || '').split('\n')
    .map((l) => l.replace(/\*\*/g, ''))
    .find((l) => l.trim()) || '';
  return '<details class="chat-fold"><summary><span class="ex-chev">▸</span>' + esc(tr('思考')) +
    (preview ? '<span class="chat-think-preview">' + esc(trunc(preview.trim(), 72)) + '</span>' : '') + '</summary>' +
    '<div class="ex-body">' + linkifyRefs(reasoning, names) + '</div></details>';
}

/** 用量 pill（D10）：>0 才渲染；title=明细（缓存命中族形态）。 */
export function usagePill(usage) {
  const total = usageTotal(usage);
  if (!total) return '';
  const detail = usageDetail(usage);
  return '<span class="chat-usage" title="' + esc(detail || tr('本轮用量')) + '">' +
    esc(tr('用量 {total}').replace('{total}', fmtNum(total))) + '</span>';
}

/** 工具行（D5/D6/D7）：details 五态 data-state + 专名标题|已调用 X + 关键参数摘要 + meta 计数
 * + 状态词（运行中 shimmer/失败+退出码徽标/已结束）+ 展开体（meta.lines 行号预览+args+结果）。 */
export function toolHtml(n) {
  const st = n.state || 'ok';
  let stateHtml = '';
  if (st === 'running') stateHtml = '<span class="chat-tool-run">' + esc(tr('运行中')) + '</span>';
  else if (st === 'error') {
    stateHtml = '<span class="chat-tool-err">' + esc(tr('失败')) + '</span>';
    const code = Number(n.meta && n.meta.exitCode);
    if (n.meta && Number.isFinite(code) && code !== 0) {
      stateHtml += '<span class="chat-tool-exit">' + esc(tr('退出码 {code}').replace('{code}', String(n.meta.exitCode))) + '</span>';
    } else if (n.meta && typeof n.meta.signal === 'string' && n.meta.signal) {
      stateHtml += '<span class="chat-tool-exit">' + esc(tr('信号 {signal}').replace('{signal}', n.meta.signal)) + '</span>';
    }
  } else if (st === 'stopped') stateHtml = '<span class="chat-tool-stop">' + esc(tr('已结束')) + '</span>';
  const head = '<summary><span class="ex-chev">▸</span>' +
    (n.title
      ? '<span class="chat-tool-title">' + esc(n.title) + '</span>'
      : '<span>' + esc(tr('已调用')) + '</span> <span class="chat-tool-name">' + esc(n.name) + '</span>') +
    (n.summary ? '<span class="chat-tool-arg">' + esc(n.summary) + '</span>' : '') +
    (n.metaLine ? '<span class="chat-tool-metaline">' + esc(n.metaLine) + '</span>' : '') +
    ' ' + stateHtml + '</summary>';
  const linesPrev = (n.meta && Array.isArray(n.meta.lines) && n.meta.lines.length)
    ? '<div class="chat-tool-lines">' + n.meta.lines.slice(0, 24).map((l) =>
      '<span class="chat-tool-ln">' + esc(String((l && l.number) != null ? l.number : '')) + '</span>' +
      '<span class="chat-tool-lt">' + esc(String((l && l.text) != null ? l.text : '')) + '</span>').join('') + '</div>'
    : '';
  const errLine = (n.error && (n.error.name || n.error.code))
    ? '\n' + tr('失败原因：') + [n.error.name, n.error.code].filter(Boolean).join('/')
    : '';
  const detail = linesPrev +
    '<div class="chat-tool-io">' + esc(trunc(String(n.args || ''), 800)) +
    (n.result ? '\n' + tr('──── 结果 ────') + '\n' + esc(trunc(String(n.result), 1200)) : '') +
    errLine + '</div>';
  return '<details class="chat-fold chat-tool" data-node="' + esc(nodeKey(n)) + '" data-state="' + esc(st) + '"' + clockAttr(n) + '>' +
    head + '<div class="ex-body">' + detail + '</div></details>';
}

/** 轮汇总行（D3）：状态词+右时间；max-tokens 附 hint。 */
export function turnTailHtml(n) {
  const tt = turnTailOf(n.reason, n.durationMs);
  return '<div class="chat-turntail-wrap" data-node="' + esc(nodeKey(n)) + '"' + clockAttr(n) + '>' +
    '<div class="chat-turntail ' + esc(tt.cls) + '"><span class="chat-tt-dot"></span>' +
    '<span class="chat-tt-word">' + esc(tt.word) + '</span>' +
    (n.time ? '<time class="chat-n-time">' + esc(formatClock(n.time)) + '</time>' : '') + '</div>' +
    (tt.hint ? '<div class="chat-tt-hint">' + esc(tt.hint) + '</div>' : '') + '</div>';
}

/** 待办清单行（D4）：{done}/{total} 已完成 + 首个进行中项；展开=三态点清单。 */
export function todoHtml(n) {
  const m = todoModel(n.todos);
  if (!m.total) return '';
  const dot = (s) => '<span class="chat-todo-dot ' + (s === 'completed' ? 'done' : s === 'in_progress' ? 'act' : 'idle') + '"></span>';
  return '<details class="chat-fold chat-todo" data-node="' + esc(nodeKey(n)) + '"' + clockAttr(n) + '>' +
    '<summary><span class="ex-chev">▸</span>' + esc(tr('更新任务清单')) + ' ' +
    '<span class="chat-todo-count">' + esc(tr('{done}/{total} 已完成').replace('{done}', String(m.done)).replace('{total}', String(m.total))) + '</span>' +
    (m.active ? '<span class="chat-todo-active">' + esc(trunc(m.active, 44)) + '</span>' : '') + '</summary>' +
    '<div class="ex-body chat-todo-list">' + m.rows.map((r) =>
      '<div class="chat-todo-row">' + dot(r.status) + '<span>' + esc(r.content) + '</span></div>').join('') + '</div></details>';
}

/** 重试行（D8）：诚实最小形态——attempt/reason 字段缺席=只显示标题。 */
export function retryHtml(n) {
  const d = (n.data && typeof n.data === 'object') ? n.data : {};
  const fail = (d.failure && typeof d.failure === 'object') ? String(d.failure.message || '') : String(d.message || '');
  const label = (typeof d.label === 'string' && d.label) ? d.label : tr('正在重试模型请求');
  const extra = [];
  if (Number.isFinite(Number(d.attempt)) && Number.isFinite(Number(d.maximum))) {
    extra.push(tr('{label}（{retry}/{maximum}）').replace('{label}', label).replace('{retry}', String(d.attempt)).replace('{maximum}', String(d.maximum)));
    if (Number.isFinite(Number(d.seconds))) extra.push(String(d.seconds) + 's');
  } else extra.push(label);
  return '<div class="chat-sysrow chat-retry" data-node="' + esc(nodeKey(n)) + '"' + clockAttr(n) + '>' +
    esc(extra.join(' · ')) + (fail ? ' · ' + esc(tr('失败原因：') + trunc(fail, 120)) : '') + '</div>';
}


/* ---------- #233：三段式 step 卡（命令折叠 + 产出单独成区） ---------- */

function stepStatusChip(status) {
  if (status === 'running') return chip(tr('进行中'), 'acc tiny');
  if (status === 'failed') return chip(tr('失败'), 'warn tiny');
  if (status === 'done') return chip(tr('完成'), 'ok tiny');
  return chip(tr('待触发'), 'mute tiny');
}

/** step 产出（文档 ref / 文件 / commit）——只报真实节点里抽到的，不编造。 */
export function stepOutputsOf(step) {
  const s = step && typeof step === 'object' ? step : {};
  // 只从助手回复抽文档引用（用户输入里提到的文档不是本轮产出，避免谎称）。
  const docs = extractRefs((Array.isArray(s.nodes) ? s.nodes : []).filter((n) => n && n.kind === 'assistant')).docs.slice(0, 6);
  return { docs, files: Array.isArray(s.files) ? s.files : [], commits: Array.isArray(s.commits) ? s.commits : [] };
}

/** 产出摘要文本（step 头一行）：`3 文件 + 1 commit`；零产出=空串。 */
export function stepOutputText(step, outs) {
  const o = outs || stepOutputsOf(step);
  const parts = [];
  if (o.files.length) parts.push(tr('{n} 文件').replace('{n}', String(o.files.length)));
  if (o.commits.length) parts.push(tr('{n} commit').replace('{n}', String(o.commits.length)));
  if (o.docs.length) parts.push(tr('{n} 文档').replace('{n}', String(o.docs.length)));
  return parts.join(' + ');
}

/** 产出区（单独成区；文档/文件可点进对象或 ref 详情，commit 显示短 sha）。 */
export function stepOutputsHtml(step, outs) {
  const o = outs || stepOutputsOf(step);
  if (!o.files.length && !o.commits.length && !o.docs.length) return '';
  const chips = [];
  for (const d of o.docs) {
    chips.push('<button type="button" class="chip llm tiny click" data-cc-doc-ref="obj"' +
      ' data-cc-doc-kind="' + esc(d.kind || 'Doc') + '" data-cc-doc-scope="' + esc(d.scope || 'global') +
      '" data-cc-doc-name="' + esc(d.name || '') + '" title="' + esc(d.label || '') + '">' +
      esc(trunc(d.kind + ' · ' + d.name, 44)) + '</button>');
  }
  for (const f of o.files) {
    chips.push('<button type="button" class="chip mute tiny click" data-cc-doc-ref="file"' +
      ' data-cc-doc-path="' + esc(f.path || '') + '" title="' + esc(f.path || '') + '">' +
      esc(tr('文件') + ' · ' + trunc(String(f.path || '').split('/').pop() || f.path || '', 36)) + '</button>');
  }
  for (const c of o.commits) {
    const label = c.short ? 'commit ' + c.short : tr('commit');
    chips.push('<span class="chip ok tiny mono" title="' + esc(c.sha || c.summary || '') + '">' + esc(label) + '</span>');
  }
  return '<div class="chat-step-out" data-step-out="' + esc(step.key) + '">' +
    '<span class="chat-step-out-h">' + esc(tr('产出')) + '</span>' + chips.join('') + '</div>';
}

/** 单条工具/命令：默认折叠为一行（命令名 + 首行输出），点开看参数与输出。 */
export function commandRowHtml(n) {
  const key = nodeKey(n);
  const name = String((n && (n.title || n.name)) || tr('工具'));
  const line = commandLineOf(n) || String((n && n.summary) || '');
  const args = String((n && (n.summary || n.args)) || '');
  const res = String((n && n.result) || '');
  return '<details class="chat-cmd" data-node="' + esc(key) + '">' +
    '<summary class="chat-cmd-sum"><span class="chat-cmd-name">' + esc(name) + '</span>' +
    (line ? '<span class="chat-cmd-line">' + esc(line) + '</span>' : '') +
    '<span class="ex-chev">▸</span></summary>' +
    '<div class="chat-cmd-body">' +
    (args ? '<div class="chat-cmd-args mono small">' + esc(trunc(args, 600)) + '</div>' : '') +
    (res ? '<pre class="chat-cmd-io">' + esc(trunc(res, 2400)) + '</pre>' : '<div class="small faint">' + esc(tr('暂无输出')) + '</div>') +
    '</div></details>';
}

/** step 内工具区：命令/工具一律折叠（默认收起），点开才逐条展开。 */
export function stepToolsHtml(step) {
  const tools = Array.isArray(step && step.tools) ? step.tools : [];
  if (!tools.length) return '';
  const cmds = tools.filter(isCommandNode).length;
  const others = tools.length - cmds;
  const head = cmds
    ? tr('{n} 条命令').replace('{n}', String(cmds)) + (others ? ' · ' + tr('{n} 个工具').replace('{n}', String(others)) : '')
    : tr('{n} 个工具').replace('{n}', String(others));
  return '<details class="chat-step-tools" data-tools="' + esc(step.key) + '">' +
    '<summary class="chat-step-tools-sum"><span class="ex-chev">▸</span>' + esc(head) +
    '<span class="chat-step-tools-hint">' + esc(tr('点开看逐条')) + '</span></summary>' +
    '<div class="chat-step-tool-list">' + tools.map(commandRowHtml).join('') + '</div></details>';
}

/** step 卡：summary=步骤头（S2 任务执行 · 12 条命令 · 产出：3 文件 + 1 commit）；
 * body=产出区 + 非工具节点（用户/助手/轮汇总等）+ 折叠工具区。默认展开正文。 */
export function stepCardHtml(step, names) {
  if (!step || !step.key) return '';
  const outs = stepOutputsOf(step);
  const outText = stepOutputText(step, outs);
  const cmds = Array.isArray(step.commands) ? step.commands.length : 0;
  const meta = [];
  if (cmds) meta.push(tr('{n} 条命令').replace('{n}', String(cmds)));
  if (outText) meta.push(tr('产出：') + outText);
  const body = (Array.isArray(step.nodes) ? step.nodes : [])
    .filter((n) => n && n.kind !== 'tool' && n.kind !== 'sendfail')
    .map((n) => nodeHtml(n, names)).join('');
  return '<details class="chat-step" data-step="' + esc(step.key) + '" open>' +
    '<summary class="chat-step-sum">' +
    stepStatusChip(step.status) +
    '<span class="chat-step-no">' + esc(step.label || ('S' + step.stage)) + '</span>' +
    '<span class="chat-step-name">' + esc(step.title || '') + '</span>' +
    (meta.length ? '<span class="chat-step-meta">' + esc(meta.join(' · ')) + '</span>' : '') +
    '<span class="ex-chev">▸</span></summary>' +
    '<div class="chat-step-body">' + stepOutputsHtml(step, outs) + body + stepToolsHtml(step) + '</div></details>';
}

/** 转录节点 → HTML（applyIncremental 整列重绘单点）。
 * #239：内置会话没有三段执行结构——flat=true 时按节点原样平铺（只有对话本身），
 * 宿主会话仍走 #233 三段式 step 卡。 */
export function renderTranscriptBody(nodes, opts) {
  const rows = Array.isArray(nodes) ? nodes : [];
  if (!rows.length) return '';
  if (opts && opts.flat === true) return rows.map((n) => nodeHtml(n, null)).join('');
  return stepGroupsOf(rows).map((s) => stepCardHtml(s, null)).join('');
}
function userMessageHtml(n) {
  const files = messageFilesHtml(n.attachments);
  const pending = n.pending
    ? '<div class="chat-pending">' + esc(tr('送达中…')) + '</div>'
    : (n.injected ? '<div class="chat-pending">' + esc(tr('注入上下文')) + '</div>' : '');
  const err = n.error
    ? '<div class="chat-err"><span>' + esc(tr('送达失败（') + String(n.error) + tr('）')) + '</span>' +
      '<button class="btn btn-ghost sm" data-cc-retry="' + esc(String(n.requestId || '')) + '">' + esc(tr('重试')) + '</button></div>'
    : '';
  const body = (n.mentions || []).reduce((value, source) =>
    value.replaceAll('@{' + source.ref + '}', ''), n.text || '').trim();
  const references = referenceLinks(n.mentions, n.toAgent);
  return '<div class="chat-msg-user" data-node="' + esc(nodeKey(n)) + '"' + clockAttr(n) + '>' +
    '<div class="chat-bubble">' + (body ? renderMarkdown(body) : (files || references ? '' : '<span class="faint">…</span>')) + references + files + '</div>' +
    (pending || err ? '<div>' + pending + err + '</div>' : '') +
    '</div>';
}

function assistantMessageHtml(n, names) {
  // 无正文助手节点不渲染（工具轮次已在 mapTranscript 过滤，这里是纯空流防御）。
  const receipt = receiptHtml(n);
  if (!n.text && !n.reasoning && !receipt) return '';
  const reasoning = n.reasoning ? reasoningFold(n.reasoning, names) : '';
  const prose = text => renderMarkdown(humanizeEnumLines(text));
  const body = n.text ? '<div class="chat-md">' + (jsonOutputHtml(n.text, prose) || prose(n.text)) + '</div>' : '';
  return '<div class="chat-msg-ai" data-node="' + esc(nodeKey(n)) + '"' + clockAttr(n) + '>' + reasoning + body + receipt + usagePill(n.usage) + '</div>';
}

function sendFailureHtml(n) {
  return '<div class="chat-sysrow chat-sendfail" data-node="' + esc(nodeKey(n)) + '">' +
    '<span class="chat-sendfail-text">' + esc(tr('发送失败（') + String(n.error || tr('网络')) + tr('）——草稿已保留。')) + '</span>' +
    (n.requestId ? '<button class="btn btn-ghost sm" data-cc-retry="' + esc(String(n.requestId)) + '">' + esc(tr('重试')) + '</button>' : '') +
    '</div>';
}

function systemMessageHtml(n) {
  const label = (n.dev ? tr('开发者') + ' · ' : '') + trunc(String(n.text || ''), 200);
  return '<div class="chat-sysrow" data-node="' + esc(nodeKey(n)) + '"' + clockAttr(n) + '>' + esc(label) + '</div>';
}

/** 一种转录节点对应一个渲染组件。保留未知系统消息的纯文本回退。 */
export function nodeHtml(n, names) {
  switch (n.kind) {
    case 'user': return userMessageHtml(n);
    case 'notice': return noticeHtml(n, names);
    case 'assistant': return assistantMessageHtml(n, names);
    case 'intent': return intentHtml(n);
    case 'tool': return toolHtml(n);
    case 'turntail': return turnTailHtml(n);
    case 'todo': return todoHtml(n);
    case 'retry': return retryHtml(n);
    case 'sendfail': return sendFailureHtml(n);
    default: return systemMessageHtml(n);
  }
}
