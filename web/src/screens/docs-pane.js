/* docs-pane.js —— 文档库左右两栏（2026-12-03 用户裁决）。
 *
 * 用户原话：「类型这个展示说了是在文档清单左边做 list 点击过滤，右边就是文档。这样展示……
 * 这个页面的 title 布局。都有问题。都丑爆了。文档可以默认展示 tag + tag 的框就是背景颜色。
 * 相关度越高就越红。」
 *
 * 于是文档库从「四行 chip 过滤条 + 单列清单」改成**左列表面板 / 右文档面板**：
 *   - 左：类型 list（点击过滤，带在册计数）+ 搜索 + 作用域/分类窄条；
 *   - 右：选中文档正文（markdown）+ 顶部 **tag 热力框**（默认展示，背景色=相关度，越红越相关）。
 *
 * 相关度定义（机读、可解释，不拍脑袋）：
 *   相关度 = 该 tag 在当前过滤结果集里出现的文档数 / 结果集里最热 tag 的文档数（0..1）。
 *   即「在这批文档里这个标签有多具代表性」。等分五档 → 五级热色（灰 → 深红）。
 *
 * 零 DOM、零网络：热力/面板全是纯投影，node 直测走这里；页面接线在 misc.js docsScreen。
 */

import { esc, trunc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { renderMarkdown, splitFrontmatter } from '../render/md.js';
import { metaHeaderHtml, frontMetaOf } from '../render/meta-header.js';

/** 热力档数（0=灰 4=最红）。 */
export const HEAT_LEVELS = 5;

/** 每档背景/前景色（0..4）——越热越红，前景保证对比度。 */
export const HEAT_STYLES = Object.freeze([
  { bg: 'transparent', fg: 'inherit', bd: 'rgba(0,0,0,.12)' },
  { bg: 'rgba(239,107,107,.10)', fg: 'inherit', bd: 'rgba(239,107,107,.28)' },
  { bg: 'rgba(239,107,107,.22)', fg: 'inherit', bd: 'rgba(239,107,107,.42)' },
  { bg: 'rgba(239,107,107,.38)', fg: 'inherit', bd: 'rgba(239,107,107,.60)' },
  { bg: 'rgba(226,64,64,.60)', fg: '#fff', bd: 'rgba(226,64,64,.85)' },
]);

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
    return '<span class="small faint" data-doc-tags-empty>' + esc(tr('（这篇文档没有 tag——相关度无从着色）')) + '</span>';
  }
  const go = !!(opts && opts.go);
  return '<div class="doc-heat" data-doc-tags style="display:flex;gap:6px;flex-wrap:wrap;align-items:center">' +
    list.map((raw) => {
      const tg = String(raw == null ? '' : raw).trim();
      if (!tg) return '';
      const h = map.get(tg) || { count: 0, level: 0 };
      const st = HEAT_STYLES[h.level] || HEAT_STYLES[0];
      const style = 'display:inline-block;padding:2px 8px;border-radius:999px;font-size:12px;' +
        'border:1px solid ' + st.bd + ';background:' + st.bg + ';color:' + st.fg + ';' +
        (go ? 'cursor:pointer;' : '');
      const title = h.count > 0
        ? tr('相关度 ') + Math.round((h.share || 0) * 100) + tr('%（这批文档里 ') + h.count + tr(' 篇带这个 tag）')
        : tr('这批文档里只此一篇带这个 tag');
      const attr = go ? ' class="click" data-doc-tag="' + esc(tg) + '"' : '';
      return '<span' + attr + ' style="' + style + '" title="' + esc(title) + '">#' + esc(tg) + '</span>';
    }).join('') + '</div>';
}

/** 左栏：类型 list（点击过滤，带在册计数）。kind 计数来自当前结果集（不是全库——过滤可解释）。 */
export function kindListHtml(kinds, counts, selected) {
  const list = Array.isArray(kinds) ? kinds : [];
  if (!list.length) {
    return '<div class="small faint" data-doc-kinds-empty>' + esc(tr('这批过滤下没有类型可筛。')) + '</div>';
  }
  const html = list.map((k) => {
    const n = (counts && counts[k]) || 0;
    const on = String(selected || '') === k;
    return '<div class="mini-row" data-doc-kind="' + esc(k) + '"' + (on ? ' data-selected="1"' : '') +
      ' style="cursor:pointer' + (on ? ';font-weight:600' : '') + '">' +
      '<span class="mr-main"><span>' + esc(k) + '</span>' +
      '<div class="mr-sub small faint">' + esc(String(n)) + tr(' 篇') + '</div></span></div>';
  }).join('');
  // #470（优化 04）：「全部类型」行带池总数（各类型计数相加=总数，机械对账）。
  const total = list.reduce((a, k) => a + ((counts && counts[k]) || 0), 0);
  const anyOn = String(selected || '') !== '';
  return '<div data-doc-kinds>' +
    '<div class="mini-row" data-doc-kind="" style="cursor:pointer' + (anyOn ? '' : ';font-weight:600') + '">' +
    '<span class="mr-main"><span>' + esc(tr('全部类型')) + '</span>' +
    '<div class="mr-sub small faint">' + esc(String(total)) + tr(' 篇') + '</div></span></div>' +
    html + '</div>';
}

