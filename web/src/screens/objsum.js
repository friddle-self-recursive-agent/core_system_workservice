/* objsum.js —— issue #188 对象工作台「文字简介」客户端面（2026-11-30 用户裁决：YAML 声明上方
 * 一段 2-4 句人话——运行时 LLM 临时生成、rv 缓存、session 编辑 Apply 末步失效重生成）。
 * 运行时面：不占 Doctype、不落权威文档——纯投影；后端亦零落库（内存+localStorage 双键）。
 * 缓存键=(kind,scope,name)@rv：rv 不变即命中（内存本拍 + localStorage 跨会话）；
 * doc 变了（rv 变）→ 键自然失配 → 重生成；Apply 尾钩子（doc-chat.js / chat.js）主动清键。
 * 容量上限 LRU（键数计——超限淘汰最旧，localStorage 只清自己的键族）。
 * 诚实降级：LLM 通路缺席/失败=seed 词形（YAML 头部 `#` 注释前 5 行）+「来自声明注释」标注，
 * 绝不冒充 LLM 结果；失败词形可重试（点「重试」重发起）。
 * 纯函数（summaryCacheKey/seedBriefOf/briefStateHtml 等）node 直测口径；渲染零裸插值（全 esc）。 */

import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';

/* ---------- 缓存（内存 Map + localStorage 双键；容量上限 LRU 淘汰最旧） ---------- */

/** 键数上限（LRU——简介 2-4 句体积小，200 键≈几十 KB，localStorage 余量充足）。 */
const CACHE_MAX = 200;
/** localStorage 键前缀（只清自己的键族——不碰宿主页面其它 cc.* 态）。 */
const LS_PREFIX = 'cc.objsum.';

/** 缓存键（与后端 objsum.go 常量口径一致）：(kind,scope,name)@rv。 */
export function summaryCacheKey(kind, scope, name, rv) {
  return String(kind || '') + '/' + String(scope || 'global') + '/' + String(name || '') + '@' + String(Number(rv) || 0);
}

function lsKeyOf(key) { return LS_PREFIX + key; }

/** localStorage 可用性探针（jsdom/无痕/配额禁用=内存-only，不抛）。 */
function lsAvailable() {
  try {
    if (typeof localStorage === 'undefined') return false;
    const probe = LS_PREFIX + '__probe__';
    localStorage.setItem(probe, '1');
    localStorage.removeItem(probe);
    return true;
  } catch { return false; }
}

/* 模块级缓存表（key → {brief, from, at}）；from='llm'|'seed'。 */
const memCache = new Map();

function touch(key, row) {
  memCache.delete(key);
  memCache.set(key, row); // Map 迭代序=插入序——尾部即最近用（LRU touch）
  while (memCache.size > CACHE_MAX) {
    const oldest = memCache.keys().next().value;
    memCache.delete(oldest);
    try { if (lsAvailable()) localStorage.removeItem(lsKeyOf(oldest)); } catch { /* ignore */ }
  }
}

/** 读缓存（内存优先，miss 回 localStorage；命中=回写内存并 LRU touch）。零键=未生成。 */
export function cachedBrief(kind, scope, name, rv) {
  const key = summaryCacheKey(kind, scope, name, rv);
  const mem = memCache.get(key);
  if (mem) { touch(key, mem); return mem; }
  if (lsAvailable()) {
    try {
      const raw = localStorage.getItem(lsKeyOf(key));
      if (raw) {
        const row = JSON.parse(raw);
        if (row && typeof row.brief === 'string' && row.brief) { touch(key, row); return row; }
      }
    } catch { /* 脏数据=当 miss */ }
  }
  return null;
}

/** 写缓存（内存+localStorage 双写；localStorage 失败=内存-only 不抛）。 */
export function cacheBrief(kind, scope, name, rv, brief, from) {
  const key = summaryCacheKey(kind, scope, name, rv);
  const row = { brief: String(brief || ''), from: from === 'llm' ? 'llm' : 'seed', at: Date.now() };
  touch(key, row);
  if (lsAvailable()) {
    try { localStorage.setItem(lsKeyOf(key), JSON.stringify(row)); } catch { /* 配额满=内存-only */ }
  }
  return row;
}

/** 失效：删对应键（内存+localStorage）——doc 变化（Apply 钩子）时调，下次打开重生成。 */
export function invalidateBrief(kind, scope, name) {
  const low = String(kind || '') + '/' + String(scope || 'global') + '/' + String(name || '') + '@';
  for (const key of [...memCache.keys()]) {
    if (key.startsWith(low)) memCache.delete(key);
  }
  if (lsAvailable()) {
    try {
      const dead = [];
      for (let i = 0; i < localStorage.length; i++) {
        const k = localStorage.key(i);
        if (k && k.startsWith(LS_PREFIX) && k.slice(LS_PREFIX.length).startsWith(low)) dead.push(k);
      }
      dead.forEach((k) => localStorage.removeItem(k));
    } catch { /* ignore */ }
  }
}

/** 刷新挂起登记（key → true）：防 skeleton 期间重复并发请求（同拍多次重绘只发一次）。 */
const inflight = new Map();

/* ---------- 生成通路（chatFaces.summarize 同族 LLM face；缺席=seed 词形） ---------- */

