import { workFilters, proposalWork } from './work-ui.js';
import { newProposal } from './new-proposal.js';
import { designDocErrorHtml, showDesignReadFailure } from './design-reader-retry.js';
import { bindPDFExport } from './design-pdf.js';
import { proposalReviewOf } from './proposal-review.js';
import { designRelations, relationGroupsHtml } from './design-relations.js';
import { editEntryHtml, wireChatEditEntry } from './settings-scheme-view.js';
import { objlistScopeFacets } from './objects.js';
import { workspaceHeading } from './workspace-heading.js';
import { esc, trunc, relAge, fmtAbs } from '../core/format.js';
import { chip, chipGo, safeLink, kv, emptyBox, screenHead, kindBadge, objRoute, docRoute } from '../render/chips.js';
import { showDesignDocumentHistory } from '../render/document-history.js';
import { bindDesignLinks } from '../render/design-links.js';
import { formatRuleLists } from '../render/design-rules.js';
import { renderMarkdown, rawDisclosure } from '../render/md.js';
import { paintMetaHeader } from '../render/meta-header.js';
import { frontmatterTags, schemeCategories, filterByCategory, categoryOfRef, loadSchemeProjection } from './tags.js';
import { t as tr } from '../core/i18n.js';
import { humanWord } from '../core/human-words.js';
import { landingAnchorOf } from '../core/trace.js';
import { seedSharedScope, setSharedScope, SCOPE_ALL } from '../core/scope-state.js';
import { tagHeatOf } from './docs-pane.js';
import { listPagerHtml, listRoute } from '../core/paged-list.js';
import { bindDesignFilters, designFiltersHtml, designScopeLabel } from './design-filters.js';
import { designFilters, designListRoute, designOrigin, withDesignOrigin, designDocRoute,
  designCatalogueQuery, saveDesignFilters, rememberDesignPage, bindDesignNavigation } from './design-navigation.js';
import { bindDesignPreview, designPreviewHtml } from './design-preview.js';

/* ---------- 视图态 ---------- */
// #161 系统树重做：tab 行 scope（与 #156 objlist 同源共享态）+ 全树即时搜索 + kind 列表分页。
const treeView = { scope: undefined, q: '', kind: '', page: 1 };
let treeSchemeFetched = false;      // GET /v1/scheme 投影现读一次（失败=仅快照投影）
let treeSchemeProjection = null;    // 现读到的 scheme 投影（分类口径 #109）
const dd = { cache: new Map() }; // designdoc 工作台态（HEAD 现读——cache 仅防抖同屏重绘）
/* ---------- 系统树落点：对象 → 设计仓文档「显式映射」（#73） ----------
 * 旧实现把 ServiceDesc 硬编码成 core_design/goal.md + repoOfScope 形态猜仓，sqlite 在册
 * 对象与设计仓 .md 各自在册却无 key 关联。现改为读后端权威映射 GET /v1/docmap
 * （scheme docTypes + 设计仓文档索引派生，见 apiserver/docmap.go）；缺映射=诚实「未关联
 * 设计文档」空态，绝不回退 goal.md。 */
let treeDocMap = Object.create(null);   // { 'Kind|scope|name': {repo, path} }——服务端投影，前端不自建
let treeDocMapFetched = false;          // 单次现读（展开树/重进不重复拉取）

