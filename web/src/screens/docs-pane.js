import { esc, trunc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { tagRoute } from '../render/chips.js';

/** 热力档数（0=灰 4=最红）。 */
export const HEAT_LEVELS = 5;
const heatIndex = n => Number.isInteger(n) && n >= 0 && n < HEAT_LEVELS ? n : 0;

/**
 * tag 热力表：在当前结果集里统计每个 tag 命中的文档数，归一到 0..1。
 * @param rows 过滤后的文档行（含 kind/scope/name）
 * @param tagsOf (row) => string[]
 * @returns {Map<string,{count:number, share:number, level:number}>} 按 count 降序无关（Map 保插入序）
 */
export function tagHeatOf(rows, tagsOf) {
  const list = Array.isArray(rows) ? rows : [];
  const count = new Map();
  for (const r of list) {
    let tags = [];
    try { tags = tagsOf ? tagsOf(r) : []; } catch { tags = []; }
    const seen = new Set();
    for (const raw of Array.isArray(tags) ? tags : []) {
      const tg = String(raw == null ? '' : raw).trim();
      if (!tg || seen.has(tg)) continue; // 同一文档内重复 tag 只计一次
      seen.add(tg);
      count.set(tg, (count.get(tg) || 0) + 1);
    }
  }
  const max = Math.max(0, ...Array.from(count.values()));
  const out = new Map();
  for (const [tg, n] of count) {
    const share = max > 0 ? n / max : 0;
    out.set(tg, { count: n, share, level: heatLevelOf(share) });
  }
  return out;
}

/** share(0..1) → 热力档 0..4（等分；share=0 恒 0 档=不热）。 */
export function heatLevelOf(share) {
  const s = Number(share);
  if (!Number.isFinite(s) || s <= 0) return 0;
  const lv = Math.min(HEAT_LEVELS - 1, Math.ceil(s * (HEAT_LEVELS - 1)));
  return lv < 0 ? 0 : lv;
}

/** tag 热力框 HTML（默认展示；颜色=相关度；title 里给「命中 N 篇」让人知道为什么红）。 */
export function tagHeatHtml(tags, heat, opts) {
  const list = Array.isArray(tags) ? tags : [];
  const map = heat instanceof Map ? heat : new Map();
  if (!list.length) {
    return '<span class="small faint" data-doc-tags-empty>' + esc(tr('未标注标签')) + '</span>';
  }
  const go = !!(opts && opts.go);
  return '<div class="doc-heat d-flex gap-2 flex-wrap align-items-center" data-doc-tags >' +
    list.map((raw) => {
      const tg = String(raw == null ? '' : raw).trim();
      if (!tg) return '';
      const h = map.get(tg) || { count: 0, level: 0 };
      const title = h.count > 0
        ? tr('相关度 ') + Math.round((h.share || 0) * 100) + tr('%（这批文档里 ') + h.count + tr(' 篇带这个 tag）')
        : tr('这批文档里只此一篇带这个 tag');
      const label = '#' + esc(tg);
      const attrs = ' data-heat="' + heatIndex(h.level) + '" title="' + esc(title) + '"';
      return go ? '<a class="click" data-doc-tag="' + esc(tg) + '" href="#/' + esc(tagRoute(tg)) + '"' + attrs + '>' + label + '</a>'
        : '<span' + attrs + '>' + label + '</span>';
    }).join('') + '</div>';
}

/** 正文标题形态（h1..h6 markdown 行——跳过围栏代码块内的 #）。 */
const HEADING_RE = /^(#{1,6})\s+(.+?)\s*$/;

/** 正文标题清单（纯函数）：level 1..6 + 文本；围栏内 # 行不算标题。 */
export function headingsOf(body) {
  const out = [];
  let fenced = false;
  for (const line of String(body == null ? '' : body).split('\n')) {
    if (/^\s*```/.test(line)) { fenced = !fenced; continue; }
    if (fenced) continue;
    const m = HEADING_RE.exec(line);
    if (m) out.push({ level: m[1].length, text: m[2] });
  }
  return out;
}

/** 生成锚 id（纯函数）：正文标题 → 目录锚（同一 used 集内唯一——重名标题自动 -2/-3）。 */
export function headingAnchorId(text, used) {
  const set = used instanceof Set ? used : new Set();
  const base = String(text || '').trim().toLowerCase()
    .replace(/[^\p{L}\p{N}\s-]/gu, '')
    .replace(/\s+/g, '-') || 'section';
  let id = base;
  let n = 2;
  while (set.has(id)) { id = base + '-' + n; n += 1; }
  set.add(id);
  return id;
}

/** 锚点目录 HTML（纯函数）：正文标题 ≥3 条才出（短文零噪声）；分级缩进，可点跳转。 */
export function tocHtml(headings) {
  const list = Array.isArray(headings) ? headings.filter((h) => h && h.text) : [];
  if (list.length < 3) return '';
  const used = new Set();
  const items = list.map((h) => {
    const id = headingAnchorId(h.text, used);
    return '<button type="button" class="doc-toc-l' + (h.level <= 2 ? '' : ' sub') + '" data-toc-go="' + esc(id) +
      '" class="clickable' + (h.level > 2 ? ' kit-pl-16' : '') + '">' + esc(trunc(String(h.text), 48)) + '</button>';
  }).join('');
  return '<details class="doc-toc kx-margin-0-14px-10px" data-doc-toc >' +
    '<summary>' + esc(tr('目录（') + list.length + tr(' 节）')) + '</summary>' +
    '<div class="doc-toc-list kx-margin-top-6px kx-display-flex kx-flex-direction-column kx-gap-2px">' + items + '</div></details>';
}

/** 正文 markdown 渲染后的 HTML → 逐标题注入 id 锚（#378：目录项与正文锚一一对应）。
 * 对**渲染产物**后处理（不在 markdown 源里裸插 HTML——两条渲染管线都会转义/剥离
 * data-* 属性：minimalRender 全 esc、DOMPurify ALLOW_DATA_ATTR=false）。标题在渲染产物里
 * 按文档序出现，与 headingsOf(body) 同序同数，逐个配 id（重名标题自动 -2/-3 去重）。 */
export function injectHeadingAnchors(html, headings) {
  const list = Array.isArray(headings) ? headings : [];
  if (!list.length) return String(html == null ? '' : html);
  const used = new Set();
  const ids = list.map((h) => headingAnchorId(h && h.text, used));
  let i = 0;
  return String(html == null ? '' : html).replace(/<h([1-6])((?:\s[^>]*)?)>/g, (m, lv, attrs) => {
    if (i >= ids.length) return m;
    return '<h' + lv + attrs + ' id="' + esc(ids[i++]) + '">';
  });
}

/** 目录 + 正文锚的跳转接线（浏览器侧；无 DOM=安全 no-op）。 */
export function bindDocPaneToc(root) {
  if (!root || typeof root.querySelectorAll !== 'function') return;
  root.querySelectorAll('[data-toc-go]').forEach((n) => {
    n.addEventListener('click', () => {
      const id = n.getAttribute('data-toc-go') || '';
      const target = root.querySelector('[id="' + id.replace(/"/g, '\\"') + '"]');
      if (target && typeof target.scrollIntoView === 'function') target.scrollIntoView({ block: 'start' });
    });
  });
}
