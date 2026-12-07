/* meta-header.js —— 文档元数据公用 header 组件（2026-11-28 用户裁决：所有文档都有
 * metadatainfo 侧车——tag/创建时间/提交 agent/提交人/相应 ref 等原数据要上屏，公用一个好 header）。
 * 数据源：①frontmatter 现解析（docType/scope/title/tags/importance/ownerRefs——R-DOC-6 侧车
 * 导出词形，git 设计文档与 DB 对象同源通用）；②/v1/doc-history（创建时间=最早 rev 行 at、
 * 最近提交=最新 rev 行 fieldManager/at——issue #23 修正取反导致的时间线倒挂）；git 文档无
 * author 词形=HEAD sha 诚实不冒充。纯函数 node 直测；一切动态文本 esc——零原文直插；缺席
 * 字段整行不渲染（零编造）。 */
import { esc, trunc, relAge } from '../core/format.js';
import { chip, chipGo, kindBadge, tagRoute, objRoute } from './chips.js';
import { splitFrontmatter, loadYaml } from './md.js';
import { t as tr } from '../core/i18n.js';
/* 2026-12-03 用户令「设计文档也有 tag 和 tag 相关性」：可选热力渲染（背景色=相关度）。 */
import { tagHeatHtml } from '../screens/docs-pane.js';

/** frontmatter → 元数据（纯函数；tags/importance/ownerRefs 三词形兼容——对象 {tag,tag_type} 对、
 * 裸字符串数组、根/metadata 区双落位）。 */
/** 设计文档是「仓+路径」寻址（kind=DesignDoc、scope=<repo>、name=<repo 内路径>），不是对象版本账：
 * 它的历史在 git，不在 /v1/doc-history（该面按 kind/scope/name 查**对象**，查不到就是 404）。
 * 判据：kind=DesignDoc，或 name 里带 '/'（对象名不含斜杠）——两条都指向「这不是对象键」。
 * 2026-12-03 实证：GET /v1/doc-history/DesignDoc/concepts%2Fagent.md?scope=core_design → 404。 */
export function isGitAddressedRef(ref) {
  if (!ref) return false;
  const kind = String(ref.kind || '').trim();
  const name = String(ref.name || '').trim();
  return kind === 'DesignDoc' || name.indexOf('/') >= 0;
}

export function frontMetaOf(content, kindHint, scopeHint, nameHint) {
  const { fm } = splitFrontmatter(String(content || ''));
  const tree = fm ? loadYaml(fm) : null;
  const t = (tree && typeof tree === 'object') ? tree : {};
  const meta = (t.metadata && typeof t.metadata === 'object') ? t.metadata : {};
  const spec = (t.spec && typeof t.spec === 'object') ? t.spec : {};
  const pick = (...cands) => { for (const c of cands) { if (c != null && c !== '') return c; } return null; };
  const rawTags = pick(meta.tags, t.tags, spec.tags) || [];
  const tags = (Array.isArray(rawTags) ? rawTags : []).map((x) => {
    if (x && typeof x === 'object' && x.tag) return { tag: String(x.tag), type: String(x.tag_type || x.tagType || '') };
    const s = String(x || '').trim();
    if (!s) return null;
    const i = s.indexOf(':');
    return i > 0 ? { tag: s.slice(i + 1).trim(), type: s.slice(0, i).trim() } : { tag: s, type: '' };
  }).filter(Boolean);
  const rawRefs = pick(t.ownerRefs, meta.ownerRefs, spec.ownerRefs) || [];
  const ownerRefs = (Array.isArray(rawRefs) ? rawRefs : []).map((r) => {
    if (r && typeof r === 'object' && r.kind && r.name) return { kind: String(r.kind), name: String(r.name), scope: String(r.scope || 'global') };
    const s = String(r || '').trim();
    const seg = s.split('/').filter(Boolean);
    return seg.length >= 2 ? { kind: seg[0], name: seg.slice(1).join('/'), scope: 'global' } : null;
  }).filter(Boolean);
  const impRaw = pick(meta.importance, t.importance, spec.importance);
  // #335 provenance 触发源三元组：兼容 YAML 对象/frontmatter metadata.labels 里的 core/trigger-* 键。
  const rawLabels = (meta.labels && typeof meta.labels === 'object') ? meta.labels
    : ((t.labels && typeof t.labels === 'object') ? t.labels : null);
  let provenance = null;
  if (rawLabels) {
    for (const k of ['core/trigger-run', 'core/trigger-event', 'core/trigger-issue']) {
      if (rawLabels[k] != null && String(rawLabels[k]).trim() !== '') {
        if (!provenance) provenance = {};
        provenance[k] = String(rawLabels[k]).trim();
      }
    }
  }
  return {
    name: String(pick(t.name, meta.name, nameHint) || nameHint || ''),
    kind: String(pick(t.kind, kindHint) || kindHint || ''),
    docType: String(pick(t.docType, meta.docType, spec.docType) || ''),
    scope: String(pick(t.scope, meta.scope, scopeHint) || scopeHint || 'global'),
    title: String(pick(t.title, meta.title) || ''),
    tags,
    importance: impRaw != null && Number.isFinite(Number(impRaw)) ? Number(impRaw) : null,
    ownerRefs,
    provenance,
  };
}

