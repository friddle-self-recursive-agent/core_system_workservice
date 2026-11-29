/* i18n-en.js —— EN 词典装载器（#36 JSON 迁移，2026-11-29：词典本体在 ./locales/en.json——
 * 词典是数据不是逻辑，JSON 单源可同时被前端 bundle、测试与后端 internal/i18n 对照校验消费；
 * P 侧 core_system 为 pin 快照（chore(pin) 提交机制统一刷新），不在本仓双写）。
 * 维护纪律：屏内新增 t('中文') 后在 en.json 补一条；en.json 只维护已翻条目——缺译回退中文键
 * 本身（i18n.js 既有语义，诚实降级不冒充翻译）；历史同形条目（品牌词 Fio、中文、EN、kinds 等
 * 11 条）已不入 JSON——回退键本身=同形显示。#60：品牌词 Fio 不翻译，唯一源见 ./brand.js。 */

import enDict from './locales/en.json' with { type: 'json' };

/** 词典条目数组（i18n.js 既有消费形态不变——键=中文源词形，值=英文词形）。 */
export const enEntries = Object.entries(enDict);

/* ==================== #100 分行律（R-UX-12 / R-ENG-11）web 侧机械 splitter ====================
 * 置于本文件末尾（文件互斥：#100 的 web 源码面只授权 i18n-en.js 尾部 + en.json 尾部），
 * 与 internal/approvaldiff/w7lines_split.go 同一套确定性规则，零 import、零 DOM、纯函数：
 *   - 一项一行：行内枚举序号（1. / （1） / ①）、分号（；;）、顿号多项、引用串
 *     （" / " 分隔的 sha / URL 编码键 / repo#n / 路由）拆行；
 *   - 分类分段：原文空行保留；长度兜底：>120 rune 在句读/空格续行；
 *   - 幂等：已分行文本再跑一次零翻转；空串/单事项零翻转。
 * resultNoteHtml 是渲染原语（逐行 div + pre-wrap + XSS 转义 + 墙文本「建议分行」提示），
 * 供结果注记等 LLM 文本屏调用；trFn 由调用方注入（这里不 import i18n.js——避免环）。
 * 本段只搬行不删词；引用在句内时只分行、不伪造可点链接（路由 chip 属 screens 层）。 */

const W7_MAX_LINE_RUNES = 120;
const W7_ENUM_RE = /(?:\d{1,2}[.)、]|[（(]\d{1,2}[）)]|[①②③④⑤⑥⑦⑧⑨⑩])/g;
const W7_REF_RE = /[0-9a-fA-F]{7,40}|[A-Za-z][A-Za-z0-9_.-]*%2F[A-Za-z0-9_.%+-]+|#\/task\/[A-Za-z0-9_.%+-]+|[A-Za-z][A-Za-z0-9_.-]*\/[A-Za-z0-9_.-]+#[0-9]+|https?:\/\/[^ ]+|\/v1\/[A-Za-z0-9_\/-]+/g;

