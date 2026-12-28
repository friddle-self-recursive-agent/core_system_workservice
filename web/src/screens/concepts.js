import { planRunLink, planReason } from './plan-run-links.js';
import { systemRows, directory, bindDirectory, systemDetail, bindDetail } from './system-management.js';
import { systemTreeOrder } from '../core/system-tree.js';
import yaml from 'js-yaml';
import { activityLabel } from './system-activity.js';
import { openConceptDocument } from './concept-document.js';
import { esc } from '../core/format.js';
import { t } from '../core/i18n.js';
import { listRoute, listStateOf } from '../core/paged-list.js';

const kinds = { registry: '注册概念', systems: '系统与方案', events: '事件路由', plans: '变更记录' };
const actions = { state: '切换系统状态', assist: '请求系统协助', sync: '反向同步文档', init: '初始化系统', import: '导入第三方服务', update: '修改声明', publish: '发布到 Git', delete: '确认删除', replace: '替换 Provider', rename: '重命名系统' };
const stages = { document: '文档', bootstrap: '初始化', development: '开发', operations: '维护', deployment: '部署', verification: '验证', rebind: '迁移已验证的绑定' };
const option = (v, title = v) => `<option value="${esc(v)}">${esc(title)}</option>`;
const objectLink = (id, label = id) => `<a href="#/obj/${id.split('/').map(encodeURIComponent).join('/')}">${esc(label)}</a>`;
const line = (k, v) => `<div class="cg-kv"><span>${esc(k)}</span><strong>${esc(v)}</strong></div>`;

// Keep the registry and live instances distinct. A dangling reference stays
// navigable, with the declared field visible on both ends of the edge.
export function graphModel(data, tab) {
  const nodes = new Map();
  const edges = [];
  function add(id, title, kind, row) {
    nodes.set(id, { id, title, kind, row, incoming: [], outgoing: [] });
  }
  if (tab === 'registry') {
    for (const k of data.kinds || []) add(k.name, k.name, k.builtin ? '内置' : '扩展', k);
    for (const k of data.kinds || []) {
      for (const [key, value] of Object.entries(k.relations || {})) {
        for (const item of (Array.isArray(value) ? value : [value])) {
          const targets = typeof item === 'string' ? item.split(/[^A-Za-z0-9_-]+/) : [item?.kind, item?.target];
          for (const target of targets) if (nodes.has(target)) edges.push([k.name, target, key]);
        }
      }
    }
  } else if (tab === 'events') {
    const events = new Map((data.eventTypes || []).map(e => [e.type, e]));
    for (const ev of data.events || []) add(ev, ev, '事件', events.get(ev) || {});
    for (const r of data.routes || []) {
      if (!nodes.has(r.on)) add(r.on, r.on, '事件', {});
      if (!nodes.has(r.dispatch)) add(r.dispatch, r.dispatch, '处理入口', {});
      edges.push([r.on, r.dispatch, r.for || 'dispatch']);
    }
  } else {
    for (const s of data.systems || []) add('System/' + s.name, s.name, 'System', s);
    for (const n of data.nodes || []) {
      add(n.id, n.managed && n.topic ? n.topic : n.name, n.managed ? '同步文档' : n.kind, n);
      if (n.owner) edges.push(['System/' + n.owner, n.id, n.managed ? '文档' : '包含']);
      for (const e of n.links || []) edges.push([n.id, e.to, e.field + (e.level ? ' · ' + e.level : '')]);
    }
  }
  for (const [from, to, label] of edges) {
    for (const key of [from, to]) if (!nodes.has(key)) add(key, key, '未解析', {});
    nodes.get(from).outgoing.push({ id: to, label });
    nodes.get(to).incoming.push({ id: from, label });
  }
  return nodes;
}

