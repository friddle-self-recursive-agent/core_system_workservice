/* session-log-ctxpack.js —— #359 SessionLog 页装配上下文折叠与锚词形链接化原语。
 *
 * 从 session-log-view.js 单向拆分（R-ENG-7 ≤800 行红线，session-log-list.js 同模式）：
 *   - 依赖单向：本模块 → core/render（无环）；session-log-view.js ← 本模块；
 *   - 纯函数零 DOM（node --test 直测）；
 *   - 模块态仅设计文档索引一处（GET /v1/design-docs 现读缓存——锚词形 → designdoc 精确路由）。
 *
 * 职责（#359 四缺陷之①②）：
 *   ① 装配上下文块识别（ContextPack 词形/session-raw 前缀）与「上下文包」折叠条渲染；
 *   ② 锚词形（Kind/scope/name、rule/*、concepts/*、systems/* 路径、·Kind name 注解）→
 *      对象工作台/设计文档路由；无路由词形纯文本降级，不编造跳转。 */

import { esc, trunc } from '../core/format.js';
import { chip, chipGo, docRoute, objRoute } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';

/* ---------- ① 装配上下文块识别（#359 P1：装配原文直出淹没对话） ---------- */

/** 装配上下文块识别词形（#359）：SessionLog transcript 首轮「用户」消息=宿主注入的 ContextPack
 * 原文（R-SESSION-1 规则+connector 清单+docType 概念+规则文档 id…数百行），不是人打的话。
 * 识别口径取宿主注入词形锚——双保险：
 *   ①【ContextPack 标记行】（宿主模板词形：装配上下文/RAG 检索）；
 *   ②【session-raw: 前缀】（ArchiveShell 会话级注入口径，session_raw_archive.go 包装 session prompt 同源）。
 * 两口径都不命中=真实用户输入，原样保留不折叠（不误伤人话）。 */
export const CTXPACK_HEADER_RE = /【装配上下文[^\n】]*】/;
export const SESSION_RAW_PROMPT_RE = /^session-raw:/;

/** 从 prompt 派生首条 user 轮（#359 装配上下文块折叠口径）：
 * 命中 ContextPack 词形 → 折叠为「上下文包（N 行 / 约 X tokens）」可展开条 + 块内文档/对象锚可点；
 * 真实用户输入 → 原 user 轮不折叠。 */
export function firstUserTurnOf(prompt) {
  const text = String(prompt || '');
  const trimmed = text.trim();
  if (!trimmed) return null;
  if (CTXPACK_HEADER_RE.test(trimmed) || SESSION_RAW_PROMPT_RE.test(trimmed)) {
    return { role: 'user', label: tr('装配上下文'), ctxPack: true, text: trimmed };
  }
  return { role: 'user', text: trimmed };
}

/** 估算 token 规模（粗估口径：中文≈1 字 1 token，其余≈4 字符 1 token——只用于折叠条上的
 * 数量级提示，不冒充精确计量）。 */
export function estimateTokens(text) {
  const s = String(text || '');
  const cjk = (s.match(/[\u4e00-\u9fff\u3000-\u303f\uff00-\uffef]/g) || []).length;
  const rest = s.length - cjk;
  return Math.max(1, Math.round(cjk + rest / 4));
}

/* ---------- 设计文档索引（锚词形 → designdoc 路由） ---------- */

let designDocIndex = { byPath: new Map(), byBase: new Map(), fetched: false };
const DESIGN_DOC_PREFIX_REPO = {
  rule: 'core_design', concepts: 'core_design', goal: 'core_design',
  desc: 'core_design', impl: 'core_design', overview: 'core_design',
};

/** 索引是否已现读过（session-log-view 挂载面决定是否发起现读）。 */
export function designDocIndexReady() {
  return designDocIndex.fetched;
}

/** 现读设计仓文档索引（fire-and-forget；返回 true=本次新装填——调用方可重绘补链接）。
 * 索引缺席（cored 缺 --design-repo）=走已知前缀兜底，词形不失链。 */
