import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { listRoute, listStateOf } from '../core/paged-list.js';
import { icon } from '../library/icons.js';
import { filterSearch } from '../render/list-filters.js';
import { systemRows, systemStateLabel } from './system-management.js';
import { dimensions, mountResource } from './system-resources.js';
import { workspaceHeading } from './workspace-heading.js';

const t = key => esc(tr(key));
const branches = ['documents','providers','reports','workflows','agents','aliases','pools','secrets','events','approvals','sessions','proposals'];

export function treeGroups(rows, selected, filter) {
  const groups = new Map();
  for (const row of rows) {
    const key = row.group || '';
    if (!groups.has(key)) groups.set(key,[]);
    groups.get(key).push(row);
  }
  return [...groups].map(([group,members]) => {
    const systems = members.map(row => {
      const path = listRoute('concepts',{system:row.name});
      return '<li><details data-system-folder="' + esc(row.name) + '"' + (row.name===selected?' open':'') +
        '><summary>' + icon('component') + '<strong>' + esc(row.name) + '</strong><small>' + esc(row.scopes.join(' · ')) +
        '</small><span class="chip tiny mute">' + esc(row.state ? systemStateLabel(row) : '—') +
        '</span><a class="lk" href="#/' + esc(path) + '">' + t('系统详情') + '</a></summary><ul>' +
        branches.filter(key => !filter || key===filter).map(key =>
          '<li><details data-branch="' + key + '"><summary>' + icon(dimensions[key][1]) + t(dimensions[key][0]) +
          '</summary><div data-leaves></div></details></li>').join('') + '</ul></details></li>';
    }).join('');
    return '<li><details open data-system-group><summary>' + icon('folder') + '<strong>' + esc(group || tr('未分组')) +
      '</strong><small>' + members.length + '</small></summary><ul>' + systems + '</ul></details></li>';
  }).join('');
}

export async function render(el, ctx) {
  const {api,signal} = ctx;
  const entry = listStateOf();
  el.innerHTML = '<section class="view-inner workspace-page systems-tree">' +
    workspaceHeading(tr('系统树'),'<a href="#/tree?view=objects" class="btn btn-secondary sm">' + t('按对象类型查看') + '</a>') +
    '<div class="workspace-surface"><form class="resource-tools">' + filterSearch({label:tr('搜索系统、系统组或作用域')}) +
    '<select class="inp" aria-label="' + t('资源类型') + '"><option value="">' + t('全部类型') + '</option>' +
    branches.map(key => '<option value="' + key + '">' + t(dimensions[key][0]) + '</option>').join('') +
    '</select><button class="btn btn-secondary sm" type="button" data-toggle>' + t('全部折叠') +
    '</button><span role="status">' + t('读取中…') + '</span></form><ul class="system-folders"></ul></div></section>';
  const find = s => el.querySelector(s);
  const tree = find('.system-folders'),status = find('[role=status]');
  const [catalog,facets] = await Promise.allSettled([api.concepts(signal),api.systemFacets?.()]);
  if (!tree.isConnected || signal?.aborted) return;
  const data = catalog.value?.ok ? catalog.value.data : null;
  const meta = facets.value?.ok ? facets.value.data : null;
  if (!data?.systems && !meta?.systems) {
    status.innerHTML = t('系统列表暂不可读') + ' <button class="btn btn-secondary sm" type="button">' + t('重试') + '</button>';
    status.querySelector('button').onclick = () => void render(el,ctx);
    return;
  }
  const rows = systemRows(data?.systems ? data : {systems:Object.entries(meta.systems).map(([name,r])=>({...r,name}))},meta);
  const search = find('input'),kind = find('select'),toggle = find('[data-toggle]');
  const paint = () => {
    const query = search.value.trim().toLowerCase();
    const shown = rows.filter(r => [r.name,r.group,...r.scopes].join(' ').toLowerCase().includes(query));
    status.textContent = shown.length + ' / ' + rows.length + ' ' + tr('个系统');
    tree.innerHTML = treeGroups(shown,entry.system,kind.value) || '<li class="workspace-document">' + t('没有匹配的系统') + '</li>';
    toggle.textContent = tr('全部折叠');
    toggle.disabled = !shown.length;
  };
  tree.addEventListener('toggle',event=>{
    const branch = event.target;
    if (branch.matches('[data-system-group]')) toggle.textContent = tr(tree.querySelector('[data-system-group][open]') ? '全部折叠' : '全部展开');
    if (!branch.open || !branch.dataset.branch || branch.dataset.loaded) return;
    branch.dataset.loaded='1';
    const system = branch.closest('[data-system-folder]').dataset.systemFolder;
    void mountResource(branch.querySelector('[data-leaves]'),api,branch.dataset.branch,{system,nodes:data?.nodes,signal,compact:true});
  },true);
  toggle.onclick = () => {
    const open = !tree.querySelector('[data-system-group][open]');
    for(const group of tree.querySelectorAll('[data-system-group]')) group.open = open;
    toggle.textContent = tr(open ? '全部折叠' : '全部展开');
  };
  search.oninput = kind.onchange = paint;
  find('form').onsubmit = event => event.preventDefault();
  paint();
}
