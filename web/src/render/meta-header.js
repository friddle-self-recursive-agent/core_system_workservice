/* meta-header.js —— 文档元数据公用 header 组件（2026-11-28 用户裁决：所有文档都有
 * metadatainfo 侧车——tag/创建时间/提交 agent/提交人/相应 ref 等原数据要展示，公用一个好 header）。
 * 数据源：①frontmatter 现解析（docType/scope/title/tags/importance/ownerRefs——R-DOC-6 侧车
 * 导出形态，git 设计文档与 DB 对象同源通用）；②/v1/doc-history（创建时间=最早 rev 行 at、
 * 最近提交=最新 rev 行 fieldManager/at——issue #23 修正取反导致的时间线倒挂）；git 文档无
 * author 形态=HEAD sha 诚实。纯函数 node 直测；一切动态文本 esc——零原文直插；缺席
 * 字段整行不渲染（零编造）。 */
import { esc, trunc, relAge, issueExternalURL } from '../core/format.js';
import { chip, chipGo, kindBadge, objRoute } from './chips.js';
import { splitFrontmatter, loadYaml } from './md.js';
import { t as tr } from '../core/i18n.js';
import { documentMetadata, documentMetadataHtml } from './document-metadata.js';

/** frontmatter → 元数据（纯函数；tags/importance/ownerRefs 三形态兼容——对象 {tag,tag_type} 对、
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
  const yamlObject = kindHint !== 'DesignDoc' && /^\s*(?:(?:apiVersion|kind|metadata):|\{)/.test(String(content || ''));
  const tree = fm ? loadYaml(fm) : yamlObject ? loadYaml(content) : null;
  const t = (tree && typeof tree === 'object') ? tree : {};
  const meta = (t.metadata && typeof t.metadata === 'object') ? t.metadata : {};
  const spec = (t.spec && typeof t.spec === 'object') ? t.spec : {};
  const pick = (...cands) => { for (const c of cands) { if (c != null && c !== '') return c; } return null; };
  const sources=[meta,t,spec.metadata,spec];
  const {tags,importance}=documentMetadata(...sources);
  const tagRelevance = Object.fromEntries(sources.slice().reverse().flatMap(field => Object.entries(field?.tagRelevance || {})));
  const ownerScope = kind => /^(ServiceDesc|ServiceInstance)$/.test(kind)
    ? String(pick(t.scope, meta.scope, spec.scope) || 'global') : 'global';
  const rawRefs = pick(t.ownerRefs, meta.ownerRefs, spec.ownerRefs) || [];
  const ownerRefs = (Array.isArray(rawRefs) ? rawRefs : []).map((r) => {
    if (r && typeof r === 'object' && r.kind && r.name) return { kind: String(r.kind), name: String(r.name), scope: String(r.scope || ownerScope(r.kind)) };
    const s = String(r || '').trim();
    const seg = s.split('/').filter(Boolean);
    return seg.length >= 2 ? { kind: seg[0], name: seg.at(-1), scope: seg.slice(1, -1).join('/') || ownerScope(seg[0]) } : null;
  }).filter(Boolean);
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
    importance, tagRelevance,
    ownerRefs,
    provenance,
  };
}

function provenanceLink(kind, value, label) {
  const v = String(value).trim();
  if (kind === 'core/trigger-issue') {
    const repoRef = /^Repository\/[^/]+\/([^#]+)#(\d+)$/.exec(v) || /^([^#]+)#(\d+)$/.exec(v);
    const url = issueExternalURL(repoRef?.[1], repoRef?.[2], /^https:\/\//i.test(v) ? v : '');
    return url ? '<a class="chip mute tiny" href="' + esc(url) + '" target="_blank" rel="noopener noreferrer">' +
      esc(label) + '</a>' : chip(label, 'mute', true);
  }
  const route = kind === 'core/trigger-run' ? 'wf/builtin-devops-core/r/' + encodeURIComponent(v)
    : kind === 'core/trigger-event' ? 'event/' + encodeURIComponent(v) : '';
  return route ? chipGo(label, route, 'mute', true, tr('触发源 ') + kind) : chip(label, 'mute', true);
}

/** 元数据 header HTML（纯函数）。history={createdAt,lastAt,lastBy,head,headSha,rv,sidecar,provenance} 缺席成员整项不渲染。
 * sidecar={tags,importance}（git 设计文档 R-DOC-6 侧车 /v1/design-docs meta 投影）——frontmatter
 * 缺 tags/importance 时补源（2026-11-28 用户裁决：所有文档都有 metadatainfo，都要展示）。
 * provenance={core/trigger-run,core/trigger-event,core/trigger-issue}（#335 触发源反查，可点跳转）。 */
