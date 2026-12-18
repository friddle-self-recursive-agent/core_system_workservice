import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { listRoute } from '../core/paged-list.js';

export function designScopeLabel(scope) {
  if (scope === 'global') return tr('全局');
  if (scope === 'builtin') return tr('内置');
  return scope?.replace(/^systems\//, '').replace('/instances/', ' / ') || '';
}

function picker(key, label, searchLabel, counts, filters) {
  const selected = filters[key] || '';
  const name = key === 'scope' ? designScopeLabel : (value) => value;
  const values = Object.keys(counts || {}).sort((a, b) =>
    counts[b] - counts[a] || name(a).localeCompare(name(b)));
  if (selected && !values.includes(selected)) values.unshift(selected);
  const option = (value) => {
    const route = listRoute('designdoc', { ...filters, ...(key === 'system_group' ? { system: '' } : {}), [key]: value, cursor: '' });
    return `<a data-value="${esc(value)}" href="#/${esc(route)}"${value === selected ? ' aria-current="page"' : ''}>
      <span>${esc(value ? name(value) : tr('全部'))}</span>${value ? `<small>${Number(counts?.[value]) || 0}</small>` : ''}
    </a>`;
  };
  const current = selected ? name(selected) : tr('全部');
  return `<details class="dd-picker" data-dd-axis="${key}">
    <summary title="${esc(label + ' · ' + current)}"${selected ? ' class="has-value"' : ''}>
      <span>${esc(label)}</span><strong>${esc(current)}</strong>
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
      <button type="submit">${esc(tr('搜索'))}</button>
    </form>
    ${picker('scope', tr('作用域'), tr('搜索作用域'), data.scopeCounts, filters)}
    ${picker('system_group', tr('系统分组'), tr('搜索系统分组'), data.groupCounts, filters)}
    ${picker('system', tr('系统'), tr('搜索系统'), data.systemCounts, filters)}
    ${picker('tag', tr('标签'), tr('搜索标签'), data.tagCounts, filters)}
  </div>`;
}

export function bindDesignFilters(root, ctx, filters) {
  const form = root.querySelector('[data-dd-search]');
  const query = () => form.querySelector('[name=q]').value.trim();
  const go = (change = {}) => ctx.go(listRoute('designdoc', { ...filters, q: query(), ...change, cursor: '' }));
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
      go({ ...(box.dataset.ddAxis === 'system_group' ? { system: '' } : {}), [box.dataset.ddAxis]: item.dataset.value });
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
