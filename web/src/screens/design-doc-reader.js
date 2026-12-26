/* design-doc-reader.js —— 设计文档工作台（#/designdoc[/:repo/:path]）：单篇读面（HEAD 正文、
 * 屏头动作、历史/PDF 导出、三栏修改入口、生命周期动作）与屏幕装配。从 misc.js 拆出
 * （R-UX-17 拆分闸）；目录清单在 design-catalogue.js，停用/恢复/删除在 design-lifecycle.js。 */
import { actionBar, btn } from '../ui/kit.js';
import { designDocErrorHtml, showDesignReadFailure } from './design-reader-retry.js';
import { bindPDFExport } from './design-pdf.js';
import { mountDesignLifecycle } from './design-lifecycle.js';
import { bindReferencePreviews } from './reference-preview.js';
import { designRelations, relationGroupsHtml } from './design-relations.js';
import { workspaceHeading } from './workspace-heading.js';
import { esc } from '../core/format.js';
import { chip } from '../render/chips.js';
import { showDesignDocumentHistory } from '../render/document-history.js';
import { bindDesignLinks } from '../render/design-links.js';
import { formatRuleLists } from '../render/design-rules.js';
import { rawDisclosure } from '../render/md.js';
import { documentMetadataHtml } from '../render/document-metadata.js';
import { paintMetaHeader, frontMetaOf } from '../render/meta-header.js';
import { t as tr } from '../core/i18n.js';
import { listRoute } from '../core/paged-list.js';
import { bindDesignFilters, designScopeLabel } from './design-filters.js';
import { designFilters, designListRoute, designOrigin, withDesignOrigin, designDocRoute, designCatalogueQuery, saveDesignFilters, rememberDesignPage, bindDesignNavigation } from './design-navigation.js';
import { bindDesignPreview, designPreviewHtml } from './design-preview.js';
import { bindCatalogueTree, bindFamily, familyDisclosure, referenceRoute, typeLabel } from './design-hierarchy.js';
import { designCatalogueHtml } from './design-catalogue.js';
import { docStatusBadge, docVersionBadge, docScopeBadge, docStatusOf, docBaseStatusOf, docEnvironmentBadges, draftVersionBadge } from './design-status.js';

const dd = { cache: new Map() }; // designdoc 工作台态（HEAD 现读——cache 仅防抖同屏重绘）


/** #163 屏头动作：选中文档=显眼「修改文档」主按钮（非 ghost——既定主通路入口），未选=空。
 * 纯函数无 DOM，供 node 单测直测。 */
/** #163 屏头动作：选中文档=显眼「修改文档」主按钮（非 ghost——既定主通路入口），未选=空。
 * 纯函数无 DOM，供 node 单测直测。停用/恢复与删除落在「更多」菜单（删除=danger 恒在菜单里）；
 * 内置文档随版本发布、只读文档无写权——两者都不出生命周期入口。 */
