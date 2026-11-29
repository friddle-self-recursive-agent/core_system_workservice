/* objects.js —— 通用对象工作台（R-UX-10 2026-11-28 内容优先：内容 → 相关任务与会话 →
 * 标签 / 适用规则 → 操作；scheme=按钮弹窗按需——人不主动看 scheme，需要修改时才看，修改主通路=对话）。
 * 语义移植旧 console-obj.js（代码全部重写为 ESM+库）。缺片显式「无」不装假（诚实空态词形）。
 * 单一真相：对象枚举/kinds=快照（store）；对象正文=docCache(rv 缓存)+api.object 现读。
 * 规则命中=确定性纯函数 rulesFor()（tag/kind/scope/正文引用四路——命中来源显式标注；
 * 零命中=「无适用规则」诚实空态；规则索引缺席=降级词形不冒充）。
 * 安全红线：一切动态文本 esc/或经 md 渲染管线；零原文直插。 */

import { esc, trunc } from '../core/format.js';
import { chip, chipGo, kv, emptyBox, screenHead, kindBadge, objRoute, docRoute, repoLinkChip, tagRoute, sessionTargetOf } from '../render/chips.js';
export { sessionTargetOf }; // #16 会话词形路由共享入口（tasks.js 同口径，避免跨屏 import 偏序）
import { loadYaml, renderMarkdown, rawDisclosure, splitFrontmatter, yamlTextView, dumpYaml } from '../render/md.js';
import { paintMetaHeader } from '../render/meta-header.js';
import { htmlModal, confirmModal } from './modal.js';
import { openDocChat } from './doc-chat.js';
import { t as tr } from '../core/i18n.js';

/* ---------- 相关任务与会话（#16 五处断链修复：数据全在，匹配规则断裂） ----------
 * 确定性纯函数（机械直测），按优先级多路命中：
 *   ① spec.agent == objKey（最强关联字段——此前被 taskRow 投影丢弃）
 *   ② ownerRefs 反查 / 任务键 agentSession hint（<scope>/<task>——非 sessionId 词形）
 *   ③ 事件 involved == objKey 反查（involved 锚被涉对象，执行者不在其中——并查 run.agent）
 *   ④ Agent.status.currentSession → 会话卡（读对象自身 status）
 *   ⑤ 文本兜底（spec.title/summary/source/sourceRef 已回投——此前全 undefined）。
 * 零编造——不在册=诚实空态；sessionId 词形判别决定 chip 路由（hint 链任务、真会话链 session）。 */

/** 任务键 hint（非 session-* 且含 /）提及 objKey——大小写不敏感，整串/末段双口径。 */
function taskHintMentions(sess, low) {
  const s = String(sess || '').trim().toLowerCase();
  if (!s || s.length < 4 || !s.includes('/') || /^session[-_]/i.test(s)) return false;
  return s === low || s.endsWith('/' + low) || s.includes(low);
}

/** 相关任务行匹配（纯函数）：五路命中任一即入列；行=可点任务 + 按词形路由的会话/任务 chip。 */
export function relatedTasksOf(name, tasks) {
  const n = String(name || '').trim();
  if (!n) return [];
  const low = n.toLowerCase();
  const out = [];
  (tasks || []).forEach((t) => {
    if (!t) return;
    const spec = t.spec || {};
    const st = t.status || t; // 嵌套缺席=扁平行兜底
    const id = (t.scope || 'global') + '/' + String(t.name || '');
    const sess = String(st.agentSession || st.sessionId || '').trim();
    const isSelf = String(t.name || '') === n;
    const agent = String(spec.agent || t.agent || '').trim().toLowerCase();
    const owners = (spec.ownerRefs || t.ownerRefs || []).map((x) => String(x || '').trim().toLowerCase());
    // ① spec.agent 精确（最强关联字段）
    const byAgent = !!agent && agent === low;
    // ② ownerRefs / 任务键 agentSession hint
    const byOwner = owners.some((r) => r === low || r.endsWith('/' + low));
    const byHint = taskHintMentions(sess, low);
    // ⑤ 文本兜底（spec 四字段回投后 hay 恢复完整）
    const hay = [t.name, spec.title, spec.summary, spec.source, spec.sourceRef, t.title]
      .map((x) => String(x || '').toLowerCase()).join(' \n');
    const byText = !isSelf && low.length >= 4 && hay.includes(low);
    if (!isSelf && !byAgent && !byOwner && !byHint && !byText) return;
    out.push({
      id, self: isSelf,
      title: String(spec.title || t.title || t.name || id),
      phase: String(st.phase || ''),
      agent: String(spec.agent || t.agent || ''),
      session: sess,
      lastAction: String(st.lastAction || ''),
    });
  });
  return out.sort((a, b) => (b.self ? 1 : 0) - (a.self ? 1 : 0)).slice(0, 8);
}

/** 相关 run 行匹配（纯函数）：#16 ③ involved 被涉对象 ∪ agent 执行者（执行者词形此前缺席）。 */
export function relatedRunsOf(name, runs) {
  const n = String(name || '').toLowerCase();
  if (!n || n.length < 4) return [];
  return (runs || []).filter((r) => {
    if (!r) return false;
    const a = String(r.agent || '').trim().toLowerCase();
    if (a && (a === n || a.endsWith('/' + n))) return true; // 执行者（与 involved 正交）
    return String(r.involved || '').toLowerCase().includes(n); // 被涉对象
  }).slice(0, 8).map((r) => ({
    workflow: String((r && (r.workflow || r.name)) || ''),
    run: r && (r.run != null ? r.run : (r.no != null ? r.no : '')),
    phase: String((r && r.phase) || ''),
    status: String((r && r.status) || ''),
  }));
}

/** 相关事件行匹配（纯函数）：#16 ③ 事件 involved==objKey 反查（实测 2 条——run 侧无执行者时兜底）。 */
export function relatedEventsOf(name, events) {
  const n = String(name || '').toLowerCase();
  if (!n || n.length < 4) return [];
  return (events || []).filter((e) => {
    if (!e) return false;
    const inv = String(e.involved || '').toLowerCase();
    const who = String(e.agent || e.owner || '').trim().toLowerCase();
    return inv.includes(n) || (!!who && (who === n || who.endsWith('/' + n)));
  }).slice(0, 8).map((e) => ({
    type: String(e.type || ''),
    eventId: String(e.eventId || e.id || ''),
    at: String(e.ts || e.at || ''),
  }));
}

/** 对象自身 status.currentSession.id（#16 ④——Agent 执行体挂着真实 session id，此前会话卡不读对象自身）。 */
export function currentSessionOf(content) {
  let src = String(content || '');
  if (!src.trim()) return '';
  if (src.startsWith('---')) {
    const end = src.indexOf('\n---', 3);
    if (end > 3) src = src.slice(3, end);
  }
  const d = loadYaml(src);
  const cur = (d && d.status && d.status.currentSession) || (d && d.currentSession);
  if (!cur) return '';
  const id = typeof cur === 'string' ? cur : (cur.id || cur.sessionId || cur.session || '');
  return String(id || '').trim();
}

/* ---------- #17 CRUD 纯逻辑（node 直测：骨架/保存载荷/删除二次确认词形） ---------- */

/** apply 载荷构造器（新建 rv=0，编辑 rv=face 现值——乐观锁恒显式，零静默重基）。 */
export function applyPayloadOf(ref, content, fieldManager, reasonRef) {
  const o = ref || {};
  return {
    kind: String(o.kind || ''), scope: String(o.scope || 'global'), name: String(o.name || ''),
    resourceVersion: Number(o.rv) || 0,
    content: String(content == null ? '' : content),
    fieldManager: String(fieldManager || 'console:object'),
    reasonRef: String(reasonRef || ''),
  };
}

/** YAML 标量（引号包裹——名字含空格/冒号也不破 YAML）。 */
function yamlScalar(v) { return JSON.stringify(String(v == null ? '' : v)); }

/** 通用新建骨架：kind/scope/name 显式，spec 留空由 scheme 校验；分类定义在场时把
 * requiredSections 作为注释提示（scheme 生成默认 spec 的可读降级——不编造字段）。 */
export function objectSkeleton(kind, scope, name, kindReg) {
  const k = String(kind || '');
  const s = String(scope || 'global') || 'global';
  const n = String(name || '');
  const lines = [
    '# 新对象骨架：按分类定义补全 spec 后点「Apply 创建」',
    'apiVersion: core/v1',
    'kind: ' + k,
    'metadata:',
    '  name: ' + yamlScalar(n),
    '  scope: ' + yamlScalar(s),
  ];
  const reg = kindReg && typeof kindReg === 'object' ? kindReg : null;
  const reqs = reg && Array.isArray(reg.requiredSections) ? reg.requiredSections : [];
  if (reqs.length) lines.push('  # 分类定义的必填章节: ' + reqs.join(', '));
  lines.push('spec: {}');
  return lines.join('\n') + '\n';
}

/** 删除二次确认：输入名与对象名逐字相等才放行（大小写/空白不猜）。 */
export function deleteNameMatches(typed, name) {
  return String(typed == null ? '' : typed).trim() === String(name == null ? '' : name);
}

/* ---------- H7 人工评分（humanScore 0–100；显式 0 分与未评分严格区分） ---------- */

/** 正文元数据区拆分（md frontmatter / 纯 yaml 双形态；返回 head/region/tail 三轮拼接无损）。 */
function frontRegionOf(content) {
  const s = String(content == null ? '' : content).replace(/\r\n/g, '\n');
  if (s.startsWith('---')) {
    const end = s.indexOf('\n---', 3);
    if (end > 3) return { head: '---\n', region: s.slice(4, end), tail: s.slice(end) };
  }
  return { head: '', region: s, tail: '' };
}

