import { btn } from '../ui/kit.js';
import { designDisabledToggleHtml } from './design-lifecycle.js';
import { esc } from '../core/format.js';
import { chip, emptyBox } from '../render/chips.js';
import { documentMetadata, metadataTagHtml } from '../render/document-metadata.js';
import { t as tr } from '../core/i18n.js';
import { listPagerHtml } from '../core/paged-list.js';
import { designFiltersHtml, designScopeLabel, designTagRailHtml } from './design-filters.js';
import { designListRoute, withDesignOrigin, designDocRoute } from './design-navigation.js';
import { catalogueTree, hierarchyMeta, typeLabel } from './design-hierarchy.js';
import { docStatusBadge, docVersionBadge, docScopeBadge, docEnvironmentBadges } from './design-status.js';

/* design-catalogue.js —— 设计文档目录（#/designdoc）：搜索条、分面筛选、标签栏、层级树与分页。
 * 从 misc.js 拆出（R-UX-17 拆分闸）；读面=GET /v1/design-docs?view=catalog。 */

export function designCatalogueHtml(data, filters) {
  const tagRouteFor = (tag) => designListRoute({ ...filters, tag, cursor: '' });
  const { rail, expand } = designTagRailHtml(data, filters, tagRouteFor);
  const files = data.items || data.docs || [];
  // 已停用文档缺省不进目录与搜索；disabled=1 只看它们——这是找回并恢复停用文档的入口。
  const disabledView = filters.disabled === '1';
  const list = catalogueTree(files, filters, (file, branch) => {
    const title = file.title || file.path.split('/').at(-1).replace(/\.md$/i, '');
    const ref = withDesignOrigin(designDocRoute(file), filters);
    const scope = designScopeLabel(file.scope);
    const group = file.system_group !== 'ungrouped' ? file.system_group : '';
    const meta = [...new Set([group, file.system, scope, typeLabel(file.docType)].filter(Boolean))].join(' · ');
    const level = Math.min(4, Math.max(0, Number(file.depth)||0));
    return '<div class="workspace-list-row" data-dd-file'+(level ? ' data-dd-level="'+level+'"' : '')+'><div class="workspace-list-copy">' +
      '<a class="workspace-row-title" title="' + esc(file.path) + '" href="#/' + esc(ref) + '">' + esc(title) + '</a>' +
      docStatusBadge(file) + ' ' + docVersionBadge(file) + (file.docScope ? ' ' + docScopeBadge(file) : '') + (file.environments?.length ? ' ' + docEnvironmentBadges(file) : '') +
      (file.summary ? '<p>' + esc(file.summary) + '</p>' : '') +
      (meta ? '<span class="small faint">' + esc(meta) + '</span>' : '') +
      hierarchyMeta({...file,childCount:0},filters) + branch +
      '</div>' + (file.tags?.length ? '<div class="workspace-row-tags">' + documentMetadata(file).tags.slice(0, 4).map(tag =>
        metadataTagHtml(tag, { route: tagRouteFor, defaultRelevance: data.tagRelevanceDefault, compact: true })).join('') +
        '</div>' : '') + '</div>';
  });
  const filtered = filters.q || filters.scope || filters.system_group || filters.system || filters.tag || filters.docType || filters.disabled;
  const reset = filtered
    ? '<a class="btn btn-ghost sm dd-reset" href="#/designdoc?all=1">' + esc(tr('清除筛选')) + '</a>' : '';
  return designFiltersHtml(data, filters) +
    '<div class="design-catalogue-grid">' + rail + '<section class="workspace-surface"><div class="workspace-section-heading">' + expand + '<h2>' + esc(tr(disabledView ? '已停用文档' : '文档')) +
    '</h2><span class="small faint">' + esc(String(data.count ?? files.length)) + '</span>' + (list.includes('data-dd-branch') ? '<button type="button" class="btn btn-ghost sm" data-dd-toggle-all>'+esc(tr('全部展开'))+'</button>' : '') + reset + designDisabledToggleHtml(filters, disabledView) + '</div>' +
    (list ? '<ul class="workspace-list">' + list + '</ul>' : emptyBox(tr(disabledView ? '没有已停用的文档' : '没有匹配的设计文档'))) +
    listPagerHtml('designdoc', filtered ? filters : { ...filters, all: '1' }, data) + '</section></div>';
}
