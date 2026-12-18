/* tags.js —— 标签屏（#/tags，2026-11-29 #75/#76 两栏化；2026-11-30 #162 点开即清单）：
 *   #/tags            左栏 tagType（scheme metadata.tagTypes 词表）/右栏该类型的 tag（命中数）；
 *   #/tags?tag=<tag>  tag 详情页——该 tag 挂载的对象清单 + service/docType tab 过滤。
 * #162：tag chip 是 button+data-go（点开即清单），清单每行 kind 徽标+名称+人话摘要+
 *   直达对象详情（路由在册校验）；service（ownerRefs/ServiceDesc 归属）与 docType
 *   （scheme docTypes.category 投影）两组 tab 叠在清单上方，与 tag 条件同一纯函数管线。
 * 详情 URL 用 hash 查询串承载（router.parseHash 剥查询串，'#/tags?tag=…' 仍落 tags 屏），
 * 不改 chips.js/misc.js/router.js——旧 tagRoute（#/docs/tag/:tag）保持原语义。
 *
 * 三源真实资源/标签聚合按对象键 kind|scope|name 严格去重（零假词表、零重复计数）：
 *   ① GET /v1/context/index 索引投影 tags（权威面）；
 *   ② 对象 ref 携带的 tags（spec.metadata.tags / metadata.tags / tags）；
 *   ③ docCache 命中正文 frontmatter 解析（预取窗口，沿用诚实注脚口径）。
 *
 * 分类过滤（#75）：形态来自 scheme docTypes.category 投影（category=runtime 或
 * exportDefault=false → 运行时；其余含缺席 = design 保守默认可见），前端零硬编码
 * docType 名单；设计默认勾选、运行时默认不勾选。投影源可为 snapshot.docTypes /
 * snapshot.scheme.docTypes / kinds 行内 docTypes / GET /v1/scheme 的 docTypes 字段。
 * 投影缺席时诚实标注「无法默认隐藏运行时」，绝不靠文件名猜分类。
 *
 * 纯函数零 DOM——node 单测机械直测口径（w4tags_*）。
 *
 * #162（2026-11-30）：chip 点开必须与计数同域——三源计数不按 docType 过滤，详情缺省
 * 也从「只勾 design」改为「design+runtime 全选」，杜绝「数得出来点不开/点开是空」。
 * 详情过滤条改两组 tab（service 归属 / docType 分类），与 tag 条件叠加走同一状态纯函数；
 * 资源行补人话摘要（#161 行规范）。 */

import { esc } from '../core/format.js';
import { humanWord } from '../core/human-words.js';
import { chip, chipGo, emptyBox, screenHead, kindBadge, objRoute, objectBrowseRoute } from '../render/chips.js';
import { objlistScopeFacets, tagVocabFromKinds, serviceOfRef, serviceOfScope, filterObjectRefs,
  openDocCreateModal, openDocDeleteModal } from './objects.js';
import { t as tr } from '../core/i18n.js';
import { wireChatEditEntry } from './settings-scheme-view.js';

/* ---------- 纯逻辑（node 单测直测） ---------- */

const DESIGN = 'design';
const RUNTIME = 'runtime';
const UNGROUPED = () => tr('未分组');

/** 对象键（三源严格去重口径与 store.objKey/misc 同形：kind|scope|name）。 */
export function docKeyOf(kind, scope, name) {
  return String(kind || '') + '|' + String(scope || 'global') + '|' + String(name || '');
}