export function designDocActionsHtml(sel) {
  if (!sel || !sel.repo || !sel.path) return '';
  const {repo, path, readOnly} = sel;
  const system = /^systems\/([^/]+)\/docs\//.exec(path)?.[1];
  const ref = 'DesignDoc/' + repo + '/' + path;
  const lifecycle = !readOnly && repo !== 'cored-builtin';
  return actionBar('doc-actions', [
    !readOnly && { label:'修改文档', variant:'primary', attrs:'data-dd-chatfix', title:tr('打开三栏修改页：左原文件 / 中对话 / 右元信息与相关性') },
    { label:'查看历史', attrs:'data-dd-history' },
    { label:'导出 PDF', attrs:'data-dd-export-pdf' },
    { label:'新增下级资料', route:referenceRoute({},sel) },
    { label:'Fork', route:listRoute('fork',{ref}) },
    system && repo !== 'cored-builtin' && { label:'文档对齐修复', route:listRoute('document-alignment',{system,repo}) },
    !readOnly && { label:'功能巡检', route:withDesignOrigin('designdoc-inspection/' + encodeURIComponent(repo) + '/' + encodeURIComponent(path)),
      title:tr('异常/优化/失效 分 scope 核对，结论以建议写入') },
    repo === 'cored-builtin' && !readOnly && { label:'编辑、版本与还原', route:listRoute('builtins',{ref}) },
    lifecycle && { label:docBaseStatusOf(sel) === 'reference' ? '设为生效' : '设为参考',
      attrs:'data-dd-set-status="' + (docBaseStatusOf(sel) === 'reference' ? 'active' : 'reference') + '"',
      title:tr('切换文档状态（参考不触发系统同步；生效参与同步）') },
    lifecycle && sel.draft && { label:'丢弃草稿', attrs:'data-dd-discard-draft', title:tr('丢弃待生效草稿，恢复为线上生效版本') },
    lifecycle && { label:sel.disabled || docStatusOf(sel) === 'disabled' ? '恢复文档' : '停用文档', attrs:'data-dd-toggle-disabled',
      title:tr(sel.disabled || docStatusOf(sel) === 'disabled' ? '让文档重新出现在搜索与目录中' : '停用后不再出现在搜索与目录中，直链仍可读') },
    lifecycle && { label:'删除文档', variant:'danger', attrs:'data-dd-delete',
      title:tr('物理删除正文与元数据（需输入文档名确认，不可恢复）') },
  ]) + '<span class="small" role="status" data-dd-export-status></span>';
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
  const data = res.data && typeof res.data === 'object' ? res.data : {};
  const actions = el.querySelector('[data-dd-actions]');
  if (actions) {
    actions.innerHTML = designDocActionsHtml({ ...data, repo, path, readOnly: data.readOnly === true, disabled: data.disabled === true });
    actions.querySelector('[data-dd-history]').addEventListener('click', () => showDesignDocumentHistory(ctx, repo, path));
    bindPDFExport(actions, ctx, repo, path, data.sha);
    bindDesignDocChat(el, ctx, { repo, path });
  }
  mountDesignLifecycle(el, ctx, { ...data, repo, path, sha: data.sha, readOnly: data.readOnly === true, disabled: data.disabled === true },
    { reload: () => void hydrateDesignDoc(el, ctx, repo, path), deleted: () => ctx.go(designListRoute(designOrigin())) });
  const heading = el.querySelector('[data-dd-heading] h1');
  const detail = el.querySelector('[data-dd-ref]');
  if (detail) detail.insertAdjacentHTML('beforeend', docStatusBadge(data) + ' ' + docVersionBadge(data) + ' ' + (docStatusOf(data) === 'draft' ? draftVersionBadge(data) : '') + (data.docScope ? ' ' + docScopeBadge(data) : '') + (data.environments?.length ? ' ' + docEnvironmentBadges(data) : ''));
  if (detail && data.readOnly) {
    detail.insertAdjacentHTML('beforeend', '<span class="chip tiny mute">' + esc(tr(data.source === 'builtin' || repo === 'cored-builtin' ? '内置文档 · 只读' : '只读')) + '</span>');
  }
  const content = data.content != null ? String(data.content) : (typeof res.data === 'string' ? res.data : '');
  // R-UX-10：正文先行——frontmatter 不再占首屏（原文折叠可查）。
  // 元数据 header（2026-11-28 用户裁决）：metadatainfo 侧车展示公用组件（HEAD 文档账=sha 诚实）。
  box.removeAttribute('role');
  const relations = relationGroupsHtml(designRelations(content, data), { repo }, designOrigin());
  const metadata=documentMetadataHtml(frontMetaOf(content,'DesignDoc',repo,path),{
    sidecar:data.meta,tagRelevanceDefault:data.tagRelevanceDefault,design:true,always:true,
  });
  box.innerHTML = '<div data-dd-bodywrap>' + designPreviewHtml({ ...data, content }, { showPath: false, reader: true }) +
    '<footer class="design-doc-footer"><details><summary>' + esc(tr('文档信息')) +
    '</summary><div data-meta-header-slot></div></details>' + familyDisclosure() + relations + metadata + rawDisclosure(tr('查看 Markdown 原文'), content) + '</footer></div>';
  bindFamily(box,ctx,repo,path,designOrigin());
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
  paintMetaHeader(box.querySelector('[data-meta-header-slot]'), ctx,
    { kind: 'DesignDoc', scope: data.repo || repo, name: path }, content,
    { head: true, headSha: String(data.sha || ''), sidecar: (data.meta && typeof data.meta === 'object') ? data.meta : null,
      provenance: (data.provenance && typeof data.provenance === 'object') ? data.provenance : null, separateMetadata:true });
  formatRuleLists(article);
  bindDesignPreview(box);
  void bindReferencePreviews(box.querySelector('.design-doc-footer'), ctx);
  bindDesignLinks(article, repo, path, new URLSearchParams(stamp.split('?')[1]).get('section'));
}