function flow(nodes, node, zoom) {
  const group = entries => {
    const m = new Map();
    for (const e of entries) if (!m.has(e.id)) m.set(e.id, e.label);
    return [...m].slice(0, 12);
  };
  const left = group(node.incoming), right = group(node.outgoing);
  const height = Math.max(260, Math.max(left.length, right.length) * 82 + 32);
  const paths = [], boxes = [];
  function box(id, x, y, label, active = false) {
    const n = nodes.get(id);
    const clip = (v, count) => v.length > count ? v.slice(0, count - 1) + '…' : v;
    boxes.push(`<g class="cg-node ${active ? 'focus' : ''}" data-node="${esc(id)}" tabindex="0" role="button" aria-haspopup="dialog" aria-label="${esc(id)}" transform="translate(${x} ${y - 30})">
      <title>${esc(id)} · ${esc(label)}</title><rect width="200" height="60" rx="9"/>
      <text x="12" y="21">${esc(clip(n.row.managed ? n.row.owner || label : label || n.kind, 24))}</text>
      <text x="12" y="43">${esc(clip(n.title, 23))}</text></g>`);
  }
  for (const [set, before] of [[left, true], [right, false]]) {
    set.forEach(([id, label], i) => {
      const y = height / 2 + (i - (set.length - 1) / 2) * 82;
      const start = before ? 212 : 495, mid = start + 41;
      const a = before ? y : height / 2, b = before ? height / 2 : y;
      paths.push(`<path d="M${start} ${a} C${mid} ${a} ${mid} ${b} ${start + 80} ${b}" marker-end="url(#cg-arrow)"/>`);
      box(id, before ? 12 : 578, y, label);
    });
  }
  box(node.id, 295, height / 2, node.kind, true);
  return `<svg viewBox="0 0 790 ${height}" width="${zoom}%" aria-label="依赖关系图">
    <defs><marker id="cg-arrow" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="6" markerHeight="6" orient="auto"><path d="M0 0 L8 4 L0 8Z"/></marker></defs>
    <g class="cg-lines">${paths.join('')}</g>${boxes.join('')}</svg>`;
}

function detail(n, tab) {
  const d = n.row;
  const links = (label, list) => list.length ? `<details open><summary>${label} · ${list.length}</summary>
    ${list.map(e => `<button aria-haspopup="dialog" data-node="${esc(e.id)}"><small>${esc(e.label)}</small>${esc(e.id)}</button>`).join('')}</details>` : '';
  const fields = tab === 'registry' ? `${line('存储', d.storage || '未声明')}
    ${Object.entries(d.spec || d.fields || {}).map(([k, v]) => line(k, typeof v === 'string' ? v : JSON.stringify(v))).join('')}
    ${Object.entries(d.relations || {}).map(([k, v]) => line(k, JSON.stringify(v))).join('')}` :
    `${d.id ? objectLink(n.id, '打开对象 ↗') + line('作用域', d.scope) + line('当前版本', 'r' + d.revision) : ''}
    ${d.source ? line('依据', d.source) : ''}${(d.facts || []).map(v => `<p>${esc(v)}</p>`).join('')}`;
  return `<small>${esc(n.kind)}</small><h3>${esc(n.title)}</h3><button type="button" class="cg-read" aria-haspopup="dialog" data-node="${esc(n.id)}">查看文档</button>${fields}${links('被引用', n.incoming)}${links('依赖与下属对象', n.outgoing)}`;
}

export function deliveryPreview(d) {
  if (!d) return '';
  return '<div class="cg-delivery"><h4>本轮交付</h4>' + (d.units || []).map(u =>
    '<article><strong>' + esc(u.name) + '</strong>' + line('仓库', u.repo) + line('允许写入', u.writePaths.join('、')) +
    u.acceptanceRefs.map(id => {
      const a = d.acceptance[id];
      return line(id, [a.owner, a.level, a.evidence.join('、'), (a.participants || []).join(' ↔ ')].filter(Boolean).join(' · '));
    }).join('') + '</article>').join('') + Object.entries(d.bindings).map(([wf,b]) => line(wf, (b.operations || []).join('、') || '未声明外部操作')).join('') +
    '<details><summary>固定版本与输入摘要</summary>' + line('摘要', d.digest) +
    Object.entries(d.schemeVersions || {}).map(([k,v]) => line(k, 'r' + v)).join('') +
    Object.values(d.bindings).map(b => Object.entries(b.versions || {}).map(([k,v]) => line(k, 'r' + v)).join('') +
      Object.entries(b.documents || {}).map(([k,v]) => line(k,v)).join('')).join('') + '</details></div>';
}

