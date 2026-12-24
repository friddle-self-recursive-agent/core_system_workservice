import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';

export function catalogLabel(catalog) {
  if (!catalog?.family) return '';
  const purpose = catalog.family === 'simple-shot' ? tr('一次性任务') : catalog.family;
  return [catalog.system_group || tr('全局'), purpose].join(' · ');
}

// Compatibility bindings remain inspectable, never executable as a batch.
export function catalogRows(rows) {
  const grouped = new Map();
  const definitions = [];
  for (const row of rows) {
    const item = row.catalog;
    if (!item?.family) {
      definitions.push(row);
      continue;
    }
    const key = [item.system_group || 'global', item.family].join('/');
    if (!grouped.has(key)) grouped.set(key, []);
    grouped.get(key).push(row);
  }
  const sections = [];
  for (const [key, list] of grouped) {
    const links = list.map(w => '<li><a class="lk" href="#/wf/' + esc(encodeURIComponent(w.name)) +
      '">' + esc(w.title || w.name) + '</a> <small class="faint">' + esc(w.primaryScope + ' / ' + w.name) +
      ' · v' + Number(w.primaryRv) + '</small></li>').join('');
    sections.push('<details class="wf-bindings"><summary>' + esc(catalogLabel(list[0].catalog)) +
      ' · ' + list.length + '</summary><a class="lk" href="#/workflows?wf=' + esc(encodeURIComponent(key)) +
      '">' + esc(tr('查看运行记录')) + '</a><ul>' + links + '</ul></details>');
  }
  const html = !sections.length ? '' : '<section class="card mb-3"><div class="card-b"><h3>' +
    esc(tr('按系统组和用途归类的工作流')) + '</h3>' + sections.join('') + '</div></section>';
  return { definitions, html };
}