// 通用文档名（scheme docType 形态投影：goal/desc/rule…）——它们是文档类型载体，不是对象落点。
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
  return '<div class="tree-cat-bar d-flex gap-2 align-items-center mb-25 flex-wrap">' +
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
      '" title="' + esc(k.kind) + '" data-tree-kind="' + esc(k.kind) + '" aria-pressed="' + on + '">' +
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
  return (go ? '<a href="#/' + esc(go) + '"' : '<div') + ' class="tree-row redo" data-tree-row="' + esc(String(o.name || '')) + '"' +
    (go ? ' data-go="' + esc(go) + '"' : '') + ' title="' + esc(hover) + '">' +
    kindBadge(o.kind) +
    '<span class="tree-row-main"><span class="tree-row-name lk">' + treeHighlight(o.name, q) + '</span>' +
    (summary ? '<span class="tree-row-summary">' + treeHighlight(trunc(summary, 72), q) + '</span>' : '') + '</span>' +
    (o.kind === 'ServiceDesc' && !go
      ? '<span class="chip warn tiny">' + esc(tr('未关联设计文档')) + '</span>' : '') +
    (go ? '</a>' : '</div>');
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
  return '<div class="view-inner workspace-page tree-redo">' + workspaceHeading(tr('系统树')) + treeTabsHtml(m, f) +
    '<div class="tree-two">' + treeKindRailHtml(m.kinds, f.kind) +
    '<section class="tree-rows-pane"><div class="tree-rows-head small faint">' + esc(head) + '</div>' +
    '<div class="tree-rows" data-tree-rows>' + rows + '</div>' + treePagerHtml(m) + '</section></div></div>';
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
      if (el.isConnected && !ctx.signal?.aborted) treeScreen(el, ctx); // 映射到位重绘落点
    }).catch(() => {});
  }
  // #109/#161 scheme 分类投影现读（GET /v1/scheme；失败=仅快照投影，诚实注脚）。
  if (!treeSchemeFetched && ctx && ctx.api && typeof ctx.api.request === 'function') {
    treeSchemeFetched = true;
    loadSchemeProjection(ctx.api).then((data) => {
      if (data) treeSchemeProjection = data;
      if (el.isConnected && !ctx.signal?.aborted) treeScreen(el, ctx);
    }).catch(() => {});
  }
  const get = typeof ctx.store.get === 'function' ? (k) => ctx.store.get(k) : () => null;
  const kinds = typeof ctx.store.kinds === 'function' ? ctx.store.kinds() : null;
  const scheme = Object.assign({}, ctx.schemeProjection || {}, treeSchemeProjection || {});
  const cats = schemeCategories(get('docTypes'), get('scheme'), kinds, scheme);
  const all = ctx.store.objects();
  const facets = objlistScopeFacets(all, { ...ctx, schemeProjection: scheme });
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

/* ---------- 设计文档工作台（#/designdoc[/:repo/:path]） ---------- */

/** #163 屏头动作：选中文档=显眼「修改文档」主按钮（非 ghost——既定主通路入口），未选=空。
 * 纯函数无 DOM，供 node 单测直测。 */
export function designDocActionsHtml(sel) {
  if (!sel || !sel.repo || !sel.path) return '';
  const pdf = '<button type="button" class="btn btn-chip sm" data-dd-export-pdf>' + esc(tr('导出 PDF')) + '</button>' +
    '<span class="small" role="status" data-dd-export-status></span>';
  const history = '<button type="button" class="btn btn-chip sm" data-dd-history>' + esc(tr('查看历史')) + '</button>' + ' ' + pdf;
  const fork = '<a class="lk" href="#/' + esc(listRoute('fork',{ref:'DesignDoc/'+sel.repo+'/'+sel.path})) + '">Fork</a> ';
  if (sel.readOnly) return fork + history;
  /* #280：功能巡检写入入口（异常/优化/失效分 scope 核对）。 */
  return '<button type="button" class="btn btn-primary sm" data-dd-chatfix title="' +
    esc(tr('打开三栏修改页：左原文件 / 中对话 / 右元信息与相关性')) + '">' + esc(tr('修改文档')) + '</button> ' + fork + history + ' ' +
    '<a class="btn btn-chip sm" href="#/' + esc(withDesignOrigin('designdoc-inspection/' + encodeURIComponent(sel.repo) + '/' + encodeURIComponent(sel.path))) +
    '" title="' + esc(tr('异常/优化/失效 分 scope 核对，结论以建议写入')) + '">' + esc(tr('功能巡检')) + '</a>';
}

/** 2026-12-04 用户裁决：「修改文档」不再弹窗——进独立三栏详情页（左原文件 / 中对话 /
 * 右 metadata·ref·相关性）。工作台只负责递深链，写面与会话全在 designdoc-edit 屏完成。 */
function bindDesignDocChat(el, ctx, sel) {
  const btn = el.querySelector('[data-dd-chatfix]');
  if (!btn || !sel || !sel.repo || !sel.path) return;
  if (ctx.api?.designDraft) {
    void ctx.api.designDraft(sel.repo, sel.path).then(r => {
      if (!btn.isConnected || ctx.signal?.aborted || !r.ok || r.data?.repo !== sel.repo ||
          r.data?.path !== sel.path || !r.data.updatedAt) return;
      btn.textContent = tr('继续编辑草稿');
      btn.title = tr('此处显示正式版本。打开草稿查看尚未 Apply 的修改');
    }).catch(() => {});
  }
  btn.addEventListener('click', () => {
    ctx.go(withDesignOrigin('designdoc/' + encodeURIComponent(sel.repo) + '/' + encodeURIComponent(sel.path) + '/edit'));
  });
}