function reviewRemaining(p, next) {
  const loop = p.systemLoop;
  if (!loop || loop.state !== 'syncing' || p.phase !== 'NeedsReview' || !p.receipt || !p.revision ||
      p.systems?.length !== 1 || p.systems[0] !== loop.system || loop.designLoop?.waiting ||
      Object.keys(loop.pending || {}).length || p.blockers?.length || next < 0) return '';
  const rest = p.stages.slice(next);
  if (rest.length < 2 || !rest.every(s => s.system === loop.system && !s.run && !s.uncertain &&
      !s.preapprovedBy && !s.approvedBy && !s.waitingFor &&
      (s.state === 'AwaitingApproval' && s.workflow ||
       s.state === 'SyncRequired' && s.kind === 'document' && !s.workflow))) return '';
  return `<div class="cg-review">
    <button class="btn btn-primary" data-review-all aria-expanded="false">全部审核通过（${rest.length} 个阶段）</button>
    <div data-review-preview hidden>
      <p>仅批准 ${esc(loop.system)} 当前计划 r${Number(p.revision)} 的以下阶段。按顺序执行，失败即停，新计划需重新审核。</p>
      <ol>${rest.map(s => `<li>${esc(stages[s.kind] || s.kind)} · ${esc([s.unit, s.workflow || '同步文档'].filter(Boolean).join(' · '))}</li>`).join('')}</ol>
      <button class="btn btn-primary" data-approve-all data-ref="${esc(p.receipt)}" data-rev="${Number(p.revision)}" data-step="${next}">确认批准全部阶段</button>
      <button class="btn btn-secondary" data-cancel-review>取消</button>
      <p role="alert" data-review-error></p>
    </div></div>`;
}

const assistWord = loop => loop?.state === 'depending'
  ? `${t('等待协助')} · v${loop.assistVersion ?? '—'}` + ((loop.assistDependsOn || []).length
    ? ' · ' + loop.assistDependsOn.map(d => d.system + (d.version ? ' v' + Number(d.version) : '')).join('、') : '')
  : '';

