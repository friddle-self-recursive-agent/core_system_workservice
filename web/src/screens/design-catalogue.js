import { btn } from '../ui/kit.js';
import { designDisabledToggleHtml } from './design-lifecycle.js';
import { esc } from '../core/format.js';
import { chip, emptyBox } from '../render/chips.js';
import { documentMetadata, metadataTagHtml } from '../render/document-metadata.js';
import { t as tr } from '../core/i18n.js';
import { listPagerHtml, listRoute } from '../core/paged-list.js';
import { designFiltersHtml, designScopeLabel, designTagRailHtml } from './design-filters.js';
import { designListRoute, withDesignOrigin, designDocRoute } from './design-navigation.js';
import { catalogueTree, hierarchyMeta, referenceRoute } from './design-hierarchy.js';
import { docStatusChips } from './design-status.js';

/* design-catalogue.js —— 设计文档目录（#/designdoc）：搜索条、分面筛选、标签栏、层级树与分页。
 * 从 misc.js 拆出（R-UX-17 拆分闸）；读面=GET /v1/design-docs?view=catalog。 */

export const NEW_DOC_TYPES = [
  ['ReferenceDoc', '参考资料'],
  ['SkillDoc', '技巧文档'],
  ['EnvironmentDoc', '环境文档'],
  ['NotesDoc', '注意事项'],
  ['DevDetailsDoc', '开发细节'],
];

/** 目录页功能按钮：新建文档按文档类型分组，其余检查入口保持次级层级。 */
export function designCatalogueActionsHtml(filters = {}) {
  const newItems = NEW_DOC_TYPES.map(([docType, label]) =>
    '<a class="dropdown-item" data-dd-new-doc="' + esc(docType) + '" href="#/' + esc(referenceRoute(filters, null, docType)) + '">' +
    esc(tr('新建' + label)) + '</a>').join('');
  return '<div class="kit-actions doc-catalogue-actions">' +
    '<div class="dropdown"><button type="button" class="btn btn-primary sm dropdown-toggle" data-kit-more aria-expanded="false" aria-controls="doc-new-menu">' +
    esc(tr('新建文档')) + '</button><div class="dropdown-menu dropdown-menu-end" id="doc-new-menu" hidden>' +
    '<div class="dropdown-header">' + esc(tr('参考与辅助文档 · 默认参考，不触发同步')) + '</div>' + newItems + '</div></div>' +
    btn(tr('文档对齐修复'), { route: listRoute('document-alignment', { system: filters.system || '' }), variant: 'secondary' }) +
    btn(tr('cored 内置文档'), { route: designDocRoute({ repo: 'cored-builtin', path: 'README.md' }), variant: 'ghost' }) +
    '</div>';
}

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
    const meta = [...new Set([group, file.system, scope].filter(Boolean))].join(' · ');
    const level = Math.min(4, Math.max(0, Number(file.depth)||0));
    return '<div class="workspace-list-row" data-dd-file'+(level ? ' data-dd-level="'+level+'"' : '')+'><div class="workspace-list-copy">' +
      '<a class="workspace-row-title" title="' + esc(file.path) + '" href="#/' + esc(ref) + '">' + esc(title) + '</a>' +
      docStatusChips(file) +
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
