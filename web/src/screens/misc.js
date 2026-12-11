/* misc.js —— 薄屏集合：系统树 / 文档库 / 设计文档 / 连接层 / 提案 / 系统详情。
 * 每屏职责单一但同族薄实现（合并一文件以少一份间接——总行数远低于 800 红线）。
 * 数据面：树/文档/连接/提案=快照聚合（store）；设计文档=GET /v1/design-docs 现读
 * （HEAD 权威零缓存——缺席=诚实降级）。展开态/过滤态=视图态（内存态，非业务状态）。 */

import { esc, trunc, relAge, fmtAbs } from '../core/format.js';
import { chip, chipGo, safeLink, kv, emptyBox, screenHead, kindBadge, objRoute, docRoute, involvedRoute, syncBadge, tagRoute } from '../render/chips.js';
import { renderMarkdown, rawDisclosure, splitFrontmatter } from '../render/md.js';
import { paintMetaHeader } from '../render/meta-header.js';
import { frontmatterTags, tagsOfRef, loadContextIndexDocs, cachedIndexTagsOf, hasCachedIndex,
  schemeCategories, filterByCategory, categoryOfRef, categoryCounts, isRuntimeKind, loadSchemeProjection } from './tags.js';
import { serviceOfDoc, schemeCatsOfCtx, openDocCreateModal, openDocDeleteModal, docCrudMsg } from './objects.js';
import { t as tr } from '../core/i18n.js';
import { humanWord } from '../core/human-words.js';
import { landingAnchorOf } from '../core/trace.js';
import { seedSharedScope, setSharedScope, SCOPE_ALL } from '../core/scope-state.js';
/* 2026-12-03 用户裁决：文档库=左类型 list / 中清单 / 右正文；节 tag 热力框（越红越相关）。 */
import { tagHeatOf, kindListHtml, docPaneHtml, docPaneLoadingHtml, bindDocPaneToc } from './docs-pane.js';
import { docsViewTabsHtml, docsWorkflowRows, docsWorkflowListHtml } from './docs-workflows.js';
import { isRawSessionLogObject } from './session-log-view.js';

/* ---------- 视图态 ---------- */
// #161 系统树重做：tab 行 scope（与 #156 objlist 同源共享态）+ 全树即时搜索 + kind 列表分页。
const treeView = { scope: undefined, q: '', kind: '', page: 1 };
let treeSchemeFetched = false;      // GET /v1/scheme 投影现读一次（失败=仅快照投影）
let treeSchemeProjection = null;    // 现读到的 scheme 投影（分类口径 #109）
// scope=undefined 未播种（首渲染取当前 core scope）；''=该维度 all；category 默认 design（运行时默认不展示，#75 口径）
const docFilter = { kind: '', q: '', tag: '', routeTag: '', scope: undefined, system: '', category: 'design', view: 'docs' };

/* #312 工作流维缓存：/v1/workflows 现读结果（模块级——切 tab 不重打 API；重读按钮可刷）。
 * undefined=未现读过；null=现读失败（诚实空态）；数组=行投影 docsWorkflowRows。 */
let docsWfCache;
const propOpen = new Set();      // 提案卡已展开集合（按 name 索引——内存视图态）
const dd = { tree: null, sel: null, cache: new Map() }; // designdoc 工作台态（HEAD 现读——cache 仅防抖同屏重绘）
/* 文档库右栏态：sel=「kind/scope/name」；content=正文缓存（选中即现读一次，切换不重复打接口）。 */
const docPane = { sel: '', content: new Map() };

/* ---------- 系统树落点：对象 → 设计仓文档「显式映射」（#73） ----------
 * 旧实现把 ServiceDesc 硬编码成 core_design/goal.md + repoOfScope 词形猜仓，sqlite 在册
 * 对象与设计仓 .md 各自在册却无 key 关联。现改为读后端权威映射 GET /v1/docmap
 * （scheme docTypes + 设计仓文档索引派生，见 apiserver/docmap.go）；缺映射=诚实「未关联
 * 设计文档」空态，绝不回退 goal.md。 */
let treeDocMap = Object.create(null);   // { 'Kind|scope|name': {repo, path} }——服务端投影，前端不自建
let treeDocMapFetched = false;          // 单次现读（展开树/重进不重复拉取）

// 通用文档名（scheme docType 词形投影：goal/desc/rule…）——它们是文档类型载体，不是对象落点。
const DOCMAP_GENERIC_NAMES = new Set(['readme', 'index', 'overview', 'goal', 'desc', 'rule', 'metrics', 'auth', 'memory']);

/** 设计仓文档索引 + 在册对象 → 显式映射（后端未接线时的同源降级派生，非硬编码落点）。
 * 算法与 apiserver/docmap.go docMapCandidateFiles/BuildDocMap 同口径：basename 匹配 +
 * impl/ 优先 + 短路径优先 + 歧义不猜。纯函数无 DOM，供 node 单测直测。 */