/** 垫底 seed：YAML 头部 `#` 注释前 5 行（现声明自带注释——免 LLM 的种子简介）。纯函数。 */
export function seedBriefOf(content) {
  const lines = String(content || '').split('\n');
  const head = [];
  for (const line of lines) {
    const s = line.trim();
    if (!s) { if (head.length) break; continue; } // 头部空行跳过；入句后空行=注释段结束
    if (s.startsWith('#')) head.push(s.replace(/^#+\s?/, ''));
    else break; // 首个非注释行=声明体开始——seed 只认注释段
    if (head.length >= 5) break;
  }
  return head.join(' ').trim();
}

/** LLM face 探针：window.__CC.chatFaces.summarize(prompt, ref) => Promise<string>|string。 */
function summarizeFace() {
  const f = (typeof window !== 'undefined' && window.__CC && window.__CC.chatFaces) || null;
  return f && typeof f.summarize === 'function' ? f.summarize : null;
}

/** 生成 prompt（对象 YAML 全文 + kind 语义词形；输出限定 2-4 句中文）。纯函数。 */
export function summarizePrompt(ref, content) {
  const o = ref || {};
  return tr('请为对象 ') + String(o.kind || '') + '/' + String(o.scope || 'global') + '/' + String(o.name || '') +
    tr(' 写一段文字简介：这个声明做什么、怎么被触发/消费、关键约束。只依据给出的 YAML，不编造；') +
    tr('输出 2-4 句中文人话，直接给正文（零代码块零列表）。YAML 全文如下：\n') + String(content || '');
}

/**
 * 取简介（真通路入口，屏内 fire-and-forget 调用）：
 *   缓存命中 → 直接回调；未命中 → LLM face 在=生成（成功 llm 词形，失败 seed 词形可重试）；
 *   face 缺席=seed 词形（标注「来自声明注释」）。
 * onDone(row, meta)——meta={hit:bool, face:bool}；回调后由调用方按 hash stamp 决定是否上屏。
 */
export function ensureBrief(ref, content, onDone) {
  const o = ref || {};
  const hit = cachedBrief(o.kind, o.scope, o.name, o.rv);
  if (hit) { if (onDone) onDone(hit, { hit: true, face: false }); return; }
  const face = summarizeFace();
  const key = summaryCacheKey(o.kind, o.scope, o.name, o.rv);
  if (!face) {
    const row = cacheBrief(o.kind, o.scope, o.name, o.rv, seedBriefOf(content), 'seed');
    if (onDone) onDone(row, { hit: false, face: false });
    return;
  }
  if (inflight.has(key)) return; // 已在生成——本轮骨架等下一拍上屏（不并发生成）
  inflight.set(key, true);
  Promise.resolve()
    .then(() => face(summarizePrompt(o, content), { kind: o.kind, scope: o.scope || 'global', name: o.name }))
    .then((out) => {
      inflight.delete(key);
      const text = String(out == null ? '' : out).trim();
      if (!text) throw new Error('LLM 通道空回复');
      if (onDone) onDone(cacheBrief(o.kind, o.scope, o.name, o.rv, text, 'llm'), { hit: false, face: true });
    })
    .catch(() => {
      inflight.delete(key);
      // 生成失败=失败词形可重试（不落缓存——下次打开/点重试重发起；不拿 seed 冒充 LLM 结果）
      if (onDone) onDone(null, { hit: false, face: true, failed: true });
    });
}

/* ---------- 渲染片（纯函数 HTML——卡头下方、YAML 声明上方插简介块） ---------- */

/** 简介块 HTML（状态机：skeleton 占位 / llm 词形 / seed 标注词形 / 失败可重试）。纯函数。 */
export function briefStateHtml(state) {
  const s = state || {};
  if (s.pending) {
    return '<div class="obj-brief" data-obj-brief data-brief-state="pending" title="' + esc(tr('简介生成中——LLM 通道就绪后自动显示')) + '">' +
      '<div class="skel" style="height:12px;width:70%"></div><div class="skel" style="height:12px;width:46%;margin-top:6px"></div>' +
      '</div>';
  }
  if (s.failed) {
    return '<div class="obj-brief" data-obj-brief data-brief-state="failed">' +
      '<span class="small">' + esc(tr('简介生成失败（LLM 通道未出结果）——')) + '</span>' +
      '<button type="button" class="btn btn-chip sm" data-obj-brief-retry>' + esc(tr('重试')) + '</button></div>';
  }
  const b = String(s.brief || '').trim();
  if (!b) {
    // 声明连注释都没有=诚实空态（无 seed 也无 LLM 词形）
    return '<div class="obj-brief" data-obj-brief data-brief-state="empty"><span class="small faint">' +
      esc(tr('简介未生成（LLM 通道未注入，声明头部亦无注释可垫底）。')) + '</span></div>';
  }
  if (s.from === 'llm') {
    return '<div class="obj-brief" data-obj-brief data-brief-state="llm"><div class="obj-brief-text">' + esc(b) + '</div></div>';
  }
  // seed 词形：显式标注来源=声明注释，绝不冒充 LLM 结果
  return '<div class="obj-brief" data-obj-brief data-brief-state="seed">' +
    '<span class="obj-brief-src" title="' + esc(tr('LLM 通道未注入——简介暂以声明头部注释垫底')) + '">' + esc(tr('简介（来自声明注释）')) + '</span>' +
    '<div class="obj-brief-text">' + esc(b) + '</div></div>';
}

/** 是否对象声明面（YAML 工作台）——markdown 散文（DesignDoc/Task/Rule…）不出简介块。 */
export function isYamlBriefEligible(kind, name, content) {
  const k = String(kind || '');
  const prose = ['Goal', 'Rule', 'Runbook', 'DriftReport', 'Proposal', 'Task', 'DesignDoc', 'DocReview', 'BugDoc'];
  if (prose.includes(k)) return false;
  if (/(^|[-_])(README|design|report|notes)([-_.]|$)/i.test(String(name || ''))) return false;
  return !!String(content || '').trim();
}