async function hydrateDesignDoc(el, ctx, repo, path, attempt = 0) {
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  const signal = ctx.signal;
  const box = el.querySelector('[data-dd-body]');
  const cacheKey = repo + '|' + path;
  const current = () => box?.isConnected && !signal?.aborted && (typeof location === 'undefined' || location.hash === stamp);
  if (!current()) return;
  const res = await ctx.api.designDoc(repo, path, signal).catch(() => null);
  if (!current()) return;
  if (!res?.ok) {
    showDesignReadFailure({ box, signal, current, attempt, result: res,
      reload: next => void hydrateDesignDoc(el, ctx, repo, path, next) });
    return;
  }
  dd.cache.delete(cacheKey);
  if (dd.cache.size >= 50) dd.cache.delete(dd.cache.keys().next().value);
  dd.cache.set(cacheKey, res);
  const actions = el.querySelector('[data-dd-actions]');
  if (actions) {
    actions.innerHTML = designDocActionsHtml({ repo, path, readOnly: res.data?.readOnly });
    const system = /^systems\/([^/]+)\/docs\//.exec(path)?.[1];
    if (system && repo !== 'cored-builtin') actions.insertAdjacentHTML('afterbegin', alignLink(system, repo));
    if (repo === 'cored-builtin' && !res.data?.readOnly) {
      actions.insertAdjacentHTML('afterbegin', '<a class="btn btn-chip sm" href="#/builtins?ref=' +
        encodeURIComponent('DesignDoc/' + repo + '/' + path) + '">' + esc(tr('编辑、版本与还原')) + '</a> ');
    }
    actions.querySelector('[data-dd-history]').addEventListener('click', () => showDesignDocumentHistory(ctx, repo, path));
    bindPDFExport(actions, ctx, repo, path, res.data?.sha);
    bindDesignDocChat(el, ctx, { repo, path });
  }
  const data = res.data && typeof res.data === 'object' ? res.data : {};
  const heading = el.querySelector('[data-dd-heading] h1');
  const detail = el.querySelector('[data-dd-ref]');
  if (detail && data.readOnly) {
    detail.insertAdjacentHTML('beforeend', '<span class="chip tiny mute">' + esc(tr(data.source === 'builtin' || repo === 'cored-builtin' ? '内置文档 · 只读' : '只读')) + '</span>');
  }
  const content = data.content != null ? String(data.content) : (typeof res.data === 'string' ? res.data : '');
  // R-UX-10：正文先行——frontmatter 不再占首屏（原文折叠可查）。
  // 元数据 header（2026-11-28 用户裁决）：metadatainfo 侧车展示公用组件（HEAD 文档账=sha 诚实）。
  box.removeAttribute('role');
  const relations = relationGroupsHtml(designRelations(content, data), { repo }, designOrigin());
  box.innerHTML = '<div data-dd-bodywrap>' + designPreviewHtml({ ...data, content }, { showPath: false, reader: true }) +
    '<footer class="design-doc-footer"><details><summary>' + esc(tr('文档信息')) +
    '</summary><div data-meta-header-slot></div></details>' + relations + rawDisclosure(tr('查看 Markdown 原文'), content) + '</footer></div>';
  const article = box.querySelector('.design-doc-prose');
  const leading = article?.firstElementChild?.matches('h1') ? article.firstElementChild : null;
  const title = data.title || leading?.textContent.trim();
  if (heading && title) heading.textContent = title;
  if (leading && leading.textContent.trim() === title) leading.remove();
  article?.querySelectorAll(':scope > h1').forEach((section) => {
    const h2 = document.createElement('h2');
    h2.append(...section.childNodes);
    section.replaceWith(h2);
  });
  // 设计文档 tag 相关性（2026-12-03 用户令）：相关度=本屏已加载设计文档里该 tag 的命中占比
  // （与文档库同一口径）；只加载 1 份时着不出差别——不硬造梯度，交给 tagHeatHtml 的原因说明。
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
    { kind: 'DesignDoc', scope: data.repo || repo, name: path }, content,
    { head: true, headSha: String(data.sha || ''), sidecar: (data.meta && typeof data.meta === 'object') ? data.meta : null,
      provenance: (data.provenance && typeof data.provenance === 'object') ? data.provenance : null, tagHeat });
  formatRuleLists(article);
  bindDesignPreview(box);
  bindDesignLinks(article, repo, path, new URLSearchParams(stamp.split('?')[1]).get('section'));
}