/* #335 provenance 三元组 chip 路由：issue→议题详情；run→devops 工作流 run 详情；
 * event→事件清单（无按 id 深链时诚实落清单，比死链好）。纯函数零副作用。 */
function provenanceRoute(kind, value) {
  const v = String(value || '').trim();
  if (kind === 'core/trigger-issue') {
    const m = /^(?:Repository\/)?[^/]*\/([^/#]+)#(\d+)$/.exec(v);
    if (m) return 'issues/' + encodeURIComponent(m[1]) + '/' + m[2];
    return 'issues';
  }
  if (kind === 'core/trigger-run') return 'wf/builtin-devops-core/r/' + encodeURIComponent(v);
  if (kind === 'core/trigger-event') return 'events';
  return '';
}

/** 元数据 header HTML（纯函数）。history={createdAt,lastAt,lastBy,head,headSha,rv,sidecar,provenance} 缺席成员整项不渲染。
 * sidecar={tags,importance}（git 设计文档 R-DOC-6 侧车 /v1/design-docs meta 投影）——frontmatter
 * 缺 tags/importance 时补源（2026-11-28 用户裁决：所有文档都有 metadatainfo，都要展示）。
 * provenance={core/trigger-run,core/trigger-event,core/trigger-issue}（#335 触发源反查，可点跳转）。 */
export function metaHeaderHtml(meta, history) {
  const m = meta || {};
  const h = history || {};
  const side = (h.sidecar && typeof h.sidecar === 'object') ? h.sidecar : null;
  const tags = (m.tags && m.tags.length) ? m.tags
    : (side && Array.isArray(side.tags) ? side.tags.map((x) => (x && typeof x === 'object' && x.tag)
      ? { tag: String(x.tag), type: String(x.tag_type || '') } : { tag: String(x || ''), type: '' }).filter((x) => x.tag) : []);
  const importance = m.importance != null ? m.importance : (side && Number.isFinite(Number(side.importance)) && Number(side.importance) > 0 ? Number(side.importance) : null);
  const parts = [];
  // 行 1：身份（名+kind/docType 徽+scope+版本锚）
  const ident = [];
  if (m.title && m.title !== m.name) ident.push('<b>' + esc(trunc(m.title, 60)) + '</b>');
  ident.push('<b class="mono">' + esc(trunc(String(m.name || ''), 60)) + '</b>');
  if (m.kind) ident.push(kindBadge(m.kind));
  if (m.docType && m.docType !== m.kind) ident.push(chip('docType: ' + m.docType, 'mute'));
  if (m.scope) ident.push(chip('scope: ' + m.scope, 'mute'));
  if (h.rv != null) ident.push(chip('r' + String(h.rv), 'mute'));
  if (h.head) ident.push(chip((h.headSha ? 'HEAD ' + String(h.headSha).slice(0, 8) : 'HEAD'), 'mute'));
  parts.push('<div class="mh-ident">' + ident.join(' ') + '</div>');
  // 行 2：账（创建时间 · 最近提交 fieldManager=提交人/agent 词形——零编造缺席不渲染）
  const ledger = [];
  if (h.createdAt) ledger.push('<span>' + esc(tr('创建 ')) + '<span class="mono" title="' + esc(String(h.createdAt)) + '">' + esc(String(h.createdAt).replace('T', ' ').slice(0, 16)) + (relAge(h.createdAt) ? ' · ' + esc(relAge(h.createdAt)) : '') + '</span></span>');
  if (h.lastAt || h.lastBy) {
    const seg = esc(tr('最近提交 ')) +
      (h.lastBy ? '<span class="mono">' + esc(trunc(String(h.lastBy), 44)) + '</span>' : '') +
      (h.lastAt ? '<span class="mono" title="' + esc(String(h.lastAt)) + '">' + (relAge(h.lastAt) ? ' · ' + esc(relAge(h.lastAt)) : '') + '</span>' : '');
    ledger.push('<span>' + seg + '</span>');
  }
  if (ledger.length) parts.push('<div class="mh-ledger small faint">' + ledger.join(' <span class="mh-dot">·</span> ') + '</div>');
  // 行 3：tags + importance（tag 可点跳聚合页；frontmatter 缺=侧车补源）
  if ((tags && tags.length) || importance != null) {
    // tagHeat 提供时走热力框（背景色=相关度，越红越相关）；缺席=原 chip 词形零翻转。
    const heat = (history && history.tagHeat) || null;
    const tagHtml = heat
      ? tagHeatHtml((tags || []).map((x) => x.tag), heat, {})
      : (tags || []).map((x) =>
        chipGo('#' + x.tag, tagRoute(x.tag), 'mute', true, x.type ? 'tagType: ' + x.type : tr('看同 tag 文档'))
      ).join(' ');
    const imp = importance != null ? chip(tr('重要度 ') + importance, Number(importance) >= 80 ? 'warn' : 'mute') : '';
    parts.push('<div class="mh-tags">' + [imp, tagHtml].filter(Boolean).join(' ') + '</div>');
  }
  // 行 4：ownerRefs（归属引用——可点对象工作台）
  if (m.ownerRefs && m.ownerRefs.length) {
    const refs = m.ownerRefs.slice(0, 6).map((r) =>
      chipGo(r.kind + '/' + r.name, objRoute(r.kind, r.scope || 'global', r.name), 'mute', true, tr('归属对象'))
    ).join(' ');
    parts.push('<div class="mh-refs small">' + '<span class="faint">' + esc(tr('归属：')) + '</span> ' + refs + '</div>');
  }
  // 行 5：provenance 触发源（#335——因何 run/event/issue 才有这份设计；可点下钻，缺席整行不渲染）
  const prov = (h.provenance && typeof h.provenance === 'object') ? h.provenance
    : ((m.provenance && typeof m.provenance === 'object') ? m.provenance : null);
  if (prov) {
    const chips = Object.keys(prov).sort().map((k) => {
      const v = prov[k];
      if (v == null || String(v).trim() === '') return '';
      const label = String(k).replace(/^core\/trigger-/, '') + ': ' + String(v);
      return chipGo(label, provenanceRoute(k, v), 'mute', true, tr('触发源 ') + k);
    }).filter(Boolean);
    if (chips.length) parts.push('<div class="mh-prov small faint">' +
      '<span class="faint">' + esc(tr('触发源：')) + '</span> ' + chips.join(' ') + '</div>');
  }
  return '<div class="meta-header" data-meta-header>' + parts.join('') + '</div>';
}

/** paintMetaHeader DOM 助手：即paint frontmatter 元数据 → doc-history 异步补账（创建/最近提交）。
 * headInfo={head,headSha,sidecar}（git 设计文档带 HEAD 词形+侧车 meta 投影）。
 * 槽缺席（无 DOM）安全 no-op；对象无 frontmatter（纯 YAML 对象）=只画身份+账两行。 */
export function paintMetaHeader(slot, ctx, ref, content, headInfo) {
  if (!slot) return;
  const meta = frontMetaOf(content, ref && ref.kind, ref && ref.scope, ref && ref.name);
  const base = (headInfo && headInfo.head) ? { head: true, headSha: headInfo.headSha } : { rv: ref ? ref.rv : null };
  if (headInfo && headInfo.sidecar) base.sidecar = headInfo.sidecar;
  if (headInfo && headInfo.provenance) base.provenance = headInfo.provenance;
  slot.innerHTML = metaHeaderHtml(meta, base);
  slot.querySelectorAll('[data-go]').forEach((n) => {
    n.addEventListener('click', (ev) => {
      ev.stopPropagation();
      const c = (typeof window !== 'undefined' && window.__CC_CONSOLE_CTX__) || null;
      if (c && c.go) c.go(n.getAttribute('data-go'));
    });
  });
  if (!ctx || !ctx.api || typeof ctx.api.docHistory !== 'function' || !ref || !ref.kind || !ref.name) return;
  if (isGitAddressedRef(ref)) return; // 设计文档：历史在 git，别去打对象版本账（404 噪声）
  const stamp = (typeof location !== 'undefined') ? location.hash : '';
  ctx.api.docHistory(ref.kind, ref.scope, ref.name).then((r) => {
    if (!slot.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
    const rows = (r && r.ok && Array.isArray(r.data && (r.data.rows || r.data.history || r.data.items))) ? (r.data.rows || r.data.history || r.data.items) : (r && r.ok && Array.isArray(r.data) ? r.data : []);
    if (!rows.length) return; // 无账=保持 frontmatter 词形（新建对象首次落库前）
    // API 逐次账按 rev 降序：rows[0]=最新一行（最近提交），rows[last]=最早一行（创建）。
    // issue #23 时间线倒挂根因=此前把两者取反（创建取最新行/最近提交取最早行），
    // 导致 header 显示「创建 10:04 · 最近提交 09:04」——修正为创建取最早、提交取最新。
    const earliest = rows[rows.length - 1];
    const latest = rows[0];
    slot.innerHTML = metaHeaderHtml(meta, Object.assign({}, base, {
      createdAt: String((earliest && (earliest.at || earliest.appliedAt)) || ''),
      lastAt: String((latest && (latest.at || latest.appliedAt)) || ''),
      lastBy: String((latest && latest.fieldManager) || ''),
    }));
    slot.querySelectorAll('[data-go]').forEach((n) => {
      n.addEventListener('click', (ev) => {
        ev.stopPropagation();
        const c = (typeof window !== 'undefined' && window.__CC_CONSOLE_CTX__) || null;
        if (c && c.go) c.go(n.getAttribute('data-go'));
      });
    });
  }).catch(() => { /* 账缺席=保持现词形 */ });
}
