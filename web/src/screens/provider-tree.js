import { icon } from '../library/icons.js';
import { filterSearch } from '../render/list-filters.js';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';

const link = (kind, name) => kind === 'Agent'
  ? '<a class="lk" href="#/system/agents?object=' + encodeURIComponent('global/' + name) + '">' + esc(name) + '</a>'
  : '<a class="lk" href="#/obj/' + kind + '/global/' + esc(encodeURIComponent(name)) + '">' + esc(name) + '</a>';

// Keep each Provider expandable once. Additional parents get a link to the
// shared child. An orphan or a cycle must never disappear from the view.
export function providerTreeHtml(rows, canManage, query = '', type = '') {
  const byName = new Map(rows.map(r => [r.name, r]));
  const children = new Map(rows.map(r => [r.name, []]));
  const parents = r => (r.parents || []).filter(p => byName.has(p));
  for (const row of rows) for (const p of parents(row)) children.get(p).push(row);
  const q = query.trim().toLowerCase();
  const visible = new Set();
  function include(r) {
    if (visible.has(r.name)) return;
    visible.add(r.name);
    parents(r).forEach(p => include(byName.get(p)));
  }
  rows.filter(r => (!type || type === r.type) &&
    [r.name, r.type, r.endpoint, ...(r.parents || []), ...(r.consumers || []), ...(r.secrets || [])].join(' ').toLowerCase().includes(q)).forEach(include);
  const seen = new Set();
  const render = (r, branch) => {
    const name = link('Provider', r.name);
    if (!visible.has(r.name)) return '';
    if (seen.has(r.name)) return '<li class="pt-alias">' + name + ' · ' + esc(tr(branch.has(r.name) ? '循环引用' : '共享引用')) + '</li>';
    seen.add(r.name);
    const next = new Set([...branch, r.name]);
    const leaves = (r.secrets || []).map(name => '<li class="pt-secret"><a class="lk" href="#/secrets?name=' +
      esc(encodeURIComponent(name)) + '">' + icon('secrets') + 'Secret · ' + esc(name) + '</a></li>').join('');
    const nested = children.get(r.name).map(child => render(child, next)).join('') + leaves;
    const missing = (r.parents || []).filter(p => !byName.has(p));
    const meta = [
      r.managed ? esc(tr('订阅托管')) : '',
      r.endpoint ? '<code>' + esc(r.endpoint) + '</code>' : '',
      r.nodeCount ? esc(r.nodeCount + tr(' 个节点')) : '',
      missing.length ? '<span class="pt-error">' + esc(tr('找不到上游 ') + missing.join(', ')) + '</span>' : '',
    ].filter(Boolean).join(' · ');
    const consumers = (r.consumers || []).map(a => link('Agent', a)).join('、');
    const line = '<div class="pt-row"><div class="pt-title"><span class="pt-kind chip kind">' + esc(r.type) + '</span>' + name +
      (meta ? '<span class="pt-meta">' + meta + '</span>' : '') + '</div>' +
      (consumers ? '<span class="pt-usage">Agent · ' + consumers + '</span>' : '') +
      (r.managed && canManage ? '<button type="button" class="btn btn-secondary sm" data-pt-refresh="' + esc(r.name) + '">' + esc(tr('刷新订阅')) + '</button>' : '') + '</div>';
    if (!nested) return '<li><div class="pt-leaf">' + line + '</div></li>';
    return '<li><details open><summary>' + line + '</summary><ul>' + nested + '</ul></details></li>';
  };
  const roots = rows.filter(r => parents(r).length === 0).sort((a, b) => children.get(b.name).length - children.get(a.name).length);
  let html = roots.map(r => render(r, new Set())).join('');
  for (const r of rows) if (!seen.has(r.name)) html += render(r, new Set());
  return html ? '<ul class="pt-tree">' + html + '</ul>' : '<p class="faint">' + esc(tr(q || type ? '未找到匹配的 Provider' : '暂无 Provider')) + '</p>';
}