export async function primeDesignDocIndex(api) {
  if (!api || typeof api.request !== 'function') return false;
  const files = [];
  try {
    const r = await api.request('v1/design-docs');
    if (r && r.ok && r.data) {
      const rows = Array.isArray(r.data) ? r.data
        : (Array.isArray(r.data.docs) ? r.data.docs : (Array.isArray(r.data.files) ? r.data.files : []));
      for (const f of rows) {
        const repo = String((f && f.repo) || '').trim();
        const path = String((f && f.path) || (typeof f === 'string' ? f : '')).trim();
        if (repo && path && /\.md$/i.test(path)) files.push({ repo, path });
      }
    }
  } catch { /* 设计文档面缺席=走前缀兜底，不冒充 */ }
  if (!files.length) return false;
  const byPath = new Map();
  const byBase = new Map();
  for (const f of files) {
    byPath.set(f.path, f);
    const base = f.path.split('/').pop().replace(/\.md$/i, '').toLowerCase();
    if (!base) continue;
    byBase.set(base, byBase.has(base) ? null : f); // 歧义=置 null 不猜落点
  }
  designDocIndex = { byPath, byBase, fetched: true };
  return true;
}

/** 文档路径词形 → designdoc 路由（索引精确/basename 唯一命中；缺席走已知前缀兜底；无落点=''）。 */
export function designDocRouteFor(path) {
  const p = String(path || '').trim();
  if (!p || /\s/.test(p)) return '';
  const hit = designDocIndex.byPath.get(p) ||
    designDocIndex.byBase.get(p.split('/').pop().replace(/\.md$/i, '').toLowerCase());
  if (hit) return 'designdoc/' + encodeURIComponent(hit.repo) + '/' + encodeURIComponent(hit.path);
  const repo = DESIGN_DOC_PREFIX_REPO[p.split('/')[0]];
  return repo ? 'designdoc/' + repo + '/' + encodeURIComponent(p) : '';
}

/* ---------- ② 锚词形路由与链接化（#359 P1：检索命中的文档行不可点） ---------- */

/** 装配上下文块内锚词形 → 控制台路由（纯函数）：
 *   - Kind/scope/name 三段对象词形 → 对象工作台；
 *   - rule/*、concepts/*、systems/* 等路径词形 → designdoc 路由（索引精确命中优先）；
 *   - 其它（id 名/hash/短词）=无路由（纯文本，不编造跳转）。 */
export function ctxAnchorRoute(token) {
  const s = String(token || '').trim();
  if (!s || /\s/.test(s)) return '';
  if (s.startsWith('#/') || s.startsWith('http://') || s.startsWith('https://')) return '';
  const segs = s.split('/').filter(Boolean);
  if (segs.length >= 3) {
    if (/^[A-Z][A-Za-z0-9]*$/.test(segs[0])) return objRoute(segs[0], segs[1], segs.slice(2).join('/'));
    return designDocRouteFor(s); // 路径词形（systems/**.md 等）→ 设计文档
  }
  if (/^[A-Z][A-Za-z0-9]*$/.test(segs[0])) return ''; // Kind 词形缺 scope/name=不编造
  if (segs.length === 2 && /\.md$/i.test(s)) return designDocRouteFor(s); // rule/rule_eng.md 同族
  return '';
}

/** involved 锚词形（Kind/scope/name）→ 对象工作台路由（不匹配=空串不编造）。 */
export function objRouteFromInvolved(s) {
  const r = String(s || '').trim();
  const m = /^([A-Za-z][A-Za-z0-9]*)\/([^/\s]+)\/([^/\s]+)$/.exec(r);
  return m ? objRoute(m[1], m[2], m[3]) : '';
}

/** 行内锚 token → 可点 chip 或转义纯文本（锚词形无路由=纯文本不冒充可点）。 */
export function ctxAnchorHtml(token) {
  const go = ctxAnchorRoute(token);
  const label = token.endsWith('/') ? token.slice(0, -1) : token;
  return go
    ? chipGo(trunc(label, 64), go, 'llm', true, label)
    : '<span class="chip mute tiny">' + esc(trunc(label, 64)) + '</span>';
}

