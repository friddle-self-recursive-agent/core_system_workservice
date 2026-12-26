import { btn } from '../ui/kit.js';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { designListRoute, saveTagRailCollapsed, tagRailCollapsed } from './design-navigation.js';
import { typeLabel } from './design-hierarchy.js';
import { systemTreeLabel, systemTreeOrder } from '../core/system-tree.js';

export function designScopeLabel(scope) {
  if (scope === 'global') return tr('全局');
  if (scope === 'builtin') return tr('内置');
  return scope?.replace(/^systems\//, '').replace('/instances/', ' / ') || '';
}

function designTagLabel(tag) {
  return tag.slice(tag.indexOf(':') + 1);
}

export function designTagRailHtml(data, filters, tagRouteFor) {
  const tags = new Map(Object.entries(data.tagCounts || {}));
  if (filters.tag && !tags.has(filters.tag)) tags.set(filters.tag, 0);
  const railRows = [...tags].sort(([a, ac], [b, bc]) => bc - ac || a.localeCompare(b));
  const tagLink = (tag, text, count) => '<a class="design-tag-filter' + ((filters.tag || '') === tag ? ' on' : '') +
    '" href="#/' + esc(tagRouteFor(tag)) + '" title="' + esc(tag || text) + '"' + ((filters.tag || '') === tag ? ' aria-current="page"' : '') +
    '><span>' + esc(text) + '</span>' + (count == null ? '' : '<small>' + esc(count) + '</small>') + '</a>';
  const collapsed = tagRailCollapsed();
  const active = filters.tag ? ' · ' + designTagLabel(filters.tag) : '';
  const expand = `<button type="button" class="dd-tag-toggle" data-dd-expand-tags${collapsed ? '' : ' hidden'}
    aria-controls="dd-tag-links" aria-expanded="false" aria-label="${esc(tr('展开标签栏') + active)}"
    title="${esc(tr('展开标签栏') + active)}"><span>${esc(tr('标签') + active)}</span></button>`;
  const rail = `<aside class="workspace-surface design-tag-rail"${collapsed ? ' hidden' : ''}>
    <h2><button type="button" class="dd-tag-toggle" data-dd-collapse-tags aria-expanded="true"
      aria-controls="dd-tag-links" aria-label="${esc(tr('收起标签栏'))}" title="${esc(tr('收起标签栏'))}">${esc(tr('标签'))}</button></h2>
    <div class="design-tag-links" id="dd-tag-links">` +
    tagLink('', tr('全部标签'), null) + railRows.map(([tag, count]) => tagLink(tag, designTagLabel(tag), count)).join('') + '</div></aside>';
  return { rail, expand };
}

function picker(key, label, searchLabel, counts, filters, tree) {
  const selected = filters[key] || '';
  const baseName = key === 'scope' ? designScopeLabel : key === 'docType' ? typeLabel : (value) => value;
  const rows = key === 'system' && tree ? systemTreeOrder(tree) : [];
  const rowByName = new Map(rows.map(row => [row.name, row]));
  let values;
  if (rows.length) {
    const allowed = new Set(Object.keys(counts || {}));
    values = rows.filter(row => allowed.has(row.name) || row.name === selected).map(row => row.name);
    for (const value of allowed) if (!values.includes(value)) values.push(value);
  } else {
    values = Object.keys(counts || {}).sort((a, b) =>
      counts[b] - counts[a] || baseName(a).localeCompare(baseName(b)));
  }
  if (selected && !values.includes(selected)) values.unshift(selected);
  const display = value => {
    const row = rowByName.get(value);
    return row ? systemTreeLabel(row) : baseName(value);
  };
  const option = (value) => {
    const route = designListRoute({ ...filters, [key]: value, cursor: '' });
    return `<a data-value="${esc(value)}" href="#/${esc(route)}"${value === selected ? ' aria-current="page"' : ''}>
      <span>${esc(value ? display(value) : tr('全部'))}</span>${value ? `<small>${Number(counts?.[value]) || 0}</small>` : ''}
    </a>`;
  };
  const current = selected ? display(selected) : tr('全部');
  return `<details class="dd-picker" data-dd-axis="${key}">
    <summary title="${esc(label + ' · ' + current)}"${selected ? ' class="has-value"' : ''}>
      <span>${esc(label)}</span><strong>${esc(key === 'tag' && selected ? designTagLabel(selected) : current)}</strong>
    </summary>
    <nav aria-label="${esc(label)}">
      <input type="search" class="inp" placeholder="${esc(searchLabel)}" aria-label="${esc(searchLabel)}" autocomplete="off">
      <div class="dd-options">${['', ...values].map(option).join('')}</div>
      <p role="status" hidden>${esc(tr('无匹配项'))}</p>
    </nav>
  </details>`;
}

export function designFiltersHtml(data, filters) {
  return `<div class="design-filters">
    <form data-dd-search role="search">
      <svg viewBox="0 0 24 24" width="17" height="17" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true"><circle cx="10.5" cy="10.5" r="7"/><path d="m16 16 5 5"/></svg>
      <input type="search" name="q" aria-label="${esc(tr('搜索设计文档'))}" placeholder="${esc(tr('搜索名称、简述或标签'))}" value="${esc(filters.q || '')}">
      ${btn('搜索', { type: 'submit', variant: 'primary' })}
    </form>
    ${picker('scope', tr('作用域'), tr('搜索作用域'), data.scopeCounts, filters)}
    ${picker('system', tr('系统'), tr('搜索系统'), data.systemCounts, filters, data.systemTree)}
    ${filters.docType || Object.keys(data.docTypeCounts || {}).length
      ? picker('docType', tr('文档类型'), tr('搜索文档类型'), data.docTypeCounts, filters) : ''}
    ${picker('tag', tr('标签'), tr('搜索标签'), data.tagCounts, filters)}
  </div>`;
}

export function bindDesignFilters(root, ctx, filters) {
  const rail = root.querySelector('.design-tag-rail');
  const collapse = rail?.querySelector('[data-dd-collapse-tags]');
  const expand = root.querySelector('[data-dd-expand-tags]');
  if (collapse && expand) {
    function toggle(collapsed) {
      rail.hidden = collapsed;
      expand.hidden = !collapsed;
      saveTagRailCollapsed(collapsed);
      (collapsed ? expand : collapse).focus({ preventScroll: true });
    }
    collapse.addEventListener('click', () => toggle(true));
    expand.addEventListener('click', () => toggle(false));
  }

  const form = root.querySelector('[data-dd-search]');
  const query = () => form.querySelector('[name=q]').value.trim();
  const go = (change = {}) => ctx.go(designListRoute({ ...filters, q: query(), ...change, cursor: '' }));
  form.addEventListener('submit', (event) => { event.preventDefault(); go(); });

  const pickers = root.querySelectorAll('[data-dd-axis]');
  function closeOthers(target) {
    for (const box of pickers) if (box.open && !box.contains(target)) box.open = false;
  }
  const document = root.ownerDocument;
  const options = { signal: ctx.signal, capture: true };
  document.addEventListener('pointerdown', (event) => closeOthers(event.target), options);
  document.addEventListener('focusin', (event) => closeOthers(event.target), options);

  for (const box of pickers) {
    const input = box.querySelector('input');
    const items = Array.from(box.querySelectorAll('[data-value]'));
    const update = () => {
      const needle = input.value.trim().toLowerCase();
      for (const link of items) {
        const text = link.dataset.value + ' ' + link.querySelector('span').textContent;
        link.hidden = !text.toLowerCase().includes(needle);
      }
      box.querySelector('[role=status]').hidden = items.some((item) => !item.hidden);
    };
    box.addEventListener('toggle', () => {
      if (!box.open) return;
      input.value = '';
      update();
      box.querySelector('.dd-options').scrollTop = 0;
      input.focus({ preventScroll: true });
    });
    input.addEventListener('input', update);
    box.addEventListener('click', (event) => {
      const item = event.target.closest('[data-value]');
      if (!item || event.ctrlKey || event.metaKey || event.altKey || event.shiftKey) return;
      event.preventDefault();
      box.open = false;
      box.querySelector('summary').focus();
      const key = box.dataset.ddAxis;
      go({ [key]: item.dataset.value });
    });
    box.addEventListener('keydown', (event) => {
      if (!box.open || event.isComposing) return;
      const visible = items.filter((item) => !item.hidden);
      const index = visible.indexOf(event.target);
      if (event.key === 'Escape') {
        box.open = false;
        box.querySelector('summary').focus();
      } else if (event.key === 'ArrowDown') {
        visible[index + 1]?.focus();
      } else if (event.key === 'ArrowUp') {
        (visible[index - 1] || input).focus();
      } else if (event.key === 'Enter' && event.target === input && input.value.trim()) {
        visible[0]?.click();
      } else return;
      event.preventDefault();
    });
  }
}