export async function mountProviderTree(el, ctx) {
  const api = ctx.api;
  el.innerHTML = '<div class="pt-tools"><b data-count></b>' + filterSearch({ label: tr('搜索 Provider、Agent 或 Secret') }) +
    '<select class="inp" aria-label="' + esc(tr('服务类型')) + '" data-pt-type></select>' +
    '<button type="button" class="btn btn-secondary sm" data-toggle disabled>' + esc(tr('全部折叠')) + '</button>' +
    '<a class="btn btn-secondary sm" href="#/obj/Provider">' + esc(tr('管理 Provider')) + '</a></div>' +
    '<p role="status">' + esc(tr('读取 Provider…')) + '</p><div data-pt-list></div>';
  const find = s => el.querySelector(s);
  const status = find('[role=status]'), list = find('[data-pt-list]'), search = find('[type=search]');
  const type = find('[data-pt-type]');
  let rows = [], manage = false, busy = false;
  const paint = () => {
    list.innerHTML = providerTreeHtml(rows, manage, search.value, type.value);
    find('[data-toggle]').textContent = tr('全部折叠');
    find('[data-toggle]').disabled = !list.querySelector('details');
    const visible = list.querySelectorAll('.pt-row').length;
    find('[data-count]').textContent = (visible < rows.length ? visible + ' / ' : '') + rows.length +
      tr(' 个 Provider · ') + rows.reduce((n, r) => n + (r.parents?.length || 0) + r.secrets.length, 0) + tr(' 条引用');
  };
  const load = async () => {
    const [res, credentials] = await Promise.all([
      api.providerTree().catch(() => null),
      api.request?.('v1/secrets?view=providers', { signal: ctx.signal, optional: true }).catch(() => null),
    ]);
    if (!el.isConnected || ctx.signal?.aborted) return;
    if (!res?.ok) {
      status.innerHTML = esc(res?.error || tr('读取失败')) + ' <button class="btn btn-secondary sm">' + esc(tr('重新读取')) + '</button>';
      status.querySelector('button').onclick = () => void load();
      return;
    }
    const edges = new Map();
    for (const secret of credentials?.ok ? credentials.data?.secrets || [] : []) {
      for (const parent of secret.providers || []) {
        if (!edges.has(parent)) edges.set(parent, []);
        edges.get(parent).push(secret.name);
      }
    }
    rows = (res.data.providers || []).map(row => ({ ...row, secrets: edges.get(row.name) || [] }));
    manage = res.data.canManage;
    const selected = type.value;
    type.innerHTML = '<option value="">' + esc(tr('全部类型')) + '</option>' +
      [...new Set(rows.map(row => row.type))].sort().map(value => '<option' +
        (value === selected ? ' selected' : '') + '>' + esc(value) + '</option>').join('');
    status.textContent = credentials && !credentials.ok ? tr('Secret 引用暂不可读') : '';
    paint();
  };
  search.addEventListener('input', paint);
  type.addEventListener('change', paint);
  list.addEventListener('toggle', () => {
    find('[data-toggle]').textContent = tr(list.querySelector('details[open]') ? '全部折叠' : '全部展开');
  }, true);
  find('[data-toggle]').onclick = e => {
    const expand = !list.querySelector('details[open]');
    list.querySelectorAll('details').forEach(d => { d.open = expand; });
    e.currentTarget.textContent = tr(expand ? '全部折叠' : '全部展开');
  };
  list.onclick = async e => {
    const button = e.target.closest('[data-pt-refresh]');
    if (!button) return;
    e.preventDefault();
    const name = button.dataset.ptRefresh;
    if (busy || !manage || !rows.some(row => row.name === name && row.managed)) return;
    busy = true;
    button.disabled = true;
    status.textContent = tr('正在刷新订阅…');
    try {
      const result = await api.refreshProviderSubscription(name);
      if (ctx.signal?.aborted || !el.isConnected) return;
      if (!result?.ok) status.textContent = result?.error || tr('刷新失败');
      else await load();
    } catch { status.textContent = tr('刷新失败'); }
    finally { busy = false; button.disabled = false; }
  };
  await load();
}