export function planHTML(p, logged = false) {
  const cycle = p.systemLoop?.designLoop;
  const sync = p.sync;
  const list = values => (values || []).map(v => `<li>${esc(v)}</li>`).join('');
  const next = (p.stages || []).findIndex(s => s.state !== 'Succeeded');
  const current = p.stages?.[next];
  const label = p.phase === 'Superseded' ? '已被新计划替代' : (assistWord(p.systemLoop) || activityLabel({ state:p.systemLoop?.state, stageKind:current?.kind, waitingFor:current?.waitingFor, stageState:current?.state, planPhase:p.phase, preapproved:!!current?.preapprovedBy }));
  return `<section class="cg-plan"><h3>${esc(actions[p.operation] || p.operation)} · ${esc(p.target)} ${p.replacement ? '→ ' + esc(p.replacement) : ''}</h3>
    <div class="cg-bar"><b>${esc(label || p.phase)}</b> ${esc(p.event)} ${p.receipt ? objectLink(p.receipt, '查看回执 ↗') : ''} ${p.taskRef ? objectLink(p.taskRef, '查看任务 ↗') : ''}</div>
    ${logged ? reviewRemaining(p, next) : ''}
    ${sync ? `<p>新增 ${sync.create} · 更新 ${sync.update} · 不变 ${sync.same}</p>
      <details><summary>文档明细</summary>${sync.pages.map(x => `<p>${esc(x.action)} · ${x.action === 'create' && !p.receipt ? esc(x.ref) : objectLink(x.ref)}</p>`).join('')}</details>` : ''}
    ${!sync && p.documents ? `<p>新增 ${Number(p.documents.create)} · 更新 ${Number(p.documents.update)} · 不变 ${Number(p.documents.same)}</p>` : ''}
    ${p.git ? line('Git', p.git.branch + ' / ' + p.git.path + ' · ' + (p.git.commit || p.git.head)) : ''}
    ${p.scheme ? line('ChangeScheme', p.scheme) : ''}
    ${p.ref?.startsWith('DocApply/') ? objectLink(p.ref) : '' }
    ${p.systemLoop ? line('系统', p.systemLoop.system + ' · ' + p.systemLoop.from + ' → ' + p.systemLoop.state) + (p.systemLoop.assistVersion ? line('协助版本', 'v' + Number(p.systemLoop.assistVersion)) : '') + ((p.systemLoop.assistDependsOn || []).length ? line('等待协助', p.systemLoop.assistDependsOn.map(d => d.system + ' · v' + Number(d.version) + (d.report ? ' · ' + d.report : '')).join('；')) : '') + (p.stages?.length ? line('Apply 审批', p.systemLoop.mode + ' · level ' + p.systemLoop.authLevel) : '') + (p.systemLoop.reason ? `<div class="cg-kv"><span>未对齐</span><strong>${planReason(p.systemLoop.reason, p.stages)}</strong></div>` : '') + (p.systemLoop.pending ? line('待合并', Object.keys(p.systemLoop.pending).join(' · ')) : '') : ''}
    ${cycle ? `<div class="cg-cycle">${line('按设计循环',cycle.checks.join('、'))}
       ${line('自动返工',cycle.repairs+' / '+cycle.maxRepairs+' · '+(cycle.redeploy?'允许再次部署':'不重复部署'))}
       ${cycle.missing?.length ? line('待修复',cycle.missing.join('、')) : ''}
       ${cycle.waiting && p.systemLoop.state==='syncing' ? '<span>等待下一次定时检查</span>' : ''}
       ${planRunLink({run:cycle.tick,workflow:'workflow-design-loop'}, '最近检查 #' + cycle.tick)}
       </div>` : ''}
    ${deliveryPreview(p.delivery)}<ul>${list(p.systemLoop?.pendingDiff)}</ul>
    <ul class="cg-errors">${list(p.blockers)}</ul><ul>${list(p.warnings)}${p.operation === 'state' && !p.systemLoop?.documentRevision ? '' : list(p.changes)}</ul>
    <details><summary>影响 ${p.systems?.length || 0} 个系统 · ${p.impact?.length || 0} 个引用</summary><ul>${list(p.systems)}${list(p.impact)}</ul></details>
    ${(p.stages || []).map((s, i) => `<div class="cg-step">${esc(s.unit || s.system)} ${s.waitingFor ? esc(s.waitingFor.startsWith('system_capacity/') ? '等待并发名额' + ' · ' + s.waitingFor.slice(16) : "等待仓库 · " + s.waitingFor) : ""} · ${esc(stages[s.kind] || s.kind)} · ${s.systemScope ? esc(t('系统作用域') + ' ' + s.systemScope) + ' · ' : ''}${s.systemScope && s.workflow && !s.run ? objectLink(s.workflow) : esc(s.workflow || s.state)} ${s.approvedBy ? esc("批准 · " + s.approvedBy) : ""} ${planRunLink(s)}
    ${s.preapprovedBy ? esc("已审核 · " + s.preapprovedBy + (i === next ? " · 等待执行" : " · 等待前序阶段")) : logged && !cycle?.waiting && (!p.systemLoop || p.systemLoop.state === "syncing" && !p.systemLoop.pending) && i === next && !p.blockers?.length && !['AwaitingBinding', 'Blocked', 'AwaitingRecovery', 'AwaitingEvidence', 'Dispatching'].includes(s.state) ?
      `<button class="btn btn-secondary" data-step="${i}" data-ref="${esc(p.receipt)}" data-rev="${Number(p.revision)}" data-retry="${s.state === 'Failed'}">${s.state === 'Running' ? '核对运行结果' : s.state === 'Failed' ? '重试此阶段' : '批准执行此阶段'}</button>` : esc(i === next && label ? label : s.state)}</div>`).join('')}
    </section>`;
}

function controls(data) {
  const systems = systemTreeOrder(data.systems || []).map(s => s.name);
  const providers = (data.nodes || []).filter(n => n.kind === 'Provider').map(n => n.id);
  const opts = values => values.map(v => option(v)).join('');
  return `<details class="cg-actions"><summary>系统操作与变更预览</summary>
    <form class="cg-form">
    <select class="inp" name="operation" aria-label="操作">${(data.lifecycle?.operations || Object.entries(actions).map(([name,label]) => ({ name,label }))).map(o => option(o.name,o.label)).join('')}</select>
    <input class="inp" aria-label="目标" name="target" list="cg-targets" required placeholder="系统名或 Provider 引用">
    <datalist id="cg-targets">${opts([...systems, ...providers, '*'])}</datalist>
    <select class="inp" name="state" aria-label="目标状态" hidden></select>
    <label for="cg-replacement" data-replacement-label hidden>替换为</label>
    <input class="inp" id="cg-replacement" name="replacement" aria-label="替换为" list="cg-targets" placeholder="目标 Provider" hidden>
    <input class="inp" name="repository" aria-label="已绑定的 Git 仓库" placeholder="仓库绑定名（同系统名）" hidden>
    <select class="inp" name="scheme" aria-label="变更方案" hidden>${option('', '自动匹配变更方案')}${opts((data.nodes || []).filter(n => n.kind === 'ChangeScheme').map(n => n.id))}</select>
    <div class="cg-cycle" data-cycle hidden>
      <label for="cg-design-loop">按设计持续开发和复验</label>
      <a href="#/builtins?ref=Workflow%2Fglobal%2Fworkflow-design-loop">查看内置 Workflow</a>
      <textarea class="inp mono" id="cg-design-loop" name="cycle" rows="3" spellcheck="false" placeholder="checks: [login, order]&#10;redeploy: false"></textarea>
      <small>填写设计中的验收编号。返工后如需重新部署，另起一行写 redeploy: true。留空按普通同步处理。</small>
    </div>
    <label data-task-field><input type="checkbox" name="task"> ${esc(t('另建跟踪任务（可选）'))}</label>
    <label data-refresh-only hidden><input type="checkbox" name="force"> 放弃在途运行（force）</label>
    <input class="inp" name="group" aria-label="系统子树" placeholder="限定系统子树作用域（目标填 * 时生效）" hidden>
    <button class="btn btn-primary" type="submit">生成计划</button>
    <textarea class="inp" name="content" rows="6" aria-label="系统声明" placeholder="粘贴 YAML 声明，或使用已绑定的 Git 仓库" hidden></textarea>
    </form><p class="faint" data-guide></p><div data-preview aria-live="polite"></div></details>`;
}