export function docMapFromDesignDocs(docs, objs, genericNames) {
  const generic = genericNames || DOCMAP_GENERIC_NAMES;
  const byName = new Map();
  for (const f of (Array.isArray(docs) ? docs : [])) {
    const repo = String((f && f.repo) || '');
    const path = String((f && f.path) || '');
    if (!/\.md$/i.test(path)) continue;
    const base = path.split('/').pop().replace(/\.md$/i, '').toLowerCase();
    if (!base || generic.has(base)) continue;
    if (!byName.has(base)) byName.set(base, []);
    byName.get(base).push({ repo, path });
  }
  const rank = (x) => ({ impl: /(^|\/)impl\//i.test('/' + x.path), len: x.path.length });
  for (const list of byName.values()) {
    list.sort((a, b) => {
      const ra = rank(a), rb = rank(b);
      if (ra.impl !== rb.impl) return ra.impl ? -1 : 1;
      if (ra.len !== rb.len) return ra.len - rb.len;
      if (a.repo !== b.repo) return a.repo < b.repo ? -1 : 1;
      return a.path < b.path ? -1 : 1;
    });
  }
  const out = Object.create(null);
  for (const o of (Array.isArray(objs) ? objs : [])) {
    if (!o || o.kind !== 'ServiceDesc' || !o.name) continue;
    const list = byName.get(String(o.name).toLowerCase());
    if (!list || !list.length) continue;
    if (list.length > 1 && rank(list[0]).impl === rank(list[1]).impl &&
        list[0].path.length === list[1].path.length) continue; // 歧义=不猜，诚实未登记
    const scope = String(o.scope || 'global');
    out['ServiceDesc|' + scope + '|' + o.name] = { repo: list[0].repo, path: list[0].path };
  }
  return out;
}

/** 树行落点：ServiceDesc 优先读显式映射；无映射=空串（诚实空态，不跳 goal.md）；
 * 其余 kind 保持 objRoute。第二参供单测注入映射（纯函数无 DOM）。 */
export function treeLandingRoute(o, docMapOverride) {
  if (o && o.kind === 'ServiceDesc' && o.name) {
    const m = docMapOverride || treeDocMap;
    const ref = (m && m['ServiceDesc|' + String(o.scope || 'global') + '|' + o.name]) ||
                (m && m['ServiceDesc|global|' + o.name]);
    if (ref && ref.repo && ref.path) {
      return 'designdoc/' + encodeURIComponent(ref.repo) + '/' + encodeURIComponent(ref.path);
    }
    return ''; // 未登记：调用方渲染「未关联设计文档」空态，绝不回退 goal.md
  }
  return objRoute(o.kind, o.scope, o.name);
}

/* ---------- 系统树（#/tree） ---------- */

/** #75 系统树分类过滤（纯函数，scheme docTypes.category 投影驱动、前端零硬编码名单）。
 * selected 缺省 ['design']：运行时文档默认剔除；显式含 runtime 才出现。
 * 无分类/投影缺席的 kind 按 design 保守默认可见（filterByCategory 同口径）。 */
export function treeCategoryModel(objs, cats, selected) {
  const all = Array.isArray(objs) ? objs : [];
  const shown = filterByCategory(all, cats, selected == null ? ['design'] : selected);
  const hidden = all.filter((o) => shown.indexOf(o) < 0);
  const kinds = Array.from(new Set(shown.map((o) => o.kind))).sort();
  const scopeMap = {};
  shown.forEach((o) => {
    const k = (scopeMap[o.kind] = scopeMap[o.kind] || {});
    (k[o.scope] = k[o.scope] || []).push(o);
  });
  return { all, shown, hidden, kinds, scopeMap };
}

/** 分类开关 HTML（纯函数）：设计默认勾选、运行时默认不勾，可一键「显示运行时文档」。
 * #125：投影缺席只留一行 chip + ⓘ 说明层（长句收进弹层，不占整行）。 */
export function treeCatBarHtml(selected, haveCats) {
  const cats = selected == null ? ['design'] : selected;
  const btn = (c, label) => {
    const on = cats.includes(c);
    return '<button type="button" class="btn ' + (on ? 'btn-primary' : 'btn-ghost') + ' sm" data-tree-cat="' + c +
      '" aria-pressed="' + on + '">' + esc(label) + '</button>';
  };
  const note = haveCats ? '' : '<span class="tree-proj-note">' + chip(tr('分类说明暂未读到'), 'warn') +
    '<details class="tree-info"><summary aria-label="' + esc(tr('为什么')) + '">ⓘ</summary>' +
    '<div class="tree-info-pop">' + esc(tr('分类信息未读到（分类说明暂未读到），无法默认隐藏运行时文档；不会按文件名猜分类。')) + '</div></details></span>';
  return '<div class="tree-cat-bar" style="display:flex;gap:8px;align-items:center;margin-bottom:10px;flex-wrap:wrap">' +
    '<span class="small faint">' + esc(tr('分类')) + '</span>' +
    btn('design', tr('设计')) +
    btn('runtime', cats.includes('runtime') ? tr('隐藏运行时文档') : tr('显示运行时文档')) + note + '</div>';
}

/** #125 大组默认折叠（>20 叶）、组内关键词过滤、计数 chip 过滤——纯逻辑，node 直测。 */
export const TREE_FOLD_THRESHOLD = 20;
export function treeFoldDefault(n) { return Number(n) > TREE_FOLD_THRESHOLD; }
export function treeLeavesOf(items, q) {
  const key = String(q == null ? '' : q).trim().toLowerCase();
  const all = Array.isArray(items) ? items : [];
  if (!key) return all;
  return all.filter((o) => String((o && (o.name || o.title)) || '').toLowerCase().includes(key));
}
export function treeFilterKinds(kinds, selected) {
  const list = Array.isArray(kinds) ? kinds : [];
  return selected && list.includes(selected) ? list.filter((k) => k === selected) : list;
}

/* ---------- #161 系统树重做（#156 双栏组件语言 / #109 分类口径 / #143 密度） ---------- */

/** 每页行数：运行时大组（DocumentDiff 311）折叠 + 分页，绝不撑爆页面。 */
export const TREE_PAGE_SIZE = 20;

/** 缺省视图态（纯函数，node 直测）：scope=undefined 首渲染按 #109 默认 core 播种；
 * q=空、kind=空（全部）、page=1。搜索/切 scope/选 kind 均归页 1。 */
export function treeStateDefaults() {
  return { scope: undefined, q: '', kind: '', page: 1 };
}

/** 一句人话摘要投影（纯函数）：对象自身 spec.title/summary/description 优先，
 * 缺席读缓存正文 frontmatter；全缺席=空串（诚实无摘要，不编造）。 */
export function treeSummaryOf(o, cached) {
  const raw = (o && o.raw && typeof o.raw === 'object') ? o.raw : (o || {});
  const spec = (raw.spec && typeof raw.spec === 'object') ? raw.spec : {};
  const pick = (x) => (typeof x === 'string' && x.trim() ? x.trim() : '');
  const text = [spec.title, spec.summary, spec.description, raw.title, raw.summary,
    o && o.title, o && o.summary, o && o.description].map(pick).find(Boolean) || '';
  if (text) return text;
  const src = typeof cached === 'string' ? cached : (cached && typeof cached.content === 'string' ? cached.content : '');
  const fm = /^---\s*\r?\n([\s\S]*?)\r?\n---/.exec(src);
  if (!fm) return '';
  for (const key of ['title', 'summary', 'description']) {
    const hit = new RegExp('^' + key + ':\\s*(.+?)\\s*$', 'm').exec(fm[1]);
    if (hit) return pick(hit[1].replace(/^["']|["']$/g, ''));
  }
  return '';
}

/** 搜索命中字段（纯函数）：名称/kind/scope/摘要，大小写不敏感；空格串=不过滤。 */
export function treeMatches(o, q, summary) {
  const key = String(q == null ? '' : q).trim().toLowerCase();
  if (!key) return true;
  const hay = [o && o.name, o && o.kind, (o && o.scope) || 'global', summary]
    .map((x) => String(x == null ? '' : x).toLowerCase()).join(' ');
  return hay.includes(key);
}

/** 命中高亮（纯函数）：转义后包 <mark class="tree-hit">；无关键词=仅转义。 */
export function treeHighlight(text, q) {
  const s = String(text == null ? '' : text);
  const key = String(q == null ? '' : q).trim();
  if (!key) return esc(s);
  const low = s.toLowerCase(), kl = key.toLowerCase();
  let out = '', from = 0, at;
  while ((at = low.indexOf(kl, from)) >= 0) {
    out += esc(s.slice(from, at)) + '<mark class="tree-hit">' + esc(s.slice(at, at + key.length)) + '</mark>';
    from = at + key.length;
  }
  return out + esc(s.slice(from));
}

/** 权限内全树模型（纯函数）：scope + 全局 q 后按 kind 计数；运行时默认折叠（不进所有行），
 * 选中 kind 才展开；显式搜索时全树命中（含运行时）都进列表——否则搜到 DocumentDiff 只在
 * kind 栏显示计数、右侧却空态，「查是啥」入口断头；分页封顶 TREE_PAGE_SIZE。
 * cats 走 #109 scheme 投影，零硬编码名单。 */
export function treeModel(objs, filter, cats, cachedOf) {
  const f = filter || {};
  const scope = f.scope == null || f.scope === undefined ? SCOPE_ALL : String(f.scope);
  const q = String(f.q || '').trim();
  const all = Array.isArray(objs) ? objs : [];
  const scopes = Array.from(new Set(all.map((o) => String((o && o.scope) || 'global')))).sort();
  const scoped = scope ? all.filter((o) => String((o && o.scope) || 'global') === scope) : all;
  const matched = scoped.map((o) => ({
    o,
    summary: treeSummaryOf(o, typeof cachedOf === 'function' ? cachedOf(o) : null),
  })).filter((x) => treeMatches(x.o, q, x.summary));
  const counts = new Map();
  matched.forEach((x) => counts.set(x.o.kind, (counts.get(x.o.kind) || 0) + 1));
  const kinds = Array.from(counts.entries())
    .map(([kind, count]) => ({ kind: String(kind), count, runtime: categoryOfRef({ kind }, cats) === 'runtime' }))
    .sort((a, b) => b.count - a.count || a.kind.localeCompare(b.kind));
  const selected = String(f.kind || '');
  // 默认折叠运行时大组（311 不撑页）；但一旦有搜索词，全树命中（含运行时）都要露出——
  // 否则搜「deploy」只命中 DocumentDiff 时 kind 栏有计数、右侧空态，违背「查是啥」入口承诺。
  const rows = selected
    ? matched.filter((x) => x.o.kind === selected)
    : matched.filter((x) => q || categoryOfRef(x.o, cats) !== 'runtime');
  const pages = Math.max(1, Math.ceil(rows.length / TREE_PAGE_SIZE));
  const page = Math.min(Math.max(1, Number(f.page) || 1), pages);
  return {
    all, scopes, scope, q, kind: selected, kinds, matched, rows,
    pageRows: rows.slice((page - 1) * TREE_PAGE_SIZE, page * TREE_PAGE_SIZE),
    page, pages, total: rows.length,
  };
}

/** tab 行（纯函数）：左圆角胶囊 scope 下拉（默认 core/全部），右即时搜索小框。
 * 与 #156 objlist 用同一 scope 投影/共享视图态，零重复筛选卡。 */
export function treeTabsHtml(model, filter) {
  const m = model || {};
  const f = filter || {};
  const cur = m.scope == null ? SCOPE_ALL : String(m.scope);
  const options = [SCOPE_ALL].concat((m.scopes || []).filter((s) => s !== SCOPE_ALL)).map((s) =>
    '<option value="' + esc(s) + '"' + (cur === String(s) ? ' selected' : '') + '>' +
    esc(s === SCOPE_ALL ? tr('全部作用域') : s) + '</option>').join('');
  return '<div class="tree-tabs" data-tree-tabs>' +
    '<span class="small faint tree-tabs-label">' + esc(tr('作用域')) + '</span>' +
    '<select class="inp tree-scope-pill scope-pill" data-tree-scope aria-label="' + esc(tr('作用域')) + '">' + options + '</select>' +
    '<input class="inp tree-search" data-tree-q-all value="' + esc(String(f.q || '')) +
    '" placeholder="' + esc(tr('搜名称 / 关键词')) + '" aria-label="' + esc(tr('搜名称 / 关键词')) + '" />' +
    '<span class="small faint tree-tabs-count">' + esc(String(m.total || 0)) + tr(' 条') + '</span>' +
    '</div>';
}

/** 左栏 kind 列表（纯函数）：kind 徽标 + 计数徽标（311 只显示计数）+ 运行时标签。 */
export function treeKindRailHtml(kinds, current) {
  const items = (Array.isArray(kinds) ? kinds : []).map((k) => {
    const on = String(current || '') === String(k.kind);
    return '<button type="button" class="tree-kind' + (on ? ' on' : '') + (k.runtime ? ' runtime' : '') +
      '" data-tree-kind="' + esc(k.kind) + '" aria-pressed="' + on + '">' +
      kindBadge(k.kind) + '<span class="tree-kind-count mono">' + Number(k.count || 0) + '</span>' +
      (k.runtime ? '<span class="chip warn tiny tree-runtime-tag">' + esc(tr('运行时')) + '</span>' : '') +
      '</button>';
  }).join('');
  return '<aside class="tree-kind-rail" data-tree-kinds>' +
    (items || '<div class="small faint">' + esc(tr('没有匹配的类型')) + '</div>') + '</aside>';
}

/** 对象行（纯函数）：kind 徽标 + 名称 + 一句人话摘要；hover 显示 scope/rv；
 * 点击走既有 data-go 深链（#73 映射保留——无映射的 ServiceDesc 不造假链接）。 */
export function treeRowHtml(item, q, docMap) {
  const o = (item && item.o) || {};
  const summary = (item && item.summary) || '';
  const go = treeLandingRoute(o, docMap);
  const hover = String(o.scope || 'global') + ' · r' + String(o.rv || 0);
  return '<div class="tree-row redo" data-tree-row="' + esc(String(o.name || '')) + '"' +
    (go ? ' data-go="' + esc(go) + '"' : '') + ' title="' + esc(hover) + '">' +
    kindBadge(o.kind) +
    '<span class="tree-row-main"><span class="tree-row-name lk">' + treeHighlight(o.name, q) + '</span>' +
    (summary ? '<span class="tree-row-summary">' + treeHighlight(trunc(summary, 72), q) + '</span>' : '') + '</span>' +
    (o.kind === 'ServiceDesc' && !go
      ? '<span class="chip warn tiny">' + esc(tr('未关联设计文档')) + '</span>' : '') +
    '</div>';
}

/** 分页条（纯函数）：上一页/下一页 + 命中计数；311 条只露出当前页。 */
export function treePagerHtml(model) {
  const m = model || {};
  return '<div class="tree-pager">' +
    '<button type="button" class="btn btn-chip sm" data-tree-page="prev"' + (m.page <= 1 ? ' disabled' : '') + '>' + esc(tr('上一页')) + '</button>' +
    '<button type="button" class="btn btn-chip sm" data-tree-page="next"' + (m.page >= m.pages ? ' disabled' : '') + '>' + esc(tr('下一页')) + '</button>' +
    '<span class="small faint">' + esc(tr('第 ') + m.page + tr(' 页 / ') + m.pages + tr(' 页 · 命中 ') + m.total + tr(' 条')) + '</span>' +
    '</div>';
}

/** 整屏 HTML（纯函数零 DOM）：tab 行 + 左 kind 栏 / 右对象行；去重复标题与功能描述（#143）。 */
export function treeViewHtml(model, filter, docMap) {
  const m = model || {};
  const f = filter || {};
  const rows = (m.pageRows || []).map((x) => treeRowHtml(x, m.q, docMap)).join('') ||
    '<div class="ob-empty">' + esc(f.q ? tr('没有匹配的关键词——换个词试试。') : tr('这一类当前没有对象。')) + '</div>';
  const head = f.kind ? tr('类型：') + f.kind : tr('全部对象');
  return '<div class="view-inner tree-redo">' + treeTabsHtml(m, f) +
    '<div class="tree-two">' + treeKindRailHtml(m.kinds, f.kind) +
    '<section class="tree-rows-pane"><div class="tree-rows-head small faint">' + esc(head) + '</div>' +
    '<div class="tree-rows" data-tree-rows>' + rows + '</div>' + treePagerHtml(m) + '</section></div></div>';
}

/** 连接层健康度归一（纯函数：只认对象自身声明，字段缺席=未知，绝不编造「正常」）。 */
const CONN_OK = new Set(['ok', 'healthy', 'up', 'connected', 'active', 'good', 'normal', 'true']);
const CONN_BAD = new Set(['error', 'failed', 'fail', 'unhealthy', 'down', 'disconnected', 'degraded', 'stale', 'warn', 'warning', 'false']);
export function connectorHealthOf(o) {
  const raw = (o && o.raw && typeof o.raw === 'object') ? o.raw : (o || {});
  const src = raw.status && typeof raw.status === 'object' ? raw.status : raw;
  const st = [src.status, src.health, src.state, raw.status, raw.health, o && o.status, o && o.health]
    .map((x) => String(x == null ? '' : (typeof x === 'object' ? (x.state || x.status || '') : x)).trim().toLowerCase())
    .find(Boolean) || '';
  const state = CONN_BAD.has(st) ? 'bad' : (CONN_OK.has(st) ? 'ok' : 'unknown');
  const at = [src.lastActiveAt, src.lastActivityAt, src.lastSeenAt, src.lastSeen, src.updatedAt,
    raw.lastActiveAt, raw.lastActivityAt, raw.lastSeenAt, raw.lastSeen, raw.updatedAt, o && o.updatedAt]
    .find((x) => x != null && String(x).trim() !== '');
  const last = at ? (relAge(at) || String(at).slice(0, 16)) : '';
  return { state, status: st, last, label: state === 'bad' ? tr('异常') : (state === 'ok' ? tr('正常') : tr('状态未知')) };
}

/** 异常行排前（同态按名字稳定序），正常/未知殿后。 */
export function connectorRowsOf(rows) {
  const rank = { bad: 0, unknown: 1, ok: 2 };
  return (Array.isArray(rows) ? rows : []).slice().sort((a, b) => {
    const d = rank[connectorHealthOf(a).state] - rank[connectorHealthOf(b).state];
    return d || String((a && a.name) || '').localeCompare(String((b && b.name) || ''));
  });
}

/** 连接行 HTML（名字=主入口；「工作台」退 hover ghost；状态点+最后活动只写真数据）。 */
export function connectorRowHtml(o) {
  const route = docRoute(o.kind, o.scope, o.name);
  const h = connectorHealthOf(o);
  return '<div class="mini-row" data-conn-row="' + esc(route) + '">' +
    '<div class="mr-main"><div><span class="conn-dot conn-dot-' + esc(h.state) + '" title="' + esc(h.label) + '"></span>' +
    '<span class="conn-name lk" data-go="' + esc(route) + '">' + esc(o.name) + '</span> ' +
    '<span class="small faint">' + esc(h.label) + (h.last ? ' · ' + esc(tr('最后活动 ')) + esc(h.last) : '') + '</span></div>' +
    '<div class="mr-sub small mono">' + esc(o.scope) + ' · r' + esc(String(o.rv || 0)) + '</div></div>' +
    '<span class="ws-chip conn-ghost">' + chipGo(tr('工作台'), objRoute(o.kind, o.scope, o.name), 'mute', true) + '</span></div>';
}

function treeScreen(el, ctx) {
  // #73：显式映射现读（GET /v1/docmap 权威）；后端未接线=从 design-docs 索引同源派生。
  if (!treeDocMapFetched && ctx && ctx.api && typeof ctx.api.request === 'function') {
    treeDocMapFetched = true;
    ctx.api.request('v1/docmap').then((r) => {
      if (r && r.ok && r.data && r.data.byKey && typeof r.data.byKey === 'object') {
        treeDocMap = r.data.byKey;
      } else if (typeof ctx.api.designDocs === 'function') {
        ctx.api.designDocs().then((dr) => {
          if (!dr || !dr.ok) return;
          const files = Array.isArray(dr.data) ? dr.data
            : (Array.isArray(dr.data && dr.data.docs) ? dr.data.docs : []);
          treeDocMap = docMapFromDesignDocs(files, ctx.store.objects());
        }).catch(() => {});
      }
      if (el.isConnected) treeScreen(el, ctx); // 映射到位重绘落点
    }).catch(() => {});
  }
  // #109/#161 scheme 分类投影现读（GET /v1/scheme；失败=仅快照投影，诚实注脚）。
  if (!treeSchemeFetched && ctx && ctx.api && typeof ctx.api.request === 'function') {
    treeSchemeFetched = true;
    loadSchemeProjection(ctx.api).then((data) => {
      if (data) treeSchemeProjection = data;
      if (el.isConnected) treeScreen(el, ctx);
    }).catch(() => {});
  }
  const get = typeof ctx.store.get === 'function' ? (k) => ctx.store.get(k) : () => null;
  const kinds = typeof ctx.store.kinds === 'function' ? ctx.store.kinds() : null;
  const scheme = Object.assign({}, ctx.schemeProjection || {}, treeSchemeProjection || {});
  const cats = schemeCategories(get('docTypes'), get('scheme'), kinds, scheme);
  const all = ctx.store.objects();
  const facets = docsFacets(all, Object.assign({}, ctx, { schemeProjection: scheme }));
  // 首渲染按 #109 默认 core scope 播种；与 #156 objlist 共用同一共享视图态。
  treeView.scope = seedSharedScope(facets.defaultScope);
  const cachedOf = (o) => (typeof ctx.store.cachedDoc === 'function'
    ? ctx.store.cachedDoc(o.kind, o.scope || 'global', o.name, o.rv) : null);
  const model = treeModel(all, treeView, cats, cachedOf);
  model.scopes = facets.scopes;
  el.innerHTML = treeViewHtml(model, treeView, treeDocMap);

  el.querySelector('[data-tree-scope]')?.addEventListener('change', (ev) => {
    treeView.scope = String(ev.target.value || '');
    setSharedScope(treeView.scope); // #156 同源：切 scope 两屏联动
    treeView.page = 1;
    treeScreen(el, ctx);
  });
  el.querySelector('[data-tree-q-all]')?.addEventListener('input', (ev) => {
    treeView.q = String(ev.target.value || '');
    treeView.page = 1;
    treeScreen(el, ctx);
    const inp = el.querySelector('[data-tree-q-all]');
    if (inp) { inp.focus(); inp.setSelectionRange(inp.value.length, inp.value.length); }
  });
  // 左栏 kind：点一次展开该类型（分页列表），再点回全部；运行时类型同样按需展开。
  el.querySelectorAll('[data-tree-kind]').forEach((b) => b.addEventListener('click', () => {
    const k = String(b.dataset.treeKind || '');
    treeView.kind = treeView.kind === k ? '' : k;
    treeView.page = 1;
    treeScreen(el, ctx);
  }));
  el.querySelectorAll('[data-tree-page]').forEach((b) => b.addEventListener('click', () => {
    const model2 = treeModel(all, treeView, cats, cachedOf);
    treeView.page = Math.min(Math.max(1, b.dataset.treePage === 'next' ? model2.page + 1 : model2.page - 1), model2.pages);
    treeScreen(el, ctx);
  }));
}

/* ---------- 文档库（#/docs 与 #/docs/tag/:tag） ---------- */
// V-19/F-06：文档族 kind 词表保留导出（tags 屏与机读判据消费）；文档库列表已改为在册
// 全量对象枚举（不再按本表白名单过滤——F-06 18 对象失明缺口收口）。
export const DOC_KINDS = ['Goal', 'Rule', 'Runbook', 'DesignDoc', 'DriftReport', 'DocReview', 'BugDoc', 'Agent', 'WorkService'];

/* frontmatter 元数据小解析（tags 列表 + importance 数值）——数据源=docCache 缓存正文
 * （main.js hydrateDocs 预取）；未缓存=返回 null。 */
function fmMeta(content) {
  if (typeof content !== 'string') return null;
  const tags = frontmatterTags(content);
  const head = content.slice(0, 4000);
  const imp = head.match(/^importance:\s*(\d{1,3})\s*$/m);
  const importance = imp ? Number(imp[1]) : null;
  if (!tags.length && importance == null) return null;
  return { tags, importance };
}

/** 某对象三源去重 tags（context/index ∪ ref tags ∪ docCache frontmatter）。 */
function objectTagsOf(ctx, o) {
  const set = new Set();
  cachedIndexTagsOf(o.kind, o.scope || 'global', o.name).forEach((x) => set.add(x));
  tagsOfRef(o).forEach((x) => set.add(x));
  const c = ctx.store.cachedDoc(o.kind, o.scope || 'global', o.name, o.rv);
  if (c) frontmatterTags(c.content).forEach((x) => set.add(x));
  return Array.from(set);
}

/* ---------- 文档库四维过滤（#109：scope → system → 运行时/核心 → kind，纯函数零 DOM） ---------- */

/** 缺省态：scope=undefined 首渲染按「当前 core scope」播种；system=all；category=design；kind=all。
 * 空串 '' 统一作「该维度 all」的内部哨兵（渲染为 all/全部 chip）。 */
export function docsFilterDefaults() {
  // #311 默认视图重设计：category 缺省=''（全部）——过滤是收窄手段不是命中前提；
  // 首屏直接列出全部文档对象（旧缺省 design 让运行时对象全被收窄掉，四维看似全放行仍空）。
  return { kind: '', q: '', tag: '', routeTag: '', scope: undefined, system: '', category: '' };
}

/** scheme 投影名单（scopes/systems）：缺席=空数组，前端零硬编码、绝不靠文件名猜。
 * 来源可为 store 顶层字段 / scheme 顶层或 spec 内字段 / 上层注入 ctx.schemeProjection。 */
function schemeListProjection(ctx, key) {
  const get = (k) => (ctx && ctx.store && typeof ctx.store.get === 'function' ? ctx.store.get(k) : undefined);
  const fromNode = (node) => {
    if (!node || typeof node !== 'object') return [];
    const v = node[key] || (node.spec && node.spec[key]);
    return Array.isArray(v) ? v.map(String) : [];
  };
  const sources = [get(key), get('scheme'), ctx && ctx.schemeProjection];
  for (const s of sources) {
    const list = Array.isArray(s) ? s.map(String) : fromNode(s);
    if (list.length) return list;
  }
  return [];
}

/** 对象显式归属系统集合（ownerRefs / spec.services——缺席=空数组，不按 scope 兜底冒充）。
 * 纯函数：ctx.store.cachedDoc 仅供 ownerRefs 正文现读，缺省=null（零命中诚实降级为无系统）。 */
export function docsSystemOf(o, ctx) {
  const out = new Set();
  if (!o || typeof o !== 'object') return [];
  const raw = (o.raw && typeof o.raw === 'object') ? o.raw : o;
  const spec = (raw.spec && typeof raw.spec === 'object') ? raw.spec : {};
  const meta = (spec.metadata && typeof spec.metadata === 'object') ? spec.metadata
    : ((raw.metadata && typeof raw.metadata === 'object') ? raw.metadata : {});
  const services = spec.services || raw.services || meta.services;
  (Array.isArray(services) ? services : []).forEach((s) => {
    const n = s && typeof s === 'object' ? String(s.name || s.system || '') : String(s || '');
    if (n.trim()) out.add(n.trim());
  });
  const addRef = (r) => {
    let kind = '', name = '';
    if (typeof r === 'string') {
      const p = r.split('/');
      // 三段对象键 <Kind>/<scope>/<name>（scope 可含 /）优先取首段 Kind；其余按末两段取。
      if (p.length >= 3 && /^Service(Desc|Instance)$/.test(p[0])) { kind = p[0]; name = p[p.length - 1]; }
      else { kind = p.length > 1 ? p[p.length - 2] : ''; name = p[p.length - 1]; }
    } else if (r && typeof r === 'object') {
      kind = String(r.kind || '');
      name = String(r.name || '');
    }
    if (/^Service(Desc|Instance)$/.test(kind) && name) out.add(name);
  };
  [].concat(raw.ownerRefs || [], meta.ownerRefs || [], spec.ownerRefs || []).forEach(addRef);
  const cached = ctx && ctx.store && typeof ctx.store.cachedDoc === 'function'
    ? ctx.store.cachedDoc(o.kind, o.scope || 'global', o.name, o.rv) : null;
  if (cached && cached.content) { const n = serviceOfDoc(cached.content); if (n) out.add(n); }
  return Array.from(out).sort();
}

/** 四维投影（纯函数）：scopes/systems 选项 + 默认 scope（当前 core scope，零硬编码）。
 * 选项从全量在册对象取（过滤切换不缩窄选项，与 tags.js filterOptionsOf 同口径）。 */
export function docsFacets(objs, ctx) {
  const list = Array.isArray(objs) ? objs : [];
  const scopes = Array.from(new Set(list.map((o) => String((o && o.scope) || 'global')))).sort();
  const systemSet = new Set();
  list.forEach((o) => docsSystemOf(o, ctx).forEach((s) => systemSet.add(s)));
  schemeListProjection(ctx, 'systems').forEach((s) => systemSet.add(s));
  const systems = Array.from(systemSet).sort();
  // 默认 scope：scheme scopes 投影首个/当前域 scope（须在在册 scopes 内）；view=core/coreScope
  // 显式注入优先。T-UI-01（2026-12-04）：无显式投影=默认 all（''）——旧「首个非 global/builtin
  // 域 scope」降级让 #/docs 打开即被字母序第一个 scope 收窄，看起来 0 篇假象；默认必须全量。
  let defaultScope = '';
  const projected = schemeListProjection(ctx, 'scopes');
  const ctxScope = ctx && (ctx.coreScope || (ctx.view === 'core' ? ctx.scope : ''));
  const prefer = projected.concat(ctxScope ? [ctxScope] : []);
  for (const s of prefer) { if (scopes.indexOf(s) >= 0) { defaultScope = s; break; } }
  return { scopes, systems, defaultScope };
}

/** 四维交叉过滤（纯函数、单一来源）：category → scope → system → kind → q → tag。
 * deps={cats, systemOf, tagsOf} 由调用方注入，node 单测可直测任意维度组合 / 缺省降级 / 空态。 */
export function filterDocs(rows, filter, deps) {
  const f = filter || {};
  const d = deps || {};
  const cats = d.cats;
  const systemOf = typeof d.systemOf === 'function' ? d.systemOf : () => [];
  const tagsOf = typeof d.tagsOf === 'function' ? d.tagsOf : () => [];
  let out = (Array.isArray(rows) ? rows : []).slice();
  // #333 ⑤：SessionLog raw 从文档库分离（统一归「会话」维度），文档库默认过滤掉 raw SessionLog。
  if (!f.includeRawSessionLog) {
    out = out.filter((o) => !isRawSessionLogObject(o));
  }
  if (f.category === 'design' || f.category === 'runtime') {
    out = out.filter((o) => categoryOfRef(o, cats) === f.category);
  }
  if (f.scope) out = out.filter((o) => String((o && o.scope) || 'global') === f.scope);
  if (f.system) out = out.filter((o) => (systemOf(o) || []).indexOf(f.system) >= 0);
  if (f.kind) out = out.filter((o) => (o && o.kind) === f.kind);
  if (f.q) {
    const q = String(f.q).toLowerCase();
    out = out.filter((o) => ((o && o.kind) + '/' + ((o && o.scope) || '') + '/' + ((o && o.name) || '')).toLowerCase().includes(q));
  }
  if (f.tag) {
    const tg = String(f.tag).toLowerCase();
    out = out.filter((o) => (tagsOf(o) || []).some((x) => String(x).toLowerCase().includes(tg)));
  }
  return out;
}

/** 四排过滤器 HTML（纯函数，顺序 scope → system → 运行时/核心 → kind，搜索行殿后）。
 * all 选项值=''；缺省投影（systems 空）只渲染 all 一个 chip，不伪造选项。 */
export function docsFilterBarHtml(facets, filter, kindChips) {
  const fc = facets || {};
  const f = filter || {};
  const row = (dim, options, current, label, allLabel) => {
    const list = Array.isArray(options) ? options : [];
    const one = (v, text) => '<span class="fchip' + (String(current || '') === String(v) ? ' on' : '') +
      '" data-docs-' + dim + '="' + esc(String(v)) + '">' + esc(text) + '</span>';
    return '<div class="docs-filter-row" data-docs-filter-row="' + dim + '">' +
      '<span class="small faint docs-filter-label">' + esc(label) + '</span>' +
      one('', allLabel) + list.map((x) => one(x, x)).join('') + '</div>';
  };
  const scopeRow = row('scope', fc.scopes || [], f.scope, tr('作用域'), tr('all'));
  const systemRow = row('system', fc.systems || [], f.system, tr('系统'), tr('all'));
  // #311：分类行加「全部」chip；两分类 chip 带池计数（与对象实况同源——计数与主区命中不再自相矛盾）。
  const cat = f.category === 'runtime' ? 'runtime' : (f.category === 'design' ? 'design' : '');
  const cc = (fc.catCounts && typeof fc.catCounts === 'object') ? fc.catCounts : {};
  const catRow = '<div class="docs-filter-row" data-docs-filter-row="category">' +
    '<span class="small faint docs-filter-label">' + esc(tr('分类')) + '</span>' +
    '<span class="fchip' + (cat === '' ? ' on' : '') + '" data-docs-category="">' + esc(tr('全部')) +
      (cc.all != null ? ' ' + Number(cc.all) : '') + '</span>' +
    '<span class="fchip' + (cat === 'design' ? ' on' : '') + '" data-docs-category="design">' + esc(tr('设计(核心)')) +
      (cc.design != null ? ' ' + Number(cc.design) : '') + '</span>' +
    '<span class="fchip' + (cat === 'runtime' ? ' on' : '') + '" data-docs-category="runtime">' + esc(tr('运行时')) +
      (cc.runtime != null ? ' ' + Number(cc.runtime) : '') + '</span></div>';
  const kindRow = row('kind', kindChips || [], f.kind, tr('类型'), tr('全部'));
  const searchRow = '<div class="docs-filter-row docs-search-row">' +
    '<input class="inp" id="docs-q" placeholder="' + esc(tr('按 kind/scope/name 过滤…')) + '" value="' + esc(f.q || '') + '">' +
    '<input class="inp" id="docs-tag" placeholder="' + esc(tr('tag 过滤（三源聚合现匹配）…')) + '" value="' + esc(f.tag || '') + '" style="max-width:220px"></div>';
  return '<div class="filter-bar docs-filter-bar">' + searchRow + scopeRow + systemRow + catRow + kindRow + '</div>';
}

/** 空态（纯函数）：快照空=「暂无文档」；四维交叉零命中=「当前过滤条件下无命中」+ 逐维命中数
 * （#311：放宽哪一维能看到几条逐维可见——「作用域 12 / 分类 0 ← 提示切这里」而不是一句建议）。
 * dimHits=[{dim,label,count}]（放宽该维后的命中数；count>0=该维正在排除命中）。 */
export function docsEmptyHtml(poolEmpty, dimHits) {
  if (poolEmpty) return emptyBox(tr('暂无文档'), tr('快照为空——在会话页提出需求即可起草文档。'));
  const rows = (Array.isArray(dimHits) ? dimHits : []).filter((x) => x && x.count > 0)
    .map((x) => '<div class="small" style="margin-top:2px">' + esc(x.label) + '：' + esc(tr('放宽后可见 ')) +
      '<b>' + Number(x.count) + '</b>' + esc(tr(' 条——切回该维即可看到')) + '</div>');
  if (!rows.length) return emptyBox(tr('当前过滤条件下无命中'), tr('已有文档对象，但四维交叉过滤未命中——把维度切回 all / 全部试试。'));
  // #311 逐维命中数走结构化词形（emptyBox 会对 body 转义——这里自建盒体保 raw 结构）。
  return '<div class="empty" data-docs-dim-hits><div class="e-title">' + esc(tr('当前过滤条件下无命中')) + '</div>' +
    '<div class="small faint">' + esc(tr('已有文档对象，但当前四维组合未命中——放宽下述任一维即可看到：')) + '</div>' +
    '<div style="margin-top:6px">' + rows.join('') + '</div></div>';
}

let docsIdxLoading = false;

/* #470：docTypes category 词表投影现读（v1/scheme → docTypes）——schemeCatsOfCtx 的 store
 * 顶层投影常缺席，DocumentDiff/SessionLog 等运行期 kind 全部落 design（5402/0 劈叉实证）。
 * 现读到投影后合并重绘一次；失败=回落 store 投影（诚实降级）。 */
let docsSchemeProj = null;
function docsCatsOf(ctx) {
  const base = schemeCatsOfCtx(ctx);
  const extra = docsSchemeProj ? schemeCategories(docsSchemeProj) : null;
  if (!extra || !extra.size) return base;
  const m = new Map(base);
  extra.forEach((v, k) => m.set(k, v));
  return m;
}

/* #470：文档清单分组渲染（纯字符串工厂）——runtime/audit 类（DocumentDiff/SessionLog/
 * VerifyReport/WorkflowPlan…）默认折叠为独立「运行期产物」分组，不与设计文档混排长列；
 * 显式搜索（q/tag/kind）或显式选「运行时」分类=全量平铺（过滤即意图，不再折叠）。 */
export function docsListHtml(rows, deps2) {
  const d = deps2 || {};
  const ctx = d.ctx;
  const list = Array.isArray(rows) ? rows : [];
  const rowHtml = (o) => {
    const c = ctx.store.cachedDoc(o.kind, o.scope || 'global', o.name, o.rv);
    const meta = c ? fmMeta(c.content) : null;
    const allTags = objectTagsOf(ctx, o);
    const tagChips = allTags.slice(0, 4).map((x) => chipGo('#' + x, tagRoute(x), 'mute', true, tr('看同 tag 文档'))).join(' ');
    const imp = meta && meta.importance != null ? chip('I:' + meta.importance, meta.importance >= 80 ? 'acc' : 'mute') : chip(tr('重要度—'), 'mute');
    const sync = syncBadge(ctx.store.runs(), o.name);
    const scope = o.scope || 'global';
    const hasDraft = d.draftSet && d.draftSet.has(o.kind + '|' + scope + '|' + o.name);
    const draftDot = hasDraft
      ? ' <span class="draft-dot click" data-go="approvals/' + encodeURIComponent(o.kind + '/' + scope + '/' + o.name) +
        '" title="' + esc(tr('有未保存的草稿——点进审批卡')) + '">● ' + esc(tr('草稿待审')) + '</span>'
      : '';
    return '<div class="mini-row" data-doc-row="' + esc(docRoute(o.kind, scope, o.name)) + '">' +
      '<div class="mr-main"><div><b>' + esc(o.name) + '</b>' + draftDot + '</div>' +
      '<div class="mr-sub small mono">' + esc(o.kind + '/' + scope) + ' · rv ' + esc(String(o.rv != null ? o.rv : '—')) + '</div>' +
      '<div class="mr-sub" style="display:flex;gap:4px;flex-wrap:wrap;align-items:center">' + tagChips + ' ' + imp + ' ' + sync + '</div></div>' +
      '<span class="ws-chip">' + chipGo(tr('打开'), docRoute(o.kind, scope, o.name), 'acc', true, tr('渲染视图')) + ' ' +
      chipGo(tr('编辑'), objRoute(o.kind, scope, o.name), 'mute', true, tr('对象工作台：页上改或对话修改')) + ' ' +
      '<span class="chip esc tiny click" data-docs-del="' + esc(o.kind + '|' + scope + '|' + o.name) + '" data-docs-del-rv="' + esc(String(o.rv || 0)) +
      '" title="' + esc(tr('删除（需输入对象名二次确认；版本变化报冲突）')) + '">' + esc(tr('删除')) + '</span></span></div>';
  };
  const rowsHtml = (arr) => arr.slice(0, 300).map(rowHtml).join('') +
    (arr.length > 300 ? tr('<div class="small faint" style="padding:8px 14px">…共 ') + arr.length + tr(' 行——用过滤收窄。</div>') : '');
  if (!list.length) return docsEmptyHtml((d.objs || []).length === 0, d.dimHits);
  const f = docFilter;
  const cats = d.deps && d.deps.cats;
  const filtering = !!(f.q || f.tag || f.kind || f.category === 'runtime');
  if (filtering || !cats) {
    return '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('文档清单')) + '</span></div><div class="card-b">' + rowsHtml(list) + '</div></div>';
  }
  const runtimeRows = list.filter((o) => categoryOfRef(o, cats) === 'runtime');
  const coreRows = list.filter((o) => categoryOfRef(o, cats) !== 'runtime');
  const runtimeGroup = runtimeRows.length
    ? '<details class="docs-runtime-group" data-docs-runtime-group style="margin-top:10px">' +
      '<summary class="small faint" style="cursor:pointer">' + esc(tr('运行期产物（') + runtimeRows.length +
        tr(' 篇——审批 diff/会话日志/校验报告等，默认折叠，不进设计文档计数）')) + '</summary>' +
      '<div class="card" style="margin-top:6px"><div class="card-b">' + rowsHtml(runtimeRows) + '</div></div></details>'
    : '';
  return '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('文档清单')) + '</span></div><div class="card-b">' +
    rowsHtml(coreRows) + '</div></div>' + runtimeGroup;
}

function docsScreen(el, ctx) {
  // V-01：#/docs/tag/:tag 第三段=tag 过滤预填；切回裸 #/docs 时清除旧路由预填态
  const routeTag = String((ctx.params && ctx.params.tag) || '');
  if (routeTag) {
    if (docFilter.routeTag !== routeTag) { docFilter.tag = routeTag; docFilter.routeTag = routeTag; }
  } else if (docFilter.routeTag) {
    docFilter.tag = '';
    docFilter.routeTag = '';
  }

  // #312 工作流维：维度 tab 独立投影面（不进四维过滤，#311 面不动）；数据 /v1/workflows。
  if (docFilter.view === 'workflows') { docsWorkflowsScreen(el, ctx); return; }

  // #333 ⑤：raw SessionLog 归「会话」维度，不进文档库列表、facets 与类型计数。
  const objs = ctx.store.objects().filter((o) => !isRawSessionLogObject(o));
  const facets = docsFacets(objs, ctx);
  // 默认 scope=当前 core scope（scheme 投影/域 scope，零硬编码）；只播种一次，用户选 all 后不再覆写。
  if (docFilter.scope === undefined) docFilter.scope = facets.defaultScope;
  const deps = {
    cats: docsCatsOf(ctx), // #470：docTypes category 词表投影合并（runtime/audit 出运行期产物桶）
    systemOf: (o) => docsSystemOf(o, ctx),
    tagsOf: (o) => objectTagsOf(ctx, o),
  };
  if (!docsSchemeProj && ctx.api && typeof loadSchemeProjection === 'function') {
    loadSchemeProjection(ctx.api).then((d) => {
      if (!d || typeof document === 'undefined' || !el || !el.isConnected) return;
      docsSchemeProj = d;
      docsScreen(el, ctx); // 投影到手=原位重绘（DocumentDiff 归组/计数同拍修正）
    }).catch(() => { /* 读失败=store 投影降级 */ });
  }
  // #311 分类计数与对象实况同源（分类 chips 带池计数；左列类型计数随主区命中同口径）。
  facets.catCounts = categoryCounts(objs, deps.cats);
  facets.catCounts.all = objs.length; // #470：分类行「全部」chip 带池总数（与各分类相加对账）
  // 四维交叉过滤单一来源（纯函数 filterDocs）；kind 选项仍从全量在册对象派生（F-06 保留）。
  const rows = filterDocs(objs, docFilter, deps);
  // #393 类型计数接对象库真账：侧栏 kind 计数从全量在册池计（不受 scope/系统/分类交叉
  // 过滤收窄）——VerifyReport/ServiceInstance 等运行时 kind 在其它 scope 有账时不再显示
  // 「0 篇」假空态；计数与清单的差=交叉过滤在排除，点击类型自动放宽 scope（下方接线）。
  const poolKindCounts = {};
  objs.forEach((o) => { poolKindCounts[o.kind] = (poolKindCounts[o.kind] || 0) + 1; });
  // #311 默认视图=按更新时间倒序（updatedAt/at/ts 在场才排序——缺席保持声明序，零编造）。
  const timeOf = (o) => Date.parse(String((o && (o.updatedAt || o.at || o.ts)) || ''));
  if (objs.some((o) => Number.isFinite(timeOf(o)))) {
    rows.sort((a, b) => (Number.isFinite(timeOf(b)) ? timeOf(b) : 0) - (Number.isFinite(timeOf(a)) ? timeOf(a) : 0));
  }
  // #311 逐维命中数：零命中时给出「放宽哪一维能看到几条」——不再只有一句建议。
  let dimHits = null;
  if (!rows.length && objs.length) {
    const dims = [
      ['scope', tr('作用域')], ['system', tr('系统')], ['category', tr('分类')],
      ['kind', tr('类型')], ['q', tr('搜索')], ['tag', tr('tag')],
    ];
    dimHits = dims.map(([dim, label]) => {
      const relaxed = Object.assign({}, docFilter);
      relaxed[dim] = dim === 'category' ? '' : (dim === 'scope' ? '' : '');
      if (dim === 'q' || dim === 'tag') relaxed[dim] = '';
      return { dim, label, count: filterDocs(objs, relaxed, deps).length };
    });
  }
  const presentKinds = Array.from(new Set(objs.map((o) => o.kind)));
  // F-06：文档库不再按 DOC_KINDS 白名单失明过滤——在册全量对象默认可见（kind chips=
  // 在册 kind 动态枚举，随快照现势；文档族 kind 置前排序，工程对象族殿后）。
  const DOC_FIRST = ['Goal', 'Rule', 'Runbook', 'DesignDoc', 'DriftReport', 'DocReview', 'BugDoc'];
  const kindChips = presentKinds.slice().sort((a, b) => {
    const ia = DOC_FIRST.indexOf(a), ib = DOC_FIRST.indexOf(b);
    return (ia < 0 ? DOC_FIRST.length + 1 : ia) - (ib < 0 ? DOC_FIRST.length + 1 : ib) || (a < b ? -1 : 1);
  });
  // tag 命中需三源索引（未缓存=异步现读后重绘）——保留原预取链路，不并入纯过滤函数。
  if (docFilter.tag && !hasCachedIndex() && !docsIdxLoading && ctx.api) {
    docsIdxLoading = true;
    const stamp = typeof location !== 'undefined' ? location.hash : '';
    loadContextIndexDocs(ctx.api).then((res) => {
      docsIdxLoading = false;
      if (res && res.ok && el.isConnected && (typeof location !== 'undefined' ? location.hash : '') === stamp) {
        docsScreen(el, ctx);
      }
    }).catch(() => { docsIdxLoading = false; });
  }
  const draftSet = new Set(ctx.store.drafts().map((d) => d.kind + '|' + (d.scope || 'global') + '|' + d.name));
  // #109：删掉顶部描述整卡（描述零 DOM）；仅保留 tag 过滤预填提示。
  const tagHint = (docFilter.tag || routeTag)
    ? '<div class="card docs-tag-hint" style="margin-bottom:10px"><div class="card-h"><span class="h-title">' + esc(tr('标签过滤')) + '</span></div><div class="card-b small">' +
      (docFilter.tag ? '<span class="chip warn tiny click" data-clear-tag="1" title="' + esc(tr('清除 tag 过滤')) + '">' + esc(tr('清除 tag：')) + esc(docFilter.tag) + ' ×</span>' : '') +
      (routeTag ? '<div class="small faint" style="margin-top:6px">' + esc(tr('当前 URL 直链 tag 过滤（#/docs/tag/')) + esc(routeTag) + esc(tr('）——三源真实命中，可刷新恢复。')) + '</div>' : '') +
      '</div></div>'
    : '';
  const crudBar = '<span style="display:inline-flex;gap:6px;vertical-align:middle">' +
    '<button type="button" class="btn btn-chip sm" data-docs-create title="' + esc(tr('新建任意分类的文档（scheme 骨架 → 保存生效）')) + '">+ ' + esc(tr('新建')) + '</button>' +
    '<button type="button" class="btn btn-chip sm" data-docs-reload title="' + esc(tr('重读清单')) + '">' + esc(tr('重读')) + '</button>' +
    '</span>';
  // —— 右栏（2026-12-03）：左类型 list / 中清单 / 右正文；tag 热力框默认展示 ——
  const heat = tagHeatOf(rows, (o) => objectTagsOf(ctx, o));
  const kindCounts = poolKindCounts;
  const selRow = rows.find((o) => docRoute(o.kind, o.scope || 'global', o.name) === docPane.sel) || null;
  let paneHtml;
  if (!selRow) {
    paneHtml = docPaneHtml(null, '', heat, {});
  } else if (!docPane.content.has(docPane.sel)) {
    paneHtml = docPaneLoadingHtml(selRow.name);
    loadDocPaneContent(ctx, el, selRow);   // 异步现读→回来重绘（失败=诚实空态）
  } else {
    const sr = selRow;
    const cRow = ctx.store.cachedDoc(sr.kind, sr.scope || 'global', sr.name, sr.rv);
    const m = cRow ? fmMeta(cRow.content) : null;
    const body = docPane.content.get(docPane.sel) || (cRow ? cRow.content : '');
    paneHtml = docPaneHtml(sr, body, heat, { tags: objectTagsOf(ctx, sr), importance: m ? m.importance : null, go: true });
  }
  el.innerHTML = '<div class="view-inner">' +
    screenHead(tr('文档库'), tr('系统的全部文档：按标签或类型查找，点开即可阅读'),
      chipGo(tr('标签聚合'), 'tags', 'mute', false) + ' ' + crudBar) +
    '<div data-doc-crud-msg></div>' +
    docsViewTabsHtml(docFilter.view) +
    tagHint +
    '<div style="display:flex;gap:16px;align-items:flex-start;flex-wrap:wrap">' +
    '<div style="flex:0 0 152px;min-width:132px" data-docs-kinds>' + kindListHtml(kindChips, kindCounts, docFilter.kind) + '</div>' +
    '<div style="flex:0 1 460px;min-width:320px" data-docs-list>' +
    docsFilterBarHtml(facets, docFilter, []) +
    docsListHtml(rows, { ctx, deps, draftSet, dimHits, objs }) + '</div>' +
    '<div style="flex:1 1 420px;min-width:320px" data-docs-pane>' + paneHtml + '</div></div>' +
    '<div class="small faint" style="margin-top:8px">' + esc(tr('标签来自文档索引、对象标签与已缓存文档；重要度取自文档正文。可按作用域、系统与分类筛选。')) + '</div>' +
    '</div>';
  bindDocsViewTabs(el, ctx);
  bindDocPaneToc(el.querySelector('[data-docs-pane]')); // #378 锚点目录跳转接线（缺席=安全 no-op）
  const inp = el.querySelector('#docs-q');
  if (inp) inp.addEventListener('input', () => { docFilter.q = inp.value; docsScreen(el, ctx); });
  const tagInp = el.querySelector('#docs-tag');
  if (tagInp) tagInp.addEventListener('input', () => { docFilter.tag = tagInp.value; docFilter.routeTag = ''; docsScreen(el, ctx); });
  const clr = el.querySelector('[data-clear-tag]');
  if (clr) clr.addEventListener('click', () => { docFilter.tag = ''; docFilter.routeTag = ''; ctx.go('docs'); });
  ['scope', 'system', 'category', 'kind'].forEach((dim) => {
    el.querySelectorAll('[data-docs-' + dim + ']').forEach((c) => {
      c.addEventListener('click', () => { docFilter[dim] = c.getAttribute('data-docs-' + dim); docsScreen(el, ctx); });
    });
  });
  el.querySelectorAll('[data-doc-kind]').forEach((n) => {
    n.addEventListener('click', () => {
      docFilter.kind = n.getAttribute('data-doc-kind') || '';
      // #393 点类型看真账：池里有该 kind 而当前 scope/系统/分类交叉过滤零命中时，自动放宽
      // scope/system/category 三维（kind 过滤保留——用户点的就是类型），不再「点了类型还是 0 篇」。
      if (docFilter.kind && filterDocs(objs, docFilter, deps).length === 0 && (poolKindCounts[docFilter.kind] || 0) > 0) {
        docFilter.scope = '';
        docFilter.system = '';
        docFilter.category = '';
      }
      docsScreen(el, ctx);
    });
  });
  el.querySelectorAll('.mini-row[data-doc-row]').forEach((row) => {
    row.style.cursor = 'pointer';
    if (row.dataset.docRow === docPane.sel) row.setAttribute('data-selected', '1');
    row.addEventListener('click', (ev) => {
      if (ev.target && ev.target.closest('[data-go]')) return; // tag / 打开 / 编辑走自身深链
      if (ev.target && ev.target.closest('[data-docs-del]')) return; // 删除=独立确认链
      // 2026-12-03：点一行=右栏直接看正文（不再跳走一层）；「打开」仍是渲染视图深链。
      docPane.sel = row.dataset.docRow;
      docsScreen(el, ctx);
    });
  });
  // #114 文档库 CRUD 绑定：新建=通用 scheme 骨架弹窗；删除=逐字二次确认+乐观锁（objects.js 同链）。
  const createBtn = el.querySelector('[data-docs-create]');
  if (createBtn) createBtn.addEventListener('click', () => {
    openDocCreateModal(el, ctx, () => docsScreen(el, ctx));
  });
  const reloadBtn = el.querySelector('[data-docs-reload]');
  if (reloadBtn) reloadBtn.addEventListener('click', async () => {
    reloadBtn.disabled = true;
    try {
      const r = await ctx.api.snapshot();
      if (r.ok && r.data) ctx.store.init(r.data);
    } catch { /* 现读失败=保留原清单，不装假 */ }
    if (el.isConnected) docsScreen(el, ctx);
  });
  el.querySelectorAll('[data-docs-del]').forEach((b) => {
    b.addEventListener('click', () => {
      const parts = String(b.getAttribute('data-docs-del') || '').split('|');
      if (parts.length !== 3 || !parts[2]) return;
      openDocDeleteModal(el, ctx, { kind: parts[0], scope: parts[1], name: parts[2], rv: Number(b.getAttribute('data-docs-del-rv')) || 0 })
        .then((ok) => { if (ok && el.isConnected) docsScreen(el, ctx); });
    });
  });
}

/* ---------- #312 文档库·工作流维（维度 tab 第二面） ---------- */

/** 维度 tab 绑定（文档/工作流两支共用；切回文档=清工作流过滤态不残留）。 */
function bindDocsViewTabs(el, ctx) {
  el.querySelectorAll('[data-docs-view]').forEach((c) => {
    c.addEventListener('click', () => {
      const v = c.getAttribute('data-docs-view') === 'workflows' ? 'workflows' : 'docs';
      if (docFilter.view === v) return;
      docFilter.view = v;
      docsScreen(el, ctx);
    });
  });
}

/** #312 工作流维屏：列在册 workflows（名称/最新 run/状态/最近终态），点行下钻 #/wf/<name>，
 * 核心 workflow 置顶。数据 /v1/workflows 模块级缓存（docsWfCache）+ 现读重绘；失败=诚实空态。 */
function docsWorkflowsScreen(el, ctx) {
  if (docsWfCache === undefined && ctx.api && typeof ctx.api.workflows === 'function') {
    docsWfCache = null; // 现读中先按空态渲染，不闪假数据
    const stamp = typeof location !== 'undefined' ? location.hash : '';
    Promise.resolve()
      .then(() => ctx.api.workflows())
      .then((res) => {
        docsWfCache = docsWorkflowRows(res);
        if (el.isConnected && (typeof location !== 'undefined' ? location.hash : '') === stamp) docsScreen(el, ctx);
      })
      .catch(() => {
        docsWfCache = null;
        if (el.isConnected) docsScreen(el, ctx);
      });
  }
  const loaded = Array.isArray(docsWfCache);
  const rows = loaded ? docsWfCache : [];
  const crudBar = '<button type="button" class="btn btn-chip sm" data-docs-wf-reload title="' + esc(tr('重读 /v1/workflows')) + '">' + esc(tr('重读')) + '</button>';
  el.innerHTML = '<div class="view-inner">' +
    screenHead(tr('文档库·工作流'), tr('在册 workflows：最新 run / 状态 / 最近终态时间，点行下钻运行视图'),
      chipGo(tr('标签聚合'), 'tags', 'mute', false) + ' ' + crudBar) +
    '<div data-doc-crud-msg></div>' +
    docsViewTabsHtml(docFilter.view) +
    '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('工作流清单')) + '</span></div><div class="card-b">' +
    docsWorkflowListHtml(rows, { loaded }) + '</div></div>' +
    '<div class="small faint" style="margin-top:8px">' + esc(tr('workflow 是 kind 非 docType，不在文档清单里——这一维直接读 /v1/workflows；核心 workflow（developer-loop / devops-core / gh-issue-trigger / session-analysis）置顶。')) + '</div>' +
    '</div>';
  bindDocsViewTabs(el, ctx);
  const reload = el.querySelector('[data-docs-wf-reload]');
  if (reload) reload.addEventListener('click', () => {
    docsWfCache = undefined;
    docsScreen(el, ctx);
  });
  el.querySelectorAll('[data-docs-wf]').forEach((row) => {
    row.addEventListener('click', () => { ctx.go('wf/' + row.getAttribute('data-docs-wf')); });
  });
}

/* ---------- 设计文档工作台（#/designdoc[/:repo/:path]） ---------- */

/** #163 屏头动作：选中文档=显眼「修改文档」主按钮（非 ghost——既定主通路入口），未选=空。
 * 纯函数无 DOM，供 node 单测直测。 */
export function designDocActionsHtml(sel) {
  if (!sel || !sel.repo || !sel.path) return '';
  /* #280：功能巡检落稿入口（异常/优化/失效分 scope 核对）。 */
  return '<button type="button" class="btn btn-primary sm" data-dd-chatfix title="' +
    esc(tr('打开三栏修改页：左原文件 / 中对话 / 右元信息与相关性')) + '">' + esc(tr('修改文档')) + '</button> ' +
    '<a class="btn btn-chip sm" href="#/designdoc-inspection/' + encodeURIComponent(sel.repo) + '/' + encodeURIComponent(sel.path) +
    '" title="' + esc(tr('异常/优化/失效 分 scope 核对，结论以建议落稿')) + '">' + esc(tr('功能巡检')) + '</a>';
}

/** 2026-12-04 用户裁决：「修改文档」不再弹窗——进独立三栏详情页（左原文件 / 中对话 /
 * 右 metadata·ref·相关性）。工作台只负责递深链，写面与会话全在 designdoc-edit 屏完成。 */
function bindDesignDocChat(el, ctx, sel) {
  const btn = el.querySelector('[data-dd-chatfix]');
  if (!btn || !sel || !sel.repo || !sel.path) return;
  btn.addEventListener('click', () => {
    ctx.go('designdoc/' + encodeURIComponent(sel.repo) + '/' + encodeURIComponent(sel.path) + '/edit');
  });
}

async function hydrateDesignDoc(el, ctx, repo, path) {
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  const cacheKey = repo + '|' + path;
  if (!dd.cache.has(cacheKey)) {
    const r = await ctx.api.designDoc(repo, path);
    if (!el.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
    dd.cache.set(cacheKey, r);
  }
  const res = dd.cache.get(cacheKey);
  const box = document.querySelector('[data-dd-body]');
  if (!box) return;
  if (!res || !res.ok) {
    box.innerHTML = tr('<div class="ob-empty">正文暂不可读（') + esc(String(res && res.error || res && res.status || tr('网络'))) + tr('）——内容稍后重试即可恢复。</div>');
    return;
  }
  const data = res.data && typeof res.data === 'object' ? res.data : {};
  const content = data.content != null ? String(data.content) : (typeof res.data === 'string' ? res.data : '');
  const { body } = splitFrontmatter(content);
  // R-UX-10：正文先行——frontmatter 不再占首屏（原文折叠可查）。
  // 元数据 header（2026-11-28 用户裁决）：metadatainfo 侧车上屏公用组件（HEAD 文档账=sha 诚实）。
  box.innerHTML = '<div data-meta-header-slot style="margin-bottom:8px"></div><div data-dd-bodywrap></div>';
  // 设计文档 tag 相关性（2026-12-03 用户令）：相关度=本屏已加载设计文档里该 tag 的命中占比
  // （与文档库同一口径）；只加载 1 份时着不出差别——不硬造梯度，交给 tagHeatHtml 的因由说明。
  const heatCorpus = [];
  if (dd && dd.cache && typeof dd.cache.forEach === 'function') {
    dd.cache.forEach((r, key) => {
      const c = r && r.ok && r.data && r.data.content;
      if (c) heatCorpus.push({ key: String(key), tags: frontmatterTags(String(c)) });
    });
  }
  const byKey = new Map(heatCorpus.map((x) => [x.key, x.tags]));
  const tagHeat = tagHeatOf(heatCorpus.map((x) => x.key), (k) => byKey.get(k) || []);
  paintMetaHeader(box.querySelector('[data-meta-header-slot]'), ctx,
    { kind: 'DesignDoc', scope: repo, name: path }, content,
    { head: true, headSha: String(data.sha || ''), sidecar: (data.meta && typeof data.meta === 'object') ? data.meta : null,
      provenance: (data.provenance && typeof data.provenance === 'object') ? data.provenance : null, tagHeat });
  box.querySelector('[data-dd-bodywrap]').innerHTML =
    '<div data-md-render="1">' + renderMarkdown(body) + '</div>' + rawDisclosure(tr('原文（HEAD）'), content) +
    '<div class="small faint" style="margin-top:6px">' + (data.sha ? 'HEAD ' + esc(String(data.sha).slice(0, 8)) : 'HEAD') +
    tr(' · 对话修改点头部「修改文档」，草稿/正式版也可经编辑器屏（doc/…）。</div>');
}

/* 右栏正文现读（kind/scope/name → 对象正文）：一次一读、失败=诚实空态（空串），
 * 回来且屏仍在=重绘右栏。与左清单的 store 缓存各管一段，不互相冒充。 */
const docPanePending = new Set();
function loadDocPaneContent(ctx, el, o) {
  const key = docRoute(o.kind, o.scope || 'global', o.name);
  if (docPanePending.has(key)) return;
  const api = ctx && ctx.api;
  if (!api || typeof api.object !== 'function') { docPane.content.set(key, ''); return; }
  docPanePending.add(key);
  Promise.resolve(api.object(o.kind, o.scope || 'global', o.name)).then((r) => {
    docPanePending.delete(key);
    docPane.content.set(key, (r && r.ok && r.data && r.data.content) ? String(r.data.content) : '');
    if (el && el.isConnected) docsScreen(el, ctx);
  }).catch(() => {
    docPanePending.delete(key);
    docPane.content.set(key, '');
    if (el && el.isConnected) docsScreen(el, ctx);
  });
}

function designDocScreen(el, ctx) {
  const repo = ctx.params && ctx.params.repo;
  const path = ctx.params && ctx.params.path;
  if (repo && path) { dd.sel = { repo, path }; }
  const sel = dd.sel;
  el.innerHTML = '<div class="view-inner">' +
    screenHead(tr('设计文档'), tr('系统的设计图纸：怎么运作的、说了算的地方'), designDocActionsHtml(sel)) +
    tr('<div class="dd-grid"><div data-dd-tree><div class="small faint">仓树现读中…</div></div>') +
    '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('正文')) + '</span></div><div class="card-b" data-dd-body>' + (sel ? tr('<div class="small faint">正在读取正文…</div>') : emptyBox(tr('未选档'), tr('左侧选择仓文件（默认首仓首文件）。'))) + '</div></div></div></div>';
  bindDesignDocChat(el, ctx, sel);

  ctx.api.designDocs().then((r) => {
    if (!el.isConnected) return;
    const treeBox = el.querySelector('[data-dd-tree]');
    if (!treeBox) return;
    if (!r.ok) {
      treeBox.innerHTML = tr('<div class="ob-empty">仓树暂不可读（') + esc(String(r.error || r.status)) + '）。</div>';
      return;
    }
    dd.tree = r.data;
    // F-07：/v1/design-docs 载荷键=docs（数组行 {repo,path}；旧词形 files/裸数组兼容读——
    // 不再读不存在的 r.data.files 致 107 份真实文档全显「文档为空」）。
    const files = Array.isArray(r.data) ? r.data : (Array.isArray(r.data && r.data.docs) ? r.data.docs : ((r.data && r.data.files) || []));
    if (!files.length) { treeBox.innerHTML = tr('<div class="ob-empty">仓树为空。</div>'); return; }
    treeBox.innerHTML = files.map((f) => {
      const fr = f.repo || (r.data.repo || '');
      const fp = f.path || String(f);
      const key = fr + '|' + fp;
      return '<div class="mini-row' + (sel && sel.repo === fr && sel.path === fp ? ' sel' : '') + '" data-dd-file="' + esc(key) + '">' +
        '<div class="mr-main"><div class="mono small">' + esc(trunc(fp, 40)) + '</div><div class="mr-sub tiny">' + esc(fr) + '</div></div></div>';
    }).join('');
    treeBox.querySelectorAll('[data-dd-file]').forEach((row) => {
      row.addEventListener('click', () => {
        const [fr, ...rest] = row.dataset.ddFile.split('|');
        const fp = rest.join('|');
        ctx.go('designdoc/' + encodeURIComponent(fr) + '/' + encodeURIComponent(fp));
      });
    });
    if (!sel && files.length) {
      const f0 = files[0];
      ctx.go('designdoc/' + encodeURIComponent(String(f0.repo || r.data.repo || '')) + '/' + encodeURIComponent(String(f0.path || f0)));
      return;
    }
    if (sel) hydrateDesignDoc(el, ctx, sel.repo, sel.path);
  }).catch(() => { /* 降级词形在 then 分支之外——网络异常=树盒保持现读词形 */ });
}

/** V-21：通知送达投影片渲染（纯函数——node 单测直测；数据=GET /v1/notifications/deliveries）。 */
export function deliveriesPanelHtml(data) {
  if (!data || typeof data !== 'object') {
    return '<div class="small faint">' + esc(tr('送达情况未就绪（还没有数据，不做空判断）。')) + '</div>';
  }
  const rows = Array.isArray(data.deliveries) ? data.deliveries : [];
  const summary = '<div style="display:flex;gap:6px;flex-wrap:wrap;margin-bottom:8px">' +
    chip(tr('总 ') + String(data.count != null ? data.count : rows.length), 'mute') +
    (data.accepted != null ? chip('accepted ' + data.accepted, 'warn') : '') +
    (data.sent != null ? chip('sent ' + data.sent, 'ok') : '') +
    (data.failed != null ? chip('failed ' + data.failed, Number(data.failed) > 0 ? 'esc' : 'mute') : '') +
    '</div>';
  if (!rows.length) {
    return summary + '<div class="small faint">' + esc(tr('还没有送达记录；消息发出后会显示在这里。')) + '</div>';
  }
  const stCls = (st) => st === 'sent' ? 'ok' : (st === 'failed' ? 'esc' : (st === 'accepted' ? 'warn' : 'mute'));
  return summary + rows.slice(0, 30).map((d) => {
    const st = String((d && d.status) || 'unknown');
    const att = d && d.attempts != null ? Number(d.attempts) : 0;
    const eid = d && d.eventId ? String(d.eventId) : '';
    const goAttr = eid ? ' data-go="event/' + encodeURIComponent(eid) + '" role="link" style="cursor:pointer"' : '';
    // req-approval-bind-user-feishu：收件人可见（挂谁头上）；失败原因用 API 键 error
    // （旧读 lastError 恒空——无绑定失败在页面上不可见的缺口）。
    const who = d && d.assignee ? String(d.assignee) : '未绑定';
    const basis = d && d.assigneeBasis ? '（' + String(d.assigneeBasis) + '）' : '';
    const why = d && d.error ? String(d.error) : (d && d.lastError ? String(d.lastError) : '');
    return '<div class="mini-row"' + goAttr + '><div class="mr-main"><div>' +
      chip(st, stCls(st)) + ' <b>' + esc(String((d && d.type) || '—')) + '</b> ' +
      chip('channel: ' + String((d && d.channel) || '*'), 'mute') + ' ' +
      chip(tr('收件人: ') + who + basis, d && d.assignee ? 'mute' : 'warn') + ' ' +
      chip('attempts: ' + att, att > 0 ? 'acc' : 'mute') + '</div>' +
      '<div class="mr-sub small mono">' + esc(trunc(String((d && (d.dedupKey || d.route)) || '—'), 64)) +
      (why ? ' · ' + esc(trunc(why, 100)) : '') + '</div></div>' +
      '<span class="small faint">' + esc(relAge(d && (d.completedAt || d.at)) || '') + '</span></div>';
  }).join('');
}

/* ---------- 连接层（#/connectors——V-12 互链 workflows + V-21 Notification 与送达投影） ---------- */
function connectorsScreen(el, ctx) {
  const kinds = ['ConnectorOps', 'WorkService', 'Provider', 'Ref', 'Notification'];
  const secs = kinds.map((kind) => {
    const rows = connectorRowsOf(ctx.store.refs(kind));
    return '<section class="card"><div class="card-h"><span class="h-title">' + esc(kind) + '</span>' +
      '<span class="h-right">' + chip(rows.length + tr(' 个'), rows.length ? 'acc' : 'mute') + '</span></div>' +
      '<div class="card-b">' + (rows.length
        ? rows.map(connectorRowHtml).join('')
        : '<div class="small faint">' + esc(tr('这里还没有登记的连接对象。')) + '</div>') + '</div></section>';
  }).join('');
  const snapDel = ctx.store.deliveries ? ctx.store.deliveries() : null;
  el.innerHTML = '<div class="view-inner">' +
    screenHead(tr('连接层'), tr('对外连接：连了哪些外部系统、消息送达没有、谁在用'),
      chipGo(tr('工作流'), 'workflows', 'mute', false)) +
    '<div class="grid cols-2">' + secs + '</div>' +
    '<h2 class="sec-title" style="margin-top:16px">' + esc(tr('消息送达情况')) + '</h2>' +
    '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('消息送达情况')) + '</span></div><div class="card-b" data-conn-deliveries>' +
    (snapDel ? deliveriesPanelHtml(snapDel) : '<div class="small faint">' + esc(tr('正在读取送达情况…')) + '</div>') +
    '</div></div>' +
    '<h2 class="sec-title" style="margin-top:16px">' + esc(tr('用到的工作流')) + '</h2>' +
    '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('用到的工作流')) + '</span></div><div class="card-b" data-conn-wfs><div class="small faint">' + esc(tr('正在读取工作流绑定…')) + '</div></div></div>' +
    '</div>';

  el.querySelectorAll('.mini-row[data-conn-row]').forEach((row) => {
    row.style.cursor = 'pointer';
    row.addEventListener('click', (ev) => {
      if (ev.target && ev.target.closest('[data-go]')) return;
      ctx.go(row.dataset.connRow);
    });
  });

  const stamp = typeof location !== 'undefined' ? location.hash : '';
  // V-21：实时现读 /v1/notifications/deliveries
  if (ctx.api && typeof ctx.api.deliveries === 'function') {
    ctx.api.deliveries().then((r) => {
      if (!el.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
      const box = el.querySelector('[data-conn-deliveries]');
      if (!box) return;
      if (r && r.ok) box.innerHTML = deliveriesPanelHtml(r.data);
      else if (!snapDel) box.innerHTML = '<div class="small faint">' + esc(tr('送达情况暂不可读（')) + esc(String((r && (r.error || r.status)) || '')) + '）</div>';
    }).catch(() => {});
  }
  // V-12：反查在册工作流绑定的 connector，回链 wf/:name
  if (ctx.api && typeof ctx.api.workflows === 'function') {
    ctx.api.workflows().then((r) => {
      if (!el.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
      const box = el.querySelector('[data-conn-wfs]');
      if (!box) return;
      const wfs = (r && r.ok && r.data && Array.isArray(r.data.workflows)) ? r.data.workflows : [];
      if (!wfs.length) { box.innerHTML = '<div class="small faint">' + esc(tr('暂无在册工作流绑定。')) + '</div>'; return; }
      box.innerHTML = wfs.map((w) => {
        const nm = String((w && w.name) || '');
        const ex = (w && w.execution) || {};
        const conn = String(ex.connector || '') + (ex.connectorScope ? '/' + String(ex.connectorScope) : '');
        return '<div class="mini-row" data-go="wf/' + encodeURIComponent(nm) + '" style="cursor:pointer">' +
          '<div class="mr-main"><div><b class="mono">' + esc(nm) + '</b> ' + chip(conn || tr('未绑定'), conn ? 'acc' : 'mute') + '</div>' +
          '<div class="mr-sub small">' + esc(String(ex.state || '—')) + '</div></div>' +
          '<span class="ws-chip">' + chipGo(tr('工作流详情'), 'wf/' + encodeURIComponent(nm), 'mute', true) + '</span></div>';
      }).join('');
    }).catch(() => {});
  }
}

/* ---------- 需求提案（#/proposals 与 #/prop/:name） ---------- */

/* #89 提案动作收口（与 #57 run 终态收口同因，覆盖提案卡）：终态只读显示结果，
 * 绝不再渲染「去审批」把人引向空审批页。status 闭合集见 concepts/proposal.md：
 * draft|submitted|approved|rejected|landed（pending=前端兼容别名）。 */
const PROPOSAL_TERMINAL_LABEL = Object.freeze({ approved: '已批准', rejected: '已驳回', landed: '已落地' });
const PROPOSAL_PENDING_STATUS = new Set(['submitted', 'pending']);
const PROPOSAL_DECIDED_AT_KEYS = ['decidedAt', 'closedAt', 'settledAt', 'statusAt',
  'approvedAt', 'rejectedAt', 'landedAt', 'updatedAt'];

const hasText = (v) => v != null && String(v).trim() !== '';
const shortTime = (v) => String(v).replace('T', ' ').slice(0, 16);

/** #433 结构化字段可读投影：对象/数组一律展开为 `k=v` / 逐项词行，
 * 绝不让 String(obj) 落出字面 [object Object]（同卡字段全检共用）。 */
export function plainFieldValue(v) {
  if (v == null) return '';
  if (Array.isArray(v)) return v.map(plainFieldValue).filter(hasText).join(' · ');
  if (typeof v === 'object') {
    return Object.entries(v)
      .filter(([, x]) => x != null && String(typeof x === 'object' ? JSON.stringify(x) : x).trim() !== '')
      .map(([k, x]) => k + '=' + plainFieldValue(x)).filter(hasText).join(' · ');
  }
  return String(v);
}

/** #433 提案 landing 结构化行（展开面）：相位(target)/产物(ref)/其余字段逐 chip 出人话，
 * 复用既有 chip/chipGo 词形；有可追锚点再附跳转 chip。landing 缺席/非对象=空串不占位。 */
export function proposalLandingLineHtml(p) {
  const o = p && typeof p === 'object' ? p : {};
  const l = (o.landing && typeof o.landing === 'object' && !Array.isArray(o.landing)) ? o.landing : null;
  if (!l) return '';
  const chips = [];
  if (hasText(l.target)) chips.push(chip(tr('相位') + ' ' + String(l.target), 'mute'));
  if (hasText(l.ref)) {
    const ref = String(l.ref);
    if (/^https?:\/\//i.test(ref)) chips.push(safeLink(tr('产物') + ' ' + trunc(ref, 40), ref, 'chip acc tiny click lk'));
    else chips.push(chip(tr('产物') + ' ' + trunc(ref, 40), 'mute'));
  }
  Object.keys(l).filter((k) => k !== 'target' && k !== 'ref' && hasText(l[k])).forEach((k) => {
    chips.push(chip(trunc(k, 16) + ' ' + trunc(plainFieldValue(l[k]), 30), 'mute'));
  });
  if (!chips.length) return '';
  const anchor = proposalLandingHtml(o);
  const nav = landingAnchorOf(o) ? ' ' + anchor : '';
  return '<div class="mr-sub small" style="margin-top:4px;display:flex;gap:6px;flex-wrap:wrap;align-items:center">' +
    '<span class="faint">' + esc(tr('落地进展')) + '</span>' + chips.join(' ') + nav + '</div>';
}

/** 终态时间：只认显式声明的收口时刻；createdAt 只作「创建」标注，
 * 全缺席=诚实「时间未知」（R-ENG-9 零编造）。
 * #433：approvedAt/updatedAt 任一在场即投影相对时间 + 绝对时刻 title（可核验）；
 * 不可解析的时刻如实出原串。 */
export function proposalTimeHtml(p) {
  const o = p && typeof p === 'object' ? p : {};
  const spec = (o.spec && typeof o.spec === 'object') ? o.spec : {};
  const decided = PROPOSAL_DECIDED_AT_KEYS.map((k) => o[k] || spec[k]).find(hasText);
  if (decided) {
    const at = String(decided);
    const abs = fmtAbs(at);
    const title = abs !== '时间未知' ? abs : at;
    const iso = (() => { const d = new Date(at); return isNaN(d) ? '' : d.toISOString(); })();
    return '<time class="small faint" datetime="' + esc(iso) + '" title="' + esc(title) + '">' +
      esc(relAge(at) || shortTime(at)) + '</time>';
  }
  if (hasText(o.createdAt) || hasText(spec.createdAt)) {
    const at = String(o.createdAt || spec.createdAt);
    return '<span class="small faint">' + esc(tr('创建 ')) +
      esc(relAge(at) || shortTime(at)) + '</span>';
  }
  return '<span class="small faint">' + esc(tr('时间未知')) + '</span>';
}

/** #120 已批准提案的落地进展：从 real 字段（run 号 / landing.ref / commit 外链）取锚，
 * 一跳到运行或产物对象，产物对象页再带 DocApplied/run/commit 链——两跳内可达落地。
 * 锚缺席=诚实空态，绝不画假链接。 */
export function proposalLandingHtml(p) {
  const a = landingAnchorOf(p);
  if (!a) return chip(tr('未落地'), 'esc');
  const label = tr('落地进展') + '·' + tr(a.kind);
  return a.external
    ? safeLink(label, a.target, 'chip acc tiny click lk')
    : chipGo(label, a.target, 'acc', true, tr('查看提案落地进展'));
}

/** 提案动作单元格（纯函数，node 单测直测）：
 * approved/rejected/landed=终态词+时间只读；submitted/pending=去审批；
 * 状态缺席=「状态未知，不提供审批入口」；其他已知非待审态=不给审批入口。 */
export function proposalActionHtml(p) {
  const o = p && typeof p === 'object' ? p : {};
  const st = hasText(o.status) ? String(o.status).trim().toLowerCase() : '';
  if (Object.prototype.hasOwnProperty.call(PROPOSAL_TERMINAL_LABEL, st)) {
    const cls = st === 'rejected' ? 'esc' : 'ok';
    // #120：批准/落地卡附「落地进展」——信息流不再断在「已批准」。
    const landing = (st === 'approved' || st === 'landed') ? ' ' + proposalLandingHtml(o) : '';
    return '<span class="ws-chip">' + chip(tr(PROPOSAL_TERMINAL_LABEL[st]), cls) +
      ' ' + proposalTimeHtml(o) + '</span>' + landing;
  }
  if (PROPOSAL_PENDING_STATUS.has(st)) {
    const route = hasText(o.name) ? 'approvals/' + encodeURIComponent(String(o.name)) : 'approvals';
    /* 2026-12-04 用户令「除了 approve 然后驳回，还有开启 session 走对话」：
     * 第三条动线=去对象工作台用「修改意图」对话修改（那里是会话草稿累积、人工确认后生效），
     * 改完再回来重新 apply。此处只给入口，不在这里改内容——
     * 「按 anchor 作废同源草稿」需要后端支持（见 req-proposal-discuss-and-reapply）。 */
    const talk = hasText(o.name)
      ? ' ' + chipGo(tr('对话修改'), objRoute('Proposal', o.scope || 'global', o.name), 'mute', true, tr('用修改意图对话改这份提案，改完再重新提交'))
      : '';
    return '<span class="ws-chip">' + chipGo(tr('去审批'), route, 'acc', true, tr('定位至审批页该提案')) + talk + '</span>';
  }
  const honest = st ? tr('当前状态不提供审批入口') : tr('状态未知，不提供审批入口');
  return '<span class="small faint">' + esc(honest) + '</span>';
}

/** 提案卡草稿面（req-proposal-discuss-and-reapply，纯函数）：
 * 只显示与本案同对象的真实草稿（kind/scope/name 全等或同 anchor），summary 来自后端而非编造；
 * 已 superseded 的旧稿显式「已作废（superseded by X）」——同源多稿收敛后可审计。
 * 无稿=空串（提案卡不画假 diff/假待批）。 */
export function proposalDraftHtml(ref, drafts) {
  const r = ref && typeof ref === 'object' ? ref : {};
  const list = Array.isArray(drafts) ? drafts : [];
  // 提案行来自 /v1/proposals 快照/对象枚举时可能没有 kind 字段——本函数只服务提案卡，
  // 缺省 kind=Proposal（不让真实页面因缺字段而恒空，R-UX-9 零编造但要取得到真稿）。
  const refKind = String(r.kind || 'Proposal');
  const refScope = String(r.scope || 'global');
  const refName = String(r.name || '');
  const refAnchor = refKind + '/' + refScope + '/' + refName;
  const rows = list.filter((d) => d && typeof d === 'object' &&
    ((String(d.kind || '') === refKind &&
      String(d.scope || 'global') === refScope &&
      String(d.name || '') === refName) ||
      String(d.anchor || '') === refAnchor));
  if (!rows.length) return '';
  const cards = rows.slice(0, 5).map((d) => {
    const summary = String(d.summary || '').trim();
    const tail = summary ? ' · ' + esc(trunc(summary, 100)) : '';
    if (d.stale === true || String(d.supersededBy || '').trim()) {
      const by = String(d.supersededBy || '').trim() || tr('另一份保留草稿');
      return '<div class="small faint">' + esc(tr('已作废（superseded by ') + by + '）') + tail + '</div>';
    }
    return '<div>' + chip(tr('会话草稿待批'), 'warn') + ' ' +
      esc(summary || tr('（无小结）')) + '</div>';
  }).join('');
  return '<div class="mr-sub small" style="margin-top:4px">' + cards + '</div>';
}

/* 提案页读面回落（2026-12-03 opt-11/opt-17 实证）：快照聚合为空 ≠ 没有提案。
 * 对象枚举里明明有 24 条 Proposal，页面却显示「暂无提案」。这里按对象枚举兜底：
 * 先取 /v1/objects/Proposal?scope=global，再从正文 frontmatter 轻解析标题/摘要/状态/提出人。 */
let proposalObjRows = null;   // null=未加载；[]=已加载但确实为空
let proposalObjLoading = false;

/** 从对象正文的 frontmatter 里取几个关键字段（轻解析：只认 `key: value` 顶格行，够用不引 yaml 依赖）。 */
function frontmatterFieldsOf(content) {
  const out = {};
  const text = String(content || '');
  const m = /^---\r?\n([\s\S]*?)\r?\n---/.exec(text);
  const head = m ? m[1] : text.slice(0, 2000);
  for (const line of head.split(/\r?\n/)) {
    const kv = /^\s{2}(title|summary|status|proposer|priority|impact):\s*(.+)$/.exec(line);
    if (!kv) continue;
    let v = String(kv[2]).trim();
    v = v.replace(/^["']|["']$/g, '').trim();
    if (!out[kv[1]]) out[kv[1]] = v;
  }
  return out;
}

function loadProposalObjects(ctx, el) {
  if (proposalObjLoading || !ctx || !ctx.api || typeof ctx.api.request !== 'function') return;
  proposalObjLoading = true;
  ctx.api.request('v1/objects/Proposal?scope=global').then((r) => {
    proposalObjLoading = false;
    const objs = (r && r.ok && r.data && (r.data.objects || r.data.items)) || [];
    // 列表接口**只给元数据**（kind/name/scope/rv），不含 content——早先直接读 o.content
    // 导致所有提案「未声明 / 状态未知」。必须逐条现读正文（并行，43 条可接受），再解析。
    Promise.all(objs.map((o) => {
      const sc = o.scope || 'global';
      const fallback = { name: o.name, scope: sc, title: o.name, summary: '', status: '',
        proposer: '', priority: '', impact: '', _source: 'objects' };
      if (!ctx.api.object) return Promise.resolve(fallback);
      return ctx.api.object('Proposal', sc, o.name).then((one) => {
        const f = frontmatterFieldsOf((one && one.data && one.data.content) || '');
        return { name: o.name, scope: sc, title: f.title || o.name,
          summary: f.summary || '', status: f.status || '', proposer: f.proposer || '',
          priority: f.priority || '', impact: f.impact || '', _source: 'objects' };
      }).catch(() => fallback);
    })).then((rows) => {
      proposalObjRows = rows;
      if (el && el.isConnected) proposalsScreen(el, ctx);
    });
  }).catch(() => { proposalObjLoading = false; proposalObjRows = []; });
}

/* #433 批准/驳回时刻投影：Proposal 对象本身不带时刻，判定权威=ops DB approval_log
 * （GET /v1/approvals，obj="Kind/scope/name" / approvalId="proposal:scope/name"）。
 * 现读一次建 key→最近判定时刻映射（granted/rejected 才算判定），渲染时注入 approvedAt；
 * 拿不到=不注入，走既有诚实「时间未知」（零编造口径不变）。 */
let proposalDecisionTs = null; // null=未加载；{}=已加载但无判定行

const decisionKeyOf = (s) => String(s || '').toLowerCase().replace(/^(draft|proposal):/, '').replace(/\s+/g, '').trim();

function loadProposalDecisionTs(ctx, el) {
  if (proposalDecisionTs || !ctx || !ctx.api || typeof ctx.api.approvals !== 'function') return;
  ctx.api.approvals(200).then((r) => {
    const items = (r && r.ok && r.data && Array.isArray(r.data.approvals)) ? r.data.approvals : [];
    const map = {};
    items.forEach((a) => {
      if (!a || !hasText(a.ts) || a.decision !== 'granted') return;
      const raw = decisionKeyOf(String(a.approvalId || '').startsWith('proposal:') ? a.approvalId : a.obj);
      if (!raw) return;
      const ts = String(a.ts);
      [raw, raw.replace(/^[a-z0-9]+\//, '')].forEach((k) => {
        if (!map[k] || ts > map[k]) map[k] = ts;
      });
    });
    proposalDecisionTs = map;
    if (el && el.isConnected) proposalsScreen(el, ctx);
  }).catch(() => { proposalDecisionTs = {}; });
}

/** 提案行 → 注入判定时刻的渲染行（approvedAt 在场不覆盖——显式声明优先）。 */
function proposalRowWithDecisionTs(p) {
  if (!proposalDecisionTs || !p || typeof p !== 'object') return p;
  if (hasText(p.approvedAt) || !['approved', 'landed'].includes(p.status)) return p;
  const pk = decisionKeyOf(((p.kind || 'Proposal')) + '/' + (p.scope || 'global') + '/' + (p.name || ''));
  const ts = proposalDecisionTs[pk] || proposalDecisionTs[pk.replace(/^[a-z0-9]+\//, '')];
  return ts ? { ...p, approvedAt: ts } : p;
}

const proposalHistoryByView = new WeakMap();

function proposalRowsWithHistory(el, ctx, rows) {
  if (typeof ctx.api?.proposals !== 'function') return rows;
  const signature = JSON.stringify(rows.map((p) => [p.scope, p.name, p.resourceVersion, p.status]));
  let entry = proposalHistoryByView.get(el);
  if (entry?.signature !== signature) {
    entry = { signature, history: null };
    proposalHistoryByView.set(el, entry);
    const requested = entry;
    const hash = globalThis.location?.hash;
    Promise.resolve(ctx.api.proposals(true)).then((response) => {
      if (!response?.ok || proposalHistoryByView.get(el) !== requested || !Array.isArray(response.data?.proposals)) return;
      requested.history = new Map();
      for (const row of response.data.proposals) {
        requested.history.set(JSON.stringify([row.scope, row.name, row.resourceVersion]), row);
      }
      if (el.isConnected && globalThis.location?.hash === hash) {
        proposalsScreen(el, ctx);
      }
    }).catch(() => {});
  }
  if (!entry.history) return rows;
  if (!rows.length) return [...entry.history.values()];
  return rows.map((row) => {
    const history = entry.history.get(JSON.stringify([row.scope, row.name, row.resourceVersion]));
    if (!history) return row;
    return {
      ...row,
      submittedAt: row.submittedAt || history.submittedAt,
      approvedAt: row.approvedAt || history.approvedAt,
      landedAt: row.landedAt || history.landedAt,
    };
  });
}

function proposalsScreen(el, ctx) {
  const snapRows = ctx.store.proposals();
  // 快照空时回落对象枚举；对象也还没回来就先渲染「现读」占位。
  const rows = snapRows.length ? snapRows : (proposalObjRows || []);
  if (!snapRows.length && proposalObjRows === null) loadProposalObjects(ctx, el);
  const currentRows = proposalRowsWithHistory(el, ctx, rows);
  if (currentRows.length) loadProposalDecisionTs(ctx, el);
  const shown = currentRows.map(proposalRowWithDecisionTs);
  const focusName = String((ctx.params && ctx.params.name) || '').trim();
  if (focusName) propOpen.add(focusName);
  const cards = shown.map((p, i) => {
    const keys = p && typeof p === 'object' ? Object.keys(p) : [];
    const key = String((p && p.name) || '') || '#' + i;
    const open = propOpen.has(key);
    const isFocus = !!focusName && key === focusName;
    const known = ['title', 'summary', 'status', 'proposer', 'createdAt', 'scope', 'name'];
    // R-ENG-9 数据零编造：空串/空白=真实缺席，不渲染标签、。
    const has = (v) => v != null && String(v).trim() !== '';
    // #288 P1：列表正文不再是 `summary: … · status: …` 裸键值转储——
    // 摘要作为正文行直接可读；其余要素用中文标签出在元信息行（缺项不占位）。
    const summaryTxt = has(p.summary) ? trunc(String(p.summary), 160) : '';
    const metaParts = [];
    if (has(p.proposer)) metaParts.push(esc(tr('提案人：')) + esc(trunc(String(p.proposer), 30)));
    if (has(p.priority)) metaParts.push(esc(tr('优先级：')) + esc(trunc(String(p.priority), 20)));
    if (has(p.impact)) metaParts.push(esc(tr('影响面：')) + esc(trunc(String(p.impact), 60)));
    for (const [label, at] of [
      [p.submittedAt ? '提交' : '创建', p.submittedAt || p.createdAt], ['批准', p.approvedAt], ['落地', p.landedAt],
    ]) {
      if (has(at)) metaParts.push(esc(tr(label)) + ' <time title="' + esc(String(at)) + '">' + esc(fmtAbs(at)) + '</time>');
    }
    const sub = metaParts.join(' <span class="faint">·</span> ');
    // #433 同卡字段全检：结构化字段一律走 plainFieldValue 展开为 `k=v` 词行，
    // landing 单独走 proposalLandingLineHtml（相位/产物 chip）——任何字段不再落出 [object Object]。
    const extras = keys.filter((k) => !known.includes(k) && k !== 'summary' && k !== 'landing' && p[k] != null && p[k] !== '')
      .map((k) => '<span class="k">' + esc(k) + '</span><span class="v">' + esc(trunc(plainFieldValue(p[k]), 200)) + '</span>')
      .filter((x) => !x.endsWith('></span>')).join('');
    // V-14：「去审批」携带提案标识 approvals/:focus（#89 仅 submitted/pending 可点，
    // 终态/未知态由 proposalActionHtml 收口）；并附对象工作台与直达链接 prop/:name
    const propLink = p && p.name ? 'prop/' + encodeURIComponent(String(p.name)) : '';
    return '<div class="mini-row" data-prop="' + esc(key) + '"' + (isFocus ? ' data-prop-focused="1" style="outline:2px solid var(--accent)"' : '') + '>' +
      '<div class="mr-main"><div><b>' + esc(String(p.title || p.name || tr('未命名提案'))) + '</b> ' +
      // #288 P2：状态 chip 出人话（approved→已批准），不再与 action 区「已批准」徽章中英双写。
      chip(has(p.status) ? humanWord(String(p.status)) : tr('未声明'), 'mute') + '</div>' +
      (summaryTxt ? '<div class="small" style="margin-top:2px">' + esc(summaryTxt) + '</div>' : '') +
      '<div class="mr-sub small">' + (sub || '<span class="faint">' + esc(tr('要素字段缺席')) + '</span>') + '</div>' +
      proposalDraftHtml({ ...(p || {}), kind: (p && p.kind) || 'Proposal' },
        (ctx.store && typeof ctx.store.drafts === 'function') ? ctx.store.drafts() : []) +
      (open
        ? '<div class="mr-sub" style="margin-top:6px;white-space:pre-wrap">' + esc(has(p.summary) ? trunc(String(p.summary), 2000) : tr('summary 缺席——详情见对象工作台')) + '</div>' +
          (extras ? '<div class="kv" style="margin-top:6px">' + extras + '</div>' : '') +
          proposalLandingLineHtml(p) +
          '<div style="margin-top:6px;display:flex;gap:6px;flex-wrap:wrap">' +
          (p && p.name ? chipGo(tr('对象工作台'), objRoute('Proposal', p.scope || 'global', p.name), 'mute', true) : '') +
          (propLink ? chipGo(tr('直达链接'), propLink, 'mute', true) : '') +
          '</div>' +
          '<div class="small faint" style="margin-top:4px">' + esc(tr('再点一次卡片收起。')) + '</div>'
        : '') +
      '</div>' +
      proposalActionHtml(p) +
      '</div>';
  }).join('');
  el.innerHTML = '<div class="view-inner">' +
    screenHead(tr('需求提案'), tr('改进建议集：谁提的、内容是什么、批没批'),
      focusName ? chipGo(tr('全部提案'), 'proposals', 'mute', false) : '') +
    (shown.length ? '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('提案清单')) + '</span>' +
        chip(snapRows.length ? tr('数据源：快照') : rows.length ? tr('数据源：对象枚举') : tr('数据源：提案现读'), 'mute') + '</div><div class="card-b">' + cards + '</div>'
      : (proposalObjRows === null && !snapRows.length
        ? emptyBox(tr('正在读取在册提案…'), tr('快照为空，正在按对象枚举兜底。'))
        : emptyBox(tr('暂无提案'), tr('快照与对象枚举均为空（两路都查过才说没有）。')))) +
    '</div>';
  el.querySelectorAll('[data-prop]').forEach((row) => {
    row.addEventListener('click', (ev) => {
      if (ev.target.closest('[data-go]')) return;
      const key = row.dataset.prop;
      if (propOpen.has(key)) propOpen.delete(key); else propOpen.add(key);
      proposalsScreen(el, ctx);
    });
  });
  if (focusName) {
    const hit = el.querySelector('[data-prop-focused="1"]');
    if (hit && hit.scrollIntoView) hit.scrollIntoView({ behavior: 'smooth', block: 'center' });
  }
}

/* ---------- V-11：系统详情补 tasks / drafts / runs 三区块 ---------- */
function systemExtraBlocks(ctx, scope) {
  const tasks = ctx.store.tasks().filter((t) => t && (String(t.scope || '') === scope || String((t.spec && t.spec.scopeRef && t.spec.scopeRef.name) || '') === scope));
  const drafts = ctx.store.drafts().filter((d) => d && String(d.scope || 'global') === scope);
  const runs = ctx.store.runs().filter((r) => {
    if (!r) return false;
    let hay = '';
    try { hay = JSON.stringify([r.scope, r.ownerScope, r.involved, r.route, r.workflow]); } catch { hay = ''; }
    return hay.includes(scope);
  });
  const sec = (title, bodyHtml, emptyText) =>
    '<h2 class="sec-title">' + esc(title) + '</h2><div class="card"><div class="card-h"><span class="h-title">' + esc(title) + '</span></div>' +
    (bodyHtml || '<div class="card-b"><div class="small faint">' + esc(emptyText) + '</div></div>') + '</div>';
  const taskHtml = tasks.slice(0, 8).map((t) => {
    const id = (t.scope || 'global') + '/' + (t.name || '');
    const ph = String((t.status && t.status.phase) || '');
    return '<div class="mini-row" data-go="task/' + encodeURIComponent(id) + '" style="cursor:pointer">' +
      '<div class="mr-main"><div><b>' + esc(String((t.spec && t.spec.title) || t.name || id)) + '</b> ' +
      (ph ? chip(ph, ph === 'running' || ph === 'verifying' ? 'acc' : 'mute') : '') + '</div>' +
      '<div class="mr-sub small mono">' + esc(id) + '</div></div></div>';
  }).join('');
  const draftHtml = drafts.slice(0, 8).map((d) => {
    const sc = d.scope || 'global';
    return '<div class="mini-row" data-go="' + esc(docRoute(d.kind, sc, d.name)) + '" style="cursor:pointer">' +
      '<div class="mr-main"><div><b>' + esc(String(d.name || '')) + '</b> ' + kindBadge(String(d.kind || '')) + ' ' + chip(tr('草稿'), 'warn') + '</div>' +
      '<div class="mr-sub small mono">' + esc(String(d.fieldManager || '—')) + '</div></div>' +
      '<span class="ws-chip">' + chipGo(tr('去审批'), 'approvals/' + encodeURIComponent(d.kind + '/' + sc + '/' + d.name), 'acc', true) + '</span></div>';
  }).join('');
  const runHtml = runs.slice(0, 8).map((r) => {
    const wf = String(r.workflow || r.name || '');
    const no = r.run != null ? r.run : (r.no != null ? r.no : '');
    const go = wf && no !== '' && no != null ? 'wf/' + encodeURIComponent(wf) + '/r/' + encodeURIComponent(String(no)) : (wf ? 'wf/' + encodeURIComponent(wf) : '');
    return '<div class="mini-row"' + (go ? ' data-go="' + esc(go) + '" style="cursor:pointer"' : '') + '>' +
      '<div class="mr-main"><div><b class="mono">' + esc(wf || '—') + '</b> ' + (no !== '' ? '<span class="small faint">#' + esc(String(no)) + '</span>' : '') + '</div>' +
      '<div class="mr-sub small mono">' + esc(trunc(String(r.involved || r.route || '—'), 56)) + '</div></div></div>';
  }).join('');
  return sec(tr('相关任务'), taskHtml, tr('暂无相关任务。')) +
    sec(tr('草稿'), draftHtml, tr('暂无草稿。')) +
    sec(tr('运行记录'), runHtml, tr('暂无运行记录。'));
}

/* ---------- L8 本会话草稿卡（session.md §4：draft 可见 + 中文小结 + 可改） ----------
 * 数据同源=store.drafts()（草稿缓存）∪ 会话文档修改留痕（draft 字段）；
 * 关联判定按 fieldManager/sourceRef/sessionId 文本锚。
 * 纯函数零 DOM——node 直测；chat.js 会话页挂载本卡（会话页不在本文件独占范围）。 */

/** 草稿是否属于本会话（fieldManager/sessionId/sourceRef 三路文本锚，大小写不敏感）。 */
export function draftOfSession(d, sessionId) {
  const sid = String(sessionId || '').trim();
  if (!sid || !d) return false;
  const hay = [d.fieldManager, d.sessionId, d.sourceRef, d.source, d.reasonRef]
    .map((x) => String(x == null ? '' : x).toLowerCase()).join(' ');
  return hay.includes(sid.toLowerCase());
}

/** 本会话草稿卡：逐条显示改了什么（中文小结）+ 去审批/看草稿按钮；空态=诚实「没有草稿」。 */
export function sessionDraftCardHtml(sessionId, drafts, docEdits) {
  const ds = (drafts || []).filter((d) => draftOfSession(d, sessionId)).slice(0, 8);
  const head = '<div class="card-h"><span class="h-title">' + esc(tr('本会话草稿')) + '</span>' +
    '<span class="h-right">' + chip(String(ds.length) + tr(' 份'), ds.length ? 'warn' : 'mute') + '</span></div>';
  const body = ds.map((d) => {
    const key = String(d.kind || '') + '/' + String(d.scope || 'global') + '/' + String(d.name || '');
    const summary = String((d.draft && d.draft.summary) || d.summary || '');
    return '<div class="mini-row"><div class="mr-main"><div><b>' + esc(String(d.name || key)) + '</b> ' +
      kindBadge(String(d.kind || '')) + ' ' + chip(tr('待审草稿'), 'warn') + '</div>' +
      (summary ? '<div class="mr-sub small">' + esc(trunc(summary, 120)) + '</div>' : '') +
      '<div class="mr-sub small mono">' + esc(trunc(key, 60)) + '</div></div>' +
      '<span class="ws-chip">' + chipGo(tr('去审批'), 'approvals/' + encodeURIComponent(key), 'acc', true, tr('审这份草稿')) +
      ' ' + chipGo(tr('看草稿'), docRoute(d.kind || 'DesignDoc', d.scope || 'global', d.name || ''), 'mute', true, tr('打开草稿正文')) +
      '</span></div>';
  }).join('');
  const edits = (docEdits || []).filter((e) => e && (e.draft && e.draft.present || draftOfSession(e, sessionId))).slice(0, 8);
  const editsHtml = edits.map((e) => '<div class="mini-row"><div class="mr-main"><div><b class="mono">' +
    esc(trunc(String(e.path || e.name || ''), 56)) + '</b> ' + chip(tr('改过待审'), 'warn') + '</div>' +
    (e.draft && e.draft.summary ? '<div class="mr-sub small">' + esc(trunc(String(e.draft.summary), 120)) + '</div>' : '') +
    '</div></div>').join('');
  const inner = ds.length || edits.length
    ? body + editsHtml
    : '<div class="small faint">' + esc(tr('本会话没有待审草稿（会话只做文档预更新，改动会先在这里列出）。')) + '</div>';
  return '<section class="card"><div class="card-h"><span class="h-title">' + esc(tr('本会话草稿')) + '</span>' +
    '<span class="h-right">' + chip(String(ds.length + edits.length) + tr(' 份'), 'mute') + '</span></div>' +
    '<div class="card-b">' + inner + '</div></section>';
}

/* ---------- 系统详情（#/s/:name——scope 视角的对象清单+摘要） ---------- */
function systemScreen(el, ctx) {
  const scope = String(ctx.params.name || '');
  const objs = ctx.store.objects().filter((o) => o.scope === scope);
  const evs = ctx.store.events().filter((e) => String(e.involved || '').includes(scope)).slice(0, 10);
  const byKind = {};
  objs.forEach((o) => { byKind[o.kind] = (byKind[o.kind] || 0) + 1; });
  el.innerHTML = '<div class="view-inner">' +
    screenHead(scope, scope + tr('：这里的对象、任务、草稿、运行与事件，点开看详情'), chipGo(tr('系统树'), 'tree', 'mute', false)) +
    '<div class="statbar">' +
    Object.keys(byKind).sort().map((k) =>
      '<div class="stat" data-go="' + esc('obj/' + encodeURIComponent(k)) + '" role="link"><div class="st-num">' + byKind[k] + '</div>' +
      '<div class="st-label">' + esc(k) + '</div></div>').join('') +
    '</div>' +
    (objs.length
      ? tr('<h2 class="sec-title">对象</h2><div class="card"><div class="card-h"><span class="h-title">对象</span></div><div class="card-b">') + objs.map((o) =>
        '<div class="mini-row" data-go="' + esc(objRoute(o.kind, o.scope, o.name)) + '">' +
        '<div class="mr-main"><div><b>' + esc(o.name) + '</b> ' + kindBadge(o.kind) + '</div>' +
        '<div class="mr-sub small mono">r' + esc(String(o.rv || 0)) + '</div></div></div>').join('') + '</div>'
      : emptyBox(tr('该 scope 暂无在册对象'), tr('该 scope 下暂无对象。'))) +
    (evs.length ? tr('<h2 class="sec-title">最近相关事件</h2><div class="card"><div class="card-h"><span class="h-title">最近相关事件</span></div><div class="card-b">') + evs.map((e) =>
      '<div class="mini-row" data-go="event/' + encodeURIComponent(String(e.id ?? '')) + '">' +
      '<div class="mr-main"><div>' + esc(String(e.type || '')) + '</div>' +
      '<div class="mr-sub small mono">' + esc(trunc(String(e.involved || '—'), 60)) + '</div></div></div>').join('') + '</div>' : '') +
    systemExtraBlocks(ctx, scope) +
    '</div>';
}

export function render(el, ctx) {
  const r = ctx.route;
  if (r === 'tree') treeScreen(el, ctx);
  else if (r === 'docs') docsScreen(el, ctx);
  else if (r === 'designdoc') designDocScreen(el, ctx);
  else if (r === 'connectors') connectorsScreen(el, ctx);
  else if (r === 'proposals' || r === 'prop') proposalsScreen(el, ctx);
  else if (r === 's') systemScreen(el, ctx);
  else el.innerHTML = '<div class="view-inner">' + emptyBox(tr('未知薄屏'), String(r)) + '</div>';
}

/* 业务控制台占位屏（2026-11-26 用户裁决：先不加东西——显式占位词形，不装内容）。
 * V-22：词形显式声明「业务层未部署（设计稿在册）」+ 设计文档深链。 */
export function renderBiz(el, ctx) {
  void ctx;
  el.innerHTML = '<div class="view-inner">' +
    '<div class="biz-hero">' +
    '<div class="biz-hero-mark">B</div>' +
    '<h2 class="sec-title">' + esc(tr('业务控制台')) + '</h2>' +
    '<div class="small faint">' + esc(tr('业务功能尚未接入。')) + '</div>' +
    '<div style="margin-top:10px">' + chipGo(tr('查看业务设计草稿'), 'designdoc/' + encodeURIComponent('core_design') + '/' + encodeURIComponent('concepts/business-system.md'), 'mute', true) + '</div>' +
    '</div></div>';
}