/** 右栏：一篇文档（标题行 + tag 热力框 + markdown 正文）。content 缺席=诚实空态。 */
export function docPaneHtml(row, content, heat, opts) {
  if (!row) {
    return '<div class="small faint" data-doc-pane-empty>' +
      esc(tr('左栏点一篇文档，这里直接看正文（不用再跳一层）。')) + '</div>';
  }
  const kind = String(row.kind || '');
  const scope = String(row.scope || 'global');
  const name = String(row.name || '');
  const tags = (opts && Array.isArray(opts.tags)) ? opts.tags : [];
  const imp = opts && opts.importance != null ? opts.importance : null;
  const raw = String(content == null ? '' : content);
  // #378 属性区分离（rule_ctx.md 实证：frontmatter 平铺混进正文）：frontmatter 不进正文流——
  // 属性卡（公用 meta-header 组件，与 designdoc/edit 屏同形）在上，正文区从一级标题开始。
  const { fm, body } = splitFrontmatter(raw);
  const meta = frontMetaOf(raw, kind, scope, name);
  const head = '<div data-doc-pane="' + esc(kind + '/' + scope + '/' + name) + '">' +
    '<div class="card-h" style="display:flex;gap:8px;align-items:baseline;flex-wrap:wrap">' +
    '<span class="h-title">' + esc(name) + '</span>' +
    '<span class="small faint mono">' + esc(kind + '/' + scope) + ' · rv ' + esc(String(row.rv != null ? row.rv : '—')) + '</span>' +
    (imp != null ? '<span class="chip ' + (Number(imp) >= 80 ? 'acc' : 'mute') + ' tiny">I:' + esc(String(imp)) + '</span>' : '') +
    '</div>' +
    (fm.trim()
      ? '<div class="doc-pane-meta" data-doc-pane-meta style="padding:8px 14px 0">' +
        metaHeaderHtml(meta, { rv: row.rv != null ? row.rv : null }) + '</div>'
      : '');
  const tagsBlock = '<div style="padding:0 14px 8px">' + tagHeatHtml(tags, heat, opts) + '</div>';
  // #378 长文锚点目录：正文标题数 ≥3 才出（短文零噪声）；渲染后逐标题注入 id 锚（scrollIntoView 跳转）。
  const headings = headingsOf(body);
  const toc = tocHtml(headings);
  const bodyBlock = body.trim()
    ? toc +
      '<div class="chat-md doc-pane-body" data-doc-pane-body data-md-render="1" style="padding:0 14px 14px">' +
      injectHeadingAnchors(renderMarkdown(body), headings) + '</div>'
    : '<div class="small faint" data-doc-pane-nobody style="padding:0 14px 14px">' +
      esc(tr('正文尚未读到（现读中或该对象没有正文）——这不是空文档，别当成已删除。')) + '</div>';
  return head + tagsBlock + bodyBlock + '</div>';
}

/** 右栏骨架（现读中）：先占位再注水，避免整屏跳动。 */
export function docPaneLoadingHtml(name) {
  return '<div class="small faint" data-doc-pane-loading>' + esc(tr('正在读 ') + String(name || '') + tr(' 的正文…')) + '</div>';
}

/* ---------- #378 属性区/正文分区 + 长文可读性（rule_ctx.md 实证同族修） ----------
 * docPaneHtml 出结构锚（data-doc-pane-body 内含 data-md-render 正文区 + data-doc-pane-meta 属性区），
 * CSS 只对正文区约束高度（属性卡不卷动、恒在场）；h1..h6 → data-h 锚点生成共用 helper（导出复用）。 */

/** 正文标题词形（h1..h6 markdown 行——跳过围栏代码块内的 #）。 */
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
    return '<div class="doc-toc-l' + (h.level <= 2 ? '' : ' sub') + '" data-toc-go="' + esc(id) +
      '" style="cursor:pointer' + (h.level > 2 ? ';padding-left:16px' : '') + '">' + esc(trunc(String(h.text), 48)) + '</div>';
  }).join('');
  return '<details class="doc-toc" data-doc-toc style="margin:0 14px 10px">' +
    '<summary>' + esc(tr('目录（') + list.length + tr(' 节）')) + '</summary>' +
    '<div class="doc-toc-list" style="margin-top:6px;display:flex;flex-direction:column;gap:2px">' + items + '</div></details>';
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