export async function render(el, ctx) {
  el.innerHTML = '<div class="view-inner">正在读取系统…</div>';
  const [r, facets] = await Promise.all([ctx.api.concepts(ctx.signal),
    ctx.api.systemFacets?.().catch(()=>null)]);
  if (ctx.signal?.aborted) return;
  if (!r.ok) { el.innerHTML = `<p class="note error">${esc(r.data?.error || '读取失败')}</p>`; return; }
  const data = r.data;
  const admin = Array.isArray(data.systems) || Array.isArray(data.nodes);
  const entry = listStateOf();
  const rows = systemRows(data, facets?.ok ? facets.data : null);
  const current = admin && entry.system ? rows.find(s=>s.name===entry.system) : null;
  if(entry.system && !current) {
    el.innerHTML = '<section class="view-inner"><a href="#/concepts">返回系统管理</a><p>找不到该系统或无访问权限。</p></section>';
    return;
  }
  el.innerHTML = `<section class="view-inner cg"><header class="cg-bar"><h2>系统管理</h2>
    <span>${admin ? '' : '登录系统管理员账号可查看系统及变更记录。'}</span><button class="btn btn-secondary" data-refresh>刷新</button></header>
    ${!admin ? '' : current ? systemDetail(current, entry, data.lifecycle?.states, data.plans?.find(p=>p.receipt===current.stateReceipt), data.lifecycle?.operations) + controls(data) :
      directory(rows, entry, !!ctx.api.systemFacets && !facets?.ok)}
    ${current && entry.tab!=='plans' ? '<div data-plans></div>' : ''}
    <details class="sm-extra" ${!admin || entry.designLoop==='1' || entry.tab==='plans'&&!current ? 'open' : ''}>
    <summary>${current ? '依赖关系' : '注册概念、依赖关系与全局操作'}</summary>
    ${admin && !current ? controls(data) : ''}
    <div class="cg-bar" data-tabs>${Object.entries(kinds).filter(([k]) => admin || k === 'registry').map(([k, v]) => `<button class="btn btn-secondary" data-tab="${k}">${v}</button>`).join('')}</div>
    <div class="cg-grid"><aside><input class="inp" type="search" aria-label="查找" placeholder="名称、类型或作用域"><select class="inp" aria-label="按类型筛选"></select><div class="cg-list"></div></aside>
    <main><div class="cg-bar"><span>被引用 → 当前节点 → 依赖</span><button class="btn btn-secondary" data-zoom="-20" aria-label="缩小">−</button><button class="btn btn-secondary" data-zoom="20" aria-label="放大">＋</button></div>
    <div class="cg-canvas"></div><small>点击节点查看文档，关闭后继续追踪依赖。每侧最多绘制 12 个节点，详情列出全部引用。</small></main>
    <aside class="cg-info"></aside></div>${current ? '' : '<div data-plans></div>'}</details></section>`;
  const root = el.querySelector('.cg'), $ = selector => root.querySelector(selector);
  const search = $('.cg-grid input[type=search]'), filter = $('.cg-grid select'), form = $('form');
  if (admin && !current) bindDirectory(root,rows);
  if (current) {
    for (const o of [...form.elements.operation.options]) if (['replace','init','import'].includes(o.value)) o.remove();
    form.elements.target.value = current.name;
    form.elements.target.readOnly = true;
    form.elements.operation.value = 'state';
    if (entry.rename === '1' && [...form.elements.operation.options].some(o => o.value === 'rename')) {
      form.elements.operation.value = 'rename';
      root.querySelector('.cg-actions').open = true;
    }
    void bindDetail(root, ctx.api, data, current, entry);
  }
  let tab, nodes, selected, zoom = 100, pending = false, preview;
  function list() {
    const term = search.value.trim().toLowerCase();
    const rows = [...nodes.values()].filter(n => (!filter.value || n.kind === filter.value) && (n.id + ' ' + n.title).toLowerCase().includes(term));
    $('.cg-list').innerHTML = rows.map(n => `<button aria-haspopup="dialog" data-node="${esc(n.id)}" aria-pressed="${n.id === selected}">${esc(n.title)}<small>${esc(n.kind)} ${esc(n.row.owner || n.row.scope || '')}</small></button>`).join('') || '<p>没有匹配项</p>';
  }
  function select(id) {
    selected = id;
    list();
    const n = nodes.get(id);
    $('.cg-info').scrollTop = 0;
    $('.cg-canvas').innerHTML = n ? flow(nodes, n, zoom) : '暂无关系';
    $('.cg-info').innerHTML = n ? detail(n, tab) : '';
    if (!current && form && n && tab === 'systems' && !pending && !preview) { form.elements.target.value = n.kind === 'Provider' ? id : n.row.owner || n.row.name || ''; invalidate({target:form.elements.target}); }
  }
  function inspect(trigger) {
    const node = nodes.get(trigger.dataset.node);
    if (!node || pending) return;
    const focus = trigger.closest('.cg-list') ? '.cg-list [aria-pressed=true]' :
      trigger.closest('.cg-info') ? '.cg-read' : '.cg-node.focus';
    if (node.id !== selected) select(node.id);
    // Selection rebuilds the graph. Give the dialog a live focus target for dismissal.
    $(focus)?.focus({ preventScroll: true });
    return openConceptDocument(ctx, data, node, tab);
  }
  function changeTab(key, system = current?.name) {
    tab = key;
    for (const b of root.querySelectorAll('[data-tab]')) b.setAttribute('aria-pressed', String(b.dataset.tab === key));
    $('.cg-grid').hidden = key === 'plans';
    if (key === 'plans') {
      const plans = (data.plans || []).filter(p => !system || p.systems?.includes(system))
        .sort((a,b) => (b.systemLoop?.sequence || 0) - (a.systemLoop?.sequence || 0));
      const html = p => planHTML(p, !p.systemLoop || rows.some(s => s.stateReceipt === p.receipt && s.state === 'syncing'));
      const active = plans.find(p => current?.stateReceipt && p.receipt === current.stateReceipt);
      const earlier = plans.filter(p=>p!==active);
      $('[data-plans]').innerHTML = active ? html(active) + (earlier.length ?
        `<details class="sm-extra"><summary>历史计划 · ${earlier.length}</summary>${earlier.map(html).join('')}</details>` : '') :
        plans.map(html).join('') || '<p>尚无变更记录</p>';
      return;
    }
    if (!current) $('[data-plans]').replaceChildren();
    nodes = graphModel(data, key);
    search.value = '';
    filter.innerHTML = option('', '全部类型') + [...new Set([...nodes.values()].map(n => n.kind))].sort().map(v => option(v)).join('');
    select(current && nodes.has('System/'+current.name) ? 'System/'+current.name : nodes.has('SystemScheme') ? 'SystemScheme' : nodes.keys().next().value);
  }
  search.oninput = filter.onchange = list;
  changeTab(current ? 'systems' : 'registry');
  if (admin && entry.tab === 'plans') changeTab('plans', entry.system);
  const reload = async key => { await render(el, ctx); if (key && !current) el.querySelector(`[data-tab="${key}"]`)?.click(); };
  const fromDesignLoop = listStateOf().designLoop === '1';
  function invalidate(event) {
    preview = null;
    $('[data-preview]').replaceChildren();
    const f = form.elements, op = f.operation.value;
    if (event?.target === f.operation) f.replacement.value = '';
    f.content.hidden = !['init', 'import', 'update'].includes(op);
    f.repository.hidden = f.content.hidden;
    f.replacement.hidden = !['replace', 'rename'].includes(op);
    const replacementLabel = $('[data-replacement-label]');
    replacementLabel.hidden = f.replacement.hidden;
    replacementLabel.textContent = op === 'rename' ? '新的 metadata.name' : '替换为';
    f.replacement.setAttribute('aria-label', replacementLabel.textContent);
    f.replacement.placeholder = op === 'rename' ? '输入新的系统名称' : '目标 Provider';
    f.replacement.removeAttribute('list');
    if (op === 'replace') f.replacement.setAttribute('list', 'cg-targets');
    f.replacement.required = !f.replacement.hidden;
    $('[data-task-field]').hidden = op === 'rename';
    if (op === 'rename') f.task.checked = false;
    f.state.hidden = op !== 'state';
    if (op === 'state' && (!event || [f.operation,f.target].includes(event.target))) {
      const sys = data.systems.find(s => s.name === f.target.value.trim());
      const states = data.lifecycle?.states || [];
      const rule = states.find(r => r.state === sys?.state);
      f.state.innerHTML = (rule?.next || []).map(to => option(to, (states.find(r => r.state === to)?.action || to) + ' · ' + to)).join('');
    }
    if (event?.target === f.target || event?.target === f.operation) {
      const enroll = fromDesignLoop && op === 'state' && event.target === f.target &&
        Array.from(f.state.options).some(option => option.value === 'syncing');
      if (enroll) f.state.value = 'syncing';
      f.cycle.value = enroll ? 'checks: []' : '';
    }
    const wantsCycle = op === 'state' && f.state.value === 'syncing';
    $('[data-cycle]').hidden = !wantsCycle;
    if (!wantsCycle) f.cycle.value = '';
    f.scheme.hidden = op === 'state' ? f.state.value !== 'syncing' : !['replace', 'delete'].includes(op);
    for (const node of form.querySelectorAll('[data-refresh-only]')) node.hidden = op !== 'refresh';
    f.group.hidden = op !== 'refresh';
    $('[data-guide]').textContent = wantsCycle ? t('按系统子树匹配阶段工作流，使用当前系统的上下文和任务输入。跟踪任务只用于记录进度。') :
      op === 'refresh' ? '按当前输入重新规划并开启新一轮。目标填系统名或 *；限定系统子树时目标填 *。等待运行回执时需勾选 force。' :
      op === 'sync' ? '输入 * 预览全部系统。仅更新受管文档，遇到手工修改时停止。' :
      op === 'publish' ? '仅将声明发布到绑定的 Git 仓库。' :
      op === 'rename' ? '修改 ServiceDesc 的 metadata.name，并同步迁移系统作用域和引用。请核对预览中的影响后确认。' :
      op === 'replace' ? '先核对能力和下游影响，再逐阶段迁移。原 Provider 将保留。' : '预览后再确认写入。';
  }
  async function run(body) {
    if (pending) return;
    pending = true;
    const out = $('[data-preview]');
    out.textContent = '正在核对当前版本…';
    for (const control of form.elements) control.disabled = true;
    try {
      const result = await ctx.api.lifecycle(body);
      if (!result.ok) {
        preview = null;
        out.innerHTML = `<p role="alert">${esc(result.data?.error || '操作失败，请重新预览')}</p>` +
          (result.data?.plan ? planHTML(result.data.plan) : '');
        return;
      }
      const p = result.data;
      if (body.confirm && ['state', 'rename'].includes(body.operation)) {
        await ctx.refreshVisibility?.();
        if (body.operation === 'rename') ctx.go?.(listRoute('concepts', {
          scope:entry.scope === body.system ? body.replacement : entry.scope,
          q:entry.q === body.system ? body.replacement : entry.q,
          state:entry.state,
          system:body.replacement,tab:entry.tab || 'overview',
        }));
        else await reload('plans');
        return;
      }
      preview = body.confirm || p.blockers?.length || !p.digest ? null : { ...body, confirm: p.digest };
      out.innerHTML = (body.state==='disable' ? '<p>暂停将停止接收新任务，已派发的任务会继续回传结果。</p>' : '') + planHTML(p) + (preview ? '<button class="btn btn-primary" data-confirm>确认执行此计划</button>' : '');
    } finally {
      pending = false;
      for (const control of form.elements) control.disabled = false;
    }
  }
  if (form) {
    form.oninput = invalidate;
    form.onchange = invalidate;
    if (fromDesignLoop) {
      $('.cg-actions').open = true;
      form.elements.operation.value = 'state';
    }
    invalidate();
    if (current && entry.rename === '1' && form.elements.operation.value === 'rename') form.elements.replacement.focus();
    form.onsubmit = e => {
      e.preventDefault();
      const f = form.elements, target = f.target.value.trim();
      const body = { operation: f.operation.value, [target.startsWith('Provider/') ? 'provider' : 'system']: target };
      if (body.operation !== 'rename') body.task = f.task.checked;
      for (const key of ['replacement', 'content', 'repository', 'scheme', 'state']) if (!f[key].hidden && f[key].value.trim()) body[key] = f[key].value.trim();
      if (body.operation === 'rename') {
        if (!body.replacement) { $('[data-preview]').textContent = '请输入新的 metadata.name。'; return; }
        if (body.replacement === target) { $('[data-preview]').textContent = '新名称需与当前系统名称不同。'; return; }
      }
      if (body.operation === 'refresh') {
        if (f.force.checked) body.force = true;
        if (f.group.value.trim()) { body.group = f.group.value.trim(); if (target !== '*') delete body.system; }
      }
      if (body.state === 'syncing' && f.cycle.value.trim()) {
        try {
          const config = yaml.load(f.cycle.value);
          if (!Array.isArray(config?.checks) || !config.checks.length || config.checks.some(v => typeof v !== 'string' || !v.trim()))
            throw new Error('请用 checks 列出验收编号，例如 checks: [login, order]');
          if (Object.keys(config).some(key => !['checks','redeploy'].includes(key)) ||
              (config.redeploy !== undefined && typeof config.redeploy !== 'boolean'))
            throw new Error('循环方案只接受 checks 和布尔值 redeploy');
          body.designLoop = {checks:config.checks,redeploy:config.redeploy === true};
        } catch (err) { $('[data-preview]').textContent = err.message; return; }
      }
      run(body);
    };
  }
  root.onkeydown = e => {
    if (e.target.matches('g[data-node]') && ['Enter', ' '].includes(e.key)) { e.preventDefault(); inspect(e.target); }
  };
  root.onclick = async e => {
    const b = e.target.closest('button, [data-node]');
    if (!b || pending) return;
    const d = b.dataset;
    if (b.hasAttribute('data-edit-state') && current) {
      $('.cg-actions').open = true;
      const f = form.elements;
      f.operation.value = 'state';
      invalidate({target:f.operation});
      f.state.focus();
    }
    if (b.hasAttribute('data-rename-system') && current) {
      $('.cg-actions').open = true;
      const f = form.elements;
      f.operation.value = 'rename';
      invalidate({target:f.operation});
      f.replacement.focus();
    }
    if (d.switch) {
      $('.cg-actions').open = true;
      form.elements.cycle.value = '';
      form.elements.target.value = d.system;
      form.elements.operation.value = 'state';
      invalidate();
      form.elements.state.value = d.switch;
      invalidate({ target: form.elements.state });
      $('.cg-actions').scrollIntoView?.({ block: 'center' });
      await run({ operation: 'state', system: d.system, state: d.switch, ...(d.document ? {queuedDocument:d.document} : {}) });
    }
    if (d.tab) changeTab(d.tab);
    if (d.node) return inspect(b);
    if (d.zoom) { zoom = Math.min(220, Math.max(60, zoom + Number(d.zoom))); select(selected); }
    if ('refresh' in d) await reload(tab);
    if ('confirm' in d && preview) await run(preview);
    if ('reviewAll' in d || 'cancelReview' in d) {
      const box = b.closest('.cg-review');
      const toggle = box.querySelector('[data-review-all]');
      const open = 'reviewAll' in d && toggle.getAttribute('aria-expanded') !== 'true';
      toggle.setAttribute('aria-expanded', String(open));
      box.querySelector('[data-review-preview]').hidden = !open;
      if (!open) toggle.focus();
      return;
    }
    if (d.step != null) {
      pending = true;
      b.disabled = true;
      const all = 'approveAll' in d;
      try {
        const request = { ref: d.ref, revision: Number(d.rev), step: Number(d.step), retry: d.retry === 'true' };
        if (all) request.approveAll = true;
        const result = await ctx.api.advanceChange(request);
        if (result.ok) await reload('plans');
        else if (all) b.closest('.cg-review').querySelector('[data-review-error]').textContent = result.data?.error || '请刷新核对审核结果';
        else b.textContent = result.data?.error || '未执行';
      } finally {
        pending = false;
        b.disabled = false;
      }
    }
  };
}
