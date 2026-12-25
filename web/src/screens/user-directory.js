import { filterBar, filterSearch, filterSelect } from '../render/list-filters.js';
import { esc } from '../core/format.js';
import { t } from '../core/i18n.js';
import { objRoute } from '../render/chips.js';
import { dumpYaml } from '../render/md.js';
import { accountPattern, button, cell, configPath, dateText, fail, feedback, field, formAction, link,
  message, panel, renderReadError, select, state, table, tx } from './user-ui.js';

const dirPath = configPath + '/directory';
const bindPath = (kind, name) => configPath + '/bindings/' + kind + '/' + encodeURIComponent(name);
const routes = {
  User: ['user/directory', '用户', '账号'],
  Group: ['user/groups', '用户组', '组名称'],
  Role: ['user/roles', '角色', '角色名称'],
};
const sources = { ldap: 'LDAP', sso: 'SSO', local: '本地', token: '内置 Token', idp: '外部认证' };
const sourceText = (row) => sources[row.source] || t('来源未登记');
const sorted = (rows) => rows.slice().sort((a, b) => a.name.localeCompare(b.name));
const refName = (kind, ref) => {
  const name = String(ref).replace(new RegExp('^' + kind.toLowerCase() + '/'), '');
  return kind === 'Role' && name.replace(/^global\//, '') === 'admin' ? 'global/admin' : name.replace(/^global\//, '');
};
const names = (kind, refs) => [...new Set((refs || []).map((ref) => refName(kind, ref)))];
const detailPath = (kind, name) => routes[kind][0] + '/' + encodeURIComponent(name);
const namedLink = (kind, name, label = name) => '<a class="user-name-link" href="#/' + esc(detailPath(kind, name)) + '">' + esc(label) + '</a>';

function referenceList(kind, refs, rows) {
  return refs.length ? '<ul class="user-ref-list">' + refs.map((name) => '<li>' +
    (rows.some((row) => row.name === name) ? namedLink(kind, name) : esc(name)) + '</li>').join('') + '</ul>' :
    '<p class="user-muted">' + tx('无') + '</p>';
}

function inheritedRoles(user, groups) {
  const memberships = names('Group', user.groups);
  return groups.filter((g) => !g.directory && memberships.includes(g.name)).flatMap((g) =>
    names('Role', g.roles).map((role) => ({ role, group: g.name })));
}

export async function renderDirectory(el, ctx, config, kind, selected = '') {
  const canEdit = Boolean(config.canConfigure);
  let directory;
  let receipt = '';
  async function load() {
    const reply = await ctx.api.request(dirPath, { signal: ctx.signal });
    if (!el.isConnected) return false;
    if (!reply.ok) {
      renderReadError(el, reply, async () => { if (await load()) paint(); });
      return false;
    }
    directory = { users: sorted(reply.data.users), groups: sorted(reply.data.groups), roles: sorted(reply.data.roles) };
    return true;
  }
  function paint() {
    const { users, groups, roles } = directory;
    const rows = kind === 'User' ? users : kind === 'Group' ? groups : roles;
    const row = rows.find((item) => item.name === selected);
    const refreshed = async (result) => {
      receipt = syncReceipt(result);
      if (await load()) paint();
    };
    el.innerHTML = '<div class="user-directory-nav"><nav aria-label="' + tx('目录分类') + '">' +
      Object.entries(routes).map(([key, [path, label]]) => '<a href="#/' + path + '"' +
        (key === kind ? ' aria-current="page"' : '') + '>' + tx(label) + '<span>' +
        ({ User: users, Group: groups, Role: roles })[key].length + '</span></a>').join('') +
      '</nav>' + (!canEdit ? '<span class="user-access-status">' + tx('只读') + '</span>' : '') + '</div>' +
      '<div data-directory-body></div>';
    const body = el.querySelector('[data-directory-body]');
    if (selected) {
      if (!row) {
        body.innerHTML = state('找不到该条目') + link(routes[kind][0], '返回列表');
        return;
      }
      renderDetail(body, ctx, config, kind, row, directory, async (result) => {
        receipt = typeof result === 'string' ? '<p class="user-feedback" role="status">' + tx(result) + '</p>' : syncReceipt(result);
        if (await load()) paint();
      }, receipt);
      return;
    }
    const create = canEdit && kind !== 'Role';
    body.innerHTML = '<section class="user-access-panel user-directory-list"><div class="user-directory-tools">' +
      filterBar({ className: 'user-directory-filters' },
        kind !== 'Role' ? filterSelect({ label: t('来源'), name: 'source', all: t('全部来源'),
          options: [...new Set(rows.map(item => item.source || 'unknown'))].map(source => [source, sources[source] || t('来源未登记')]) }) : '',
        filterSearch({ label: t(kind === 'User' ? '搜索账号或姓名' : '搜索名称') })) +
      (create ? '<a class="btn btn-primary" href="#/' + routes[kind][0] + '/actions/new">' + tx(kind === 'User' ? '创建内置用户' : '创建本地组') + '</a>' : '') +
      '</div><div data-directory-results></div><footer data-directory-pages class="user-directory-pages"></footer></section>' +
      (canEdit && kind === 'User' && config.ldapOps?.some((op) => ['user-get', 'group-get', 'user-search'].includes(op))
        ? ldapPanel(config, receipt) : '') +
      (canEdit && kind === 'Group' ? groupSyncPanel(config, receipt) : '');
    renderList(body, kind, rows, users, groups);
    wireLdap(body, ctx, refreshed);
    formAction(body.querySelector('[data-group-sync]'), async () => {
      const reply = await ctx.api.request(dirPath + '/groups/sync', { method: 'POST', timeout: 120000 });
      if (reply.ok && body.isConnected) await refreshed(reply.data);
      return reply;
    });
  }
  if (ctx.pattern?.endsWith('/actions/new')) {
    if (canEdit) renderCreate(el, ctx, kind, config.portal);
    else el.innerHTML = state('需要用户管理权限');
  } else if (await load()) paint();
}

function renderList(el, kind, rows, users, groups) {
  const search = el.querySelector('[name=q]');
  const source = el.querySelector('[name=source]');
  const results = el.querySelector('[data-directory-results]');
  const footer = el.querySelector('[data-directory-pages]');
  const pageSize = 20;
  let page = 0;
  const groupCount = new Map();
  for (const user of users) for (const group of names('Group', user.groups)) groupCount.set(group, (groupCount.get(group) || 0) + 1);
  const userRoles = new Map();
  for (const user of users) {
    const effective = new Set([...names('Role', user.roles), ...inheritedRoles(user, groups).map(({ role }) => role)]);
    for (const role of effective) userRoles.set(role, (userRoles.get(role) || 0) + 1);
  }
  const labels = {
    User: ['账号', '来源', '所属组', '直接角色', '最近登录'],
    Group: ['组名称', '来源', '成员', '直接角色'],
    Role: ['角色名称', '授权范围', '涉及用户'],
  }[kind];
  function draw() {
    const q = search.value.trim().toLowerCase();
    const matches = rows.filter((row) => (!source?.value || (row.source || 'unknown') === source.value) &&
      [row.name, row.display, row.connector].some((value) => value?.toLowerCase().includes(q)));
    const visible = matches.slice(page * pageSize, (page + 1) * pageSize);
    results.innerHTML = visible.length ? table(labels, visible.map((row) => {
      const directoryGroup = kind === 'Group' && row.directory;
      const title = '<div>' + namedLink(kind, row.name, directoryGroup ? row.display || row.name : row.name) +
        (!directoryGroup && row.display && row.display !== row.name ? '<small>' + esc(row.display) + '</small>' : '') + '</div>';
      const columns = kind === 'User' ? [
        '<span class="user-access-status">' + esc(sourceText(row)) + '</span>' +
          (row.connector ? '<small>' + esc(row.connector) + '</small>' : ''),
        String(names('Group', row.groups).length), String(names('Role', row.roles).length), esc(dateText(row.lastSeen)),
      ] : kind === 'Group' ? [
          esc(sourceText(row)) + (row.missing ? '<small>' + tx('目录已移除') + '</small>' : ''),
          String(row.directory ? (row.members || []).length : (groupCount.get(row.name) || 0)),
          String(names('Role', row.roles).length),
        ]
        : [esc([...new Set(row.permissions.map((p) => p.scope === '*' ? t('所有范围') : p.scope))].join(' · ') || '—'),
          String(userRoles.get(row.name) || 0)];
      return '<tr>' + cell(labels[0], title) + columns.map((html, i) => cell(labels[i + 1], html)).join('') + '</tr>';
    })) : state('没有找到条目', matches.length || !rows.length ? '' : t('试试其他关键词或来源条件。'));
    footer.innerHTML = '<span role="status">' + (matches.length ? (page * pageSize + 1) + '–' +
      (page * pageSize + visible.length) + ' / ' + matches.length : '0') + '</span>' +
      (matches.length > pageSize ? '<div class="user-actions"><button type="button" class="btn btn-secondary" data-page="-1"' +
        (page ? '' : ' disabled') + '>' + tx('上一页') + '</button><button type="button" class="btn btn-secondary" data-page="1"' +
        ((page + 1) * pageSize < matches.length ? '' : ' disabled') + '>' + tx('下一页') + '</button></div>' : '');
  }
  search.addEventListener('input', () => { page = 0; draw(); });
  source?.addEventListener('change', () => { page = 0; draw(); });
  footer.addEventListener('click', (event) => {
    const button = event.target.closest('[data-page]');
    if (!button) return;
    page += Number(button.dataset.page);
    draw();
    (footer.querySelector('[data-page="' + button.dataset.page + '"]:enabled') || footer.querySelector('button:enabled'))?.focus();
  });
  draw();
}

function renderCreate(el, ctx, kind, portal) {
  const isUser = kind === 'User';
  const title = isUser ? '创建内置用户' : '创建本地组';
  el.innerHTML = '<div class="user-actions">' + link(routes[kind][0], '返回列表') + '</div>' +
    panel(title, isUser ? t(portal?.type && portal.type !== 'builtin' ?
      '创建本地账号以分配权限。当前实例的内置 Token 登录需通过身份来源启用。' :
      '创建后可为账号分配权限，并在个人凭据页签发 Token。') :
      t('创建后可添加成员并绑定角色。'), '<form class="user-form" data-user-create>' +
      field(isUser ? '账号' : '组名称', 'name', { required: true, hint: '使用字母、数字、点、下划线或短横线。' }) +
      (isUser ? field('显示姓名', 'display') : '') +
      '<div class="user-actions">' + button(title) + '</div>' + feedback() + '</form>');
  formAction(el.querySelector('[data-user-create]'), async (values) => {
    const name = values.get('name').trim();
    if (!accountPattern.test(name)) return fail('名称格式无效');
    const spec = isUser ? { display: values.get('display').trim() || name, roles: [], groups: [],
      auth: { mode: 'token', tokenRefs: ['secret:user-system/token/' + name] } } : { roles: [] };
    const reply = await ctx.api.apply({
      kind, scope: 'global', name, resourceVersion: 0,
      content: dumpYaml({ apiVersion: 'core/v1', kind, metadata: { scope: 'global', name }, spec }),
      fieldManager: 'console:user-system',
    });
    if (reply.ok && el.isConnected) location.hash = '#/' + detailPath(kind, name);
    return reply;
  });
}

function renderDetail(el, ctx, config, kind, row, data, refresh, receipt) {
  const { users, groups, roles } = data;
  const isUser = kind === 'User';
  const isRole = kind === 'Role';
  const object = row.object || (!isRole ? row.name : '');
  const heading = '<div class="user-detail-heading"><div><h2>' + esc(row.display || row.name) + '</h2>' +
    (row.display && row.display !== row.name ? '<p>' + esc(row.name) + '</p>' : '') + '</div><div class="user-actions">' +
    link(routes[kind][0], '返回列表') + (object ? link(objRoute(kind, 'global', object), '查看对象') : '') + '</div></div>';
  const roleRefs = names('Role', row.roles);
  const groupRefs = names('Group', row.groups);
  const via = isUser ? inheritedRoles(row, groups) : [];
  const members = kind === 'Group' && !row.directory ? users.filter((user) => names('Group', user.groups).includes(row.name)) : [];
  const roleUsers = isRole ? users.filter((user) => names('Role', user.roles).includes(row.name)) : [];
  const roleGroups = isRole ? groups.filter((g) => names('Role', g.roles).includes(row.name)) : [];
  const roleVia = isRole ? users.filter((user) => inheritedRoles(user, groups).some(({ role }) => role === row.name)) : [];
  const ldapAdmin = isRole && row.name === 'global/admin' && config.portal?.type === 'ldap';
  const summary = isUser ? panel('账号资料', '', '<dl class="user-facts">' +
    '<div><dt>' + tx('来源') + '</dt><dd>' + esc(sourceText(row)) + '</dd></div>' +
    (row.connector ? '<div><dt>ConnectOps</dt><dd>' + esc(row.connector) + '</dd></div>' : '') +
    '<div><dt>' + tx('最近登录') + '</dt><dd>' + esc(dateText(row.lastSeen)) + '</dd></div></dl>' +
    (config.canConfigure && row.source === 'token' ? '<div class="user-actions">' +
      link('user/credentials/' + encodeURIComponent(row.name), '管理账号 Token') + '</div>' : '') +
    (config.canConfigure && row.directory && row.connector === config.portal?.connector && config.ldapOps?.includes('user-get') ?
      '<form class="user-form" data-directory-sync>' + '<div class="user-actions">' + button('重新同步此账号', false) +
      '</div>' + feedback() + '</form>' : '')) :
    isRole ? panel('角色权限', '', row.permissions.length ? table(['范围', '允许动作'], row.permissions.map((p) =>
      '<tr>' + cell('范围', esc(p.scope === '*' ? t('所有范围') : p.scope)) +
      cell('允许动作', esc(p.actions.map((action) => action === '*' ? t('全部动作') : action).join(' · '))) + '</tr>')) :
      state('暂无权限条目')) : panel('组成员', '', '<div data-group-members-list>' +
      (row.directory ? '<p>' + esc(sourceText(row)) + ' · ' + tx(row.missing ? '目录已移除' : '成员由身份源同步') + '</p>' +
        referenceList('User', row.members || [], []) : referenceList('User', members.map((u) => u.name), users)) + '</div>' +
      (config.canConfigure && !row.directory ? membershipForm(users, members) : ''));
  el.innerHTML = heading + '<div class="user-detail-grid">' + summary +
    (isRole ? panel('角色绑定', '', '<div class="user-detail-list"><h3>' + tx('直接授权的用户') + '</h3>' +
      referenceList('User', roleUsers.map((u) => u.name), users) + '<h3>' + tx('绑定到的组') + '</h3>' +
      referenceList('Group', roleGroups.map((g) => g.name), groups) + '<h3>' + tx('通过组获得角色的用户') + '</h3>' +
      referenceList('User', roleVia.map((u) => u.name), users) +
      (ldapAdmin ? '<h3>' + tx('LDAP 登录授权') + '</h3><p class="user-muted">' +
        (config.ldapAdminGroup ? esc(config.ldapAdminGroup) + ' · ' : '') +
        tx('LDAP 管理员组成员登录时也可获得此角色。') + '</p>' : '') + '</div>') :
      panel('组与角色', '', '<div class="user-detail-list"><h3>' + tx('直接角色') + '</h3>' +
        referenceList('Role', roleRefs, roles) + (isUser ? '<h3>' + tx('所属组') + '</h3>' +
          referenceList('Group', groupRefs, groups) + '<h3>' + tx('由组继承的角色') + '</h3>' +
          (via.length ? '<ul class="user-ref-list">' + via.map(({ role, group }) =>
            '<li>' + (roles.some((r) => r.name === role) ? namedLink('Role', role) : esc(role)) +
            '<span class="user-muted"> · </span>' + namedLink('Group', group) + '</li>').join('') + '</ul>'
            : '<p class="user-muted">' + tx('无') + '</p>') : '') + '</div>' +
        (config.canConfigure && !row.unreadable ? '<details class="user-detail-editor"><summary>' + tx('编辑绑定') +
          '</summary><div data-user-binding></div></details>' : ''))) + '</div>' + receipt;
  if (config.canConfigure && !isRole) {
    if (row.unreadable) el.insertAdjacentHTML('beforeend', state('对象资料无法读取'));
    const editor = el.querySelector('.user-detail-editor');
    editor?.addEventListener('toggle', () => {
      if (editor.open && !editor.dataset.loaded) {
        editor.dataset.loaded = 'true';
        void bindEditor(editor.querySelector('[data-user-binding]'), ctx, kind, row.name, data, refresh);
      }
    });
    wireMembership(el, ctx, row, members);
    wireLdap(el, ctx, refresh, row.name);
  }
}

function choices(name, kind, rows, refs) {
  const selected = new Set(names(kind, refs));
  const available = rows.map((row) => '<label><input type="checkbox" name="' + name + '" value="' + esc(row.name) + '"' +
    (selected.has(row.name) ? ' checked' : '') + '><span>' + esc(row.name) + '</span></label>');
  const missing = [...selected].filter((value) => !rows.some((row) => row.name === value));
  return '<fieldset class="user-choice"><legend>' + tx(name === 'roles' ? '直接角色' : '所属组') +
    '</legend>' + (available.length ? '<div>' + available.join('') + '</div>' : '<p>' + tx('暂无可选值') + '</p>') +
    (missing.length ? '<p>' + tx('已有引用会保留') + ' · ' + esc(missing.join('、')) + '</p>' : '') + '</fieldset>';
}

function updatedRefs(values, kind, refs, rows) {
  const available = new Set(rows.map((row) => row.name));
  const selected = new Set(values);
  const keep = (refs || []).filter((ref) => !available.has(refName(kind, ref)) || selected.has(refName(kind, ref)));
  const retained = new Set(names(kind, keep));
  for (const value of selected) {
    if (!retained.has(value)) keep.push(kind.toLowerCase() + '/global/' + value.replace(/^global\//, ''));
  }
  return keep;
}

async function bindEditor(el, ctx, kind, name, directory, refresh) {
  const path = bindPath(kind, name);
  el.innerHTML = state('正在读取绑定');
  const reply = await ctx.api.request(path, { signal: ctx.signal });
  if (!el.isConnected) return;
  if (!reply.ok) {
    renderReadError(el, reply, () => bindEditor(el, ctx, kind, name, directory, refresh));
    return;
  }
  const current = reply.data;
  el.innerHTML = '<form class="user-form">' + choices('roles', 'Role', directory.roles, current.roles) +
    (kind === 'User' ? choices('groups', 'Group', directory.groups.filter((g) => !g.directory), current.groups) : '') +
    '<div class="user-actions">' + button('保存绑定') + '</div>' + feedback() + '</form>';
  formAction(el.querySelector('form'), async (values, form) => {
    const body = { rv: current.rv, roles: updatedRefs(values.getAll('roles'), 'Role', current.roles, directory.roles) };
    if (kind === 'User') body.groups = updatedRefs(values.getAll('groups'), 'Group', current.groups, directory.groups.filter((g) => !g.directory));
    const saved = await ctx.api.request(path, { method: 'PUT', body });
    if (saved.ok && el.isConnected) await refresh('绑定已保存');
    if (saved.status === 409) {
      form.querySelector('[data-user-reload-binding]')?.remove();
      form.insertAdjacentHTML('beforeend', '<button class="btn btn-secondary" type="button" data-user-reload-binding>' + tx('重新读取绑定') + '</button>');
      form.querySelector('[data-user-reload-binding]').addEventListener('click', () => bindEditor(el, ctx, kind, name, directory, refresh));
    }
    return saved;
  });
}

function membershipForm(users, members) {
  return users.length ? '<details class="user-detail-editor"><summary>' + tx('管理组成员') + '</summary>' +
    '<form class="user-form" data-user-members>' + select('账号', 'user', users.map((u) => [u.name, u.name])) +
    '<div class="user-actions">' + button(members.some((u) => u.name === users[0].name) ? '移除成员' : '添加成员') +
    '</div>' + feedback() + '</form></details>' : '';
}

function wireMembership(el, ctx, row, members) {
  const form = el.querySelector('[data-user-members]');
  if (!form) return;
  const memberNames = new Set(members.map((user) => user.name));
  const update = () => { form.querySelector('button').textContent = t(memberNames.has(form.elements.user.value) ? '移除成员' : '添加成员'); };
  form.elements.user.addEventListener('change', update);
  formAction(form, async (values) => {
    const name = values.get('user');
    const path = bindPath('User', name);
    const current = await ctx.api.request(path);
    if (!current.ok) return current;
    const groups = current.data.groups || [];
    const exists = names('Group', groups).includes(row.name);
    const remove = memberNames.has(name);
    if (remove !== exists) {
      if (exists) memberNames.add(name);
      else memberNames.delete(name);
      update();
      return fail('成员关系已更新，请核对操作后重试');
    }
    const next = remove ? groups.filter((ref) => refName('Group', ref) !== row.name) : [...groups, 'group/global/' + row.name];
    const reply = await ctx.api.request(path, { method: 'PUT', body: { rv: current.data.rv, roles: current.data.roles || [], groups: next } });
    if (reply.ok) {
      if (remove) memberNames.delete(name);
      else memberNames.add(name);
      const list = el.querySelector('[data-group-members-list]');
      if (list) list.innerHTML = referenceList('User', [...memberNames].sort(), [...memberNames].map((name) => ({ name })));
      update();
      message(form, t(remove ? '成员已移除' : '成员已添加'));
    }
    return reply;
  });
}

const syncIssues = {
  invalid_name: 'UID 无法用于本地账号', missing_identity: '目录未返回唯一身份标识',
  reserved_name: '账号名由系统保留', ambiguous_identity: '目录返回了重复的账号或身份',
  identity_has_other_name: '目录身份已绑定到另一账号', name_conflict: '同名本地账号已保留',
  invalid_user: '本地用户对象无效', group_name_conflict: '已有同名组', apply_failed: '写入失败或对象已更新',
};

function syncReceipt(result) {
  const skipped = result.skipped || [];
  const counts = [['新增', result.created], ['更新', result.updated], ['未变更', result.unchanged], ['跳过', skipped.length]];
  return '<div class="user-receipt" data-sync-receipt role="status">' + counts.map(([label, count]) =>
    '<span>' + tx(label) + ' <strong>' + esc(count ?? 0) + '</strong></span>').join('') +
    (skipped.length ? '<details><summary>' + tx('查看跳过的条目') + '</summary><ul>' +
      skipped.map((issue) => '<li>' + (issue.user || issue.group ? esc(issue.user || issue.group) + ' · ' : '') +
        tx(syncIssues[issue.reason] || '同步失败') + '</li>').join('') + '</ul></details>' : '') + '</div>';
}

function groupSyncPanel(config, receipt) {
  const type = config.portal?.type;
  if (type !== 'ldap' && type !== 'sso') return '';
  const ready = type === 'ldap' ? config.ldapGroupSync : config.ssoGroupSync;
  const title = type === 'ldap' ? '同步 LDAP 组' : '同步 SSO 组';
  return panel('目录同步', '', (ready ? '<form data-group-sync class="user-form"><div class="user-actions">' +
    button(title) + '</div>' + feedback() + '</form>' :
    state(type === 'ldap' ? 'LDAP 目录未接入' : '请在 Scheme 的 runtime.userSystem.ssoGroupTokenRef 配置 Authentik API Token Secret 引用。')) +
    receipt);
}

function ldapPanel(config, receipt) {
  const ops = config.ldapOps || [];
  const choices = [['users', t('用户'), 'user-get'], ['groups', t('用户组'), 'group-get']]
    .filter(([, , op]) => ops.includes(op));
  return panel('LDAP 目录', config.portal.connector,
    (ops.includes('user-search') ? '<form data-directory-sync class="user-form"><div class="user-actions">' +
      button('同步 LDAP 用户') + '</div>' + feedback() + '</form>' : '') + receipt +
    (choices.length ? '<form class="user-form user-lookup-form" data-ldap-lookup><div class="user-form-grid">' +
      select('查询范围', 'kind', choices) + field('名称', 'name', { required: true }) + '</div><div class="user-actions">' +
      button('查询目录', false) + '</div>' + feedback() + '<div data-ldap-result></div></form>' : ''),
    'user-ldap-panel');
}

function wireLdap(el, ctx, onSync, name = '') {
  formAction(el.querySelector('[data-directory-sync]'), async () => {
    const reply = await ctx.api.request(dirPath + '/sync' + (name ? '/' + encodeURIComponent(name) : ''),
      { method: 'POST', timeout: 120000 });
    if (reply.ok && el.isConnected) await onSync(reply.data);
    return reply;
  });
  formAction(el.querySelector('[data-ldap-lookup]'), async (values, form) => {
    const result = form.querySelector('[data-ldap-result]');
    result.innerHTML = '';
    const name = values.get('name').trim();
    if (!accountPattern.test(name)) return fail('目录名称格式无效');
    const reply = await ctx.api.request(dirPath + '/' + values.get('kind') + '/' + encodeURIComponent(name));
    if (reply.ok) {
      const entries = reply.data.entries || [];
      result.innerHTML = entries.length ? entries.map((entry) => '<dl class="user-facts user-lookup-result">' +
        [['账号或组名', entry.uid || entry.cn], ['姓名', entry.displayname], ['邮箱', entry.mail],
          ['成员', entry.memberuid || entry.member]].filter(([, value]) => value?.length).map(([label, value]) =>
          '<div><dt>' + tx(label) + '</dt><dd>' + esc(value.join('、')) + '</dd></div>').join('') + '</dl>').join('') :
        state('目录没有匹配结果');
    }
    return reply;
  });
}