/** 正文 frontmatter tags 解析：兼容 inline `tags: [a, b]` 与 YAML 列表 `tags:\n  - a`。 */
export function frontmatterTags(content) {
  const s = String(content || '');
  const head = s.slice(0, 4000);
  if (!head.includes('tags:')) return [];
  const out = [];
  const flat = head.match(/tags:\s*\[([^\]]*)\]/);
  if (flat) {
    flat[1].split(',').forEach((x) => {
      const v = x.trim().replace(/^['"]|['"]$/g, '');
      if (v) out.push(v);
    });
    return out;
  }
  const block = head.match(/tags:\s*\n((?:[ \t]+-[ \t]+[^\n]+\n?)+)/);
  if (block) {
    block[1].split('\n').forEach((line) => {
      const m = /^[ \t]+-[ \t]+(.+?)\s*$/.exec(line);
      if (m) {
        const v = m[1].trim().replace(/^['"]|['"]$/g, '');
        if (v) out.push(v);
      }
    });
  }
  return out;
}

/** 对象 ref 携带的 tags 提取（兼容 raw.spec.metadata.tags / raw.metadata.tags / tags）。 */
export function tagsOfRef(o) {
  if (!o || typeof o !== 'object') return [];
  const raw = (o.raw && typeof o.raw === 'object') ? o.raw : o;
  const spec = (raw.spec && typeof raw.spec === 'object') ? raw.spec : {};
  const lists = [o.tags, raw.metadata?.tags, raw.tags, spec.metadata?.tags, spec.tags];
  const tags = lists.filter(Array.isArray).flat().map((tag) => {
    if (typeof tag === 'string') return tag.trim();
    if (!tag?.tag || typeof tag.tag !== 'string') return '';
    const type = String(tag.tag_type || tag.tagType || '').trim();
    const value = tag.tag.trim();
    return type && value ? type + ':' + value : value;
  });
  return [...new Set(tags.filter(Boolean))];
}

/** 三源真实 tag 聚合（严格按 kind|scope|name 对象键去重——同对象多源命中只计 1 次）。
 * 返回 [{tag, type, n, keys}] 按计数降序 + tag 字典序。 */
export function aggregateTags(indexDocs, objs, cached, vocab) {
  const V = vocab || {};
  const UN = UNGROUPED();
  const m = new Map(); // tag -> Set<docKey>
  const add = (tag, key) => {
    const t = String(tag || '').trim();
    if (!t || !key) return;
    let set = m.get(t);
    if (!set) { set = new Set(); m.set(t, set); }
    set.add(key);
  };
  // ① 索引投影（/v1/context/index——权威面）
  (Array.isArray(indexDocs) ? indexDocs : []).forEach((d) => {
    if (!d || !d.name) return;
    const key = docKeyOf(d.kind, d.scope, d.name);
    const tags = Array.isArray(d.tags) ? d.tags : [];
    tags.forEach((t) => add(t, key));
  });
  // ②③ 对象 ref tags ∪ docCache frontmatter
  (Array.isArray(objs) ? objs : []).forEach((o) => {
    if (!o || !o.kind || !o.name) return;
    const key = docKeyOf(o.kind, o.scope, o.name);
    tagsOfRef(o).forEach((t) => add(t, key));
    const c = cachedDocOf(cached, o);
    if (c && typeof c.content === 'string') {
      frontmatterTags(c.content).forEach((t) => add(t, key));
    }
  });
  const out = Array.from(m.entries()).map(([tag, set]) => {
    const colon = tag.indexOf(':');
    const prefix = colon > 0 ? tag.slice(0, colon) : '';
    const type = V[tag] || (prefix ? (V[prefix] || prefix) : '') || UN;
    return { tag, type, n: set.size, keys: Array.from(set).sort() };
  });
  out.sort((a, b) => (b.n - a.n) || (a.tag < b.tag ? -1 : 1));
  return out;
}

function cachedDocOf(cached, o) {
  if (typeof cached !== 'function') return null;
  try { return cached(o.kind, o.scope || 'global', o.name, o.rv); } catch { return null; }
}

/** 分组段。 */
export function groupByType(rows) {
  const UN = UNGROUPED();
  const m = new Map();
  (rows || []).forEach((r) => {
    const key = (r && r.type) ? r.type : UN;
    if (!m.has(key)) m.set(key, []);
    m.get(key).push(r);
  });
  return Array.from(m.keys())
    .sort((a, b) => (a === UN ? 1 : b === UN ? -1 : (a < b ? -1 : 1)))
    .map((type) => ({ type, rows: m.get(type) }));
}

/* ---------- #75 scheme docTypes.category 投影（前端零硬编码名单） ---------- */

/** 从任意投影形态抽 docTypes 行（去重按 name 小写）：
 *   [docType,…] / {docTypes:[…]} / {data:{docTypes}} / kinds 行内 spec.docTypes / snapshot.scheme.docTypes。 */
export function docTypeRowsOf(...sources) {
  const seen = new Set();
  const out = [];
  const visit = (node, depth) => {
    if (!node || typeof node !== 'object' || depth > 6) return;
    if (Array.isArray(node)) { node.forEach((x) => visit(x, depth + 1)); return; }
    const name = node.name || node.docType || node.typeName;
    const declared = Object.prototype.hasOwnProperty.call(node, 'category')
      || Object.prototype.hasOwnProperty.call(node, 'exportDefault')
      || (node.appliesTo !== undefined && !!name);
    if (name && declared) {
      const key = String(name).trim().toLowerCase();
      if (key && !seen.has(key)) {
        seen.add(key);
        out.push({ name: String(name), category: node.category, exportDefault: node.exportDefault });
      }
      return;
    }
    ['docTypes', 'documentTypes', 'spec', 'data', 'scheme', 'kinds', 'rows', 'items'].forEach((k) => {
      if (node[k]) visit(node[k], depth + 1);
    });
  };
  sources.forEach((s) => visit(s, 0));
  return out;
}

/** kind(小写) → 'runtime'|'design' 的分类投影 Map。运行时判定与 scheme.DocType.IsRuntimeDoc
 * 同口径：category=runtime 或 exportDefault=false；其余（含无分类）design 保守默认可见。 */
export function schemeCategories(...sources) {
  const m = new Map();
  docTypeRowsOf(...sources).forEach((dt) => {
    const name = String(dt.name || '').trim().toLowerCase();
    if (!name) return;
    // #470（R-DOC-11 词表投影）：category=runtime 与 category=audit 同归「运行期产物」桶——
    // 不进设计(核心)计数；exportDefault=false 同口径（缺省排除导出=运行面文档）。
    const rawCat = String(dt.category || '').toLowerCase();
    const runtime = rawCat === RUNTIME || rawCat === 'audit' || dt.exportDefault === false;
    m.set(name, runtime ? RUNTIME : DESIGN);
  });
  return m;
}

function lookupCategory(cats, key) {
  if (!cats) return '';
  if (typeof cats.get === 'function') return cats.get(key) || '';
  try { return cats[key] || ''; } catch { return ''; }
}

/** 无分类/投影缺席 → design（保守默认可见）；未知 kind 。 */
export function categoryOfKind(kind, cats) {
  const found = String(lookupCategory(cats, String(kind || '').trim().toLowerCase()) || '').toLowerCase();
  return found === RUNTIME ? RUNTIME : DESIGN;
}

/** 投影中显式 runtime 的 kind 集合（供 #/obj、#/tree 等屏复用同一投影口径）。 */
export function runtimeKindsOf(cats) {
  const out = new Set();
  if (!cats) return out;
  if (typeof cats.forEach === 'function') {
    cats.forEach((v, k) => { if (String(v).toLowerCase() === RUNTIME) out.add(String(k)); });
  } else {
    Object.keys(cats).forEach((k) => { if (String(cats[k]).toLowerCase() === RUNTIME) out.add(k); });
  }
  return out;
}

/** 资源行可带显式 category（快照对象自带 category 时优先），否则按 kind 投影判定。 */
export function categoryOfRef(ref, cats) {
  const explicit = String((ref && ref.category) || '').toLowerCase();
  if (explicit === RUNTIME || explicit === DESIGN) return explicit;
  return categoryOfKind(ref && ref.kind, cats);
}

export function isRuntimeKind(kind, cats) { return categoryOfKind(kind, cats) === RUNTIME; }

/** 分类过滤：selected 缺省=['design']（运行时默认不展示）；空数组=一类也不选（诚实空态）。 */
export function filterByCategory(rows, cats, selected) {
  const raw = selected == null ? [DESIGN]
    : Array.isArray(selected) ? selected
      : (selected instanceof Set ? Array.from(selected) : String(selected).split(','));
  const set = new Set(raw.map((x) => String(x).trim()).filter((x) => x === DESIGN || x === RUNTIME));
  return (rows || []).filter((r) => set.has(categoryOfRef(r, cats)));
}

export function categoryCounts(rows, cats) {
  const out = { design: 0, runtime: 0 };
  (rows || []).forEach((r) => { out[categoryOfRef(r, cats)]++; });
  return out;
}

/* ---------- #76 详情 URL / 过滤状态 ---------- */

/** '#/tags?tag=x&type=y&scope=s&service=v&q=k&cat=design,runtime' → 可直测状态对象。
 * #162：cat 缺席 = design+runtime 全选（与三源计数同域，杜绝数得出点不开）；
 * cat= 空串 = 一类未选（诚实空态）。 */
export function parseTagQuery(hash) {
  const s = String(hash || '');
  const i = s.indexOf('?');
  const p = new URLSearchParams(i >= 0 ? s.slice(i + 1) : '');
  const rawCat = p.get('cat');
  const categories = rawCat == null ? [DESIGN, RUNTIME]
    : String(rawCat).split(',').map((x) => x.trim()).filter((x) => x === DESIGN || x === RUNTIME);
  return {
    tag: p.get('tag') || '',
    type: p.get('type') || '',
    scope: p.get('scope') || '',
    service: p.get('service') || '',
    q: p.get('q') || '',
    categories,
  };
}

/** 详情页路由（data-go 形态，去 '#'；router 剥查询串仍落 tags 屏，刷新可恢复）。 */
export function detailRouteOf(tag, state = {}) {
  const p = new URLSearchParams();
  p.set('tag', String(tag || ''));
  if (state.type) p.set('type', String(state.type));
  if (state.scope) p.set('scope', String(state.scope));
  if (state.service) p.set('service', String(state.service));
  if (state.q) p.set('q', String(state.q));
  const cats = state.categories == null ? [DESIGN, RUNTIME] : state.categories;
  p.set('cat', (Array.isArray(cats) ? cats : [cats]).join(','));
  return 'tags?' + p.toString();
}

export function listRouteOf(type) {
  return type ? 'tags?type=' + encodeURIComponent(String(type)) : 'tags';
}

/** tag 命中的资源全集（三源严格按 kind|scope|name 去重；sources 显式标出命中来源）。
 * 同对象多源命中合并为一行、sources 数组含全部命中源——只计 1 个资源。 */
export function tagResourcesOf(indexDocs, objs, cached, tag) {
  const want = String(tag || '').trim();
  const m = new Map();
  const prio = { index: 0, frontmatter: 1, object: 2 }; // 标题取值优先级：对象 spec.title > 正文 > 索引投影
  const best = new Map();
  const add = (row, source) => {
    if (!want || !row || !row.key) return;
    let hit = m.get(row.key);
    if (!hit) { hit = Object.assign({}, row, { sources: [] }); m.set(row.key, hit); best.set(row.key, -1); }
    if (!hit.sources.includes(source)) hit.sources.push(source);
    if (row.title && (prio[source] || 0) > best.get(row.key)) {
      hit.title = row.title;
      best.set(row.key, prio[source] || 0);
    }
  };
  (Array.isArray(indexDocs) ? indexDocs : []).forEach((d) => {
    if (!d || !d.name) return;
    const tags = Array.isArray(d.tags) ? d.tags.map((x) => String(x)) : [];
    if (!tags.includes(want)) return;
    add({ key: docKeyOf(d.kind, d.scope, d.name), kind: String(d.kind || ''),
      scope: String(d.scope || 'global'), name: String(d.name), title: String(d.title || ''),
      category: d.category || '', rv: d.rv, raw: d }, 'index');
  });
  (Array.isArray(objs) ? objs : []).forEach((o) => {
    if (!o || !o.kind || !o.name) return;
    const c = cachedDocOf(cached, o);
    const fm = c && typeof c.content === 'string' ? frontmatterTags(c.content) : [];
    const fromRef = tagsOfRef(o).includes(want);
    const fromFm = fm.includes(want);
    if (!fromRef && !fromFm) return;
    const raw = (o.raw && typeof o.raw === 'object') ? o.raw : o;
    const spec = (raw.spec && typeof raw.spec === 'object') ? raw.spec : {};
    const contentTitle = c && typeof c.title === 'string' ? c.title : '';
    const meta = (spec.metadata && typeof spec.metadata === 'object') ? spec.metadata : {};
    const row = { key: docKeyOf(o.kind, o.scope, o.name), kind: String(o.kind),
      scope: String(o.scope || 'global'), name: String(o.name),
      title: String(spec.title || raw.title || contentTitle || ''),
      category: o.category || raw.category || spec.category || meta.category || '',
      rv: o.rv, raw };
    if (fromRef) add(row, 'object');
    if (fromFm) add(row, 'frontmatter');
  });
  return Array.from(m.values()).sort((a, b) => {
    const cmp = (x, y) => (x < y ? -1 : (x > y ? 1 : 0));
    return cmp(a.kind, b.kind) || cmp(a.scope, b.scope) || cmp(a.name, b.name);
  });
}

/** 详情页过滤管线：分类（scheme 投影）→ scope/service/关键词（复用 objects.js filterObjectRefs 同款形态）。 */
export function detailRowsOf(indexDocs, objs, cached, state, cats, ctx) {
  const all = tagResourcesOf(indexDocs, objs, cached, state.tag);
  const byCategory = filterByCategory(all, cats, state.categories);
  const svc = (o) => serviceOfRef(o, ctx) || serviceOfScope(o && o.scope);
  return filterObjectRefs(byCategory, { scope: state.scope, service: state.service, q: state.q }, svc, ctx?.systemFacets);
}

/** 过滤条选项从该 tag 的全量资源取（过滤切换不缩窄选项；scope 原词、service 归属系统形态）。 */
export function filterOptionsOf(rows, ctx) {
  const uniq = (a) => Array.from(new Set(a.filter((x) => !!x).map(String))).sort();
  return {
    scopes: objlistScopeFacets(rows, ctx).scopes,
    services: uniq(rows.map((o) => (serviceOfRef(o, ctx) || serviceOfScope(o && o.scope)))),
  };
}

/* ---------- #95 三态诚实面（未加载 / 索引不可读 / 真空）——失败绝不吞成空 ---------- */

/** res → 'loading'（尚未读到）| 'ok'（索引可读）| 'error'（失败/503）。 */
export function tagFaceStateOf(res) {
  if (!res || res.loading === true) return 'loading';
  return res.ok === true ? 'ok' : 'error';
}

/** 失败原因（status / error / 网络异常）——错误面必须带可诊断原因。 */
export function tagFaceReasonOf(res) {
  if (!res || res.ok !== false) return '';
  return String(res.error || res.status || tr('不可读'));
}

/** 重试入口（仅错误态渲染；click 委托 data-w4tags-retry → 重跑现读）。 */
export function tagRetryHtml() {
  return '<button type="button" class="btn btn-ghost sm" data-w4tags-retry="1" title="' +
    esc(tr('重新读取标签索引')) + '">' + esc(tr('重试')) + '</button>';
}

/** 三态注脚 HTML：loading=读取中；error=索引暂不可读（原因）+重试入口；ok=收录口径。 */
export function tagFaceNoteHtml(res, haveCats, detail = false) {
  const st = tagFaceStateOf(res);
  if (st === 'loading') {
    return '<div class="small faint" data-w4tags-loading="1">' +
      esc(detail ? tr('标签关联资源汇总中…') : tr('标签汇总读取中…')) + '</div>';
  }
  if (st === 'error') {
    const reason = tagFaceReasonOf(res);
    return '<div class="small faint" data-w4tags-index-error="' + esc(reason) + '">' +
      esc(tr('标签索引暂不可读（') + reason + tr('）——当前无法确认标签，稍后重试；对象上已标注的标签仅供参考。')) +
      ' ' + tagRetryHtml() + '</div>';
  }
  const docs = (res && res.docs) || [];
  const base = tr('已收录 ') + docs.length + tr(' 篇文档的标签，三源按对象键去重后计数。');
  const full = haveCats ? base
    : base + tr(' Scheme 分类信息暂未读到，设计/运行时无法自动区分（零硬编码名单，不猜分类）。');
  return '<div class="small faint" data-w4tags-index-ok="1">' + esc(full) + '</div>';
}

/** 三态空态 HTML：只有 ok 态才断言「暂无标签」；失败/未加载各有独立 DOM 锚。 */
export function tagEmptyHtml(status, column = 'left') {
  if (status === 'loading') {
    return '<div data-w4tags-loading="1">' + emptyBox(tr('标签汇总读取中…'), tr('正在读取标签汇总，未读完不判断有无标签。')) + '</div>';
  }
  if (status === 'error') {
    return '<div data-w4tags-empty-unknown="1">' + emptyBox(
      tr('暂时无法确认标签'),
      tr('标签索引暂不可读，当前无法确认标签；稍后重试。'),
      tagRetryHtml()) + '</div>';
  }
  if (column === 'right') {
    return '<div data-w4tags-empty-real="1">' + emptyBox(tr('该类型下暂无标签'), tr('词表里登记了类型，但当前内容尚未使用该类型的标签。')) + '</div>';
  }
  return '<div data-w4tags-empty-real="1">' + emptyBox(tr('暂无标签'), tr('还没有标签：文档尚未标注任何标签。')) + '</div>';
}

/* ---------- 渲染 HTML（纯函数——node 单测直测） ---------- */

function optHtml(list, current, allLabel) {
  return '<option value="">' + esc(allLabel) + '</option>' + list.map((x) =>
    '<option value="' + esc(x) + '"' + (String(current || '') === String(x) ? ' selected' : '') + '>' + esc(x) + '</option>'
  ).join('');
}

/** 类型选择缺省：落计数最高的类型（#125——默认选中 0 计数会造首屏大空态）。
 * 全零（索引未读到/真空）仍取词表首项，保持既有诚实空态；UNGROUPED 恒殿后不抢默认。 */
export function defaultTypeOf(types, totals) {
  const list = (Array.isArray(types) ? types : []).filter(Boolean);
  if (!list.length) return UNGROUPED();
  let best = list[0];
  let max = -1;
  list.forEach((t) => {
    const n = Number((totals && totals.get(t)) || 0) || 0;
    if (n > max) { best = t; max = n; }
  });
  return best;
}

/** 左 tagType / 右 tag 两栏。词表（含 0 命中的在册类型）+ 实际分组并集；未分组恒殿后。
 * #95：face={status,reason,noteHtml} 决定三态注脚与空态；缺省按 ok 兼容旧调用。
 * #125：默认落计数最高类型；计数降序；0 命中类型收进「未使用的类型 (N)」折叠组；
 *       选中态用 accent 浅蓝描边（黑底只留给主按钮）。 */
export function tagListHtml(rows, vocab, state = {}, note = '', face = {}, meta = {}) {
  const status = face.status || 'ok';
  const noteHtml = face.noteHtml != null ? face.noteHtml
    : (note ? '<div class="small faint mb-2">' + esc(note) + '</div>' : '');
  const UN = UNGROUPED();
  const present = new Map(groupByType(rows).map((g) => [g.type, g.rows]));
  const types = [];
  Object.keys(vocab || {}).map(String).forEach((t) => { if (t && t !== UN && !types.includes(t)) types.push(t); });
  present.forEach((_, t) => { if (!types.includes(t)) types.push(t); });
  types.sort((a, b) => (a < b ? -1 : 1));
  if (types.includes(UN)) { types.splice(types.indexOf(UN), 1); types.push(UN); }
  const totals = new Map();
  present.forEach((list, t) => totals.set(t, list.reduce((s, r) => s + (Number(r.n) || 0), 0)));
  const hasType = (t) => types.includes(state.type) && state.type === t;
  const firstNonEmpty = types.slice()
    .sort((a, b) => (totals.get(b) || 0) - (totals.get(a) || 0))
    .find((t) => (totals.get(t) || 0) > 0) || null;
  const cur = hasType(state.type) ? state.type : (firstNonEmpty || defaultTypeOf(types, totals));
  const typeBtn = (t) => {
    const n = totals.get(t) || 0;
    const on = t === cur;
    return '<button type="button" class="btn ' + (on ? 'btn-ghost tag-type-on' : 'btn-ghost') + ' sm" data-go="' +
      esc(listRouteOf(t)) + '"' + (on ? ' aria-current="true"' : '') + '>' +
      (n > 0 ? '' : esc(tr('未使用：'))) + esc(t) + (n > 0 ? ' <span class="small faint">' + n + '</span>' : '') + '</button>';
  };
  const used = types.filter((t) => (totals.get(t) || 0) > 0);
  const unused = types.filter((t) => (totals.get(t) || 0) === 0);
  const left = used.map(typeBtn).join('') +
    (unused.length ? '<details class="tag-unused"><summary>' + esc(tr('未使用的类型 (')) + unused.length + ')' +
      '</summary><div class="tag-unused-list">' + unused.map(typeBtn).join('') + '</div></details>' : '');
  const list = (present.get(cur) || []).slice().sort((a, b) => (Number(b.n) || 0) - (Number(a.n) || 0));
  const right = list.length
    ? '<div class="d-flex gap-2 flex-wrap">' + list.map((r) => chipGo('#' + r.tag + ' · ' + r.n,
        detailRouteOf(r.tag, { type: cur }), r.n >= 2 ? 'acc' : 'mute', true, tr('看该标签关联的全部内容'))).join('') + '</div>'
    : tagEmptyHtml(status, 'right');
  const head = screenHead(tr('标签'), tr('内容的目录：按标签快速找到同类的东西'),
    chipGo(tr('浏览对象'), objectBrowseRoute(), 'mute', false) + ' ' + (meta.actionsHtml || ''));
  if (status === 'loading' && !rows.length) {
    return head + '<div role="status" class="card"><div class="card-b">' + (noteHtml || tagEmptyHtml(status)) + '</div></div>';
  }
  if (status === 'error' && !rows.length && noteHtml) {
    return head + '<div role="alert" class="card" data-w4tags-empty-unknown="1"><div class="card-b">' + noteHtml + '</div></div>';
  }
  const cols = '<div class="workspace-filter-layout">' +
    '<section class="card"><div class="card-h"><span class="h-title">' + esc(tr('标签类型')) + '</span></div>' +
    '<div class="card-b d-flex flex-column gap-2">' + (left || tagEmptyHtml(status, 'left')) + '</div></section>' +
    '<section class="card"><div class="card-h"><span class="h-title">' + esc(cur) + '</span>' +
    '<span class="h-right">' + chip(list.length + tr(' 个 tag'), 'mute') + '</span></div>' +
    '<div class="card-b">' + right + '</div></section></div>';
  return head + noteHtml + cols;
}

/* ---------- #161 行规范：一行人话摘要（纯函数，零 DOM） ---------- */

/** 资源行摘要：优先显式 summary/description（raw / spec / metadata / 投影），其次标题；
 * 全缺席时诚实兜底「挂载了 #<tag> 的<kind 人话>对象」——不编造内容、。 */
export function humanSummaryOf(row, tag, cats) {
  const pick = (o) => (o && typeof o === 'object') ? o : {};
  const raw = pick(row && row.raw);
  const spec = pick(raw.spec);
  const meta = pick(spec.metadata && typeof spec.metadata === 'object' ? spec.metadata : raw.metadata);
  const candidate = [row && row.summary, row && row.description, raw.summary, raw.description,
    spec.summary, spec.description, meta.summary, meta.description,
    row && row.title, raw.title, spec.title];
  const found = candidate.find((x) => typeof x === 'string' && x.trim());
  const clean = String(found || '').replace(/\s+/g, ' ').trim();
  if (clean) return clean.length > 120 ? clean.slice(0, 117) + '…' : clean;
  const kind = String((row && row.kind) || '');
  return tr('挂载了 #') + String(tag || '') + tr(' 的') + (kind ? humanWord(kind) : tr('')) + tr('对象');
}

/* ---------- #162 详情页两组过滤 tab（纯函数——同一状态形态） ---------- */

/** 详情页过滤条：docType tab（全部/设计/运行时）+ service tab（全部归属/各归属），
 * 外加 scope 下拉 + 关键词；每一维都 patch 同一 detailRouteOf 状态，与 tag 条件叠加，
 * 切换即时生效（data-go 走全仓统一委托）。缺省 docType=全部（与三源计数同域）。 */
export function filterBarHtml(state = {}, opts = {}) {
  const cats = state.categories || [DESIGN, RUNTIME];
  const patch = (next) => detailRouteOf(state.tag, Object.assign({}, state, next));
  const catTab = (val, label) => {
    const on = val === '' ? cats.length > 1 : (cats.length === 1 && cats[0] === val);
    const next = val === '' ? [DESIGN, RUNTIME] : [val];
    return '<button type="button" class="btn ' + (on ? 'btn-primary' : 'btn-ghost') + ' sm" data-doctype-tab="' +
      esc(val || 'all') + '" data-go="' + esc(patch({ categories: next })) + '" aria-pressed="' + on + '">' +
      esc(label) + '</button>';
  };
  const docTabs = catTab('', tr('全部类型')) + catTab(DESIGN, tr('设计')) + catTab(RUNTIME, tr('运行时'));
  const svcTab = (s, label) => {
    const on = String(state.service || '') === String(s);
    return '<button type="button" class="btn ' + (on ? 'btn-primary' : 'btn-ghost') + ' sm" data-service-tab="' +
      esc(s || 'all') + '" data-go="' + esc(patch({ service: s })) + '" aria-pressed="' + on + '">' +
      esc(label) + '</button>';
  };
  const svcTabs = svcTab('', tr('全部归属')) +
    (opts.services || []).map(String).map((s) => svcTab(s, s)).join('');
  const scopeSel = '<label class="small">' + esc(tr('作用域')) + ' <select class="inp" data-w4tags-filter="scope">' +
    optHtml(opts.scopes || [], state.scope, tr('全部作用域')) + '</select></label>';
  const search = '<label class="small">' + esc(tr('查找')) +
    ' <input class="inp" data-w4tags-q value="' + esc(state.q || '') + '" placeholder="' + esc(tr('名称/标题')) + '" /></label>';
  return '<section class="card mb-25"><div class="card-h"><span class="h-title">' + esc(tr('筛选')) + '</span></div><div class="card-b kx-display-flex kx-flex-direction-column kx-gap-8px">' +
    '<div class="d-flex gap-2 flex-wrap align-items-center"><span class="small faint">' + esc(tr('docType')) +
    '</span>' + docTabs + '</div>' +
    '<div class="d-flex gap-2 flex-wrap align-items-center"><span class="small faint">' + esc(tr('service 归属')) +
    '</span>' + svcTabs + '</div>' +
    '<div class="d-flex gap-3 flex-wrap align-items-center">' + scopeSel + search + '</div>' +
    '</div></section>';
}

/** 资源分区（按 kind）；每行显式来源（索引/对象/正文）与分类，链接走对象工作台权威路由。 */
export function tagDetailHtml(state, rows, opts = {}, meta = {}) {
  const extraActions = meta.actionsHtml || '';
  const cats = meta.cats || null;
  const groups = new Map();
  rows.forEach((r) => {
    if (!groups.has(r.kind)) groups.set(r.kind, []);
    groups.get(r.kind).push(r);
  });
  const sourceLabel = { index: tr('索引'), object: tr('对象'), frontmatter: tr('正文') };
  const sections = Array.from(groups.entries()).sort((a, b) => (a[0] < b[0] ? -1 : 1)).map(([kind, list]) =>
    '<section class="card mb-25"><div class="card-h"><span class="h-title">' + esc(kind) + '</span>' +
    '<span class="h-right">' + chip(list.length + tr(' 项'), 'mute') + '</span></div><div class="card-b">' +
    list.map((r) => {
      const designRepo = r.kind === 'Doc' && r.scope?.startsWith('design/') ? r.scope.slice(7) : '';
      const route = designRepo ? 'designdoc/' + encodeURIComponent(designRepo) + '/' + encodeURIComponent(r.name)
        : objRoute(r.kind, r.scope, r.name);
      /* 2026-12-17 裁决：编辑默认=chat 对话编辑（data-obj-chat-edit 单源）；
       * design 仓文档保留 designdoc 编辑器（仓文件不走对象 Apply）。 */
      const edit = designRepo
        ? chipGo(tr('编辑'), route + '/edit', 'mute', true, tr('编辑文档'))
        : '<button type="button" class="chip mute tiny click" data-obj-chat-edit=\'' +
          esc(JSON.stringify({ kind: r.kind, scope: r.scope || 'global', name: r.name, path: r.name, label: [r.kind, r.scope || 'global', r.name].join('/') })) +
          '\' title="' + esc(tr('编辑（chat 对话修改）')) + '">' + esc(tr('编辑')) + '</button>';
      const remove = designRepo ? '' :
        '<span class="chip esc tiny click" data-tags-del="' + esc(r.kind + '|' + (r.scope || 'global') + '|' + r.name) + '" data-tags-del-rv="' +
        esc(String(r.rv || 0)) + '" title="' + esc(tr('删除（需输入对象名二次确认）')) + '">' + esc(tr('删除')) + '</span>';
      return '<div  class="kx-padding-5px-0 kx-border-bottom-1px-solid-var-line-eee">' +
        chipGo(r.title || r.name, route, 'lk', true, tr(designRepo ? '打开文档' : '看对象详情')) + ' ' +
        kindBadge(r.kind) + chip(r.scope || 'global', 'mute') +
        chip(categoryOfRef(r, cats) === RUNTIME ? tr('运行时') : tr('设计'), 'mute') +
        (r.sources || []).map((source) => chip(sourceLabel[source] || source, 'mute')).join(' ') +
        '<div class="small faint" data-tag-summary="1">' + esc(humanSummaryOf(r, state.tag, cats)) + '</div>' +
        '<span  class="kx-display-inline-flex kx-gap-4px kx-margin-left-6px">' + edit + remove + '</span></div>';
    }).join('') + '</div></section>').join('');
  const total = Number(meta.total) || 0;
  const status = (meta.face && meta.face.status) || 'ok';
  const empty = status !== 'ok' ? tagEmptyHtml(status)
    : emptyBox(total ? tr('当前过滤条件下没有命中的内容') : tr('没有带此标签的内容'),
      total ? tr('试试勾选分类、放宽作用域或清空归属过滤。') : tr('三源索引/对象/正文均未标注此标签，零命中不装假。'));
  const noteHtml = meta.noteHtml != null ? meta.noteHtml
    : (meta.note ? '<div class="small faint mb-2">' + esc(meta.note) + '</div>' : '');
  const head = screenHead('#' + String(state.tag || ''), tr('该标签关联的全部内容'),
    chipGo(tr('返回标签'), listRouteOf(state.type), 'mute', false) + ' ' + extraActions);
  const prefix = head + '<div data-doc-crud-msg></div>' + filterBarHtml(state, opts);
  if (!rows.length && status === 'loading' && noteHtml) return prefix + '<div role="status">' + noteHtml + '</div>';
  if (!rows.length && status === 'error' && noteHtml) {
    return prefix + '<div role="alert" data-w4tags-empty-unknown="1">' + noteHtml + '</div>';
  }
  return prefix + noteHtml + (rows.length ? sections : empty);
}

/* 索引投影轻量缓存（跨 #/tags 与 #/docs/tag/:tag 复用，避免重复拉取；失败不缓存）。 */
let INDEX_CACHE = { docs: null, at: 0 };
const INDEX_TTL_MS = 30000;

export async function loadContextIndexDocs(api, { fresh = false } = {}) {
  if (!fresh && INDEX_CACHE.docs && Date.now() - INDEX_CACHE.at < INDEX_TTL_MS) {
    return { ok: true, docs: INDEX_CACHE.docs };
  }
  const fn = api && (typeof api.contextIndex === 'function'
    ? () => api.contextIndex()
    : (typeof api.request === 'function' ? () => api.request('v1/context/index') : null));
  if (!fn) return { ok: false, status: 503, docs: [], error: 'api 缺席' };
  let r;
  try { r = await fn(); } catch (err) {
    const msg = (err && (err.message || err.name)) || String(err || '');
    return { ok: false, status: 0, docs: [], error: tr('网络异常') + (msg ? '（' + msg + '）' : '') };
  }
  if (!r || !r.ok) {
    const status = Number((r && r.status) || 0) || 0;
    const reason = String((r && (r.error || r.status)) || '不可读');
    return { ok: false, status, docs: [], error: reason };
  }
  const docs = (r.data && Array.isArray(r.data.docs)) ? r.data.docs : [];
  INDEX_CACHE = { docs, at: Date.now() };
  return { ok: true, docs };
}

export function hasCachedIndex() {
  return !!(INDEX_CACHE.docs && Date.now() - INDEX_CACHE.at < INDEX_TTL_MS);
}

/** 取某对象在缓存的索引投影中的 tags（docs/tag/:tag 过滤用）。 */
export function cachedIndexTagsOf(kind, scope, name) {
  if (!INDEX_CACHE.docs) return [];
  const k = docKeyOf(kind, scope, name);
  const hit = INDEX_CACHE.docs.find((d) => d && docKeyOf(d.kind, d.scope, d.name) === k);
  return hit && Array.isArray(hit.tags) ? hit.tags : [];
}

/* scheme 分类投影轻量缓存（/v1/scheme 或 /v1/scheme/docTypes 任一形态——新增 docType 零改前端）。 */
let SCHEME_PROJ_CACHE = { data: null, at: 0 };
const SCHEME_TTL_MS = 30000;

/** 现读 scheme 分类投影：优先 GET /v1/scheme 的 docTypes 字段，缺席再探 /v1/scheme/docTypes；
 * 两路都无= null（UI 显式标注无法默认隐藏运行时，不靠文件名猜分类）。30s 缓存避免反复 404。 */
export async function loadSchemeProjection(api, opts = {}) {
  if (!opts.fresh && SCHEME_PROJ_CACHE.data && Date.now() - SCHEME_PROJ_CACHE.at < SCHEME_TTL_MS) return SCHEME_PROJ_CACHE.data;
  if (!api || typeof api.request !== 'function') return null;
  const first = await api.request('v1/scheme').catch(() => null);
  let data = first && first.ok ? first.data : null;
  if (!docTypeRowsOf(data).length) {
    const second = await api.request('v1/scheme/docTypes').catch(() => null);
    if (second && second.ok) data = second.data;
  }
  SCHEME_PROJ_CACHE = { data, at: Date.now() };
  return data;
}

/* ---------- 屏渲染 ---------- */

function bindFilters(el) {
  if (el.__w4tagsBound) return;
  el.__w4tagsBound = true;
  el.addEventListener('change', (ev) => {
    const node = ev && ev.target;
    if (!node || typeof node.getAttribute !== 'function') return;
    const f = node.getAttribute('data-w4tags-filter');
    const isQ = node.getAttribute('data-w4tags-q') !== null;
    if (!f && !isQ) return;
    const ctx = el.__w4tagsCtx || {};
    const state = parseTagQuery(typeof location !== 'undefined' ? location.hash : '');
    if (f === 'scope') state.scope = node.value || '';
    if (f === 'service') state.service = node.value || '';
    if (isQ) state.q = node.value || '';
    const go = (ctx.router && ctx.router.go) || ctx.go;
    if (typeof go === 'function' && state.tag) go(detailRouteOf(state.tag, state));
  });
  /* #95 重试入口：错误态注脚/空态的 data-w4tags-retry 统一委托，load 由 render 注入。 */
  el.addEventListener('click', (ev) => {
    const node = ev && ev.target;
    if (!node || typeof node.closest !== 'function') return;
    if (!node.closest('[data-w4tags-retry]')) return;
    const load = el.__w4tagsLoad;
    if (typeof load === 'function') load();
  });
}

/** 标签屏入口：#/tags 两栏 / #/tags?tag=… 详情（同一路由，查询串分段）。 */
export function render(el, ctx) {
  const store = ctx.store;
  bindFilters(el);
  wireChatEditEntry(el); // 「编辑」=chat 对话编辑（标签屏行内钮同链——单源接线）
  el.__w4tagsCtx = ctx;
  const state = parseTagQuery(typeof location !== 'undefined' ? location.hash : '');
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  let vocab = tagVocabFromKinds(store.kinds());
  let cats = schemeCategories(store.get('docTypes'), store.get('scheme'), store.kinds());
  const cachedFn = (k, s, n, rv) => store.cachedDoc(k, s, n, rv);
  const LOADING = { loading: true, docs: [] };

  el.innerHTML = '<div class="view-inner workspace-page"><div data-w4tags-body><div class="card"><div class="card-h"><span class="h-title">' + esc(tr('标签汇总')) + '</span></div><div class="card-b"><div class="small faint">' +
    esc(state.tag ? tr('正在读取标签关联资源…') : tr('正在读取标签汇总…')) + '</div></div></div></div></div>';

  let generation = 0;
  // #114 屏头新建入口（通用 scheme 骨架弹窗——与对象工作台同链零旁路）。
  const actionsHtml = '<button type="button" class="btn btn-chip sm" data-tags-create title="' +
    tr('新建任意分类的对象（scheme 骨架 → 保存生效）') + '">+ ' + tr('新建') + '</button>';
  const bindCrud = () => {
    // 测试桩/极简容器可能不带 querySelectorAll（零 CRUD 锚=零绑定，不炸渲染）
    if (!el || typeof el.querySelectorAll !== 'function') return;
    const createBtn = el.querySelector('[data-tags-create]');
    if (createBtn) createBtn.addEventListener('click', () => openDocCreateModal(el, ctx, () => { if (typeof el.__w4tagsLoad === 'function') el.__w4tagsLoad(); }));
    el.querySelectorAll('[data-tags-del]').forEach((b) => {
      b.addEventListener('click', () => {
        const parts = String(b.getAttribute('data-tags-del') || '').split('|');
        if (parts.length !== 3 || !parts[2]) return;
        openDocDeleteModal(el, ctx, { kind: parts[0], scope: parts[1], name: parts[2], rv: Number(b.getAttribute('data-tags-del-rv')) || 0 })
          .then((ok) => { if (ok && typeof el.__w4tagsLoad === 'function') el.__w4tagsLoad(); });
      });
    });
  };
  const paint = (res) => {
    const body = el.querySelector('[data-w4tags-body]');
    if (!body) return;
    const docs = (res && res.docs) || [];
    const indexed = new Set(docs.map((doc) => docKeyOf(doc.kind, doc.scope, doc.name)));
    const objs = store.objects().filter((obj) => !indexed.has(docKeyOf(obj.kind, obj.scope, obj.name)));
    const status = tagFaceStateOf(res);
    const face = { status, reason: tagFaceReasonOf(res), noteHtml: tagFaceNoteHtml(res, cats.size > 0, !!state.tag) };
    if (!state.tag) {
      body.innerHTML = tagListHtml(aggregateTags(docs, objs, cachedFn, vocab), vocab, state, '', face, { actionsHtml });
      bindCrud();
      return;
    }
    const all = tagResourcesOf(docs, objs, cachedFn, state.tag);
    body.innerHTML = tagDetailHtml(state, detailRowsOf(docs, objs, cachedFn, state, cats, ctx),
      filterOptionsOf(all, ctx), { total: all.length, noteHtml: face.noteHtml, face, cats, actionsHtml });
    bindCrud();
  };

  /* #95 现读（可重试）：先画 loading（未读完不判断有无/失败），旧代次回包不再落画。 */
  const load = () => {
    const gen = ++generation;
    paint(LOADING);

    /* 正文预取（沿用旧口径：stale 文档现读进 docCache，frontmatter 命中进 aggregate）。 */
    const stale = store.staleDocs ? store.staleDocs(24) : [];
    const hydrateP = (stale.length && ctx.api && typeof ctx.api.object === 'function')
      ? (async () => {
        let i = 0;
        const w = async () => {
          while (i < stale.length) {
            const r = stale[i++];
            const res = await ctx.api.object(r.kind, r.scope || 'global', r.name);
            if (res && res.ok) {
              const d = res.data && typeof res.data === 'object' ? res.data : {};
              const c = d.content != null ? String(d.content) : '';
              if (c) store.cacheDoc(r.kind, r.scope || 'global', r.name, r.rv, c);
            }
          }
        };
        await Promise.all(Array.from({ length: Math.min(4, stale.length) }, w));
      })()
      : Promise.resolve();

    /* tagType 词表现读 + scheme 分类投影现读（kinds 行内 docTypes / GET /v1/scheme 或其
     * /v1/scheme/docTypes 分支）。两路失败均
     * 分类缺席显式标注无法默认隐藏运行时。 */
    const kindsP = (ctx.api && typeof ctx.api.kinds === 'function')
      ? ctx.api.kinds().catch(() => null)
      : Promise.resolve(null);
    const schemeP = loadSchemeProjection(ctx.api);

    Promise.all([loadContextIndexDocs(ctx.api, { fresh: true }), hydrateP, kindsP, schemeP]).then(([res, , kr, sr]) => {
      if (!el.isConnected || gen !== generation || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
      if (kr && kr.ok && kr.data && Array.isArray(kr.data.kinds)) {
        vocab = tagVocabFromKinds(kr.data.kinds);
      }
      const merged = schemeCategories(
        store.get('docTypes'), store.get('scheme'), store.kinds(),
        kr && kr.data, sr,
      );
      if (merged.size) cats = merged;
      paint(res);
    }).catch((err) => {
      if (!el.isConnected || gen !== generation || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
      const msg = (err && (err.message || err.name)) || String(err || '');
      paint({ ok: false, status: 0, docs: [], error: tr('网络异常') + (msg ? '（' + msg + '）' : '') });
    });
  };

  el.__w4tagsLoad = load;
  load();
}
