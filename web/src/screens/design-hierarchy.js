import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { listRoute } from '../core/paged-list.js';
import { designDocRoute, withDesignOrigin } from './design-navigation.js';

const text = key => esc(tr(key));
const link = (entry, filters) => '<a class="lk" href="#/' + esc(withDesignOrigin(designDocRoute(entry),filters)) +
  '" title="' + esc(entry.path) + '">' + esc(entry.title || entry.path) + '</a>';

export function typeLabel(type) {
  if (type === 'ReferenceDoc') return tr('参考资料');
  if (type === 'Desc') return tr('功能文档');
  return type;
}

export function hierarchyMeta(file,filters) {
  const parts = [];
  if (file.parent) parts.push(text('上级') + ' ' + link(file.parent,filters));
  if (file.childCount) parts.push(text('下级文档') + ' ' + Number(file.childCount));
  if (file.referenceOnly) parts.push(text('不触发系统同步'));
  return parts.length ? '<span class="small faint">' + parts.join(' · ') + '</span>' : '';
}

export function newReferenceLink(filters, parent) {
  const target = parent ? {ref:'DesignDoc/'+parent.repo+'/'+parent.path} :
    {system: filters.system || '',system_group: filters.system ? '' : filters.system_group || ''};
  const route = listRoute('fork', {docType:'ReferenceDoc',...target});
  return '<a class="lk dd-new-reference" href="#/' + esc(route) + '">' +
    text(parent ? '新增下级资料' : '新建参考资料') + '</a>';
}

export function familyDisclosure() {
  return '<details data-dd-family><summary>' + text('文档层级') + '</summary><nav class="dd-family"></nav></details>';
}

// Reverse links need a catalogue lookup. Reading plain Markdown should never wait for it.
export function bindFamily(host,ctx,repo,path,filters) {
  const details = host.querySelector('[data-dd-family]');
  if (!details) return;
  const nav = details.querySelector('nav');
  let loaded = false;
  details.addEventListener('toggle',async () => {
    if (!details.open || loaded) return;
    loaded = true;
    nav.textContent = tr('读取中…');
    try {
      const response = await ctx.api.request(listRoute('v1/design-docs',
        {view:'catalog', familyOf:'DesignDoc/'+repo+'/'+path}), {signal:ctx.signal});
      if (ctx.signal?.aborted || !details.isConnected) return;
      if (!response.ok) throw new Error();
      const {parent, children} = response.data;
      const entries = [];
      if (parent) entries.push('<div>'+text('上级')+' '+link(parent,filters)+'</div>');
      if (children?.length) entries.push('<div>'+text('下级文档')+' · '+children.length+'</div>'+
        children.map(d=>'<div>'+link(d,filters)+' <span class="small faint">'+esc(typeLabel(d.docType))+'</span></div>').join(''));
      nav.innerHTML = entries.join('') || text('暂无上下级文档');
    } catch {
      loaded = false;
      nav.textContent = tr('文档层级读取失败，请重新展开');
    }
  });
}