export function designDocScreen(el, ctx) {
  const { repo, path } = ctx.params || {};
  const signal = ctx.signal;
  if (repo && path) {
    const origin = designOrigin();
    const back = origin ? designListRoute(origin) : 'designdoc';
    const source = origin && [origin.q && '“' + origin.q + '”', designScopeLabel(origin.scope), origin.system_group, origin.system, typeLabel(origin.docType),
      origin.tag && '#' + origin.tag].filter(Boolean).join(' · ');
    el.innerHTML = '<div class="view-inner workspace-page design-doc-reader"><div class="design-doc-toolbar">' +
      btn('← 设计文档', {route:back, variant:'ghost'}) +
      '<div data-dd-heading><h1>' + esc(path.split('/').at(-1).replace(/\.md$/i, '')) +
      '</h1></div>' +
      (origin ? '<nav class="dd-neighbors" aria-label="' + esc(tr('文档导航')) + '"></nav>' : '') +
      '<div data-dd-actions></div></div>' +
      '<div class="design-doc-ref small faint" data-dd-ref><code>' + esc(repo + '/' + path) + '</code>' +
      (source ? '<a class="dd-origin" href="#/' + esc(back) + '">' + esc(tr('来源') + ' · ' + source) + '</a>' : '') + '</div>' +
      '<section class="workspace-surface workspace-document" data-dd-body role="status">' + esc(tr('正在读取正文…')) + '</section></div>';
    void hydrateDesignDoc(el, ctx, repo, path);
    if (origin) void bindDesignNavigation(el.querySelector('.dd-neighbors'), ctx, origin, { repo, path });
    return;
  }
  const filters = designFilters();
  el.innerHTML = '<div class="view-inner workspace-page">' + workspaceHeading(tr('设计文档'),
    actionBar('catalogue-actions', [
      { label: '新建参考资料', route: referenceRoute(filters) },
      { label: '文档对齐修复', route: listRoute('document-alignment', { system: filters.system }), more: true },
      { label: 'cored 内置文档', route: designDocRoute({ repo: 'cored-builtin', path: 'README.md' }), more: true },
    ])) +
    '<div data-dd-tree><p class="small faint" role="status">' + esc(tr('正在读取设计文档…')) + '</p></div></div>';
  const treeBox = el.querySelector('[data-dd-tree]');
  const showListError = (result) => {
    if (signal?.aborted || !treeBox?.isConnected) return;
    treeBox.innerHTML = designDocErrorHtml(tr('设计文档列表暂不可读'), result,
      '<button type="button" class="btn btn-secondary sm" data-dd-list-retry>' + esc(tr('重试')) + '</button>');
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
    bindCatalogueTree(treeBox, filters);
  });
  load().catch(() => showListError(null));
}