export function designCatalogueHtml(data, filters) {
  const tagRouteFor = (tag) => designListRoute({ ...filters, tag, cursor: '' });
  const tags = new Map(Object.entries(data.tagCounts || {}));
  if (filters.tag && !tags.has(filters.tag)) tags.set(filters.tag, 0);
  const labelFor = (tag) => tag.includes(':') ? tag.slice(tag.indexOf(':') + 1) : tag;
  const railRows = [...tags].sort(([a, ac], [b, bc]) => bc - ac || a.localeCompare(b));
  const tagLink = (tag, text, count) => '<a class="design-tag-filter' + ((filters.tag || '') === tag ? ' on' : '') +
    '" href="#/' + esc(tagRouteFor(tag)) + '" title="' + esc(tag || text) + '"' + ((filters.tag || '') === tag ? ' aria-current="page"' : '') +
    '><span>' + esc(text) + '</span>' + (count == null ? '' : '<small>' + esc(count) + '</small>') + '</a>';
  const rail = '<aside class="workspace-surface design-tag-rail"><h2>' + esc(tr('标签')) + '</h2><div class="design-tag-links">' +
    tagLink('', tr('全部标签'), null) + railRows.map(([tag, count]) => tagLink(tag, labelFor(tag), count)).join('') + '</div></aside>';
  const files = data.items || data.docs || [];
  const list = files.map((file) => {
    const title = file.title || file.path.split('/').at(-1).replace(/\.md$/i, '');
    const ref = withDesignOrigin(designDocRoute(file), filters);
    const scope = designScopeLabel(file.scope);
    const meta = [...new Set([file.system, scope, file.docType].filter(Boolean))].join(' · ');
    return '<li class="workspace-list-row" data-dd-file><div class="workspace-list-copy">' +
      '<a class="workspace-row-title" title="' + esc(file.path) + '" href="#/' + esc(ref) + '">' + esc(title) + '</a>' +
      (file.summary ? '<p>' + esc(file.summary) + '</p>' : '') +
      (meta ? '<span class="small faint">' + esc(meta) + '</span>' : '') +
      '</div>' + (file.tags?.length ? '<div class="workspace-row-tags">' + file.tags.slice(0, 4).map((tag) =>
        '<a class="chip mute tiny" title="' + esc(tag) + '" href="#/' + esc(tagRouteFor(tag)) + '">' + esc(labelFor(tag)) + '</a>').join('') +
        '</div>' : '') + '</li>';
  }).join('');
  const filtered = filters.q || filters.scope || filters.system || filters.tag || filters.docType;
  const reset = filtered
    ? '<a class="dd-reset" href="#/designdoc?all=1">' + esc(tr('清除筛选')) + '</a>' : '';
  return designFiltersHtml(data, filters) +
    '<div class="design-catalogue-grid">' + rail + '<section class="workspace-surface"><div class="workspace-section-heading"><h2>' + esc(tr('文档')) +
    '</h2><span class="small faint">' + esc(String(data.count ?? files.length)) + '</span>' + reset + '</div>' +
    (list ? '<ul class="workspace-list">' + list + '</ul>' : emptyBox(tr('没有匹配的设计文档'))) +
    listPagerHtml('designdoc', filtered ? filters : { ...filters, all: '1' }, data) + '</section></div>';
}

function alignLink(system, repo) {
  return '<a class="btn btn-secondary sm" href="#/' + esc(listRoute('document-alignment', { system, repo })) +
    '">' + esc(tr('文档对齐修复')) + '</a> ';
}

