import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { listRoute, listStateOf } from '../core/paged-list.js';
import { icon } from '../library/icons.js';
import { filterSearch } from '../render/list-filters.js';

const keyOf = row => (row.scope || 'global') + '/' + row.name;

// The narrow layout and the keyboard-accessible list select the very same object.
export function settingsDirectory(host, section, rows, select) {
  const models = section === 'models';
  const label = tr(models ? '模型服务' : 'Agent 列表');
  const { location, history } = host.ownerDocument.defaultView;
  const query = listStateOf(location.hash);
  const first = Math.max(0, rows.findIndex(row => keyOf(row) === query.object));
  const name = row => models ? row.spec.config?.defaultModel || tr('未设置') : row.scope || 'global';
  host.innerHTML = '<div class="settings-split"><aside class="settings-directory">' +
    '<header><h2>' + esc(label) + '</h2><span data-result-count role="status"></span></header>' +
    filterSearch({ label: tr(models ? '搜索服务或模型' : '搜索名称或作用域'), attrs: 'data-object-search' }) +
    '<div class="settings-entries" role="tablist" aria-orientation="vertical" aria-label="' + esc(label) + '">' +
    rows.map((row, i) => '<button type="button" role="tab" id="settings-object-' + i +
      '" aria-controls="settings-agent-config" title="' + esc(keyOf(row)) + '">' + icon(models ? 'system/models' : 'agent-design') +
      '<span><strong>' + esc(row.name) + '</strong><small>' + esc(name(row)) + '</small></span>' +
      '<i hidden aria-label="' + esc(tr('未保存')) + '"></i></button>').join('') + '</div>' +
    '<select class="inp" data-quick-object aria-label="' + esc(label) + '">' +
    rows.map((row, i) => '<option value="' + i + '">' + esc(models ? row.name : keyOf(row)) + '</option>').join('') +
    '</select><p data-no-result hidden>' + esc(tr('没有匹配的对象')) + '</p></aside>' +
    '<section class="settings-quick-config" id="settings-agent-config" role="tabpanel" data-quick-config></section></div>';
  const search = host.querySelector('[data-object-search]');
  const picker = host.querySelector('[data-quick-object]');
  const tabs = Array.from(host.querySelectorAll('[role=tab]'));
  const panel = host.querySelector('[data-quick-config]');
  let active = -1;
  let locked = false;
  function filter() {
    const q = search.value.trim().toLowerCase();
    let count = 0;
    tabs.forEach((tab, i) => {
      const match = (keyOf(rows[i]) + ' ' + name(rows[i])).toLowerCase().includes(q);
      tab.hidden = picker.options[i].hidden = !match;
      if (match) count++;
    });
    const focus = tabs[active]?.hidden ? tabs.find(tab => !tab.hidden) : tabs[active];
    tabs.forEach(tab => { tab.tabIndex = tab === focus ? 0 : -1; });
    host.querySelector('[data-result-count]').textContent = q ? count + ' / ' + rows.length : rows.length;
    host.querySelector('[data-no-result]').hidden = count > 0;
    picker.disabled = locked || !count;
    // A one-result mobile search must still fire change when that option is picked.
    picker.selectedIndex = tabs[active]?.hidden ? -1 : active;
  }
  function choose(index, sync = true) {
    if (locked || !rows[index] || index === active) return;
    active = index;
    tabs.forEach((tab, i) => tab.setAttribute('aria-selected', String(i === index)));
    panel.setAttribute('aria-labelledby', tabs[index].id);
    filter();
    const list = tabs[index].parentElement;
    const top = tabs[index].offsetTop;
    if (top < list.scrollTop || top + tabs[index].offsetHeight > list.scrollTop + list.clientHeight) list.scrollTop = top;
    if (sync && location.hash.startsWith('#/system')) {
      history.replaceState(history.state, '', '#/' + listRoute('system/' + section, { ...query, object: keyOf(rows[index]) }));
    }
    return select(index);
  }
  search.addEventListener('input', filter);
  search.addEventListener('keydown', e => {
    if (e.key !== 'Enter') return;
    const index = tabs.findIndex(tab => !tab.hidden);
    if (index >= 0) void choose(index);
  });
  picker.addEventListener('change', () => void choose(picker.selectedIndex));
  tabs.forEach((tab, index) => {
    tab.onclick = () => void choose(index);
    tab.onkeydown = event => {
      const visible = tabs.filter(item => !item.hidden);
      const i = visible.indexOf(tab), n = visible.length;
      const next = { ArrowRight: (i + 1) % n, ArrowDown: (i + 1) % n, ArrowLeft: (i + n - 1) % n,
        ArrowUp: (i + n - 1) % n, Home: 0, End: n - 1 }[event.key];
      if (next == null) return;
      event.preventDefault();
      visible[next].focus();
      void choose(tabs.indexOf(visible[next]));
    };
  });
  return {
    panel, start: () => choose(first, false),
    dirty(changed) {
      tabs[active].querySelector('i').hidden = !changed;
      tabs[active].querySelector('small').textContent = name(rows[active]);
      picker.options[active].textContent = (models ? rows[active].name : keyOf(rows[active])) + (changed ? ' *' : '');
    },
    lock(value) {
      locked = value;
      tabs.forEach(tab => { tab.disabled = locked; });
      filter();
    },
  };
}