function w7Norm(raw) { return String(raw == null ? '' : raw).replace(/\r\n?/g, '\n'); }
function w7TrimItems(parts) {
  const out = parts.map((p) => String(p).trim()).filter(Boolean);
  return out.length ? out : [''];
}
function w7Refs(s) { return [...String(s).matchAll(W7_REF_RE)]; }
function w7Esc(s) {
  return String(s == null ? '' : s)
    .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
}
function w7SplitSemi(s) { return s.includes('；') || s.includes(';') ? w7TrimItems(s.split(/[；;]/)) : [s]; }
function w7EnumCuts(s) {
  const cuts = [];
  for (const m of s.matchAll(W7_ENUM_RE)) {
    if (m.index === 0) continue;
    const prev = [...s.slice(0, m.index)].pop() || '';
    if (' \t；;。，,:：（( '.includes(prev)) cuts.push(m.index);
  }
  return cuts;
}
function w7SplitEnum(s) {
  const cuts = w7EnumCuts(s);
  if (!cuts.length) return [s];
  const parts = [s.slice(0, cuts[0])];
  cuts.forEach((cut, i) => parts.push(s.slice(cut, i + 1 < cuts.length ? cuts[i + 1] : s.length)));
  return w7TrimItems(parts);
}
function w7ParenBody(s, sep) {
  let body = s, prefix = '', suffix = '';
  const open = s.search(/[（(]/);
  const close = Math.max(s.lastIndexOf('）'), s.lastIndexOf(')'));
  if (open >= 0 && close > open && s.slice(open, close).includes(sep)) {
    prefix = s.slice(0, open).trim();
    suffix = s.slice(close + 1).trim();
    body = s.slice(open + 1, close);
  }
  return { body, prefix, suffix };
}
function w7SplitDunhao(s) {
  if (!s.includes('、')) return [s];
  const n = s.split('、').length - 1;
  const labeled = /[=:：]/.test(s) || w7Refs(s).length > 0;
  if (n < 3 && !labeled) return [s];
  const { body, prefix, suffix } = w7ParenBody(s, '、');
  const out = [];
  if (prefix) out.push(prefix);
  out.push(...w7TrimItems(body.split('、')));
  if (suffix) out.push(suffix);
  return out;
}
function w7SplitRefRun(s) {
  if (w7Refs(s).length < 2 || !s.includes(' / ')) return [s];
  const { body, prefix, suffix } = w7ParenBody(s, ' / ');
  const out = [];
  if (prefix) out.push(prefix);
  out.push(...w7TrimItems(body.split(' / ')));
  if (suffix) out.push(suffix);
  return out;
}
function w7SplitLong(s) {
  const chars = [...s];
  if (chars.length <= W7_MAX_LINE_RUNES) return [s];
  const out = [];
  let buf = '', n = 0;
  for (const ch of chars) {
    buf += ch;
    n++;
    if ('。！？，,'.includes(ch) && n >= 40) { out.push(buf.trim()); buf = ''; n = 0; }
    else if (n >= W7_MAX_LINE_RUNES && ' ，,'.includes(ch)) { out.push(buf.trim()); buf = ''; n = 0; }
  }
  if (buf.trim()) out.push(buf.trim());
  return w7TrimItems(out);
}

/** 一段墙 → 一项一行文本（\n 连接；幂等、空/单事项零翻转）。 */
export function w7SplitLines(raw) {
  const text = w7Norm(raw);
  if (!text.trim()) return '';
  const out = [];
  for (const para of text.split('\n')) {
    if (!para.trim()) {
      if (out.length && out[out.length - 1] !== '') out.push('');
      continue;
    }
    let items = [para.trim()];
    for (const stage of [w7SplitSemi, w7SplitEnum, w7SplitDunhao, w7SplitRefRun, w7SplitLong]) {
      const next = [];
      for (const item of items) next.push(...stage(item));
      items = next;
    }
    out.push(...items);
  }
  while (out.length && out[out.length - 1] === '') out.pop();
  return out.join('\n');
}

/** 机械判定「一段墙」（与 Go NeedsLineSplit 同口径），供 UI「建议分行」提示/lint。 */
export function w7NeedsLineSplit(raw) {
  return w7Norm(raw).split('\n').some((line) =>
    (line.split('；').length - 1) + (line.split(';').length - 1) >= 2 ||
    w7EnumCuts(line).length > 0 ||
    line.split('、').length - 1 >= 2 ||
    [...line].length > W7_MAX_LINE_RUNES ||
    (w7Refs(line).length >= 2 && line.includes(' / ')));
}

/** 结果注记渲染原语：逐行 div + pre-wrap；原文 XSS 转义；墙文本给「建议分行」提示。
 *  trFn 可选（签名同 t()）：调用方传 i18n 的 t 即可切换语言；缺席=中文源词形。 */
export function w7ResultNoteHtml(raw, trFn) {
  const tr = trFn || ((k) => k);
  const text = w7SplitLines(raw);
  if (!text) return '';
  const lines = text.split('\n').map((line) => '<div class="w7-line">' + w7Esc(line) + '</div>').join('');
  const hint = w7NeedsLineSplit(raw)
    ? '<div class="small faint">' + w7Esc(tr('建议分行')) + '：' + w7Esc(tr('一项一行')) + '</div>'
    : '';
  return '<div class="small w7-result-note" style="white-space:pre-wrap;word-break:break-word">' + lines + hint + '</div>';
}