export function metaHeaderHtml(meta, history) {
  const m = meta || {};
  const h = history || {};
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
  // 行 2：账（创建时间 · 最近提交 fieldManager=提交人/agent 形态——零编造缺席不渲染）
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
  if(!h.separateMetadata) parts.push(documentMetadataHtml(m,{
    sidecar:h.sidecar,design:m.kind==='DesignDoc',tagRelevanceDefault:h.tagRelevanceDefault,open:!!h.head,
  }));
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
      return provenanceLink(k, v, label);
    }).filter(Boolean);
    if (chips.length) parts.push('<div class="mh-prov small faint">' +
      '<span class="faint">' + esc(tr('触发源：')) + '</span> ' + chips.join(' ') + '</div>');
  }
  return '<div class="meta-header" data-meta-header>' + parts.join('') + '</div>';
}

/** paintMetaHeader DOM 助手：即paint frontmatter 元数据 → doc-history 异步补账（创建/最近提交）。
 * headInfo={head,headSha,sidecar}（git 设计文档带 HEAD 形态+侧车 meta 投影）。
 * 槽缺席（无 DOM）安全 no-op；纯 YAML 对象也读取 metadata。 */
export function paintMetaHeader(slot, ctx, ref, content, headInfo) {
  if (!slot) return;
  const meta = frontMetaOf(content, ref && ref.kind, ref && ref.scope, ref && ref.name);
  const base = (headInfo && headInfo.head) ? { head: true, headSha: headInfo.headSha } : { rv: ref ? ref.rv : null };
  base.separateMetadata=headInfo?.separateMetadata;
  base.tagRelevanceDefault=headInfo?.tagRelevanceDefault;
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
  if (ref.kind === 'AttentionReport' || isGitAddressedRef(ref)) return; // 聚合报告与 Git 文档没有对象版本记录
  const stamp = (typeof location !== 'undefined') ? location.hash : '';
  ctx.api.docHistory(ref.kind, ref.scope, ref.name).then((r) => {
    if (!slot.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
    const rows = (r && r.ok && Array.isArray(r.data && (r.data.rows || r.data.history || r.data.items))) ? (r.data.rows || r.data.history || r.data.items) : (r && r.ok && Array.isArray(r.data) ? r.data : []);
    if (!rows.length) return; // 无账=保持 frontmatter 形态（新建对象首次入库前）
    // API 逐次账按 rev 降序：rows[0]=最新一行（最近提交），rows[last]=最早一行（创建）。
    // issue #23 时间线倒挂根因=此前把两者取反（创建取最新行/最近提交取最早行），
    // 导致 header 显示「创建 10:04 · 最近提交 09:04」——修正为创建取最早、提交取最新。
    const earliest = rows[rows.length - 1];
    const latest = rows[0];
    const opened=slot.querySelector?.('[data-document-metadata]')?.open;
    slot.innerHTML = metaHeaderHtml(meta, Object.assign({}, base, {
      createdAt: String((earliest && (earliest.at || earliest.appliedAt)) || ''),
      lastAt: String((latest && (latest.at || latest.appliedAt)) || ''),
      lastBy: String((latest && latest.fieldManager) || ''),
    }));
    const group=slot.querySelector?.('[data-document-metadata]');
    if(group && opened!=null)group.open=opened;
    slot.querySelectorAll('[data-go]').forEach((n) => {
      n.addEventListener('click', (ev) => {
        ev.stopPropagation();
        const c = (typeof window !== 'undefined' && window.__CC_CONSOLE_CTX__) || null;
        if (c && c.go) c.go(n.getAttribute('data-go'));
      });
    });
  }).catch(() => { /* 账缺席=保持现形态 */ });
}
