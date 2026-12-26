import { questionsOfToolCall } from './agent-questions.js';
/* chat-nodes.js —— 转录映射纯函数 v5（2026-11-27 D 批：DeepSeek harness 展示类型对账）。
 * 上游权威=deepseek-ai/deepseek-harness：事件词表 @deepseek-ai/dsh-session types.d.ts
 * （SessionEventMap）；语义形态 @deepseek-ai/dsh-llm message.d.ts（MessageSourceMap +
 * ContextForm：instructions/catalog/snapshot/notice≤120/relay/recall）；文案=ui-chat
 * src/client/locale.ts zh 段；组件形态=ui-chat conversation-nodes/* + ui-tool toolviews/*。
 * 对账表=core_system_instance/acceptance/console/chat-ds.md（D1..D13 逐条带依据）。
 * 零 DOM——node 单测机械直测；输出节点={kind,...} 供 chat.js nodeHtml 渲染。 */

import { esc, trunc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';

/** content 块 → {text, reasoning, toolCalls[]}（user/assistant 两族共用块结构）。 */
export function blocksOf(content) {
  const out = { text: '', reasoning: '', toolCalls: [] };
  if (!Array.isArray(content)) return out;
  for (const b of content) {
    if (!b || typeof b !== 'object') continue;
    if (b.type === 'text' && typeof b.text === 'string') out.text += (out.text ? '\n' : '') + b.text;
    else if (b.type === 'reasoning' && typeof b.text === 'string') out.reasoning += (out.reasoning ? '\n' : '') + b.text;
    else if (b.type === 'tool-call') out.toolCalls.push({ id: String(b.id || b.callId || ''), name: String(b.name || ''), argsRaw: typeof b.arguments === 'string' ? b.arguments : JSON.stringify(b.arguments ?? b.args ?? '') });
  }
  return out;
}

/** 节点渲染去重键（seq+kind——同 seq 双族不互撞；chat.js/chat-views 共用）。 */
export function nodeKey(n) {
  return String(Number(n && n.seq) || 0) + ':' + String((n && n.kind) || '');
}

/** tool/result 载荷 → 结果文本：上游形态 data.message.content 块（ToolResultBlock），
 * 兼容旧 data.content/data.output 直串形态——2026-11-27 实测「执行中…」卡死的病根。 */
export function resultTextOf(data) {
  const d = (data && typeof data === 'object') ? data : {};
  if (typeof d.content === 'string' && d.content) return d.content;
  const msg = (d.message && typeof d.message === 'object') ? d.message : null;
  if (msg && Array.isArray(msg.content)) {
    const text = msg.content.filter((b) => b && b.type === 'text' && typeof b.text === 'string').map((b) => b.text).join('\n');
    if (text) return text;
  }
  if (Array.isArray(d.content)) return blocksOf(d.content).text;
  if (d.output != null) return typeof d.output === 'string' ? d.output : JSON.stringify(d.output);
  return '';
}

/* ---------- D1/D2：轮触发行卡 + 上下文注入行（source.kind → 词族） ---------- */

/** source → 词族 id（上游 turn-trigger.ts 词表 + ContextForm）。 */
export function triggerOf(source) {
  const s = (source && typeof source === 'object') ? source : {};
  const kind = String(s.kind || '');
  switch (kind) {
    case 'tool-jobs': return { id: 'job' };
    case 'cordis-host-runner': return { id: 'plugin' };
    case 'subagent-settled': return { id: 'subagent', stopReason: String(s.stopReason || '') };
    case 'agent-message': return { id: 'agent' };
    case 'team-message': return { id: 'team' };
    case 'webhook': return { id: String(s.provider || '') === 'github' ? 'github' : 'webhook' };
    case 'schedule':
    case 'retry': return { id: kind };
    case 'goal': return { id: 'goal' };
    case 'session-recall': return { id: 'recall' };
    default: {
      const form = String(s.form || '');
      return form === 'recall' ? { id: 'recall' } : { id: 'inject', form };
    }
  }
}

const TRIGGER_TITLES = {
  job: () => tr('后台任务状态更新'),
  plugin: () => tr('插件状态更新'),
  schedule: () => tr('自动化任务'),
  goal: () => tr('继续执行目标'),
  agent: () => tr('收到任务消息'),
  team: () => tr('收到团队消息'),
  github: () => tr('收到 GitHub 事件'),
  webhook: () => tr('收到外部事件'),
  retry: () => tr('已请求继续生成'),
  inject: () => tr('上下文注入'),
  recall: () => tr('跨会话召回'),
};

const SUBAGENT_TITLES = {
  completed: () => tr('子智能体已完成任务'),
  aborted: () => tr('子智能体任务已结束'),
  error: () => tr('子智能体执行失败'),
  'max-tokens': () => tr('子智能体已达 token 上限'),
  refusal: () => tr('子智能体拒绝执行'),
};

/** 触发/注入行标题。 */
export function noticeTitle(tg) {
  if (tg.id === 'subagent') return (SUBAGENT_TITLES[tg.stopReason] || (() => tr('子任务状态更新')))();
  return (TRIGGER_TITLES[tg.id] || TRIGGER_TITLES.inject)();
}

/** notice 摘要（上游契约：form=notice 携 ≤120 字 summary——boundContextSummary 同族：
 * 超界=截断+省略号，总长恒 ≤120；其余 form 字段不可读=无摘要（opaque body，documented default）。 */
export function noticeSummary(source) {
  const s = (source && typeof source === 'object') ? source : {};
  if (String(s.form || '') === 'notice' && typeof s.summary === 'string' && s.summary) {
    const t = String(s.summary);
    return t.length > 120 ? t.slice(0, 119) + '…' : t;
  }
  return '';
}

/** producer 标签（ContextInjectionRow 的 producer.label 标注——来源可读才显示）。 */
export function producerLabel(source) {
  const s = (source && typeof source === 'object') ? source : {};
  if (typeof s.plugin === 'string' && s.plugin) return s.plugin;
  const kind = String(s.kind || '');
  return kind && kind !== 'user' ? kind : '';
}

/* ---------- D3：轮汇总（已完成，用时 X）+ D13 时钟 ---------- */

/** 时长分段（上游 formatRunDuration：时/分/秒，分钟从 60s 起；<1s=''——调用方落「已完成」）。 */
export function formatRunDuration(ms) {
  const total = Math.floor(Number(ms) || 0);
  if (total < 1000) return '';
  const h = Math.floor(total / 3600000);
  const m = Math.floor((total % 3600000) / 60000);
  const s = Math.floor((total % 60000) / 1000);
  const parts = [];
  if (h) parts.push(h + tr('小时'));
  if (m) parts.push(m + tr('分'));
  parts.push(s + tr('秒'));
  return parts.join('');
}

const pad2 = (n) => String(n).padStart(2, '0');

/** 消息时钟（上游 formatMessageClock：当天 HH:MM；同年 M月D日 HH:MM；跨年 Y年M月D日 HH:MM）。 */
export function formatClock(time, now) {
  const d = new Date(Number(time) || 0);
  const n = new Date(Number(now) || Date.now());
  if (!Number(time) || isNaN(d.getTime())) return '';
  const clock = pad2(d.getHours()) + ':' + pad2(d.getMinutes());
  if (d.getFullYear() === n.getFullYear() && d.getMonth() === n.getMonth() && d.getDate() === n.getDate()) return clock;
  const md = d.getFullYear() === n.getFullYear()
    ? tr('{m}月{d}日').replace('{m}', String(d.getMonth() + 1)).replace('{d}', String(d.getDate()))
    : tr('{y}年{m}月{d}日').replace('{y}', String(d.getFullYear())).replace('{m}', String(d.getMonth() + 1)).replace('{d}', String(d.getDate()));
  return md + ' ' + clock;
}

/** turn/end reason 归一化（2026-11-28 修复：会话账 reason=嵌套对象 {kind:'completed'}|
 * {kind:'aborted',reason:{kind:'disposed'}}——naive String() 变 "[object Object]"
 * 恒落「处理失败」。取 kind 族形态；字符串形态直通。纯函数 node 直测。 */
export function normalizeTurnReason(raw) {
  if (raw && typeof raw === 'object') {
    if (raw.kind) return String(raw.kind);
    if (raw.reason && typeof raw.reason === 'object' && raw.reason.kind) return String(raw.reason.kind);
    return '';
  }
  return String(raw ?? '');
}

/** turn/end → 汇总形态 {word, duration, hint, cls}（上游 TurnProcessNodeView）。 */
export function turnTailOf(reason, durationMs) {
  const r = normalizeTurnReason(reason);
  if (r === 'unexecuted_tool_call') {
    return { word: tr('工具调用未执行'), duration: '', hint: tr('模型没有给出有效答复，请重试。'), cls: 'failed' };
  }
  if (r === 'interrupted' || r === 'aborted' || r === 'disposed' || r === 'cancelled' || r === 'canceled') {
    return { word: tr('已结束'), duration: '', hint: '', cls: 'stopped' };
  }
  if (r === 'max-tokens') return { word: tr('已达到输出 token 上限'), duration: '', hint: tr('回答被截断，已有输出保留在对话中。发送「继续」可让模型接着输出。'), cls: 'maxtok' };
  if (r && r !== 'complete' && r !== 'completed' && r !== 'end_turn' && r !== 'stop-sequence') {
    return { word: tr('处理失败'), duration: '', hint: '', cls: 'failed' };
  }
  const dur = formatRunDuration(durationMs);
  return { word: dur ? tr('已完成，用时 ') + dur : tr('已完成'), duration: dur, hint: '', cls: 'ok' };
}

/* ---------- D4：待办清单 ---------- */

/** todo/write → {done, total, active}（上游 todo-row：{done}/{total} 已完成 + 首个进行中项）。 */
export function todoModel(todos) {
  const rows = (Array.isArray(todos) ? todos : []).filter((x) => x && typeof x.content === 'string');
  const done = rows.filter((x) => x.status === 'completed').length;
  const active = rows.find((x) => x.status === 'in_progress');
  return { rows, done, total: rows.length, active: active ? active.content : '' };
}

/* ---------- D5/D6/D7：工具行五态 + 专名标题 + 关键参数摘要 + meta 计数 ---------- */

const TOOL_TITLES = {
  bash: () => tr('运行命令'), pwsh: () => tr('运行命令'),
  read: () => tr('读取'), read_image: () => tr('读取图片'),
  write: () => tr('写入'), edit: () => tr('编辑'), apply_patch: () => tr('编辑'),
  grep: () => tr('搜索文件内容'), glob: () => tr('查找文件'),
  web_search: () => tr('网页搜索'), web_fetch: () => tr('网页获取'),
  todo_write: () => tr('更新任务清单'), ask_user_question: () => tr('提问'),
};

/** 工具专名标题（D6；未知=''——渲染层落「已调用 {name}」沿用形态）。
 *  同时接受点号 op 名（cored 会话工具如 web.search / web.fetch）与上游下划线函数名。 */
export function toolTitle(name) {
  const raw = String(name || '').toLowerCase();
  const fn = TOOL_TITLES[raw] || TOOL_TITLES[raw.replaceAll('.', '_')];
  return fn ? fn() : '';
}

const SUMMARY_KEYS = ['file_path', 'path', 'command', 'url', 'query', 'pattern', 'note', 'q', 'involved', 'system', 'workflow', 'service'];

/** 关键参数摘要（D6：折叠行显示第一关键参数而非裸 JSON；完整 JSON 保留在展开体）。 */
export function toolSummary(name, argsRaw) {
  let obj = null;
  try { obj = JSON.parse(String(argsRaw || '')); } catch { /* 非 JSON=原样首行 */ }
  if (obj && typeof obj === 'object' && !Array.isArray(obj)) {
    if (Number.isSafeInteger(obj.run) && obj.run > 0) return '#' + obj.run;
    for (const k of SUMMARY_KEYS) {
      const v = obj[k];
      if (typeof v === 'string' && v.trim()) return trunc(v.trim(), 90);
    }
  }
  const s = String(argsRaw || '').trim();
  return s ? trunc(s.split('\n')[0], 90) : '';
}

/** 工具行状态（D5 五态——上游 tool-call-model：running/error/stopped/ok；preparing 不入账）。 */
export function toolStateOf(hasResult, errorObj, meta, name) {
  if (!hasResult) return 'running';
  if (meta && typeof meta === 'object' && meta.stopped === true) return 'stopped';
  if (errorObj) return 'error';
  const nm = String(name || '').toLowerCase();
  if ((nm === 'bash' || nm === 'pwsh') && meta && typeof meta === 'object') {
    const code = Number(meta.exitCode);
    if (Number.isFinite(code) && code !== 0) return 'error';
    if (typeof meta.signal === 'string' && meta.signal) return 'error';
  }
  return 'ok';
}

/** meta 计数摘要。 */
export function metaSummary(name, meta) {
  if (!meta || typeof meta !== 'object') return '';
  const nm = String(name || '').toLowerCase();
  if (nm === 'grep' || nm === 'glob') {
    if (meta.shape === 'paths' && Number.isFinite(Number(meta.total))) {
      return tr('{shown} 个路径').replace('{shown}', String(meta.truncated != null ? Number(meta.shown ?? meta.total) : Number(meta.total)));
    }
    if (Number.isFinite(Number(meta.total))) {
      if (Number(meta.total) === 0) return tr('无结果');
      const files = Number.isFinite(Number(meta.files)) ? Number(meta.files) : null;
      return tr('{shown} 处匹配 · {files} 个文件')
        .replace('{shown}', String(Number(meta.shown ?? meta.total)))
        .replace('{files}', files != null ? String(files) : '—');
    }
    return '';
  }
  if (nm === 'read' && Array.isArray(meta.lines) && meta.lines.length) {
    return tr('{n} 行').replace('{n}', String(meta.lines.length));
  }
  if ((nm === 'edit' || nm === 'apply_patch' || nm === 'write') && Array.isArray(meta.diffs)) {
    return meta.diffs.length
      ? tr('{n} 个文件变更').replace('{n}', String(meta.diffs.length))
      : '';
  }
  if (nm === 'web_fetch' && Number.isFinite(Number(meta.statusCode))) {
    return 'HTTP ' + String(meta.statusCode);
  }
  return '';
}

/* ---------- D10：用量 ---------- */

/** usage → 总 token 数（上游 TokenUsage 四字段求和；缺席=0）。 */
export function usageTotal(usage) {
  const u = (usage && typeof usage === 'object') ? usage : {};
  return ['inputTokens', 'outputTokens', 'cacheReadTokens', 'cacheWriteTokens']
    .reduce((sum, k) => sum + (Number.isFinite(Number(u[k])) ? Number(u[k]) : 0), 0);
}

/** usage → title 明细行（D10 形态：缓存命中/未缓存输入/缓存读取/缓存写入/输出/其中推理）。 */
export function usageDetail(usage) {
  const u = (usage && typeof usage === 'object') ? usage : {};
  const lines = [];
  if (Number.isFinite(Number(u.inputTokens))) lines.push(tr('未缓存输入') + ' ' + u.inputTokens);
  if (Number.isFinite(Number(u.cacheReadTokens))) lines.push(tr('缓存读取') + ' ' + u.cacheReadTokens);
  if (Number.isFinite(Number(u.cacheWriteTokens))) lines.push(tr('缓存写入') + ' ' + u.cacheWriteTokens);
  if (Number.isFinite(Number(u.outputTokens))) lines.push(tr('输出') + ' ' + u.outputTokens);
  if (Number.isFinite(Number(u.reasoningTokens))) lines.push(tr('（其中推理 {tokens}）').replace('{tokens}', String(u.reasoningTokens)));
  return lines.join(' · ');
}

/** #124 运行命令折叠组：转录里 bash/pwsh 工具节点 → 人话一行摘要（「执行了 3 条命令，均已停止」），
 * 终端原文藏展开态。 */
export function commandRunSummary(nodes) {
  const rows = (Array.isArray(nodes) ? nodes : []).filter((n) => {
    const nm = String((n && n.name) || '').toLowerCase();
    return n && n.kind === 'tool' && (nm === 'bash' || nm === 'pwsh');
  });
  if (!rows.length) return { count: 0, stopped: 0, running: 0, failed: 0, text: '', rawHtml: '' };
  const stopped = rows.filter((n) => n.state === 'stopped').length;
  const running = rows.filter((n) => n.state === 'running').length;
  const failed = rows.filter((n) => n.state === 'error').length;
  let text;
  if (stopped === rows.length) text = tr('执行了 {n} 条命令，均已停止').replace('{n}', String(rows.length));
  else if (running) text = tr('执行了 {n} 条命令（{r} 条运行中）').replace('{n}', String(rows.length)).replace('{r}', String(running));
  else if (failed) text = tr('执行了 {n} 条命令（{f} 条失败）').replace('{n}', String(rows.length)).replace('{f}', String(failed));
  else text = tr('执行了 {n} 条命令，均已完成').replace('{n}', String(rows.length));
  const rawHtml = '<details class="chat-fold cmdgroup-raw"><summary class="ex-sum"><span class="ex-chev">▶</span>' +
    esc(tr('终端原文（{n} 条）').replace('{n}', String(rows.length))) + '</summary><div class="ex-body">' +
    rows.map((n) => '<div class="cmdgroup-row">' +
      '<div class="mono small faint">' + esc(trunc(String(n.summary || ''), 120)) + '</div>' +
      '<pre class="cmdgroup-io">' + esc(trunc(String(n.result || ''), 1200)) + '</pre></div>').join('') +
    '</div></details>';
  return { count: rows.length, stopped, running, failed, text, rawHtml };
}

/* ---------- #233：三段式步骤骨架（背景装配 / 预更新草稿 / 属性回整） ----------
 * 用户诉求（2026-12-02）：一屏 78 条「运行命令」平铺，看不出这轮几步/每步产出/当前状态。
 * 本组纯函数把转录节点切成 step：S1=会话开头的注入/通知，S2=每条用户消息一轮（含工具/助手），
 * S3=末轮结束后的属性回整系统行。step 头只报真实计数（命令/文件/commit），缺席不编造。 */

const CMD_TOOLS = new Set(['bash', 'pwsh']);
const WRITE_TOOLS = new Set(['write', 'edit', 'apply_patch']);
const TOOL_PATH_KEYS = ['file_path', 'path', 'note_path'];

/** 命令行判据（bash/pwsh——只有这两族计「命令」）。 */
export function isCommandNode(n) {
  return !!(n && n.kind === 'tool' && CMD_TOOLS.has(String(n.name || '').toLowerCase()));
}

/** 命令折叠行摘要：命令名 + 首行输出（无输出=空串，不编造）。 */
export function commandLineOf(n) {
  const out = String((n && n.result) || '').split('\n').map((x) => x.trim()).find(Boolean) || '';
  return trunc(out, 96);
}

function toolPathOf(n) {
  const meta = (n && n.meta && typeof n.meta === 'object') ? n.meta : null;
  if (meta && Array.isArray(meta.diffs)) {
    const hit = meta.diffs.find((d) => d && typeof d.path === 'string' && d.path.trim());
    if (hit) return String(hit.path).trim();
  }
  try {
    const a = JSON.parse(String((n && n.args) || ''));
    if (a && typeof a === 'object') {
      for (const k of TOOL_PATH_KEYS) if (typeof a[k] === 'string' && a[k].trim()) return a[k].trim();
    }
  } catch { /* 非 JSON args=用摘要兜底 */ }
  return String((n && n.summary) || '').trim();
}

/** bash 结果/参数 → commit 产出（只认 git commit；sha 从结果行 [branch sha] 提取，缺席诚实空）。 */
export function commitOfCommand(n) {
  const blob = [n && n.args, n && n.summary, n && n.result].filter(Boolean).join('\n');
  if (!/git\s+commit/i.test(blob)) return null;
  const res = String((n && n.result) || '');
  const m = /\[[^\]\n]*?([0-9a-f]{7,40})\]/.exec(res);
  const sha = m ? m[1] : '';
  const msgM = /-m\s+["']([^"'\n]+)/.exec(String((n && n.args) || ''));
  return { sha, short: sha ? sha.slice(0, 7) : '', summary: trunc(msgM ? msgM[1] : '', 72), node: n };
}

/** step 状态（诚实推导）：任一工具运行中=进行中；工具/末轮失败=失败；有 turn/end=完成。 */
export function stepStatusOf(nodes) {
  const rows = Array.isArray(nodes) ? nodes : [];
  const tools = rows.filter((n) => n && n.kind === 'tool');
  if (tools.some((n) => n.state === 'running')) return 'running';
  const lastTail = [...rows].reverse().find((n) => n && n.kind === 'turntail');
  if (tools.some((n) => n.state === 'error') ||
      (lastTail && turnTailOf(lastTail.reason, lastTail.durationMs).cls === 'failed')) return 'failed';
  if (lastTail) return 'done';
  const last = rows[rows.length - 1];
  if (last && last.kind === 'user') return 'running';
  return rows.some((n) => n && (n.kind === 'assistant' || n.kind === 'tool')) ? 'done' : 'idle';
}

function stepModelOf(stage, idx, nodes) {
  const rows = (Array.isArray(nodes) ? nodes : []).filter(Boolean);
  const tools = rows.filter((n) => n && n.kind === 'tool');
  const commands = tools.filter(isCommandNode);
  const files = [];
  const seen = new Set();
  const commits = [];
  for (const n of tools) {
    const nm = String(n.name || '').toLowerCase();
    if (WRITE_TOOLS.has(nm)) {
      const p = toolPathOf(n);
      if (p && !seen.has(p)) { seen.add(p); files.push({ path: p, name: nm }); }
    }
    if (isCommandNode(n)) {
      const c = commitOfCommand(n);
      if (c && !commits.some((x) => x.sha && c.sha && x.sha === c.sha)) commits.push(c);
    }
  }
  return {
    key: 's' + stage + '-' + idx,
    stage, idx,
    label: 'S' + stage,
    title: stage === 1 ? tr('背景装配') : stage === 2 ? tr('预更新草稿') : tr('属性回整'),
    nodes: rows,
    tools, commands, files, commits,
    status: stepStatusOf(rows),
  };
}

/** 转录节点 → step 组。S1=首条对话前的注入/通知；S2 按用户消息分轮；S3=末轮后的属性回整系统行。 */
export function stepGroupsOf(nodes) {
  const rows = (Array.isArray(nodes) ? nodes : []).filter(Boolean);
  const out = [];
  let i = 0;
  while (i < rows.length && (rows[i].kind === 'notice' || rows[i].kind === 'system')) i += 1;
  if (i > 0) out.push(stepModelOf(1, 1, rows.slice(0, i)));
  const rest = rows.slice(i);
  let lastTail = -1;
  rest.forEach((n, idx) => { if (n && n.kind === 'turntail') lastTail = idx; });
  let bodyEnd = rest.length;
  let tail = [];
  if (lastTail >= 0) {
    const after = rest.slice(lastTail + 1);
    if (after.length && after.every((n) => n && (n.kind === 'system' || n.kind === 'notice'))) {
      bodyEnd = lastTail + 1;
      tail = after;
    }
  }
  const body = rest.slice(0, bodyEnd);
  let cur = null;
  let s2 = 0;
  for (const n of body) {
    if (n.kind === 'user' && n.injected !== true) {
      cur = { stage: 2, idx: ++s2, nodes: [n] };
      out.push(cur);
      continue;
    }
    if (!cur) { cur = { stage: 2, idx: ++s2, nodes: [] }; out.push(cur); }
    cur.nodes.push(n);
  }
  if (tail.length) out.push(stepModelOf(3, 1, tail));
  return out.map((g) => (g.nodes && g.title ? g : stepModelOf(g.stage, g.idx, g.nodes)));
}

/* ---------- 映射主函数 ---------- */

/** journal 事件 → 渲染节点族 v5（seq 升序；工具组按首次 call 顺序；callId 去重）。
 * 词族：user/notice(触发+注入)/assistant(含 usage)/tool(五态)/turntail/todo/retry/system。 */
export function mapTranscript(events) {
  const nodes = [];
  const tools = new Map(); // callId → {seq, time, name, args, result, error, meta}
  const order = [];
  const rows = Array.isArray(events) ? [...events] : [];
  rows.sort((a, b) => (Number(a && a.seq) || 0) - (Number(b && b.seq) || 0));
  // Older caches and external transcripts may predate the server-side guard.
  let unexecuted = false;
  const turnStarts = new Map(); // turn → time（D3 用时）
  let emittedSinceTurnStart = 0; // 轮首判别：turn/start 后尚未出节点→该注入词=轮触发
  let lastBoundaryTurnStart = false; // 最近边界词=turn/start 且其后零出账（无 turn/start 证据≠轮触发）
  for (const ev of rows) {
    if (!ev || typeof ev !== 'object') continue;
    const type = String(ev.type || '');
    const data = (ev.data && typeof ev.data === 'object') ? ev.data : {};
    const seq = Number(ev.seq) || 0;
    const time = Number(ev.time) || 0;
    switch (type) {
      case 'turn/start': {
        unexecuted = false;
        turnStarts.set(Number(data.turn) || 0, time);
        emittedSinceTurnStart = 0;
        lastBoundaryTurnStart = true;
        continue;
      }
      case 'user/message': {
        const src = (data.source && typeof data.source === 'object') ? data.source : null;
        const kind = String((src && src.kind) || '');
        if (kind === 'compact-checkpoint') continue; // 压缩检查点=替换面事件，不渲染
        const b = blocksOf(data.content);
        if (kind === 'user-question-reply' && data.answerSummary) {
          if (src.outcome === 'skipped') continue; // Older sessions recorded an empty answer on ignore.
          nodes.push({ kind: 'user', seq, time, injected: false, text: String(data.answerSummary).split('\n').slice(1).join('\n') });
          continue;
        }
        if (kind !== 'user') {
          const tg = triggerOf(src);
          const waking = lastBoundaryTurnStart && emittedSinceTurnStart === 0;
          nodes.push({
            kind: 'notice', seq, time, text: b.text, waking,
            trigger: tg, title: noticeTitle(tg),
            summary: noticeSummary(src), producer: producerLabel(src),
          });
          break;
        }
        nodes.push({ kind: 'user', seq, time, text: b.text, injected: false,
          ...(data.toAgent ? { toAgent: data.toAgent } : {}),
          ...(Array.isArray(data.mentions) ? { mentions: data.mentions } : {}),
          ...(Array.isArray(data.attachments) ? { attachments: data.attachments } : {}) });
        break;
      }
      case 'assistant/message': {
        const b = blocksOf(data.content);
        if (/<\s*\/?\s*[|｜]\s*[|｜]\s*DSML\s*[|｜]\s*[|｜]\s*(?:(?:tool_|function_)?calls?|invoke|parameter)\b/i.test(b.text)) {
          unexecuted = true;
          continue;
        }
        for (const tc of b.toolCalls) order.push(tc.id);
        // 工具轮次（只有 tool-call、无 text/reasoning）不生成助手节点——工具本身渲染
        if (!b.text && !b.reasoning && b.toolCalls.length) break;
        const doc = data.documentPreview;
        const result = {};
        const draft = typeof doc?.content === 'string' && doc.content.trim();
        const source = typeof doc?.repo === 'string' && doc.repo && typeof doc?.path === 'string' && doc.path;
        if ((draft || source) && typeof doc.title === 'string' && doc.title.trim()) result.documentPreview = doc;
        if (typeof data.proposedWorkflow === 'string' && /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$/.test(data.proposedWorkflow)) result.proposedWorkflow = data.proposedWorkflow;
        if (Number.isSafeInteger(data.run) && data.run > 0 && typeof data.workflow === 'string' && data.workflow) Object.assign(result, {run: data.run, workflow: data.workflow});
        if (data.modeProposal && typeof data.modeProposal === 'object' && typeof data.modeProposal.mode === 'string') result.modeProposal = data.modeProposal;
        if (Array.isArray(data.cards) && data.cards.length) result.cards = data.cards;
        if (data.modeSwitch && typeof data.modeSwitch === 'object' && typeof data.modeSwitch.mode === 'string') result.modeSwitch = data.modeSwitch;
        nodes.push({ kind: 'assistant', seq, time, text: b.text, reasoning: b.reasoning, usage: data.usage ?? null, ...result });
        break;
      }
      case 'assistant/task':
      case 'assistant/workflow':
      case 'assistant/object': {
        // #451 / R17：零 LLM 直通通道回执（任务直达/workflow 直触发/对象操作）——渲染为助手回复
        const b = blocksOf(data.content);
        const text = b.text || String(data.reply || data.text || '');
        const receipt = Number.isSafeInteger(data.run) && data.run > 0 && typeof data.workflow === 'string' && data.workflow ? { run: data.run, workflow: data.workflow } : {};
        if (type === 'assistant/task' && receipt.run && data.model === 'core-task-channel' && typeof data.eventId === 'string') {
          receipt.taskIntake = data.eventId;
        }
        if (type === 'assistant/task' && receipt.run && typeof data.completedEvent === 'string' && data.completedEvent) {
          Object.assign(receipt, { completedEvent: data.completedEvent, runStatus: data.runStatus });
        }
        const cards = type === 'assistant/object' && Array.isArray(data.cards) ? data.cards : null;
        const modeSwitch = type === 'assistant/object' && data.modeSwitch && typeof data.modeSwitch === 'object' && typeof data.modeSwitch.mode === 'string' ? data.modeSwitch : null;
        if (!text && !receipt.run && !(cards && cards.length) && !modeSwitch) continue;
        nodes.push({ kind: 'assistant', seq, time, text, reasoning: '', usage: null, ...receipt,
          ...(cards && cards.length ? { cards } : {}), ...(modeSwitch ? { modeSwitch } : {}) });
        break;
      }
      case 'tool/call': {
        if (data.channel === 'intent' && data.name === 'switch_chat_mode') continue;
        if (data.channel === 'chat' && data.name === 'ask_user_question') {
          const questions = questionsOfToolCall(ev)?.questions || [];
          nodes.push({ kind: 'assistant', seq, time, text: questions.map(q => q.question).join('\n\n') });
          continue;
        }
        const id = String(data.callId || data.id || '');
        if (!tools.has(id)) tools.set(id, { seq, time, turn: data.turn, channel: data.channel, name: String(data.name || ''), args: typeof data.arguments === 'string' ? data.arguments : JSON.stringify(data.arguments ?? data.args ?? ''), result: '', error: null, meta: null });
        order.push(id);
        break;
      }
      case 'tool/result': {
        if (data.channel === 'intent' && data.name === 'switch_chat_mode' && data.modeDecision?.mode) {
          nodes.push({ kind: 'intent', seq, time, from: data.from || 'talk', mode: data.modeDecision.mode });
          continue;
        }
        const id = String(data.callId || data.id || '');
        const t = tools.get(id);
        if (t) {
          t.received = true;
          t.result = resultTextOf(data);
          // Built-in read tools can also report a top-level error in a JSON text block.
          if (t.channel === 'tool' && t.result.startsWith('{')) {
            try {
              if (JSON.parse(t.result)?.error) t.error = { name: '', code: '' };
            } catch { /* plain text or a clipped result */ }
          }
          if (data.error && typeof data.error === 'object') t.error = { name: String(data.error.name || ''), code: String(data.error.code || '') };
          if (data.meta && typeof data.meta === 'object') t.meta = data.meta;
          if (!t.error && data.message && typeof data.message === 'object') {
            const bad = Array.isArray(data.message.content)
              && data.message.content.some((b) => b && typeof b === 'object' && b.isError === true);
            if (bad) t.error = { name: '', code: '' };
          }
        }
        continue;
      }
      case 'turn/end': {
        const turn = Number(data.turn) || 0;
        const startedAt = turnStarts.get(turn) || 0;
        const reason = unexecuted || data.code === 'unexecuted_tool_call'
          ? 'unexecuted_tool_call' : normalizeTurnReason(data.reason);
        nodes.push({ kind: 'turntail', seq, time, reason, durationMs: startedAt ? Math.max(0, time - startedAt) : 0 });
        unexecuted = false;
        emittedSinceTurnStart = 0;
        lastBoundaryTurnStart = false;
        continue;
      }
      case 'todo/write': {
        nodes.push({ kind: 'todo', seq, time, todos: Array.isArray(data.todos) ? data.todos : [] });
        break;
      }
      case 'llm/retry': {
        nodes.push({ kind: 'retry', seq, time, data });
        break;
      }
      case 'system/message':
      case 'developer/message': {
        nodes.push({ kind: 'system', seq, time, text: String(data.text ?? data.content ?? ''), dev: type === 'developer/message' });
        break;
      }
      default: continue;
    }
    emittedSinceTurnStart += 1;
    lastBoundaryTurnStart = false;
  }
  // callId 去重：assistant 消息里的 tool-call block 与独立 tool/call 事件可能同时携带
  // 同一 callId，不去重会渲染两个「已调用 X」节点（2026-11-27 实测）。
  const seenToolIds = new Set();
  let lastTurnEndSeq = 0;
  for (const n of nodes) if (n.kind === 'turntail' && Number(n.seq) > lastTurnEndSeq) lastTurnEndSeq = Number(n.seq);
  for (const id of order) {
    if (seenToolIds.has(id)) continue;
    seenToolIds.add(id);
    const t = tools.get(id);
    if (!t) continue;
    // 中断合成（上游 tool.ts 同族）：turn/end 已过而调用未闭合=本轮中断遗留——已停止
    const interrupted = !t.received && lastTurnEndSeq > 0 && t.seq < lastTurnEndSeq;
    const state = interrupted ? 'stopped' : toolStateOf(!!t.received, t.error, t.meta, t.name);
    nodes.push({
      kind: 'tool', seq: t.seq, time: t.time, ...(t.turn != null ? { turn: t.turn } : {}), name: t.name || tr('工具'), args: t.args,
      result: t.result, error: t.error, meta: t.meta,
      state,
      title: toolTitle(t.name), summary: toolSummary(t.name, t.args),
      metaLine: metaSummary(t.name, t.meta),
    });
  }
  nodes.sort((a, b) => a.seq - b.seq);
  return nodes;
}
