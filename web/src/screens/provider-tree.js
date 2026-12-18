import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';

const link = (kind, name) => '<a class="lk" href="#/obj/' + kind + '/global/' + esc(encodeURIComponent(name)) + '">' + esc(name) + '</a>';

// Keep each Provider expandable once. Additional parents get a link to the
// shared child. An orphan or a cycle must never disappear from the view.
export function providerTreeHtml(rows, canManage, query = '') {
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
  rows.filter(r => [r.name, r.type, r.endpoint, ...(r.consumers || [])].join(' ').toLowerCase().includes(q)).forEach(include);
  const seen = new Set();
  const render = (r, branch) => {
    const name = link('Provider', r.name);
    if (!visible.has(r.name)) return '';
    if (seen.has(r.name)) return '<li class="pt-alias">' + name + ' · ' + esc(tr(branch.has(r.name) ? '循环引用' : '共享引用')) + '</li>';
    seen.add(r.name);
    const next = new Set([...branch, r.name]);
    const nested = children.get(r.name).map(child => render(child, next)).join('');
    const missing = (r.parents || []).filter(p => !byName.has(p));
    const meta = [
      r.managed ? 'Mihomo' : '',
      r.endpoint ? '<code>' + esc(r.endpoint) + '</code>' : '',
      r.nodeCount ? esc(r.nodeCount + tr(' 个节点')) : '',
      missing.length ? '<span class="pt-error">' + esc(tr('找不到上游 ') + missing.join(', ')) + '</span>' : '',
    ].filter(Boolean).join(' · ');
    const consumers = (r.consumers || []).map(a => link('Agent', a)).join('、');
    const line = '<div class="pt-row"><div class="pt-title"><span class="pt-kind">' + esc(r.type) + '</span>' + name +
      (meta ? '<span class="pt-meta">' + meta + '</span>' : '') + '</div>' +
      (consumers ? '<span class="pt-usage">Agent · ' + consumers + '</span>' : '') +
      (r.managed && canManage ? '<button type="button" class="btn btn-secondary sm" data-pt-refresh="' + esc(r.name) + '">' + esc(tr('刷新订阅')) + '</button>' : '') + '</div>';
    if (!nested) return '<li><div class="pt-leaf">' + line + '</div></li>';
    return '<li><details open><summary>' + line + '</summary><ul>' + nested + '</ul></details></li>';
  };
  const roots = rows.filter(r => parents(r).length === 0).sort((a, b) => children.get(b.name).length - children.get(a.name).length);
  let html = roots.map(r => render(r, new Set())).join('');
  for (const r of rows) if (!seen.has(r.name)) html += render(r, new Set());
  return html ? '<ul class="pt-tree">' + html + '</ul>' : '<p class="faint">' + esc(tr(q ? '未找到匹配的 Provider' : '暂无 Provider')) + '</p>';
}

export async function mountProviderTree(el, ctx) {
  const api = ctx.api;
  el.innerHTML = '<div class="pt-tools"><b data-count></b><input type="search" class="input" aria-label="搜索 Provider" placeholder="搜索名称、类型或 Agent">' +
    '<button type="button" class="btn btn-secondary sm" data-toggle>全部折叠</button>' +
    '<button type="button" class="btn btn-primary sm" data-new hidden>接入 Mihomo</button></div>' +
    '<form data-mihomo hidden><label>上游名称<input class="input" name="name" pattern="[a-z][a-z0-9\\-]{0,38}[a-z0-9]" required placeholder="my-mihomo"></label>' +
    '<label>运行方式<select class="input" name="mode"><option value="cli">CLI · Linux</option><option value="docker">Docker</option></select></label>' +
    '<label>订阅 Secret<select class="input" required name="secretRef"></select></label><label>端口<input class="input" name="port" type="number" min="1024" max="65535" required value="17890"></label>' +
    '<p>仅监听本机。通过 HTTPS 检查后生成下游 HTTP 代理。<a class="lk" href="#/secrets">管理 Secret</a></p><button class="btn btn-primary sm">初始化并验证</button></form>' +
    '<p role="status">读取 Provider…</p><div data-pt-list></div>';
  const find = s => el.querySelector(s);
  const status = find('[role=status]'), list = find('[data-pt-list]'), form = find('form'), search = find('[type=search]');
  let rows = [], manage = false, busy = false;
  const paint = () => {
    list.innerHTML = providerTreeHtml(rows, manage, search.value);
    find('[data-toggle]').textContent = '全部折叠';
    find('[data-toggle]').disabled = !list.querySelector('details');
    find('[data-count]').textContent = rows.length + ' 个 Provider · ' + rows.reduce((n, r) => n + r.parents.length, 0) + ' 条引用';
  };
  const load = async () => {
    const res = await api.providerTree();
    if (!res.ok) { status.textContent = res.error || '读取失败'; return; }
    rows = res.data.providers; manage = res.data.canManage;
    find('[data-new]').hidden = !manage;
    status.textContent = '';
    paint();
  };
  search.addEventListener('input', paint);
  find('[data-toggle]').onclick = e => {
    const expand = !list.querySelector('details[open]');
    list.querySelectorAll('details').forEach(d => { d.open = expand; });
    e.currentTarget.textContent = expand ? '全部折叠' : '全部展开';
  };
  find('[data-new]').onclick = async () => {
    form.hidden = !form.hidden;
    if (form.hidden) return;
    const res = await api.secretsProbe();
    form.elements.secretRef.innerHTML = '<option value="">选择已保存的 Secret</option>' + (res.data?.secrets || [])
      .map(s => '<option value="secret:' + esc(s.name) + '">' + esc(s.name) + '</option>').join('');
    if (!res.ok) status.textContent = '无法读取 Secret 名称';
  };
  const ensure = async payload => {
    if (busy) return;
    busy = true;
    const lock = v => el.querySelectorAll('button, input, select').forEach(x => { x.disabled = v; });
    lock(true);
    status.textContent = '正在初始化 Mihomo 并验证代理连接…';
    try {
      const r = await api.mihomoEnsure(payload);
      if (r.ok) { form.hidden = true; search.value = ''; }
      await load();
      status.textContent = r.ok ? '已验证 ' + r.data.result.endpoint + '，订阅包含 ' + r.data.result.count + ' 个节点' : (r.error || '初始化失败');
    } finally { busy = false; lock(false); paint(); }
  };
  form.onsubmit = e => {
    e.preventDefault();
    const payload = Object.fromEntries(new FormData(form));
    payload.port = Number(payload.port);
    void ensure(payload);
  };
  list.onclick = e => {
    const button = e.target.closest('[data-pt-refresh]');
    if (button) { e.preventDefault(); void ensure({ name: button.dataset.ptRefresh }); }
  };
  await load();
}