function designDocScreen(el, ctx) {
  const { repo, path } = ctx.params || {};
  const signal = ctx.signal;
  if (repo && path) {
    const origin = designOrigin();
    const back = origin ? designListRoute(origin) : 'designdoc';
    const source = origin && [origin.q && '“' + origin.q + '”', designScopeLabel(origin.scope), origin.system,
      origin.tag && '#' + origin.tag].filter(Boolean).join(' · ');
    el.innerHTML = '<div class="view-inner workspace-page design-doc-reader"><div class="design-doc-toolbar">' +
      '<a class="btn btn-ghost sm" href="#/' + esc(back) + '">' + esc(tr('← 设计文档')) +
      '</a><div data-dd-heading><h1>' + esc(path.split('/').at(-1).replace(/\.md$/i, '')) +
      '</h1></div>' +
      (origin ? '<nav class="dd-neighbors" aria-label="' + esc(tr('文档导航')) + '"></nav>' : '') +
      '<span data-dd-actions></span></div>' +
      '<div class="design-doc-ref small faint" data-dd-ref><code>' + esc(repo + '/' + path) + '</code>' +
      (source ? '<a class="dd-origin" href="#/' + esc(back) + '">' + esc(tr('来源') + ' · ' + source) + '</a>' : '') + '</div>' +
      '<section class="workspace-surface workspace-document" data-dd-body role="status">' + esc(tr('正在读取正文…')) + '</section></div>';
    void hydrateDesignDoc(el, ctx, repo, path);
    if (origin) void bindDesignNavigation(el.querySelector('.dd-neighbors'), ctx, origin, { repo, path });
    return;
  }
  const filters = designFilters();
  el.innerHTML = '<div class="view-inner workspace-page">' + workspaceHeading(tr('设计文档'),
    alignLink(filters.system) + chipGo(tr('cored 内置文档'), designDocRoute({ repo: 'cored-builtin', path: 'README.md' }), 'mute')) +
    '<div data-dd-tree><p class="small faint" role="status">' + esc(tr('正在读取设计文档…')) + '</p></div></div>';
  const treeBox = el.querySelector('[data-dd-tree]');
  const showListError = (result) => {
    if (signal?.aborted || !treeBox?.isConnected) return;
    treeBox.innerHTML = designDocErrorHtml(tr('设计文档列表暂不可读'), result,
      '<button type="button" class="btn btn-chip sm" data-dd-list-retry>' + esc(tr('重试')) + '</button>');
    treeBox.querySelector('[data-dd-list-retry]')?.addEventListener('click', () => designDocScreen(el, ctx));
  };
  const load = () => ctx.api.request(designCatalogueQuery(filters), { signal }).then((response) => {
    if (signal?.aborted || !treeBox?.isConnected) return;
    // Catalogues can change between visits. Keep the criteria if the saved
    // cursor expired or no longer has any results on its side of the boundary.
    if (filters.cursor && (response?.status === 400 ||
        (response?.ok && !(response.data?.items || response.data?.docs)?.length))) {
      filters.cursor = '';
      return load();
    }
    if (!response?.ok) { showListError(response); return; }
    saveDesignFilters(filters);
    rememberDesignPage(filters, response.data || {});
    treeBox.innerHTML = designCatalogueHtml(response.data || {}, filters);
    bindDesignFilters(treeBox, ctx, filters);
  });
  load().catch(() => showListError(null));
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
 * 复用既有 chip/chipGo 形态；有可追锚点再附跳转 chip。landing 缺席/非对象=空串不占位。 */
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
  return '<div class="mr-sub small mt-1 d-flex gap-2 flex-wrap align-items-center">' +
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
 * 一跳到运行或产物对象，产物对象页再带 SystemChannel/run/commit 链——两跳内可达落地。
 * 锚缺席=诚实空态，绝不画假链接。 */
export function proposalLandingHtml(p) {
  const a = landingAnchorOf(p);
  if (!a) return '';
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
    const landing = (st === 'approved' || st === 'landed') && landingAnchorOf(o) ? ' ' + proposalLandingHtml(o) : '';
    return '<span class="ws-chip">' + chip(tr(PROPOSAL_TERMINAL_LABEL[st]), cls) +
      ' ' + proposalTimeHtml(o) + '</span>' + landing;
  }
  if (PROPOSAL_PENDING_STATUS.has(st)) {
    const route = hasText(o.name) ? 'approval/' + encodeURIComponent(['proposal', o.scope || 'global', o.name].join('|')) : 'approvals';
    /* 2026-12-04 用户令「除了 approve 然后驳回，还有开启 session 走对话」：
     * 第三条动线=去对象工作台用「修改意图」对话修改（那里是会话草稿累积、人工确认后生效），
     * 改完再回来重新 apply。此处只给入口，不在这里改内容——
     * 「按 anchor 作废同源草稿」需要后端支持（见 req-proposal-discuss-and-reapply）。 */
    const talk = hasText(o.name)
      ? ' ' + editEntryHtml({ kind: 'Proposal', scope: o.scope || 'global', name: o.name }, '对话修改', false)
      : '';
    return '<span class="ws-chip">' + chipGo(tr('去审批'), route, 'acc', true, tr('定位至审批页该提案')) + talk + '</span>';
  }
  const honest = st ? tr('当前状态不提供审批入口') : tr('状态未知，不提供审批入口');
  return '<span class="small faint">' + esc(honest) + '</span>';
}