/** 读正文里的显式评分；缺席/越界= null（不把 0 冒充未评分，也不把坏值冒充有效分）。 */
export function humanScoreOf(content) {
  const { region } = frontRegionOf(content);
  const lines = region.split('\n');
  for (let i = lines.length - 1; i >= 0; i--) {
    const m = /^\s*(?:humanScore|human_score)\s*:\s*"?(\d+)"?\s*(?:#.*)?$/.exec(lines[i]);
    if (m) {
      const v = Number(m[1]);
      return v >= 0 && v <= 100 ? v : null;
    }
  }
  return null;
}

/** 幂等补丁：只写评分键与人话注释，不写回合成分（合成为读侧派生，二次读不漂移）。 */
export function humanScorePatchOf(content, score, note) {
  const n = Number(score);
  if (!Number.isInteger(n) || n < 0 || n > 100) return null;
  const { head, region, tail } = frontRegionOf(content);
  const kept = region.split('\n').filter((ln) =>
    !/^\s*(?:humanScore|human_score)\s*:/.test(ln) && !/^\s*#\s*人工评分：/.test(ln));
  const c = String(note == null ? '' : note).trim().replace(/[\r\n]+/g, ' ');
  if (c) kept.unshift('# 人工评分：' + c);
  kept.unshift('humanScore: ' + n);
  return head + kept.join('\n') + tail;
}

/* ---------- M22 设计追踪（GET /v1/trace/{kind}/{scope}/{name} 的前端消费） ---------- */

/** 追踪请求路径（scope 允许多段，逐段编码；不把整段 scope 编成一个路径段）。 */
export function traceApiPathOf(ref) {
  const o = ref || {};
  const scope = String(o.scope || 'global').split('/').filter(Boolean);
  return 'v1/trace/' + [String(o.kind || ''), ...scope, String(o.name || '')].map(encodeURIComponent).join('/');
}

/** 追踪行归一化（三族关系同构；未解析/过期如实标注，不冒充在册/未过期）。 */
export function traceRowsOf(report) {
  const d = report && typeof report === 'object' ? report : {};
  const groups = [
    ['implements', tr('本内容承接的设计')],
    ['implemented_by', tr('实现本内容的内容')],
    ['verified_by', tr('验证本内容的内容')],
  ];
  const out = [];
  groups.forEach(([key, label]) => {
    const rows = Array.isArray(d[key]) ? d[key] : [];
    rows.forEach((e) => {
      const x = e && typeof e === 'object' ? e : {};
      const doc = String(x.doc || '');
      out.push({
        group: key, label, doc,
        sections: Array.isArray(x.sections) ? x.sections.slice(0, 8).map(String) : [],
        rev: String(x.designRev || ''),
        stale: !!x.stale, resolved: !!x.resolved,
      });
    });
  });
  return out;
}

/** 追踪文档键 → 对象工作台路由（三段键可点；路径词形不猜，落地纯 chip）。 */
export function traceDocRoute(doc) {
  const parts = String(doc || '').split('/');
  if (parts.length !== 3 || !parts[0] || !parts[1] || !parts[2]) return '';
  if (!/^[A-Z]/.test(parts[0]) || /\.(md|yaml|json)$/i.test(parts[2])) return ''; // 路径词形不猜路由
  return objRoute(parts[0], parts[1], parts[2]);
}

/** 追踪卡（纯 HTML）；stale=设计已更新需复核、resolved=false=指向内容未登记。 */
export function tracePanelHtml(report, state) {
  const rows = traceRowsOf(report);
  const st = String((state && state.text) || '');
  const body = rows.length
    ? rows.map((x) => {
      const route = traceDocRoute(x.doc);
      const link = route
        ? chipGo(x.doc, route, 'mute', true, tr('打开这个内容'))
        : chip(x.doc || tr('未声明目标'), 'mute');
      const badge = x.stale ? chip(tr('原设计已更新，需复核'), 'warn')
        : (x.resolved ? chip(tr('已登记'), 'ok') : chip(tr('指向的内容未登记'), 'warn'));
      const sec = x.sections.length ? '<div class="mr-sub small">' + esc(tr('相关章节：') + x.sections.join('、')) + '</div>' : '';
      const rev = x.rev ? ' <span class="mono faint">' + esc(tr('对齐版本 ') + x.rev) + '</span>' : '';
      return '<div class="mini-row"><div class="mr-main"><div><span class="small faint">' + esc(x.label) +
        '</span> · ' + link + ' ' + badge + rev + '</div>' + sec + '</div></div>';
    }).join('')
    : '<div class="small faint">' + esc(tr('这份内容没有登记设计对应关系（没有记录不等于没有实现）。')) + '</div>';
  return '<section class="card" style="margin-bottom:12px"><div class="card-h"><span class="h-title">' +
    esc(tr('设计追踪')) + '</span><span class="h-right">' + chip(String(rows.length) + tr(' 条'), rows.length ? 'acc' : 'mute') +
    '</span></div><div class="card-b">' +
    (st ? '<div class="small faint" style="margin-bottom:6px">' + esc(st) + '</div>' : '') +
    body + '</div></section>';
}

const PHASE_CHIP = {
  running: ['正在做', 'acc'], verifying: ['验证中', 'acc'],
  queued: ['排队中', 'mute'], ready: ['待启动', 'mute'], pending: ['等待拉起', 'mute'],
  blocked: ['受阻', 'warn'], failed: ['失败', 'esc'], done: ['已完成', 'ok'],
  converged: ['已收敛', 'ok'], executing: ['执行中', 'acc'], suspended: ['挂起', 'warn'],
  canceled: ['已取消', 'mute'],
};
function phaseChipText(p) {
  const v = PHASE_CHIP[String(p || '')];
  return v ? chip(v[0], v[1]) : chip(String(p || tr('状态未知')), 'mute');
}

/** agentSession chip：真实 sessionId→session 屏；任务键 hint（<scope>/<task>）→任务详情（#16 路由防断）。 */
function sessionChipHtml(sess) {
  const target = sessionTargetOf(sess);
  if (!target) return '';
  const isTask = target.startsWith('task/');
  return chipGo(isTask ? tr('看任务') : tr('看会话'), target, 'acc', true,
    isTask ? tr('任务键会话提示——链任务详情') : tr('查看执行会话'));
}

function relatedPanelHtml(tasks, runs, currentSess, events) {
  if (!tasks.length && !runs.length && !currentSess && !events.length) {
    return tr('<div class="ob-empty">无相关任务/会话/运行/事件（快照零命中——不编造）。</div>');
  }
  const taskRows = tasks.map((x) =>
    '<div class="mini-row"><div class="mr-main"><div>' + phaseChipText(x.phase) + ' <b>' + esc(trunc(x.title, 44)) + '</b> ' +
    (x.agent ? chip(tr('负责 ') + x.agent, 'mute') : '') + '</div>' +
    '<div class="mr-sub small mono">' + esc(trunc(x.id, 48)) +
    (x.lastAction ? ' · ' + esc(trunc(x.lastAction, 60)) : '') + '</div></div>' +
    '<span class="w-ev-time">' +
    (x.session ? sessionChipHtml(x.session) : '') + ' ' +
    chipGo(tr('任务详情'), 'task/' + encodeURIComponent(x.id), 'mute', true) + '</span></div>'
  ).join('');
  // #16 ④：对象自身 status.currentSession（Agent 执行体真 session id）——独立会话卡可点。
  const sessHtml = currentSess ? '<div class="mini-row"><div class="mr-main"><div>' + chip(tr('当前会话'), 'acc') +
    ' <span class="mono">' + esc(trunc(currentSess, 56)) + '</span></div></div><span class="w-ev-time">' +
    sessionChipHtml(currentSess) + '</span></div>' : '';
  const runRows = runs.map((x) =>
    '<div class="mini-row"><div class="mr-main"><div>' + phaseChipText(x.phase || x.status) + ' <b>' +
    esc(x.workflow) + '</b> ' + chip('run #' + String(x.run != null ? x.run : '?'), 'mono') + '</div></div>' +
    '<span class="w-ev-time">' + chipGo(tr('看运行'), 'wf/' + encodeURIComponent(x.workflow) + '/r/' + encodeURIComponent(String(x.run != null ? x.run : '')), 'mute', true) + '</span></div>'
  ).join('');
  // #16 ③：事件 involved 反查（被涉对象侧的真实关联——run.agent 缺席时兜底）。
  const eventRows = events.map((x) =>
    '<div class="mini-row"><div class="mr-main"><div>' + chip(tr('事件'), 'mute') + ' <b>' + esc(trunc(x.type, 44)) + '</b> ' +
    (x.eventId ? chip('#' + String(x.eventId), 'mono') : '') + '</div></div>' +
    '<span class="w-ev-time">' + esc(trunc(x.at, 20)) + '</span></div>'
  ).join('');
  return (taskRows ? '<div class="small faint" style="margin-bottom:4px">' + esc(tr('相关任务')) + '</div>' + taskRows : '') +
    (sessHtml ? '<div class="small faint" style="margin:8px 0 4px">' + esc(tr('当前会话')) + '</div>' + sessHtml : '') +
    (runRows ? '<div class="small faint" style="margin:8px 0 4px">' + esc(tr('相关工作流运行')) + '</div>' + runRows : '') +
    (eventRows ? '<div class="small faint" style="margin:8px 0 4px">' + esc(tr('相关事件')) + '</div>' + eventRows : '');
}

/** tagType 词表提取（V-16：读 scheme kinds 内 metadata.tagTypes 声明；缺席=空表全落未分组）。
 * F-08 ③：词表读 /v1/scheme/kinds 行（store.kinds 快照聚合缺席=空表降级——不再「暂不可达」）。 */
export function tagVocabFromKinds(kinds) {
  const rows = Array.isArray(kinds) ? kinds : [];
  for (const k of rows) {
    const meta = k && k.spec && k.spec.metadata && typeof k.spec.metadata === 'object' ? k.spec.metadata : null;
    const t = meta && meta.tagTypes;
    if (t && typeof t === 'object' && !Array.isArray(t)) return t;
    if (Array.isArray(t)) return t.reduce((acc, x) => { acc[String(x)] = String(x); return acc; }, {});
  }
  return {};
}

/* ---------- tagType 分组（词表缺席=「未分组」；未分组恒殿后，tags 字典序） ----------
 * 支持两式词表：vocab[tag] 精确映射 ∪ type:value 前缀命中 vocab[type] 或显式前缀。 */
export function tagGroups(tags, vocab) {
  const V = vocab || {};
  const UN = tr('未分组');
  const m = {};
  (tags || []).forEach((t) => {
    const s = String(t || '');
    const colon = s.indexOf(':');
    const prefix = colon > 0 ? s.slice(0, colon) : '';
    const type = V[s] || (prefix ? (V[prefix] || prefix) : '') || UN;
    (m[type] = m[type] || []).push(s);
  });
  return Object.keys(m).sort((a, b) => {
    if (a === UN) return 1;
    if (b === UN) return -1;
    return a < b ? -1 : 1;
  }).map((type) => ({ type, tags: m[type].sort() }));
}

/* ---------- 规则命中（确定性纯函数——四路显式来源；≥1 路命中即列；上限 8） ---------- */
export function rulesFor(obj, rules) {
  if (!rules) return { hits: [], degraded: true, reason: tr('规则文档族索引暂不可达——命中判定暂缺（不冒充无适用）。'), scanned: 0 };
  const o = obj || {};
  const text = String(o.content || '');
  const low = text.toLowerCase();
  const nameLow = String(o.name || '').toLowerCase();
  const scopeLow = String(o.scope || '').toLowerCase();
  const kindLow = String(o.kind || '').toLowerCase();
  const objTags = o.tags || [];
  const out = [];
  (rules || []).forEach((r) => {
    if (!r || !r.path) return;
    const base = String(r.path).replace(/^.*\//, '').replace(/\.md$/, '');
    const rlow = String(r.content || '').toLowerCase();
    const rtags = r.tags || [];
    const why = [];
    const tagHit = objTags.filter((t) => rtags.includes(t));
    if (tagHit.length) why.push(tr('标签「') + tagHit.join('、') + tr('」同组'));
    if (kindLow && rlow.includes(kindLow)) why.push(tr('规则原文提及 ') + o.kind);
    if (scopeLow && scopeLow !== 'global' && scopeLow !== 'builtin' && rlow.includes(scopeLow)) why.push(tr('规则原文提及 ') + o.scope);
    const nameStem = nameLow.replace(/[-_].*$/, '');
    if (nameStem && nameStem.length >= 3 && rlow.includes(nameStem)) why.push(tr('规则原文提及 ') + nameStem);
    if (base && low && low.includes(base.toLowerCase())) why.push(tr('对象正文引用 ') + base);
    if (!why.length) return;
    out.push({ ref: (r.repo || 'core_design') + '/' + r.path + '#' + base, name: base, why });
  });
  out.sort((a, b) => b.why.length - a.why.length || (a.name < b.name ? -1 : 1));
  return { hits: out.slice(0, 8), degraded: false, reason: '', scanned: (rules || []).length };
}

/** 必填段完成度（requiredSections 与正文标题对照——诚实勾缺）。 */
export function sectionCompletion(content, requiredSections) {
  const secs = requiredSections || [];
  if (!secs.length) return [];
  const heads = {};
  String(content || '').split('\n').forEach((line) => {
    const m = /^\s*#{1,6}\s+(.+?)\s*$/.exec(line);
    if (m) heads[m[1].toLowerCase()] = true;
  });
  return secs.map((s) => {
    const key = String(s).toLowerCase();
    return { name: String(s), done: !!heads[key] || String(content || '').toLowerCase().includes(key) };
  });
}

/** 正文 yaml/frontmatter 中的 tags 现读（支持 md `---` frontmatter + 纯 yaml；支持字符串数组与 `{tag,tag_type}` 对）。
 * F-08 ④：元数据路径=顶层 metadata.tags 优先（scheme 2026-11-26 统一口径），spec.metadata.tags
 * 与 spec.tags 兜底——不再只读 spec.metadata 致「未声明 spec.metadata.tags」全屏假空态。 */
export function tagsOfDoc(content) {
  const s = String(content || '');
  let yamlSrc = s;
  if (s.startsWith('---')) {
    const end = s.indexOf('\n---', 3);
    if (end > 3) yamlSrc = s.slice(3, end);
  }
  const t = loadYaml(yamlSrc);
  if (t && typeof t === 'object') {
    const spec = t.spec && typeof t.spec === 'object' ? t.spec : {};
    const topMeta = t.metadata && typeof t.metadata === 'object' ? t.metadata : {};
    const specMeta = spec.metadata && typeof spec.metadata === 'object' ? spec.metadata : {};
    const raw = topMeta.tags || specMeta.tags || spec.tags || t.tags;
    if (Array.isArray(raw)) {
      return raw.map((x) => {
        if (x && typeof x === 'object' && x.tag) {
          const tt = x.tag_type || x.tagType || '';
          return tt ? String(tt) + ':' + String(x.tag) : String(x.tag);
        }
        return String(x || '').trim();
      }).filter(Boolean);
    }
  }
  // 兜底：轻量正则解析 frontmatter inline `tags: [...]`
  const head = s.slice(0, 4000);
  const flat = head.match(/tags:\s*\[([^\]]*)\]/);
  if (flat) return flat[1].split(',').map((x) => x.trim().replace(/^['"]|['"]$/g, '')).filter(Boolean);
  return [];
}

/** markdown 判据（语义移植旧 console isMarkdownDoc）。
 * F-08 ②：Proposal/Task 声明载体=markdown-frontmatter（scheme 2026-11-26 显式）——
 * `---` frontmatter + Markdown 正文双形态进 md 渲染管线（不再整篇当 yaml 致「空正文」）。 */
export function isMarkdownDoc(kind, name) {
  if (kind === 'Goal' || kind === 'Rule' || kind === 'Runbook' || kind === 'DriftReport' ||
      kind === 'Proposal' || kind === 'Task' || kind === 'DesignDoc' || kind === 'DocReview' || kind === 'BugDoc') return true;
  return /(^|[-_])(README|design|report|notes)([-_.]|$)/i.test(String(name || ''));
}

/* ---------- 展示片渲染 ---------- */
function tagPanel(groups) {
  if (!groups || !groups.length) {
    return tr('<div class="ob-empty">暂无标签——对象正文未声明 spec.metadata.tags（声明并保存后此处显示）。</div>');
  }
  return groups.map((g) =>
    '<div class="ob-tagrow">' + chip(g.type, 'mute') + ' ' +
    g.tags.map((t) => chipGo('#' + t, tagRoute(t), 'mute', true, tr('看同 tag 文档'))).join(' ') + '</div>'
  ).join('');
}

function rulePanel(res) {
  if (res.degraded) return '<div class="ob-empty">' + esc(res.reason) + '</div>';
  if (!res.hits.length) {
    // F-08 ①：无规则=诚实终态（不再「判定中…」永卡——hydrateRules null 缺席也落到本函数外的终态词）。
    return tr('<div class="ob-empty">无适用规则——按 kind/scope/tag/正文引用四路检查零命中（检查范围=') + res.scanned + tr(' 份规则文档）。</div>');
  }
  return res.hits.map((h, i) =>
    '<details class="ob-rule"><summary>' +
    '<span class="lk mono" data-go="' + esc('designdoc/core_design/' + encodeURIComponent(String(h.ref.replace(/^[^/]+\/([^#]+).*/, '$1') + '.md'))) + '">' + esc(h.ref) + '</span></summary>' +
    '<div class="ob-rule-why small">' + h.why.map((w) => chip(w, 'mute')).join(' ') + '</div></details>'
  ).join('');
}

/* （R-UX-10：上下文片退役——版本 rv 徽章已在头部，文档库入口=编辑器 chip。） */

function opsPanel(ref, content) {
  // 代码 ref 直达仓库（2026-11-26 用户裁决——内部仓与外部仓都可 [ref] 打开代码仓库地址）。
  // N-02 接线补充：connector.download 词形（pkg://<仓>/<子路径>）优先——对象 connector 声明
  // 携带真实仓库路径；缺失=scope/name 词形降级（仓家族名才出 chip，不编造外链）。
  // R-UX-10：编辑器/所属 scope 已前置到内容卡与相关卡头部——操作片只剩仓库直达。
  let downloadRef = '';
  const m = /download:\s*"?(pkg:\/\/[^"\s}]+)/.exec(String(content || ''));
  if (m) downloadRef = m[1];
  const repoChips = [downloadRef, ref.scope, ref.name]
    .map((x) => repoLinkChip(String(x || ''), String(x || '')))
    .filter(Boolean).join(' ');
  return repoChips ? '<div class="ob-ctx">' + repoChips + '</div>' : tr('<div class="ob-empty">无仓库直达声明（connector.download/scope 未匹配）。</div>');
}

function schemePanel(kindReg, content) {
  if (!kindReg) return tr('<div class="ob-empty">scheme 暂不可达（kinds 聚合缺席）。</div>');
  const comp = sectionCompletion(content, (kindReg.requiredSections || [])).map((c) =>
    chip(c.name + (c.done ? ' ✓' : tr(' 缺')), c.done ? 'ok' : 'mute')
  ).join(' ');
  const row = {};
  if (kindReg.name != null) row.name = kindReg.name;
  if (kindReg.requiredSections != null) row.requiredSections = kindReg.requiredSections;
  if (kindReg.spec != null) row.spec = kindReg.spec;
  const yamlText = dumpYaml(row);
  if (!yamlText && !comp) return '';
  return (comp ? '<div class="ob-seccomp" style="margin-bottom:8px">' + comp + '</div>' : '') +
    (yamlText ? yamlTextView(yamlText, tr('kind 定义（YAML 纯文本）')) : tr('<div class="ob-empty">该 kind 无字段声明（spec 缺席）。</div>'));
}

/** R-UX-10：scheme=弹窗按需（人不主动看 scheme，需要修改时才看——修改主通路=对话）。
 * 点击「scheme」按钮现读 kind 定义（快照 kinds 优先，缺席=现读 /v1/scheme/kinds）→ htmlModal 宽体。 */
function bindSchemeModal(el, ctx, kind, content) {
  const btn = el.querySelector('[data-obj-scheme]');
  if (!btn) return;
  btn.addEventListener('click', async () => {
    const paint = (kinds) => {
      const k = (kinds || []).find((x) => x && x.name === kind) || null;
      htmlModal({ title: tr('scheme · ') + kind, wide: true, html: schemePanel(k, content || '') });
    };
    const snapKinds = ctx.store.kinds();
    if (snapKinds.length) { paint(snapKinds); return; }
    if (ctx.api && typeof ctx.api.kinds === 'function') {
      try {
        const r = await ctx.api.kinds();
        paint(r && r.ok && r.data && Array.isArray(r.data.kinds) ? r.data.kinds : []);
      } catch { paint([]); }
    } else paint([]);
  });
}

export function contentPanel(kind, name, content) {
  if (!String(content || '').trim()) return tr('<div class="ob-empty">本文档暂无正文。</div>');
  if (isMarkdownDoc(kind, name)) {
    // R-UX-10：正文先行——frontmatter scheme chips 不再占首屏（scheme 经按钮弹窗按需看）。
    const { body } = splitFrontmatter(content);
    return '<div data-md-render="1">' + renderMarkdown(body) + '</div>' + rawDisclosure(tr('原文'), content);
  }
  // 2026-11-28 用户裁决：scheme 看优先=text-area 纯文本 YAML 全文（结构化视图信息密度太低——
  // 结构化只在编辑器编辑态出现；修改主通路=对话修改）。
  return yamlTextView(content, tr('YAML 声明（纯文本全文）'));
}

/* ---------- 正文懒取（docCache(rv) 命中=复用；未命中=现读后入缓存并重绘） ---------- */
async function hydrateDoc(el, ctx, ref) {
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  const cached = ctx.store.cachedDoc(ref.kind, ref.scope, ref.name, ref.rv);
  if (cached) return cached.content;
  const r = await ctx.api.object(ref.kind, ref.scope, ref.name);
  if (!el.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return null;
  if (!r.ok) return null;
  const data = r.data && typeof r.data === 'object' ? r.data : {};
  const content = data.content != null ? String(data.content) : (typeof r.data === 'string' ? r.data : JSON.stringify(r.data, null, 2));
  ctx.store.cacheDoc(ref.kind, ref.scope, ref.name, ref.rv, content);
  return content;
}

/** 规则文档族懒取（Rule kind 在册=逐份现读上限 12；缺席=degraded 降级词形——不再永卡「判定中」）。 */
async function hydrateRules(el, ctx) {
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  const ruleRefs = ctx.store.refs('Rule').slice(0, 12);
  if (!ruleRefs.length) return { hits: [], degraded: false, reason: '', scanned: 0 }; // F-08 ①：无 Rule 在册=诚实「无适用规则」终态（非永卡判定中）
  const rules = [];
  for (const rr of ruleRefs) {
    let content = '';
    const cached = ctx.store.cachedDoc(rr.kind, rr.scope, rr.name, rr.rv);
    if (cached) content = cached.content;
    else {
      const r = await ctx.api.object(rr.kind, rr.scope, rr.name);
      if (!el.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return null;
      if (r.ok) {
        const data = r.data && typeof r.data === 'object' ? r.data : {};
        content = data.content != null ? String(data.content) : '';
        if (content) ctx.store.cacheDoc(rr.kind, rr.scope, rr.name, rr.rv, content);
      }
    }
    rules.push({ repo: rr.scope, path: rr.name + '.md', tags: tagsOfDoc(content), content });
  }
  return rules;
}

/** 对象相关草稿（同 kind/scope/name 的在册草稿——session.md §4：draft 可见 + 中文小结）。 */
function relatedDraftsPanel(ref, ctx) {
  const mine = ctx.store.drafts().filter((d) => d && String(d.kind || '') === ref.kind &&
    String(d.scope || 'global') === (ref.scope || 'global') && String(d.name || '') === ref.name).slice(0, 5);
  const key = ref.kind + '/' + (ref.scope || 'global') + '/' + ref.name;
  const rows = mine.map((d) => {
    const summary = String((d.draft && d.draft.summary) || d.summary || '');
    return '<div class="mini-row"><div class="mr-main"><div><b>' + esc(tr('待审草稿')) + '</b> ' +
      chip(String((d.draft && d.draft.updatedAt) || d.updatedAt || ''), 'mute') + '</div>' +
      (summary ? '<div class="mr-sub small">' + esc(trunc(summary, 120)) + '</div>' : '') + '</div>' +
      '<span class="ws-chip">' + chipGo(tr('去审批'), 'approvals/' + encodeURIComponent(key), 'acc', true, tr('审这份草稿')) + '</span></div>';
  }).join('');
  return '<section class="card" style="margin-bottom:12px"><div class="card-h"><span class="h-title">' +
    esc(tr('相关草稿')) + '</span><span class="h-right">' + chip(String(mine.length) + tr(' 份'), mine.length ? 'warn' : 'mute') +
    '</span></div><div class="card-b">' +
    (rows || '<div class="small faint">' + esc(tr('这份内容目前没有待审草稿（改动先在会话里做预更新）。')) + '</div>') +
    '</div></section>';
}

/** 人工评分卡（点赞=100/点踩=0，另允许 0–100 精确打分；显式 0 vs 未评分分开显示）。 */
function humanScorePanel(ref, content) {
  const hs = humanScoreOf(content);
  const label = hs == null ? tr('尚未评分') : tr('人工评分 ') + hs + tr(' / 100');
  return '<section class="card" style="margin-bottom:12px" data-obj-score-panel><div class="card-h"><span class="h-title">' +
    esc(tr('这份内容有用吗')) + '</span><span class="h-right">' + chip(label, hs == null ? 'mute' : 'acc') +
    '</span></div><div class="card-b"><div class="ob-ctx">' +
    '<button type="button" class="btn btn-chip sm" data-hs-up title="' + esc(tr('有用——把这份内容的重要度调高')) + '">' + esc(tr('有用')) + '</button> ' +
    '<button type="button" class="btn btn-chip sm" data-hs-down title="' + esc(tr('无用——把这份内容的重要度调低')) + '">' + esc(tr('无用')) + '</button> ' +
    '<input class="inp mono" data-hs-input type="number" min="0" max="100" step="1" value="' + esc(String(hs == null ? 80 : hs)) +
    '" style="width:74px" title="' + esc(tr('按 0–100 给出明确评分')) + '" /> ' +
    '<button type="button" class="btn btn-chip sm" data-hs-custom>' + esc(tr('保存评分')) + '</button>' +
    '<span class="small faint" data-hs-msg>' + esc(tr('评分会保存在这份内容里，并参与重要度计算（可随时改）。')) + '</span>' +
    '</div></div></section>';
}

/** 人工评分写回：经页面 Apply 既有写通路（期望 rv 显式，冲突不静默覆盖），成功后快照收敛+重绘。 */
async function saveHumanScore(el, ctx, ref, score, note) {
  const patch = humanScorePatchOf(ctx.store.cachedDoc(ref.kind, ref.scope, ref.name, ref.rv)?.content || '', score, note);
  if (!patch) { crudMsg(el, esc(tr('评分须为 0–100 的整数——未保存。'))); return; }
  const r = await ctx.api.apply(applyPayloadOf(ref, patch, 'console:human-score', 'human-score:' + ref.name));
  if (!r.ok) {
    crudMsg(el, esc(tr('评分未保存：') + String(r.error || r.status) +
      (r.status === 409 ? tr('——版本冲突：请重进本页再评。') : '')));
    return;
  }
  const ok = await refreshSnapshot(ctx);
  if (!ok) { crudMsg(el, esc(tr('评分已保存，但快照刷新失败——重进页面即现读。'))); return; }
  crudMsg(el, esc(tr('评分已保存（') + String(score) + tr('）——重要度已按人工评分重算。')));
  const next = ctx.store.objects().find((o) => o.kind === ref.kind && o.name === ref.name && (o.scope || 'global') === (ref.scope || 'global'));
  if (next && el.isConnected) renderScreen(el, ctx, next);
}

function bindHumanScore(el, ctx, ref) {
  const up = el.querySelector('[data-hs-up]');
  if (up) up.addEventListener('click', () => saveHumanScore(el, ctx, ref, 100, '点赞'));
  const down = el.querySelector('[data-hs-down]');
  if (down) down.addEventListener('click', () => saveHumanScore(el, ctx, ref, 0, '点踩'));
  const custom = el.querySelector('[data-hs-custom]');
  if (custom) custom.addEventListener('click', () => {
    const inp = el.querySelector('[data-hs-input]');
    saveHumanScore(el, ctx, ref, Number(inp && inp.value), tr('手动评分'));
  });
}

/** M22 追踪卡现读（GET /v1/trace/…；缺席=诚实降级，不把读失败冒充「无声明」）。 */
async function hydrateTrace(el, ctx, ref) {
  const slot = el.querySelector('[data-obj-trace]');
  if (!slot || !ctx.api || typeof ctx.api.request !== 'function') return;
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  slot.innerHTML = '<div class="small faint">' + esc(tr('设计追踪读取中…')) + '</div>';
  try {
    const r = await ctx.api.request(traceApiPathOf(ref));
    if (!el.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
    if (!r || !r.ok) {
      slot.innerHTML = tracePanelHtml({},
        { text: tr('追踪关系暂不可读（') + String((r && (r.error || r.status)) || tr('网络')) + tr('）——重进本页再读。') });
      return;
    }
    slot.innerHTML = tracePanelHtml(r.data || {});
  } catch {
    if (el.isConnected) slot.innerHTML = tracePanelHtml({}, { text: tr('追踪关系读取异常——重进本页再读。') });
  }
}

/** 对象工作台渲染（R-UX-10 内容优先版：内容 → 相关任务与会话 → 标签/规则 → 操作；scheme=按钮弹窗按需）。 */
function renderScreen(el, ctx, ref) {
  const kinds = ctx.store.kinds();
  const cached = ctx.store.cachedDoc(ref.kind, ref.scope, ref.name, ref.rv);
  const content = cached ? cached.content : '';
  const tags = tagsOfDoc(content);
  const ruleState = rulesPending.get(ref.kind + '|' + ref.name) || null;
  const related = relatedPanelHtml(
    relatedTasksOf(ref.name, ctx.store.tasks()),
    relatedRunsOf(ref.name, ctx.store.runs()),
    currentSessionOf(content), // #16 ④ 对象自身 status.currentSession
    relatedEventsOf(ref.name, ctx.store.events())); // #16 ③ 事件 involved 反查
  const pkHtml = pickerHtml(el, ctx, ref);

  el.innerHTML = '<div class="view-inner">' +
    screenHead(ref.name, tr('这份文件的内容和相关信息：正文、相关任务与会话，点开即看'),
      kindBadge(ref.kind) + ' ' + chip('r' + String(ref.rv || 0), 'mute') +
      ' <button type="button" class="btn btn-chip sm" data-obj-chatfix title="' + esc(tr('对话修改：说明想改什么，Fio 会更新这份文档')) + '">' + esc(tr('对话修改')) + '</button>' +
      ' <button type="button" class="btn btn-chip sm" data-obj-scheme title="' + esc(tr('查看分类定义')) + '">' + esc(tr('分类定义')) + '</button>' +
      ' <button type="button" class="btn btn-chip sm" data-obj-create title="' + esc(tr('新建任意分类的对象（scheme 骨架 → Apply）')) + '">+ ' + esc(tr('新建')) + '</button>' +
      ' <button type="button" class="btn btn-chip sm" data-obj-delete title="' + esc(tr('删除本对象（需输入对象名二次确认）')) + '">' + esc(tr('删除')) + '</button>') +
    (pkHtml ? '<div style="margin-bottom:10px">' + pkHtml +
      (ref.kind === 'Provider' ? '<button type="button" class="btn btn-chip sm" data-add-provider style="margin-left:8px" title="' + esc(tr('新建 Provider（表单手填=降级通路——默认对话修改）')) + '">+ ' + esc(tr('添加 Provider')) + '</button>' : '') +
      '</div>' : '') +
    '<div data-obj-crud-msg>' + crudNoticeHtml() + '</div>' +
    '<div data-provider-create></div>' +
    (ref.kind === 'Agent' ? '<div data-agent-binding style="margin-bottom:10px"><div class="small faint">' + esc(tr('Provider 绑定现读中…')) + '</div></div>' : '') +
    tr('<section class="card obj-content" style="margin-bottom:12px"><div class="card-h"><span class="h-title">内容</span><span class="h-right">') +
    chip('scope: ' + ref.scope, 'mute') + ' ' + chipGo(tr('编辑器'), docRoute(ref.kind, ref.scope, ref.name), 'mute', true) + '</span></div>' +
    '<div class="card-b"><div data-meta-header-slot style="margin-bottom:8px">' + (cached ? '' : '') + '</div>' +
    '<div data-panel="content">' + (cached ? contentPanel(ref.kind, ref.name, content) : tr('<div class="small faint">正文现读中…</div>')) + '</div></div></section>' +
    (cached ? '<section class="card" style="margin-bottom:12px" data-obj-apply-panel><div class="card-h"><span class="h-title">' +
      esc(tr('页上 Apply（手改最后手段）')) + '</span><span class="h-right">' + chip('r' + String(ref.rv || 0), 'mute') + '</span></div>' +
      '<div class="card-b"><textarea class="inp mono" data-obj-apply-text rows="8" spellcheck="false" style="width:100%;font-size:12px;line-height:1.5">' + esc(content) + '</textarea>' +
      '<div style="margin-top:8px;display:flex;gap:8px;align-items:center">' +
      '<button type="button" class="btn btn-primary sm" data-obj-apply>' + esc(tr('Apply 当前文本')) + '</button>' +
      '<span class="small faint">' + esc(tr('保存时期望 r') + String(ref.rv || 0) + tr('；版本变化会报冲突，不静默覆盖。')) + '</span></div></div></section>' : '') +
    (cached ? humanScorePanel(ref, content) : '') +
    relatedDraftsPanel(ref, ctx) +
    tr('<section class="card" style="margin-bottom:12px"><div class="card-h"><span class="h-title">相关任务与会话</span><span class="h-right">') +
    chipGo(tr('所属 scope'), 's/' + encodeURIComponent(ref.scope), 'mute', true) + '</span></div>' +
    '<div class="card-b">' + related + '</div></section>' +
    '<div data-obj-trace></div>' +
    '<div class="obj-grid">' +
    tr('<section class="card"><div class="card-h"><span class="h-title">标签</span></div><div class="card-b" data-panel="tags">') + tagPanel(tagGroups(tags, tagVocabFromKinds(kinds))) + '</div></section>' +
    tr('<section class="card"><div class="card-h"><span class="h-title">适用规则</span></div><div class="card-b" data-panel="rules">') +
    (ruleState ? rulePanel(ruleState) : tr('<div class="small faint">规则命中判定中…</div>')) + '</div></section>' +
    '</div>' +
    '<div class="card" style="margin-top:12px"><div class="card-h"><span class="h-title">' + esc(tr('操作')) + '</span></div><div class="card-b">' +
    opsPanel(ref, cached ? content : '') + '</div></div>' +
    '</div>';

  // #15 切换器：折叠面板 + 四维过滤/搜索/分页/显式截断（结果行 data-go 走全局路由）。
  bindPicker(el, ctx, ref);
  // #17 CRUD：新建 / 删除（二次确认 + 乐观锁）/ 页上 Apply（rv 冲突显式）。
  const createBtn = el.querySelector('[data-obj-create]');
  if (createBtn) createBtn.addEventListener('click', () => openObjectCreate(el, ctx));
  const delBtn = el.querySelector('[data-obj-delete]');
  if (delBtn) delBtn.addEventListener('click', () => deleteCurrentObject(el, ctx, ref));
  const applyBtn = el.querySelector('[data-obj-apply]');
  if (applyBtn) applyBtn.addEventListener('click', () => pageApply(el, ctx, ref));
  if (cached) bindHumanScore(el, ctx, ref);
  hydrateTrace(el, ctx, ref);

  // R-UX-10：scheme=按钮弹窗按需；对话修改=主通路预填跳会话屏。
  bindSchemeModal(el, ctx, ref.kind, cached ? content : '');
  // 元数据 header（2026-11-28 用户裁决：metadatainfo 侧车上屏——tag/创建/提交人/refs 公用组件）。
  paintMetaHeader(el.querySelector('[data-meta-header-slot]'), ctx, ref, cached ? content : '');
  const chatBtn = el.querySelector('[data-obj-chatfix]');
  if (chatBtn) chatBtn.addEventListener('click', async () => {
    // R-UX-10 二次裁决（2026-11-28）：不跳转——原地嵌入对话修改面板（同对象续跑同会话，
    // 首条自带当前 YAML+意图，助手回 yaml 块→对比→人审 Apply）。
    let cur = cached ? content : '';
    if (!cur) {
      const r = await ctx.api.object(ref.kind, ref.scope, ref.name);
      cur = (r.ok && r.data && r.data.content != null) ? String(r.data.content) : '';
    }
    openDocChat({
      title: tr('对话修改 · ') + ref.kind + '/' + ref.name,
      refKey: 'obj|' + ref.kind + '|' + (ref.scope || 'global') + '|' + ref.name,
      ref: { kind: ref.kind, scope: ref.scope, name: ref.name, rv: ref.rv },
      current: cur,
      ctx,
      onApplied: (modified) => {
        ctx.store.cacheDoc(ref.kind, ref.scope, ref.name, (ref.rv || 0) + 1, String(modified || ''));
        renderScreen(el, ctx, ref);
      },
    });
  });

  // Provider 工作台增强（2026-11-27 用户指令：页面上添加 Provider+配置 openai key）。
  if (ref.kind === 'Provider') hydrateProviderCreate(el, ctx);
  // Agent 默认 Provider 绑定编辑（scheme Agent spec.defaultProvider 缺省 openai-default——不同 agent 绑不同 provider）。
  if (ref.kind === 'Agent') hydrateAgentProviderBinding(el, ctx, ref);

  if (!cached) {
    hydrateDoc(el, ctx, ref).then((c) => {
      if (c == null || !el.isConnected) return;
      renderScreen(el, ctx, ref); // rv 缓存已建——整屏重绘（首版允许）
    });
  }
  if (!ruleState) {
    hydrateRules(el, ctx).then((rules) => {
      if (rules == null || !el.isConnected) return;
      const fresh = ctx.store.cachedDoc(ref.kind, ref.scope, ref.name, ref.rv);
      const res = rulesFor({ kind: ref.kind, scope: ref.scope, name: ref.name, content: fresh ? fresh.content : '', tags }, rules);
      rulesPending.set(ref.kind + '|' + ref.name, res);
      const panel = el.querySelector('[data-panel="rules"]');
      if (panel) panel.innerHTML = rulePanel(res);
    }).catch(() => {
      // 现读失败=诚实终态（不永卡「判定中」——F-08 ①）。
      const panel = el.querySelector('[data-panel="rules"]');
      if (panel) panel.innerHTML = tr('<div class="ob-empty">规则命中判定暂不可读（现读失败）——重进本页即重判。</div>');
    });
  }
}

/* ---------- #17 对象工作台 CRUD：通用新建 / 删除 / 页上 Apply + 缓存即时失效 ---------- */

let crudNotice = ''; // 写面回执（跨重绘保真——成功/冲突不被整屏重绘吞掉）

function crudNoticeHtml() {
  return crudNotice ? '<div class="small faint" style="margin-bottom:8px">' + crudNotice + '</div>' : '';
}

function crudMsg(el, text) {
  crudNotice = String(text || '');
  const slot = el && el.querySelector ? el.querySelector('[data-obj-crud-msg]') : null;
  if (slot) slot.innerHTML = crudNoticeHtml();
}

/** 写成功后现读快照（传入 ctx——store.js 独占，本文件只调公开接口不改写实现）：
 * docCache 全量失效 + 规则/归属索引清空 + 快照现读（切换器与快照同拍收敛）。 */
async function refreshSnapshot(ctx) {
  if (ctx.store && typeof ctx.store.clearDocCache === 'function') ctx.store.clearDocCache();
  rulesPending.clear();
  pickerServices.clear();
  pickerRestRefs = null;
  pickerState.offset = 0;
  const r = await ctx.api.snapshot();
  if (r.ok && r.data) ctx.store.init(r.data);
  return !!r.ok;
}

function closeTopModal() {
  if (typeof document === 'undefined') return;
  const x = document.querySelector('.chat-modal [data-cc-modal-x]');
  if (x) x.click();
}

/** 通用新建：kind 来自 scheme 在册分类，scope 显式；骨架=scheme 默认 spec（缺席=空 spec），
 * Apply 与编辑器同一写通路（rv=0+校验闸门），成功后切换器即时可见并深链到新对象。 */
async function openObjectCreate(el, ctx) {
  const regByName = new Map();
  try {
    const r = await ctx.api.kinds();
    if (r.ok && r.data && Array.isArray(r.data.kinds)) {
      r.data.kinds.forEach((k) => { if (k && (k.name || k.kind)) regByName.set(String(k.name || k.kind), k); });
    }
  } catch { /* kinds 面缺席=降级用快照 schemeKinds */ }
  const names = regByName.size
    ? Array.from(regByName.keys())
    : ctx.store.kinds().map((k) => String(k && k.name ? k.name : k)).filter(Boolean);
  if (!names.length) {
    crudMsg(el, esc(tr('新建暂不可用：分类定义在册为空（scheme 快照缺席）。')));
    return;
  }
  const holder = document.createElement('div');
  holder.hidden = true;
  el.appendChild(holder);
  const form = document.createElement('div');
  form.innerHTML = '<div style="display:grid;gap:10px">' +
    '<div><div class="small faint">' + esc(tr('对象分类')) + '</div><select class="inp" data-oc-kind style="width:100%">' +
    names.map((n) => '<option value="' + esc(n) + '">' + esc(n) + '</option>').join('') + '</select></div>' +
    '<div style="display:flex;gap:10px;flex-wrap:wrap">' +
    '<div><div class="small faint">' + esc(tr('作用域')) + '</div><input class="inp mono" data-oc-scope value="global" style="width:180px" /></div>' +
    '<div><div class="small faint">' + esc(tr('对象名')) + '</div><input class="inp mono" data-oc-name placeholder="my-object" style="width:220px" /></div></div>' +
    '<div><div class="small faint">' + esc(tr('YAML 声明（可手改；保存走同一校验闸门）')) + '</div>' +
    '<textarea class="inp mono" data-oc-yaml rows="12" spellcheck="false" style="width:100%;font-size:12px"></textarea></div>' +
    '<div style="display:flex;gap:8px;align-items:center"><button type="button" class="btn btn-primary sm" data-oc-apply>' + esc(tr('Apply 创建')) + '</button>' +
    '<span class="small faint" data-oc-msg></span></div></div>';
  const kindSel = form.querySelector('[data-oc-kind]');
  const scopeIn = form.querySelector('[data-oc-scope]');
  const nameIn = form.querySelector('[data-oc-name]');
  const ta = form.querySelector('[data-oc-yaml]');
  const msg = form.querySelector('[data-oc-msg]');
  const sync = () => { ta.value = objectSkeleton(kindSel.value, scopeIn.value, nameIn.value, regByName.get(kindSel.value)); };
  sync();
  [kindSel, scopeIn, nameIn].forEach((n) => n.addEventListener('change', sync));
  nameIn.addEventListener('input', sync);
  form.querySelector('[data-oc-apply]').addEventListener('click', async () => {
    const kind = String(kindSel.value || '');
    const scope = String(scopeIn.value || 'global').trim() || 'global';
    const name = String(nameIn.value || '').trim();
    if (!name) { msg.textContent = tr('对象名必填'); return; }
    msg.textContent = tr('正在创建…');
    const r = await ctx.api.apply(applyPayloadOf({ kind, scope, name, rv: 0 }, ta.value,
      'console:object-create', 'object-create:' + name));
    if (!r.ok) { msg.textContent = tr('创建失败：') + String(r.error || r.status); return; }
    const ok = await refreshSnapshot(ctx);
    closeTopModal();
    if (!ok) { crudMsg(el, esc(tr('对象已创建，但快照刷新失败——重进页面即可见。'))); return; }
    crudMsg(el, esc(tr('对象已创建生效（') + kind + '/' + scope + '/' + name + tr('）。')));
    ctx.go(objRoute(kind, scope, name));
  });
  htmlModal({ title: tr('新建对象（通用）'), wide: true, node: form, holder });
}

/** 删除：二次确认必须逐字回显对象名；expectRV 乐观锁；成功后 docCache/快照即时收敛。 */
async function deleteCurrentObject(el, ctx, ref) {
  let typed = '';
  const confirmP = confirmModal({
    title: tr('删除对象'),
    confirmText: tr('删除'),
    danger: true,
    body: '<div style="line-height:1.7">' + esc(tr('将永久删除 ')) + '<b>' + esc(ref.kind + '/' + ref.scope + '/' + ref.name) + '</b>' +
      esc(tr('（含版本历史留痕）。此操作不可撤销；请输入对象名确认：')) + '</div>' +
      '<input class="inp mono" data-obj-del-input style="width:100%;margin-top:10px" placeholder="' + esc(ref.name) + '" />',
  });
  const input = document.querySelector('.chat-modal [data-obj-del-input]');
  const okBtn = document.querySelector('.chat-modal [data-cc-modal-ok]');
  if (input && okBtn) {
    okBtn.disabled = true;
    input.addEventListener('input', () => { typed = input.value; okBtn.disabled = !deleteNameMatches(typed, ref.name); });
    input.focus();
  }
  if (!await confirmP) return;
  if (!deleteNameMatches(typed, ref.name)) { crudMsg(el, esc(tr('对象名未逐字匹配——删除未执行。'))); return; }
  const r = await ctx.api.deleteObject(ref.kind, ref.scope, ref.name, ref.rv,
    { fieldManager: 'console:delete', reasonRef: 'object-page-delete' });
  if (!r.ok) {
    crudMsg(el, esc(tr('删除失败：') + String(r.error || r.status) +
      (r.status === 409 ? tr('——版本冲突：现值已变，请重进本页再删。') : '')));
    return;
  }
  const ok = await refreshSnapshot(ctx);
  if (!ok) { crudMsg(el, esc(tr('对象已删除，但快照刷新失败——重进页面即收敛。'))); return; }
  crudMsg(el, esc(tr('对象已删除：') + ref.kind + '/' + ref.scope + '/' + ref.name + tr('。')));
  ctx.go('obj');
}

/** 页上 Apply（手改最后手段的一等入口）：rv 期望随行，409 显式冲突不静默重基；
 * 成功后本对象 docCache 失效 + 快照现读 + 整屏重绘。 */
async function pageApply(el, ctx, ref) {
  const ta = el.querySelector('[data-obj-apply-text]');
  if (!ta) return;
  const content = ta.value;
  const yes = await confirmModal({
    title: tr('Apply 当前文本'), confirmText: tr('Apply'),
    body: esc(tr('按读到的版本 r') + String(ref.rv || 0) + tr(' 保存 ') + ref.kind + '/' + ref.scope + '/' + ref.name +
      tr('？版本变化时报冲突，不覆盖别人改动。')),
  });
  if (!yes) return;
  const r = await ctx.api.apply(applyPayloadOf(ref, content, 'console:object-apply', 'object-apply:' + ref.name));
  if (!r.ok) {
    crudMsg(el, esc(tr('Apply 失败：') + String(r.error || r.status) +
      (r.status === 409 ? tr('——版本冲突：文本仍在输入框，请重新载入现值后再改。') : '')));
    return;
  }
  const ok = await refreshSnapshot(ctx);
  if (!ok) { crudMsg(el, esc(tr('Apply 已生效，但快照刷新失败——重进页面即现读。'))); return; }
  crudMsg(el, esc(tr('Apply 成功（rv=') + String((r.data && r.data.rv) != null ? r.data.rv : '?') + tr('）——正文缓存已失效并重绘。')));
  const next = ctx.store.objects().find((o) => o.kind === ref.kind && o.name === ref.name && (o.scope || 'global') === (ref.scope || 'global'));
  if (next && el.isConnected) renderScreen(el, ctx, next);
}

/* ---------- #15 对象切换器：四维过滤 + 搜索 + 分页 + 显式截断 + 声明排序 ----------
 * 纯函数先行（node 直测）：服务归属从正文 ownerRefs（ServiceDesc/ServiceInstance）读，
 * 正文未载/缺席按 scope 词形降级并显式标注；排序按 scheme kind 桶序 + name 字典序，
 * 不再吃 Go map 键序。硬上限 PICKER_CAP=500：到顶显式「还有 N 个」词形，零静默截断。 */
export const PICKER_PAGE = 20;
export const PICKER_CAP = 500;

const pickerState = { kind: '', scope: '', service: '', q: '', offset: 0, open: false };
const pickerServices = new Map();
let pickerRestRefs = null; // 首次展开经 REST /v1/objects/{kind} 现读清单（快照之外的在册对象也可见）
let pickerSvcHydration = null;

/** 快照 ∪ REST 清单（同键以快照为先——快照权威；REST 补快照外新对象）。 */
export function mergeObjectRefs(snapshot, restByKind) {
  const seen = new Set();
  const out = [];
  const add = (o) => {
    const k = String((o && o.kind) || '') + '|' + String((o && o.scope) || 'global') + '|' + String((o && o.name) || '');
    if (!seen.has(k)) { seen.add(k); out.push(o); }
  };
  (snapshot || []).forEach(add);
  Object.keys(restByKind || {}).forEach((kind) => (restByKind[kind] || []).forEach(add));
  return out;
}

function pickerObjectsOf(ctx) {
  return mergeObjectRefs(ctx.store.objects(), pickerRestRefs);
}

function pickerKey(o) {
  return String((o && o.kind) || '') + '|' + String((o && o.scope) || 'global') + '|' + String((o && o.name) || '') + '|' + (Number(o && o.rv) || 0);
}

/** scope → 归属系统（builtin/global 原词；systems/<s>/… → <s>）。 */
export function serviceOfScope(scope) {
  const s = String(scope == null ? '' : scope).trim();
  if (!s) return 'global';
  if (s === 'global' || s === 'builtin') return s;
  const m = /^systems\/([^/]+)/.exec(s);
  return m ? m[1] : s.split('/')[0];
}

/** 正文 ownerRefs → 归属系统名（ServiceDesc/ServiceInstance 优先；零命中=空串）。 */
export function serviceOfDoc(content) {
  const s = String(content == null ? '' : content);
  let src = s;
  if (s.startsWith('---')) {
    const end = s.indexOf('\n---', 3);
    if (end > 3) src = s.slice(3, end);
  }
  const d = loadYaml(src);
  if (!d || typeof d !== 'object') return '';
  const meta = d.metadata && typeof d.metadata === 'object' ? d.metadata : {};
  const spec = d.spec && typeof d.spec === 'object' ? d.spec : {};
  const refs = [].concat(d.ownerRefs || [], meta.ownerRefs || [], spec.ownerRefs || []);
  for (const r of refs) {
    let kind = '';
    let name = '';
    if (typeof r === 'string') {
      const parts = r.split('/');
      // 三段对象键 <Kind>/<scope>/<name> 与两段 <scope>/<name> 两词形（后者无 Kind 不猜归属）。
      if (parts.length >= 3 && /^Service(Desc|Instance)$/.test(parts[0])) {
        kind = parts[0];
        name = parts[parts.length - 1];
      } else {
        kind = parts.length > 1 ? parts[parts.length - 2] : '';
        name = parts[parts.length - 1];
      }
    } else if (r && typeof r === 'object') {
      kind = String(r.kind || '');
      name = String(r.name || '');
    }
    if (/^Service(Desc|Instance)$/.test(kind) && name) return name;
  }
  return '';
}

/** 单 ref 的归属系统：ownerRefs 现读命中优先，缺席按 scope 推（不冒充 ownerRefs）。 */
export function serviceOfRef(ref, ctx, cache) {
  const c = cache || pickerServices;
  const key = pickerKey(ref);
  if (c.has(key)) return c.get(key);
  let fallback = serviceOfScope(ref && ref.scope);
  if (ctx && ctx.store && typeof ctx.store.cachedDoc === 'function') {
    const hit = ctx.store.cachedDoc(ref.kind, ref.scope, ref.name, ref.rv);
    if (hit && hit.content) fallback = serviceOfDoc(hit.content) || fallback;
  }
  return fallback;
}

/** 声明排序：scheme kind 桶序（未知 kind 殿后）→ kind → scope → name 字典序。 */
export function sortedObjectRefs(objs, kindOrder) {
  const rank = new Map();
  (kindOrder || []).forEach((k, i) => { rank.set(String(k && k.name ? k.name : k), i); });
  const cmp = (a, b) => (a < b ? -1 : a > b ? 1 : 0);
  return (objs || []).slice().sort((a, b) => {
    const ka = String((a && a.kind) || '');
    const kb = String((b && b.kind) || '');
    const ra = rank.has(ka) ? rank.get(ka) : rank.size + 1;
    const rb = rank.has(kb) ? rank.get(kb) : rank.size + 1;
    return ra - rb || cmp(ka, kb) || cmp(String((a && a.scope) || 'global'), String((b && b.scope) || 'global')) ||
      cmp(String((a && a.name) || ''), String((b && b.name) || ''));
  });
}

/** 四维过滤（kind + scope + service + 关键词；关键词查 name/标题/scope/归属，大小写不敏感）。 */
export function filterObjectRefs(objs, filters, serviceOf) {
  const f = filters || {};
  const q = String(f.q == null ? '' : f.q).trim().toLowerCase();
  const svc = typeof serviceOf === 'function' ? serviceOf : ((o) => serviceOfScope(o && o.scope));
  return (objs || []).filter((o) => {
    if (!o) return false;
    if (f.kind && String(o.kind) !== String(f.kind)) return false;
    if (f.scope && String(o.scope || 'global') !== String(f.scope)) return false;
    const service = svc(o);
    if (f.service && String(service) !== String(f.service)) return false;
    if (!q) return true;
    const raw = o.raw && typeof o.raw === 'object' ? o.raw : {};
    const hay = [o.kind, o.name, o.scope, service, raw.title, raw.summary].map((x) => String(x == null ? '' : x).toLowerCase()).join(' ');
    return hay.includes(q);
  });
}

/** 分页（有界展示：cap 到顶即停，hidden 显式计数——零静默截断）。 */
export function pageObjectRefs(rows, offset, pageSize, cap) {
  const all = rows || [];
  const size = Math.max(1, Number(pageSize) || PICKER_PAGE);
  const limit = Math.max(1, Number(cap) || PICKER_CAP);
  const off = Math.max(0, Number(offset) || 0);
  const shown = all.slice(off, Math.min(off + size, limit));
  const next = off + shown.length < all.length && off + shown.length < limit ? off + shown.length : null;
  return { rows: shown, total: all.length, next, hidden: Math.max(0, all.length - off - shown.length),
    capped: all.length > limit };
}

function pickOptions(values, current, allLabel) {
  return '<option value="">— ' + esc(allLabel) + ' —</option>' + values.map((v) =>
    '<option value="' + esc(v) + '"' + (String(current || '') === String(v) ? ' selected' : '') + '>' + esc(v) + '</option>').join('');
}

/** 结果区（单独重绘——输入/选择不整屏重建，焦点保真）。 */
function pickerResultsHtml(el, ctx, ref) {
  const objs = sortedObjectRefs(pickerObjectsOf(ctx), ctx.store.kinds());
  if (!objs.length) return '';
  const svcOf = (o) => serviceOfRef(o, ctx);
  const rows = filterObjectRefs(objs, pickerState, svcOf);
  const pg = pageObjectRefs(rows, pickerState.offset, PICKER_PAGE, PICKER_CAP);
  if (!rows.length) {
    return '<div class="ob-empty">' + esc(tr('无匹配对象——放宽过滤词再找（在册 ') + objs.length + tr('）。')) + '</div>';
  }
  const body = pg.rows.map((o) => {
    const key = o.kind + '/' + (o.scope || 'global') + '/' + o.name;
    const cur = ref && key === ref.kind + '/' + (ref.scope || 'global') + '/' + ref.name;
    return '<button type="button" class="btn btn-chip sm obj-pick-row' + (cur ? ' is-active' : '') + '" data-go="' +
      esc(objRoute(o.kind, o.scope || 'global', o.name)) + '">' + esc(o.kind + ' · ' + o.name) +
      '<span class="small faint"> ' + esc((o.scope || 'global') + ' · ' + svcOf(o)) + '</span></button>';
  }).join(' ');
  const foot = '<div class="small faint" style="margin-top:8px">' +
    esc(tr('显示 ') + pg.rows.length + tr(' / 匹配 ') + pg.total + tr(' / 在册 ') + objs.length) +
    (pg.hidden > 0 ? ' · ' + esc(tr('还有 ') + pg.hidden + tr(' 个未显示——用过滤缩小范围或点「加载更多」。')) : '') +
    (pg.capped && pg.next == null ? ' · ' + esc(tr('本页最多展示 ') + PICKER_CAP + tr(' 个——请用过滤缩小范围。')) : '') +
    '</div>' + (pg.next != null ? '<button type="button" class="btn btn-chip sm" data-pk-more>' +
      esc(tr('加载更多（还有 ') + pg.hidden + tr(' 个）')) + '</button>' : '');
  return body + foot;
}

function paintPickerResults(el, ctx, ref) {
  const box = el.querySelector('[data-pk-results]');
  if (box) box.innerHTML = pickerResultsHtml(el, ctx, ref);
}

/** 切换器（R-UX-10 升级 #15）：默认折叠只占一行；展开后四维过滤+搜索+分页，
 * 不再 300 条硬截平铺（超过阈值显式「还有 N 个」）。 */
function pickerHtml(el, ctx, ref) {
  const objs = pickerObjectsOf(ctx);
  if (!objs.length) return '';
  const uniq = (xs) => Array.from(new Set(xs.filter(Boolean).map(String))).sort();
  const kinds = uniq(objs.map((o) => o.kind));
  const scopes = uniq(objs.map((o) => o.scope || 'global'));
  const services = uniq(objs.map((o) => serviceOfRef(o, ctx)));
  return '<div class="obj-picker" data-obj-picker-panel>' +
    '<button type="button" class="btn btn-chip sm" data-pk-toggle title="' + esc(tr('按类型/作用域/归属/名称定位对象')) + '">' +
    esc(tr('切换对象（') + objs.length + tr(' 在册）')) + (pickerState.open ? ' ▴' : ' ▾') + '</button>' +
    '<span class="small faint" style="margin-left:8px">' + esc(tr('当前：') + (ref ? ref.kind + '/' + ref.name : tr('未选'))) + '</span>' +
    '<div data-pk-body style="margin-top:8px"' + (pickerState.open ? '' : ' hidden') + '>' +
    '<div style="display:flex;gap:8px;flex-wrap:wrap;align-items:center">' +
    '<select class="inp" data-pk-kind>' + pickOptions(kinds, pickerState.kind, tr('全部类型')) + '</select>' +
    '<select class="inp" data-pk-scope>' + pickOptions(scopes, pickerState.scope, tr('全部作用域')) + '</select>' +
    '<select class="inp" data-pk-service>' + pickOptions(services, pickerState.service, tr('全部归属')) + '</select>' +
    '<input class="inp" data-pk-q value="' + esc(pickerState.q) + '" placeholder="' + esc(tr('搜名称或标题')) + '" style="min-width:180px" />' +
    '</div><div class="small faint" style="margin:6px 0">' +
    esc(tr('归属取正文 ownerRefs（未载正文按作用域推）；结果按类型/名称排序，每页 ') + PICKER_PAGE + tr(' 条。')) +
    '</div><div data-pk-results>' + pickerResultsHtml(el, ctx, ref) + '</div></div></div>';
}

/** 首次展开：①REST 清单现读（补快照外对象——api.listObjects 真正落地）；
 * ②现读正文补 ownerRefs 归属（有界 120 份、并发 8；失败按 scope 推诚实标注）。 */
async function hydratePickerServices(el, ctx, ref) {
  if (pickerSvcHydration) return pickerSvcHydration;
  const p = (async () => {
    if (!pickerRestRefs) {
      const rest = {};
      const kinds = (ctx.store.kinds() || []).map((k) => String(k && k.name ? k.name : k)).filter(Boolean).slice(0, 40);
      await Promise.all(kinds.map(async (kind) => {
        try {
          const r = await ctx.api.listObjects(kind, ''); // scope 空=跨 scope 枚举（后端同语义）
          if (!r.ok || !r.data || !Array.isArray(r.data.objects)) return;
          rest[kind] = r.data.objects.map((o) => ({
            kind, scope: String((o && o.scope) || 'global'), name: String((o && o.name) || ''),
            rv: Number((o && o.resourceVersion) || 0) || 0, raw: o,
          })).filter((o) => o.name);
        } catch { /* 单 kind 读失败=跳过（不冒充空清单） */ }
      }));
      pickerRestRefs = rest;
    }
    const objs = sortedObjectRefs(pickerObjectsOf(ctx), ctx.store.kinds()).slice(0, 120);
    const missing = objs.filter((o) => !pickerServices.has(pickerKey(o)));
    for (let i = 0; i < missing.length; i += 8) {
      await Promise.all(missing.slice(i, i + 8).map(async (o) => {
        const cached = ctx.store.cachedDoc ? ctx.store.cachedDoc(o.kind, o.scope, o.name, o.rv) : null;
        let content = cached && cached.content ? cached.content : '';
        if (!content) {
          try {
            const r = await ctx.api.object(o.kind, o.scope, o.name);
            if (r.ok && r.data && r.data.content != null) content = String(r.data.content);
          } catch { /* 现读失败=按 scope 推，零编造 */ }
        }
        pickerServices.set(pickerKey(o), serviceOfDoc(content) || serviceOfScope(o.scope));
      }));
    }
    if (el.isConnected) paintPickerResults(el, ctx, ref);
  })().catch(() => {});
  pickerSvcHydration = p;
  p.then(() => { if (pickerSvcHydration === p) pickerSvcHydration = null; });
  return p;
}

function bindPicker(el, ctx, ref) {
  const panel = el.querySelector('[data-obj-picker-panel]');
  if (!panel) return;
  const toggle = panel.querySelector('[data-pk-toggle]');
  if (toggle) toggle.addEventListener('click', () => {
    pickerState.open = !pickerState.open;
    const body = panel.querySelector('[data-pk-body]');
    if (body) body.hidden = !pickerState.open;
    toggle.textContent = tr('切换对象（') + pickerObjectsOf(ctx).length + tr(' 在册）') + (pickerState.open ? ' ▴' : ' ▾');
    if (pickerState.open) hydratePickerServices(el, ctx, ref).then(() => paintPickerResults(el, ctx, ref));
  });
  panel.addEventListener('change', (ev) => {
    const el2 = ev.target;
    const key = el2 && el2.dataset && ['kind', 'scope', 'service'].find((k) => el2.hasAttribute('data-pk-' + k));
    if (!key) return;
    pickerState[key] = String(el2.value || '');
    pickerState.offset = 0;
    paintPickerResults(el, ctx, ref);
  });
  panel.addEventListener('input', (ev) => {
    const el2 = ev.target;
    if (!el2 || !el2.hasAttribute || !el2.hasAttribute('data-pk-q')) return;
    pickerState.q = String(el2.value || '');
    pickerState.offset = 0;
    paintPickerResults(el, ctx, ref);
  });
  panel.addEventListener('click', (ev) => {
    const more = ev.target && ev.target.closest && ev.target.closest('[data-pk-more]');
    if (!more) return;
    pickerState.offset += PICKER_PAGE;
    paintPickerResults(el, ctx, ref);
  });
}

const rulesPending = new Map(); // 会话内规则命中结果（键 kind|name——换对象现判不跨对象复用）

/** 路由入口：#/obj（默认首个）、#/obj/:kind（该 kind 首个）、#/obj/:kind/:scope/:name。 */
export function render(el, ctx) {
  const p = ctx.params || {};
  let objs = ctx.store.objects();
  let ref = null;
  if (p.kind && p.name) {
    ref = objs.find((o) => o.kind === p.kind && o.name === p.name && (!p.scope || p.scope === 'global' || o.scope === p.scope)) || null;
  } else if (p.kind) {
    ref = objs.find((o) => o.kind === p.kind) || null;
  } else {
    ref = objs[0] || null;
  }
  if (!ref) {
    const hint = p.kind ? 'kind「' + p.kind + '」' : tr('快照');
    el.innerHTML = '<div class="view-inner">' + screenHead(tr('对象工作台'), tr('一个对象的一切：正文、相关任务和会话、标签、规则与操作')) +
      emptyBox(hint + tr('暂无在册对象'), tr('暂无在册对象。')) + '</div>';
    return;
  }
  renderScreen(el, ctx, ref);
}

/** 添加 Provider 表单（2026-11-27 用户指令；R-UX-10 二次收紧：表单=手填降级通路——点击弹窗，不占页面）——
 * 组装 Provider 对象 YAML（auth.secret 引用式零明文）apply 创建；默认 provider 名可自定。 */
async function hydrateProviderCreate(el, ctx) {
  const slot = el.querySelector('[data-provider-create]');
  const btn = el.querySelector('[data-add-provider]');
  if (!slot || !btn) return;
  btn.addEventListener('click', () => {
    const form = document.createElement('div');
    form.innerHTML = '<div style="display:grid;grid-template-columns:repeat(auto-fit,minmax(200px,1fr));gap:10px">' +
      prow('name', 'openai-2', tr('对象名（如 openai-2）')) +
      prow('account', 'openai-main', tr('账号标识 (auth.account)')) +
      prow('secretSrc', 'secret:llm/openai-key', tr('密钥引用 (auth.secret.source)——零明文')) +
      prow('baseUrl', 'https://api.openai.com/v1', tr('Base 地址 (config.baseUrl)')) +
      prow('lowModel', 'flash-tier', tr('Low 档模型')) +
      prow('stdModel', 'standard-tier', tr('Standard 档模型')) +
      prow('highModel', 'reasoning-tier', tr('High 档模型')) +
      '</div><div style="margin-top:10px;display:flex;gap:8px;align-items:center">' +
      '<button type="button" class="btn btn-chip sm" data-prov-create>' + esc(tr('创建 Provider')) + '</button>' +
      '<span class="small faint" data-prov-create-msg></span></div>';
    const createBtn = form.querySelector('[data-prov-create]');
    if (createBtn) createBtn.addEventListener('click', () => createProvider(el, ctx, form));
    htmlModal({ title: tr('添加 Provider（OpenAI 兼容）——手填降级通路'), wide: true, node: form, holder: slot });
  });
}

function prow(key, def, label) {
  return '<div><div class="small faint">' + esc(label) + '</div>' +
    '<input class="inp mono" data-prov-new="' + key + '" value="' + esc(def) + '" style="width:100%" /></div>';
}

async function createProvider(el, ctx, slot) {
  const get = (k) => { const n = slot.querySelector('[data-prov-new="' + k + '"]'); return n ? String(n.value || '').trim() : ''; };
  const msg = slot.querySelector('[data-prov-create-msg]');
  const name = get('name');
  if (!name) { if (msg) msg.textContent = tr('对象名必填'); return; }
  const yaml = [
    'apiVersion: core/v1',
    'kind: Provider',
    'metadata:',
    '  name: ' + name,
    '  scope: global',
    'spec:',
    '  auth:',
    '    account: ' + (get('account') || 'openai-main'),
    '    secret:',
    '      source: ' + (get('secretSrc') || 'secret:llm/openai-key'),
    '  config:',
    '    baseUrl: ' + (get('baseUrl') || 'https://api.openai.com/v1'),
    '    models:',
    '      low: ' + (get('lowModel') || 'flash-tier'),
    '      standard: ' + (get('stdModel') || 'standard-tier'),
    '      high: ' + (get('highModel') || 'reasoning-tier'),
  ].join('\n');
  if (msg) msg.textContent = tr('正在创建 Provider…');
  const r = await ctx.api.apply({
    kind: 'Provider', scope: 'global', name, resourceVersion: 0,
    content: yaml, fieldManager: 'console:provider-create', reasonRef: 'provider-create:' + name,
  });
  if (msg) msg.textContent = r.ok
    ? tr('Provider 已创建生效 (rv=' + ((r.data && r.data.rv) != null ? r.data.rv : '?') + ')——刷新后可在切换器看到')
    : (tr('创建失败：') + String(r.error || r.status));
}

/** Agent 默认 Provider 绑定（scheme Agent spec.defaultProvider）——R-UX-10 二次收紧：
 * 默认=只读现势一行（值+修改按钮）；表单编辑收「修改绑定」弹窗（手改降级通路）。
 * 现读对象 YAML defaultProvider 行→下拉选在册 Provider→apply 更新（rv 乐观锁）。 */
async function hydrateAgentProviderBinding(el, ctx, ref) {
  const slot = el.querySelector('[data-agent-binding]');
  if (!slot) return;
  const res = await ctx.api.object('Agent', ref.scope, ref.name);
  if (!res.ok || !el.isConnected) { slot.innerHTML = '<div class="small faint">' + esc(tr('Provider 绑定暂不可读')) + '</div>'; return; }
  const raw = String((res.data && res.data.content) || '');
  const rv = (res.data && res.data.resourceVersion != null) ? Number(res.data.resourceVersion) : 0;
  const m = raw.match(/defaultProvider:\s*([^\n#]+)/);
  const cur = m ? m[1].trim().replace(/^["']|["']$/g, '') : 'openai-default';
  const provs = (ctx.store.objects() || []).filter((o) => o.kind === 'Provider');
  // 默认只读行（当前绑定值+修改按钮——表单不占页面）
  slot.innerHTML = '<div class="ob-ctx">' + chip(tr('默认 Provider: ') + cur, 'ok') + ' ' +
    '<button type="button" class="btn btn-chip sm" data-bind-open>' + esc(tr('修改绑定')) + '</button> ' +
    '<span class="small faint">rv=' + esc(String(rv)) + '</span></div>';
  const openBtn = slot.querySelector('[data-bind-open]');
  if (!openBtn) return;
  openBtn.addEventListener('click', () => {
    const opts = provs.map((p) => '<option value="' + esc(p.name) + '"' + (p.name === cur ? ' selected' : '') + '>' + esc(p.name) + '</option>').join('');
    const form = document.createElement('div');
    form.innerHTML = '<div style="display:flex;gap:10px;align-items:center;flex-wrap:wrap">' +
      '<span class="small faint">' + esc(tr('spec.defaultProvider（缺省 openai-default；不同 Agent 可绑不同 Provider）')) + ':</span>' +
      '<select class="inp" data-bind-pick style="max-width:220px"><option value="">' + esc(tr('— 选择在册 Provider（') + provs.length + tr(' 在册）')) + ' —</option>' + opts + '</select>' +
      '<input class="inp mono" data-bind-free style="width:170px" placeholder="' + esc(tr('或手填 provider 名')) + '" />' +
      '<button type="button" class="btn btn-chip sm" data-bind-save>' + esc(tr('保存绑定')) + '</button>' +
      '<span class="small faint" data-bind-msg></span></div>';
    const pick = form.querySelector('[data-bind-pick]');
    const free = form.querySelector('[data-bind-free]');
    if (pick) pick.addEventListener('change', () => { if (free) free.value = String(pick.value || ''); });
    const save = form.querySelector('[data-bind-save]');
    if (save) save.addEventListener('click', async () => {
      const msg = form.querySelector('[data-bind-msg]');
      const val = String((free && free.value) || '').trim().replace(/^["']|["']$/g, '');
      if (!val) { if (msg) msg.textContent = tr('provider 名必填'); return; }
      const next = m && m[1] !== undefined
        ? raw.replace(/defaultProvider:\s*[^\n#]*/, 'defaultProvider: ' + val)
        : raw.replace(/(spec:\n)/, '$1  defaultProvider: ' + val + '\n');
      if (msg) msg.textContent = tr('正在保存绑定…');
      const r = await ctx.api.apply({
        kind: 'Agent', scope: ref.scope, name: ref.name, resourceVersion: rv,
        content: next, fieldManager: 'console:agent-provider-bind', reasonRef: 'agent-bind:' + ref.name,
      });
      if (msg) msg.textContent = r.ok
        ? tr('绑定已保存生效 (rv=' + ((r.data && r.data.rv) != null ? r.data.rv : '?') + ')——该 Agent 后续调用改用此 Provider')
        : (tr('保存失败：') + String(r.error || r.status));
    });
    htmlModal({ title: tr('修改 Provider 绑定 · ') + ref.name, wide: true, node: form, holder: slot });
  });
}