/** 锚词形 token 正则（行首/标点后起）：三段对象词形 / rule|concepts 路径词形。 */
export const ANCHOR_TOKEN_RE = /(?:^|[\s（(【,，;；:：])([A-Za-z][A-Za-z0-9_]*\/[^\s（）()【】,，;；:：]*\/[^\s（）()【】,，;；:：]+|rule\/[^\s（）()【】,，;；:：]+|concepts\/[^\s（）()【】,，;；:：]+)/;

/** 装配上下文块行 → 行内锚链接化（纯函数，全部转义后拼装）：
 * ① 路径/对象锚词形（rule/*、Kind/scope/name）→ ctxAnchorRoute；
 * ② 注解词形「·<Kind> <name>」（如 ·ConnectorOps connectops-docs）→ 对象工作台
 *    （Kind 须大写开头、name 须含字母数字——标题/中文词形不冒充对象锚）；
 * ③ 都不命中=原样转义文本（裸 id/短词不编造跳转）。 */
export const CTX_ANNOTATION_RE = /·\s*([A-Z][A-Za-z0-9]*)\s+([^\s·—）)，,；;】]+)/;

export function linkifyCtxLine(ln) {
  const s = String(ln || '');
  const m = ANCHOR_TOKEN_RE.exec(s);
  if (m) {
    const token = m[1].replace(/[…。」』】]+$/, '');
    const go = ctxAnchorRoute(token);
    if (go) {
      const i = s.indexOf(token);
      return esc(s.slice(0, i)) + ctxAnchorHtml(token) + linkifyCtxLine(s.slice(i + token.length));
    }
  }
  const a = CTX_ANNOTATION_RE.exec(s);
  if (a && /[A-Za-z0-9]/.test(a[2]) && ctxAnchorRoute(a[1] + '/global/' + a[2])) {
    const i = s.indexOf(a[0]);
    return esc(s.slice(0, i)) + ctxAnchorHtml(a[1] + '/global/' + a[2]) + esc(s.slice(i + a[0].length));
  }
  return esc(s);
}

/** 文本行内锚词形 → 控制台路由 chip（已转义；无路由 token=原样转义文本）。 */
export function linkifyAnchorLine(ln) {
  const s = String(ln || '');
  const m = ANCHOR_TOKEN_RE.exec(s);
  if (!m) return esc(s);
  const token = m[1].replace(/[…。」』】]+$/, '');
  const go = ctxAnchorRoute(token);
  if (!go) return esc(s);
  const i = s.indexOf(token);
  return esc(s.slice(0, i)) + chipGo(trunc(token, 64), go, 'llm', true, token) + esc(s.slice(i + token.length));
}

/** 锚词形行（清单行）→ 链接化行 HTML（行整体路由=整行可点；行内锚=锚 chip 可点；
 * 两者都不命中=转义文本截断展示）。 */
export function anchorRowHtml(ln, idx) {
  const s = String(ln || '').trim();
  if (!s) return '';
  const direct = ctxAnchorRoute(s.replace(/[…。」』】]+$/, ''));
  if (direct) {
    return '<div class="sesslog-anchor-row mono small" data-sesslog-anchor="' + idx + '">' +
      chipGo(trunc(s, 72), direct, 'llm', true, s) + '</div>';
  }
  const m = ANCHOR_TOKEN_RE.exec(s);
  if (m) {
    const token = m[1].replace(/[…。」』】]+$/, '');
    if (ctxAnchorRoute(token)) return '<div class="sesslog-anchor-row mono small" data-sesslog-anchor="' + idx + '">' + linkifyAnchorLine(s) + '</div>';
  }
  return '<div class="sesslog-anchor-row mono small" data-sesslog-anchor="' + idx + '">' + esc(trunc(s, 120)) + '</div>';
}

/* ---------- ① 折叠条渲染（「上下文包」条） ---------- */

/** 装配上下文块正文 → 折叠条 HTML（summary=行数/估算 tokens；内部锚词形行链接化可点——
 * #359 缺陷②同口径覆盖装配块内清单）。 */
export function ctxPackBannerHtml(turn) {
  const lines = String(turn.text || '').split('\n');
  const rows = lines.map(linkifyCtxLine);
  const body = '<div class="sesslog-ctxpack-body mono small">' + rows.join('\n') + '</div>';
  const n = lines.filter((x) => x.trim()).length;
  const summary = tr('上下文包（') + n + tr(' 行 / 约 ') + estimateTokens(turn.text) + tr(' tokens）——展开查看装配明细');
  return '<details class="sesslog-ctxpack" data-sesslog-ctxpack>' +
    '<summary class="small" data-sesslog-ctxpack-summary>' + esc(summary) + '</summary>' + body + '</details>';
}
