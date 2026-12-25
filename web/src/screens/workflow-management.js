import { editDisplay } from './workflow-display.js';
import { wireWorkflowBindings, workflowBindingsHtml } from './workflow-bindings.js';
import { chatFaces } from '../core/core-faces.js';
import { esc, trunc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { editEntryHtml, wireChatEditEntry } from './settings-scheme-view.js';
import { listRoute } from '../core/paged-list.js';
import { chip, emptyBox, objRoute } from '../render/chips.js';
import { dumpYaml, loadYaml, rawDisclosure, splitFrontmatter, yamlLayeredHtml } from '../render/md.js';
import { bindDesignPreview, designPreviewHtml } from './design-preview.js';
import { confirmModal, toast } from './modal.js';
import { wfApplyPayloadOf, wfDeleteGuardOf } from './workflow-manage.js';
import { workspaceHeading } from './workspace-heading.js';

const route = 'workflow-design';
const detailRoute = ({ scope, name }) => route + '/' + [scope, name].map(encodeURIComponent).join('/');
const runRoute = (row) => 'wf/' + encodeURIComponent(row.name);
function link(to, label, primary = false) {
  return '<a class="btn ' + (primary ? 'btn-secondary' : 'btn-chip') + ' sm" href="#/' + esc(to) + '">' + esc(tr(label)) + '</a>';
}

export function workflowManagementRows(data) {
  return (data?.workflows || []).flatMap((workflow) => {
    const { name, title, specSource, objects, primaryScope, spec, undeletable } = workflow;
    if (!name) return [];
    if (!objects?.length) return specSource === 'builtin'
      ? [{ name, title, description:workflow.description, displayRevision:workflow.displayRevision, scope: primaryScope || 'global', enabled: spec?.enabled !== false, phases: workflow.phases, spec, stored: false, undeletable }]
      : [];
    return objects.map((object) => {
      const primary = object.scope === primaryScope;
      return { ...object, name, title: object.title || (primary ? title : name), enabled: object.enabled !== false,
        spec: primary ? spec : null, stored: true, undeletable };
    });
  });
}

function description(row, doc) {
  const isSummary = (s) => typeof s === 'string' && s.trim() &&
    !/^(?:入口(?:声明|见对象)?|entryPoints|entryEvents|apiVersion|kind|spec)\s*(?:[:：]|spec\.)/i.test(s.trim().replace(/[`*_]/g, ''));
  if (row.description != null) return row.description;
  const declared = [row.spec?.description, row.spec?.summary, row.spec?.purpose].find(isSummary);
  if (declared) return declared;
  const { fm, body } = splitFrontmatter(doc?.content);
  const meta = loadYaml(fm) || {};
  const intro = [meta.description, meta.summary, meta.digest].find(isSummary) ||
    body.split(/\n\s*\n/).find((block) => /^[\p{L}\p{N}]/u.test(block.trim()) && isSummary(block));
  if (typeof intro === 'string' && intro.trim()) return trunc(intro.replace(/\[([^\]]+)\]\([^)]+\)/g, '$1').replace(/[`*_]/g, '').replace(/\s+/g, ' ').trim(), 165);
  return row.phases?.length ? tr('阶段') + ' · ' + row.phases.slice(0, 4).map((phase) => phase?.title || phase?.name || phase).join(' → ') : '';
}

function stateChip(row) {
  return chip(row.enabled ? tr('已启用') : tr('已停用'), row.enabled ? 'ok' : 'mute', true);
}

function actions(row, from, index) {
  const display = '<button type="button" class="btn btn-chip sm" data-wfm-action="display" data-wfm-index="' + index + '">' +
    esc(tr('编辑名称和介绍')) + '</button>';
  if (!row.stored) {
    // 内置声明未落对象库时仍保留 Scheme 编辑入口（只读的是文档/代码，Scheme 可编辑设置动态性）。
    return display + editEntryHtml({ kind: 'Workflow', scope: row.scope, name: row.name }, '编辑', false);
  }
  const canDelete = wfDeleteGuardOf(row).deletable;
  const versions = row.undeletable && row.scope === 'global' ? link('builtins?ref=' + encodeURIComponent('Workflow/global/' + row.name), '版本与还原') : '';
  return display + versions + editEntryHtml({ kind: 'Workflow', scope: row.scope, name: row.name }, '编辑', false) +
    '<button type="button" class="btn btn-chip sm" data-wfm-action="toggle" data-wfm-index="' + index + '">' +
    esc(tr(row.enabled ? '停用' : '启用')) + '</button>' +
    (canDelete ? '<button type="button" class="btn btn-danger sm workspace-delete" data-wfm-action="delete" data-wfm-index="' +
      index + '">' + esc(tr('删除')) + '</button>' : '');
}

function rowHtml(row, index) {
  return '<li class="workspace-list-row" data-wfm-row><div class="workspace-list-copy"><div class="workspace-row-line">' +
    '<a class="workspace-row-title" href="#/' + esc(detailRoute(row)) + '">' + esc(row.title || row.name) + '</a>' +
    stateChip(row) + '</div><p data-wfm-summary>' + esc(description(row, row.doc)) + '</p><div class="small faint">' +
    esc(row.scope === 'global' ? tr('全局') : row.scope) + (row.stored ? '' : ' · ' + esc(tr('内置'))) + '</div></div>' +
    '<div class="workspace-row-actions">' + actions(row, route, index) + '</div></li>';
}

async function confirmDelete(row) {
  const fullName = row.scope + '/' + row.name;
  const pending = confirmModal({
    title: tr('删除 Workflow'), confirmText: tr('删除'), danger: true, initialFocus: '[data-wfm-delete-name]',
    body: '<p>' + esc(tr('将永久删除此 Workflow。请输入对象名确认。')) + '</p><label class="settings-field"><code>' +
      esc(fullName) + '</code><input class="inp" data-wfm-delete-name autocomplete="off"></label>',
  });
  const input = document.querySelector('[data-wfm-delete-name]');
  const ok = input?.closest('[data-cc-modal]')?.querySelector('[data-cc-modal-ok]');
  const matchesName = () => {
    const typed = input?.value.trim();
    return typed === row.name || typed === fullName;
  };
  if (ok) {
    ok.disabled = true;
    input.addEventListener('input', () => { ok.disabled = !matchesName(); });
  }
  return (await pending) && matchesName();
}

async function mutate(ctx, row, action) {
  const deleting = action === 'delete';
  const target = !row.enabled;
  const label = tr(target ? '启用' : '停用');
  const approved = deleting ? await confirmDelete(row) : await confirmModal({
    title: label + ' Workflow', confirmText: label,
    body: '<p><b>' + esc(row.title || row.name) + '</b></p><p>' +
      esc(tr(target ? '启用后可接收新触发。' : '停用后暂停接收新触发，在途运行继续。')) + '</p>',
  });
  if (!approved || ctx.signal?.aborted) return false;
  const object = await ctx.api.object('Workflow', row.scope, row.name);
  if (!object?.ok) throw new Error(object?.error || tr('暂时无法读取对象版本'));
  if (row.resourceVersion > 0 && Number(object.data.resourceVersion) !== Number(row.resourceVersion)) {
    throw new Error(tr('对象版本已变化，请刷新后再试'));
  }
  const options = { fieldManager: 'console:workflow-management', reasonRef: 'workflow-management:' + action };
  let result;
  if (deleting) {
    result = await ctx.api.deleteObject('Workflow', row.scope, row.name, object.data.resourceVersion, options);
  } else {
    const declaration = loadYaml(object.data.content);
    if (!declaration?.spec) throw new Error(tr('Scheme 无法读取'));
    declaration.spec.enabled = target;
    result = await ctx.api.apply({ ...wfApplyPayloadOf({ ...row, resourceVersion: object.data.resourceVersion }, row.name, dumpYaml(declaration)), ...options });
  }
  if (!result?.ok) throw new Error(result?.error || tr('操作失败'));
  toast(deleting ? tr('Workflow 已删除') : tr(target ? 'Workflow 已启用' : 'Workflow 已停用'), 'accent');
  return { deleted: deleting, enabled: target, resourceVersion: result.data?.rv };
}

function bindActions(host, ctx, rows, updated) {
  let busy = false;
  host.querySelectorAll('[data-wfm-action]').forEach((button) => button.addEventListener('click', async () => {
    if (busy) return;
    const row = rows[Number(button.dataset.wfmIndex)];
    if (button.dataset.wfmAction === 'display') {
      await editDisplay(ctx, row, 'wf', change => updated(row, change));
      return;
    }
    busy = true;
    button.disabled = true;
    try {
      const change = await mutate(ctx, row, button.dataset.wfmAction);
      if (change && host.isConnected && !ctx.signal?.aborted) updated(row, change);
    } catch (error) {
      toast(esc(error.message || tr('操作失败')), 'error');
    } finally {
      busy = false;
      if (button.isConnected) {
        button.disabled = false;
        if (!ctx.signal?.aborted && document.activeElement === document.body) button.focus({ preventScroll: true });
      }
    }
  }));
}

function retry(host, title, again) {
  host.innerHTML = emptyBox(tr(title), '', '<button type="button" class="btn btn-chip sm" data-wfm-retry>' + esc(tr('重试')) + '</button>');
  host.querySelector('[data-wfm-retry]').addEventListener('click', again);
}

// Section membership comes from an exact scope/name/revision on the server.
// Keep the original row indices for actions, even when scopes share a name.
function designDirectory(sections, rows) {
  const scopes = new Map();
  const members = new Map();
  for (const section of sections) {
    const scope = section.system_group || 'global';
    if (!scopes.has(scope)) scopes.set(scope, []);
    const key = scope + '/' + section.key;
    const indices = [];
    scopes.get(scope).push({ ...section, key, indices });
    members.set(key, indices);
  }
  const other = [];
  rows.forEach((row, index) => (members.get(row.designKey) || other).push(index));
  const sectionHtml = ({ key, indices, title, description }) => {
    const enabled = indices.filter(i => rows[i].enabled).length;
    const status = !indices.length ? tr('未配置') : enabled ? tr('已启用') + ' ' + enabled + ' / ' + indices.length
      : tr('已停用') + ' · ' + indices.length;
    const copy = '<strong>' + esc(title) + '</strong>' +
      (description ? '<span class="small faint">' + esc(description) + '</span>' : '') +
      chip(status, enabled ? 'ok' : 'mute', true);
    if (!indices.length) return '<div class="wfm-duty wfm-empty">' + copy + '</div>';
    return '<details class="wfm-duty" data-wfm-key="' + esc(key) + '"><summary>' + copy +
      '</summary><ul class="workspace-list" data-wfm-members="' + indices.join(',') + '"></ul></details>';
  };
  let html = '';
  for (const [scope, duties] of scopes) {
    html += '<section class="workspace-surface wfm-catalogue"><div class="workspace-section-heading"><h2>' +
      (scope === 'global' ? esc(tr('全局')) : esc(scope) + ' <span class="small faint">' + esc(tr('系统组')) + '</span>') +
      '</h2></div>' + duties.map(sectionHtml).join('') + '</section>';
  }
  if (other.length) html += '<section class="workspace-surface wfm-catalogue">' + sectionHtml({
    key: 'other', title: tr('其他定义'), description: tr('工具、未归类和版本待核对的工作流'), indices: other,
  }) + '</section>';
  return html;
}

async function renderList(host, ctx) {
  const response = await ctx.api.workflows().catch(() => null);
  if (!host.isConnected || ctx.signal?.aborted) return;
  const rows = workflowManagementRows(response?.data);
  if (!response?.ok || (response.data?.refreshing && !rows.length)) {
    retry(host, 'Workflow 列表暂不可读', () => renderList(host, ctx));
    return;
  }
  const sections = response.data?.designSections;
  if (sections?.length) {
    const drawDirectory = () => {
      const expanded = new Set([...host.querySelectorAll('details[data-wfm-key][open]')].map(el => el.dataset.wfmKey));
      host.innerHTML = designDirectory(sections, rows);
      for (const details of host.querySelectorAll('details[data-wfm-key]')) {
        const list = details.querySelector('[data-wfm-members]');
        const populate = () => {
          if (!details.open || list.childElementCount) return;
          const indices = list.dataset.wfmMembers.split(',').map(Number);
          list.innerHTML = indices.map(i => rowHtml(rows[i], i)).join('');
          bindActions(list, ctx, rows, (row, change) => {
            if (change.deleted) rows.splice(rows.indexOf(row), 1);
            else Object.assign(row, change, change.displayRevision ? {} : { designKey: undefined });
            drawDirectory();
          });
          void loadSummaries(list, ctx, indices.map(i => rows[i]));
        };
        details.addEventListener('toggle', populate);
        if (expanded.has(details.dataset.wfmKey)) {
          details.open = true;
          populate();
        }
      }
    };
    drawDirectory();
    return;
  }
  const draw = () => {
    host.innerHTML = '<section class="workspace-surface wfm-catalogue"><div class="workspace-section-heading"><h2>Workflow' +
      '<span class="small faint">' + rows.length + '</span></h2>' +
      '<div class="wfm-columns small faint"><span>' + esc(tr('阶段与说明')) + '</span><span>' + esc(tr('作用域')) +
      '</span><span>' + esc(tr('操作')) + '</span></div></div>' +
      (rows.length ? '<ul class="workspace-list">' + rows.map(rowHtml).join('') + '</ul>' : emptyBox(tr('暂无 Workflow'))) + '</section>';
    bindActions(host, ctx, rows, (row, change) => {
      if (change.deleted) rows.splice(rows.indexOf(row), 1);
      else Object.assign(row, change);
      draw();
    });
  };
  draw();
  await loadSummaries(host, ctx, rows);
}

async function loadSummaries(host, ctx, rows) {
  // Fetch descriptions only for rows near the viewport. Preserve row identity
  // while descriptions arrive (a delete can redraw the list in the meantime).
  const summaries = host.querySelectorAll('[data-wfm-summary]');
  const pending = new Map();
  rows.forEach((row, i) => {
    if (row.description == null && !row.spec?.description && !row.spec?.summary && !row.spec?.purpose && summaries[i]) pending.set(summaries[i], row);
  });
  async function fill(summary) {
    const row = pending.get(summary);
    if (!row || !summary.isConnected || ctx.signal?.aborted) return;
    pending.delete(summary);
    try {
      const facet = await ctx.api.schemeDesignFacet('Workflow', row.name, row.scope);
      if (!summary.isConnected || ctx.signal?.aborted) return;
      row.doc = facet?.data?.object?.designDoc;
      summary.textContent = description(row, row.doc);
    } catch { /* Keep the existing row label when documentation is unavailable. */ }
  }
  if (typeof IntersectionObserver === 'undefined') {
    await Promise.all([...pending.keys()].map(fill));
    return;
  }
  const observer = new IntersectionObserver(entries => {
    for (const entry of entries) if (entry.isIntersecting) {
      observer.unobserve(entry.target);
      void fill(entry.target);
    }
  }, { rootMargin: '160px' });
  ctx.signal?.addEventListener('abort', () => observer.disconnect(), { once: true });
  pending.forEach((_, summary) => observer.observe(summary));
}

/** gh 绑定检测：调 connectops-gh 只读 op（issue-list 1 条）——凭据在位=绿色在册形态；
 * 缺席/401/502=「连接 GitHub」按钮 → 打开 install 模式 chat 会话（connectops-gh install 流程引导）。 */
async function bindGhCheck(host, ctx) {
  const slot = host.querySelector('[data-wfm-gh-check]');
  if (!slot || !host.isConnected) return;
  let ok = false, detail = '';
  try {
    const r = await ctx.api.request('v1/connectops/connectops-gh/issue-list', { method: 'POST',
      body: { params: { repo: 'friddle-self-recursive-agent/core_system_workservice', state: 'open', perPage: 1 } } });
    ok = r.ok || r.status === 200;
    detail = ok ? '' : ((r.data && r.data.error) || ('HTTP ' + (r.status || '')));
  } catch (e) { detail = String(e.message || e); }
  if (!host.isConnected) return;
  if (ok) {
    slot.innerHTML = '<span class="chip tiny ok">' + esc(tr('GitHub 凭据已绑定（secretRef）')) + '</span>';
    return;
  }
  slot.innerHTML = '<span class="chip tiny warn">' + esc(tr('GitHub 凭据未绑定')) + '</span> ' +
    '<span class="small faint">' + esc(detail || '') + '</span> ' +
    '<button type="button" class="btn btn-primary sm ml-2" data-wfm-gh-install>' + esc(tr('连接 GitHub')) + '</button>' +
    '<span class="small faint" class="ml-2">' + esc(tr('进入安装引导会话（install 模式），走 connectops-gh install 流程')) + '</span>';
  slot.querySelector('[data-wfm-gh-install]')?.addEventListener('click', async (ev) => {
    const btn = ev.currentTarget;
    const prompt = '请引导我完成 connectops-gh 的安装与凭据绑定（install 流程）：\n' +
      '1. 核对 Provider/global/gh 与 ConnectorOps/global/connectops-gh 的声明（secretRef=secret:cored-gh-token，禁 env 直读）；\n' +
      '2. 请我提供 GitHub token，经凭据输入框提交（credential.input，不落明文）；\n' +
      '3. 用 issue-list 探针验证凭据可用，回执绑定结果；\n' +
      '4. 完成后提示我回到 workflow 详情页刷新检测。';
    if (btn) btn.disabled = true;
    try {
      const f = chatFaces('create');
      const r = f && typeof f.create === 'function' ? await f.create({ mode: 'install' }) : null;
      if (r && r.status === 200 && r.data && r.data.sessionId) {
        ctx.go('session/' + encodeURIComponent(String(r.data.sessionId)) + '?mode=install&prompt=' + encodeURIComponent(prompt));
        return;
      }
      toast(esc(tr('创建安装引导会话失败，已跳转会话列表')), 'warn');
      ctx.go('chatlist');
    } catch (e) {
      toast(esc(e?.message || tr('创建安装引导会话失败')), 'error');
    } finally {
      if (btn && btn.isConnected) btn.disabled = false;
    }
  });
}

async function renderDetail(el, host, ctx, scope, name) {
  const [object, facet, workflows] = (await Promise.allSettled([
    ctx.api.object('Workflow', scope, name), ctx.api.schemeDesignFacet('Workflow', name, scope), ctx.api.workflows(),
  ])).map((result) => result.value);
  if (!host.isConnected || ctx.signal?.aborted) return;
  const registered = workflowManagementRows(workflows?.data).find((row) => row.name === name && row.scope === scope);
  if (!object?.ok && !(object?.status === 404 && registered && !registered.stored)) {
    retry(host, 'Workflow 暂不可读', () => renderDetail(el, host, ctx, scope, name));
    return;
  }
  const raw = object?.data?.content || (registered?.spec ? dumpYaml({ spec: registered.spec }) : '');
  const declaration = loadYaml(raw);
  const row = { ...registered, undeletable: object?.data?.undeletable || registered?.undeletable, scope, name, title: registered?.displayRevision ? registered.title : declaration?.spec?.title || declaration?.metadata?.title || registered?.title || name,
    resourceVersion: object?.data?.resourceVersion, stored: !!object?.ok, enabled: declaration?.spec?.enabled ?? registered?.enabled ?? true };
  // 内置判定：labels.core/origin=builtin（发行面 distTiers 五件——simple-shot/开发环两件/self-update/bug-report）。
  const builtin = (declaration?.metadata?.labels?.['core/origin'] ?? declaration?.spec?.labels?.['core/origin']) === 'builtin'
    || registered?.specSource === 'builtin';
  const doc = facet?.data?.object?.designDoc || facet?.data?.design?.designDoc;
  const docRoute = doc?.repo && doc?.path ? 'designdoc/' + [doc.repo, doc.path].map(encodeURIComponent).join('/') : '';
  const pageHeading = el.querySelector('[data-wfm-heading]');
  // gh 绑定检测：gh-issue-trigger / cored-bug-report 依赖 connectops-gh——凭据缺席时出
  // 「连接 GitHub」按钮 → 打开 install 模式 chat 会话走 connectops-gh install 流程。
  const needsGh = name === 'gh-issue-trigger' || name === 'cored-bug-report';
  const draw = () => {
    pageHeading.innerHTML = workspaceHeading(row.title, link(route, '返回管理') + link(runRoute(row), '查看运行', true),
      [scope === 'global' ? tr('全局') : scope, row.title !== name ? name : '', builtin ? tr('内置') : ''].filter(Boolean).join(' · '));
    host.innerHTML = (row.description ? '<p class="wf-description">' + esc(row.description) + '</p>' : '') + workflowBindingsHtml(declaration?.spec,row.stored && object.data.editable!==false) +
      (needsGh ? '<div data-wfm-gh-check class="workspace-surface" class="kit-px-14 kit-py-10"><span class="small faint">' + esc(tr('GitHub 凭据检测中…')) + '</span></div>' : '') +
      '<section class="workspace-surface" data-wfm-document><div class="workspace-section-heading"><h2>' +
      esc(tr('设计文档')) + '</h2><div class="workspace-row-actions">' +
      (builtin && doc?.readOnly !== false ? '<span class="chip tiny mute">' + esc(tr('内置 · 只读')) + '</span>' : '') +
      (docRoute ? link(docRoute, '打开文档') + (doc.readOnly === false && builtin ? link('builtins?ref=' + encodeURIComponent('DesignDoc/' + doc.repo + '/' + doc.path), '编辑文档与版本') : !doc.readOnly && !builtin ? link(docRoute + '/edit', '编辑文档') : '') : '') +
      '</div></div><div class="workspace-document">' + designPreviewHtml(doc) + '</div></section>' +
      '<section class="workspace-surface" data-wfm-scheme><div class="workspace-section-heading"><div class="workspace-row-line"><h2>Scheme</h2>' +
      stateChip(row) + '</div><div class="workspace-row-actions">' + actions(row, detailRoute(row), 0) +
      '</div></div><div class="workspace-document">' + (raw
        ? yamlLayeredHtml(raw, { dropKeys: ['apiVersion', 'kind', 'metadata', 'status'] })
        : '<p class="small faint">' + esc(tr('内置声明随 cored 发布')) + '</p>') + '</div></section>';
    wireWorkflowBindings(host,ctx,declaration,raw,row.resourceVersion,()=>renderDetail(el,host,ctx,scope,name));
    bindDesignPreview(host);
    if (needsGh) void bindGhCheck(host, ctx);
    bindActions(host, ctx, [row], (_, change) => {
      if (change.deleted) ctx.go(route);
      else void renderDetail(el, host, ctx, scope, name);
    });
  };
  draw();
}

export function render(el, ctx) {
  const { scope, name } = ctx.params || {};
  el.innerHTML = '<div class="view-inner workspace-page"><div data-wfm-heading>' +
    workspaceHeading(tr('Workflow 管理'), link(scope && name ? route : 'workflows', scope && name ? '返回管理' : '查看运行')) +
    '</div><div class="workspace-stack" data-wfm-body><p class="small faint" role="status">' + esc(tr('读取中…')) + '</p></div></div>';
  const host = el.querySelector('[data-wfm-body]');
  if (scope && name) return renderDetail(el, host, ctx, scope, name);
  return renderList(host, ctx);
}