/** 提案卡草稿面（req-proposal-discuss-and-reapply，纯函数）：
 * 只显示与本案同对象的真实草稿（kind/scope/name 全等或同 anchor），summary 来自后端而非编造；
 * 已 superseded 的旧稿显式「已作废（superseded by X）」——同源多稿收敛后可审计。
 * 无草稿=空串（提案卡不画假 diff/假待批）。 */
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
  return '<div class="mr-sub small mt-1">' + cards + '</div>';
}

const proposalViews = new WeakMap();
const proposalStatuses = ['draft', 'submitted', 'approved', 'rejected', 'landed'];

function readProposalView(el, ctx, name, params, hash) {
  const scope = ctx.params?.scope || params.get('scope') || '';
  const list = !name && (ctx.api?.proposalsPage || ctx.api?.proposals);
  const detail = name && (ctx.api?.proposal || ctx.api?.request);
  if (!list && !detail) {
    const rows = ctx.store?.proposals?.() || [];
    return { rows: name ? rows.filter((row) => row.name === name && (!scope || row.scope === scope)) : rows };
  }
  const current = proposalViews.get(el);
  if (current?.hash === hash && current.name === name && current.signal === ctx.signal) return current;
  const entry = { hash, name, signal: ctx.signal, rows: [], loading: true };
  proposalViews.set(el, entry);
  const opts = ctx.signal ? { signal: ctx.signal } : undefined;
  const request = name
    ? (ctx.api.proposal
      ? ctx.api.proposal(name, scope, opts)
      : ctx.api.request('v1/proposals/' + encodeURIComponent(name) + '?' + new URLSearchParams({ history: 'true', scope }), opts))
    : (ctx.api.proposalsPage
      ? ctx.api.proposalsPage({ limit: 25, scope, system:params.get('system'),tag:params.get('tag'),category:params.get('category'),source:params.get('source'), q: params.get('q'), status: params.get('status'), cursor: params.get('cursor') }, opts)
      : ctx.api.proposals(true));

  const repaint = () => {
    if (el.isConnected && proposalViews.get(el) === entry && !entry.signal?.aborted &&
        (globalThis.location?.hash || '') === hash) proposalsScreen(el, ctx);
  };
  Promise.resolve(request).then((res) => {
    entry.loading = false;
    if (res?.ok && res.data) {
      entry.rows = name ? [{ ...res.data.spec, ...res.data }] : (res.data.items || res.data.proposals || []);
      entry.page = res.data;
      entry.total = res.data.total;
    } else {
      entry.error = res?.status === 404 ? tr('找不到这份提案') : tr('读取提案失败，请重试');
    }
    repaint();
  }, () => {
    entry.loading = false;
    entry.error = tr('读取提案失败，请重试');
    repaint();
  });
  return entry;
}

function proposalsScreen(el, ctx) {
  if (el.addEventListener) wireChatEditEntry(el);
  const hash = globalThis.location?.hash || '';
  const params = new URLSearchParams(hash.split('?')[1] || '');
  const focusName = String(ctx.params?.name || '').trim();
  if (!focusName && params.get('new')==='1') return newProposal(el,ctx,params);
  const state = readProposalView(el, ctx, focusName, params, hash);
  const shown = state.rows;
  const back = listRoute('proposals', Object.fromEntries(new URLSearchParams(params.get('from') || '')));
  const cards = shown.map((p, i) => {
    const keys = p && typeof p === 'object' ? Object.keys(p) : [];
    const key = String((p && p.name) || '') || '#' + i;
    const open = !!focusName;
    const isFocus = !!focusName && key === focusName;
    const known = ['system','category','tags','source','sourceRun','sourceSession','title', 'summary', 'status', 'proposer', 'createdAt', 'scope', 'name', 'spec', 'content',
      'resourceVersion', 'impact', 'priority', 'submittedAt', 'approvedAt', 'landedAt', 'acceptance', 'acceptanceCount'];
    // R-ENG-9：空白字段不渲染标签。
    const has = (v) => v != null && String(v).trim() !== '';
    // #288 P1：列表正文不再是 `summary: … · status: …` 裸键值转储——
    // 摘要作为正文行直接可读；其余要素用中文标签出在元信息行（缺项不占位）。
    const summaryTxt = has(p.summary) ? trunc(String(p.summary), 160) : '';
    const metaParts = [];
    if (has(p.proposer)) metaParts.push(esc(tr('提案人：')) + esc(trunc(String(p.proposer), 30)));
    if (has(p.priority)) metaParts.push(esc(tr('优先级：')) + esc(trunc(String(p.priority), 20)));
    if (has(p.impact)) metaParts.push(esc(tr('影响范围：')) + esc(open ? p.impact : trunc(String(p.impact), 60)));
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
    const detailParams = new URLSearchParams({ scope: p.scope || 'global' });
    if (!focusName && params.size) detailParams.set('from', params.toString());
    const propLink = p.name ? 'prop/' + encodeURIComponent(p.name) + '?' + detailParams : '';
    const body = open ? proposalReviewOf(p).body : '';
    const acceptance = Array.isArray(p.acceptance) ? p.acceptance : [];
    return '<div class="mini-row proposal-row" data-prop="' + esc(key) + '"' + (isFocus ? ' data-prop-focused="1" ' : '') + '>' +
      '<div class="mr-main"><div>' +
      (propLink && !open
        ? '<a class="lk" href="#/' + esc(propLink) + '">' + esc(p.title || p.name) + '</a>'
        : '<b>' + esc(String(p.title || p.name || tr('未命名提案'))) + '</b>') + ' ' +
      // #288 P2：状态 chip 出人话（approved→已批准），不再与 action 区「已批准」徽章中英双写。
      (Object.hasOwn(PROPOSAL_TERMINAL_LABEL, String(p.status || '').trim().toLowerCase()) ? '' :
        chip(has(p.status) ? humanWord(String(p.status)) : tr('未声明'), 'mute')) + '</div>' +
      proposalWork(p) +
      (summaryTxt && p.summary!==p.title ? '<div class="small mt-05">' + esc(open ? p.summary : summaryTxt) + '</div>' :
        (open ? '<div class="small faint">' + esc(tr('这份提案未提供摘要')) + '</div>' : '')) +
      (sub ? '<div class="mr-sub small">' + sub + '</div>' : !p.title && !p.summary && !p.name ?
        '<div class="mr-sub small faint">' + esc(tr('要素字段缺席')) + '</div>' : '') +
      proposalDraftHtml({ ...(p || {}), kind: (p && p.kind) || 'Proposal' },
        (ctx.store && typeof ctx.store.drafts === 'function') ? ctx.store.drafts() : []) +
      (open
        ? (body ? '<div class="md-body">' + renderMarkdown(body) + '</div>' : '') +
          (acceptance.length ? '<h2>' + esc(tr('验收标准')) + '</h2><ul>' +
            acceptance.map((line) => '<li>' + esc(line) + '</li>').join('') + '</ul>' : '') +
          (extras ? '<div class="kv mt-15">' + extras + '</div>' : '') +
          proposalLandingLineHtml(p) +
          '<div class="mt-15 d-flex gap-2 flex-wrap">' +
          (p && p.name ? chipGo(tr('对象工作台'), objRoute('Proposal', p.scope || 'global', p.name), 'mute', true) : '') +
          '</div>'
        : '') +
      '</div>' +
      '<div class="proposal-actions">' + proposalActionHtml(p) + '</div>' +
      '</div>';
  }).join('');
  const searchReset = !focusName && params.size
    ? '<a class="btn btn-ghost sm" href="#/proposals">' + esc(tr('清除筛选')) + '</a>' : '';
  const create=listRoute('proposals',{new:1,scope:params.get('scope'),system:params.get('system'),tag:params.get('tag'),category:params.get('category'),from:params.toString()});
  const search = '<form data-proposal-search class="work-filters">' +
    workFilters(Object.fromEntries(params),state.page?.facets,['scope','system','tag','category','source']) +
    '<label>' + esc(tr('搜索提案')) + ' <input class="inp" type="search" name="q" value="' + esc(params.get('q') || '') + '"></label>' +
    '<label>' + esc(tr('状态')) + ' <select class="inp" name="status">' +
    '<option value="">' + esc(tr('所有状态')) + '</option>' +
    proposalStatuses.map((status) => '<option value="' + status + '"' +
      (status === params.get('status') ? ' selected' : '') + '>' + esc(humanWord(status)) + '</option>').join('') +
    '</select></label> <button type="submit" class="btn btn-secondary">' + esc(tr('搜索')) + '</button>' + (shown.length ? searchReset : '') + '</form>';
  el.innerHTML = '<div class="view-inner workspace-page">' +
    screenHead(focusName ? tr('提案详情') : tr('需求提案'), '',
      focusName ? chipGo(tr('返回提案列表'), back, 'mute', false) : '<a class="btn btn-primary sm" href="#/'+esc(create)+'">'+esc(tr('新建提案'))+'</a>') +
    (focusName ? '' : search) +
    (shown.length ? '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr(focusName ? '提案内容' : '提案清单')) + '</span>' +
        (Number.isFinite(state.total) ? chip(state.total + tr(' 条提案'), 'mute') : '') + '</div><div class="card-b">' + cards + '</div></div>'
      : state.loading ? emptyBox(tr('正在读取提案…'), '') :
        state.error ? emptyBox(state.error, '', '<button type="button" class="btn btn-secondary" data-proposal-retry>' + esc(tr('重试')) + '</button>') :
          emptyBox(tr('暂无匹配提案'), '', searchReset)) +
    (focusName ? '' : listPagerHtml('proposals', Object.fromEntries(params), state.page)) +
    '</div>';
  const form = el.querySelector('[data-proposal-search]');
  form?.querySelectorAll('select').forEach(select=>select.addEventListener('change', () => form.requestSubmit()));
  form?.addEventListener('submit', (event) => {
    event.preventDefault();
    const fields = new FormData(event.currentTarget);
    const filters = new URLSearchParams();
    for (const key of ['q','status','scope','system','tag','category','source']) {
      const value = String(fields.get(key) || '').trim();
      if (value) filters.set(key, value);
    }
    ctx.router.go(listRoute('proposals', Object.fromEntries(filters)));
  });
  el.querySelector('[data-proposal-retry]')?.addEventListener('click', () => {
    proposalViews.delete(el);
    proposalsScreen(el, ctx);
  });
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
    return '<div class="mini-row clickable" data-go="task/' + encodeURIComponent(id) + '">' +
      '<div class="mr-main"><div><b>' + esc(String((t.spec && t.spec.title) || t.name || id)) + '</b> ' +
      (ph ? chip(ph, ph === 'running' || ph === 'verifying' ? 'acc' : 'mute') : '') + '</div>' +
      '<div class="mr-sub small mono">' + esc(id) + '</div></div></div>';
  }).join('');
  const draftHtml = drafts.slice(0, 8).map((d) => {
    const sc = d.scope || 'global';
    return '<div class="mini-row clickable" data-go="' + esc(docRoute(d.kind, sc, d.name)) + '">' +
      '<div class="mr-main"><div><b>' + esc(String(d.name || '')) + '</b> ' + kindBadge(String(d.kind || '')) + ' ' + chip(tr('草稿'), 'warn') + '</div>' +
      '<div class="mr-sub small mono">' + esc(String(d.fieldManager || '—')) + '</div></div>' +
      '<span class="ws-chip">' + chipGo(tr('去审批'), 'approvals/' + encodeURIComponent(d.kind + '/' + sc + '/' + d.name), 'acc', true) + '</span></div>';
  }).join('');
  const runHtml = runs.slice(0, 8).map((r) => {
    const wf = String(r.workflow || r.name || '');
    const no = r.run != null ? r.run : (r.no != null ? r.no : '');
    const go = wf && no !== '' && no != null ? 'wf/' + encodeURIComponent(wf) + '/r/' + encodeURIComponent(String(no)) : (wf ? 'wf/' + encodeURIComponent(wf) : '');
    return '<div class="mini-row clickable"' + (go ? ' data-go="' + esc(go) + '" ' : '') + '>' +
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
  el.innerHTML = '<div class="view-inner workspace-page">' +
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
  else if (r === 'designdoc') designDocScreen(el, ctx);
  else if (r === 'proposals' || r === 'prop' || r === 'proposal') proposalsScreen(el, ctx);
  else if (r === 's') systemScreen(el, ctx);
  else el.innerHTML = '<div class="view-inner workspace-page">' + emptyBox(tr('未知薄屏'), String(r)) + '</div>';
}
