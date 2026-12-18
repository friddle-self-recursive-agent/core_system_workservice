import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { objRoute } from '../render/chips.js';
import { loadYaml, yamlTextView } from '../render/md.js';
import { permissionViewOf } from './agent-permission.js';

function words(value) {
  return Array.isArray(value) ? [...new Set(value.filter((item) => typeof item === 'string').map((item) => item.trim()).filter(Boolean))] : [];
}

function refOf(kind, value) {
  const parts = String(value || '').trim().split('/');
  if (parts.length === 1) return parts[0] ? { kind, scope: 'global', name: parts[0] } : null;
  if (parts.shift().toLowerCase() !== kind.toLowerCase() || !parts.every(Boolean)) return null;
  const name = parts.pop();
  return { kind, scope: parts.join('/') || 'global', name };
}

export function agentCallerNodes(ref, workflow) {
  const spec = loadYaml(workflow?.content)?.spec || {};
  const target = 'Agent/' + ref.scope + '/' + ref.name;
  return (Array.isArray(spec.phases) ? spec.phases : [])
    .filter((node) => node?.agentRef === target)
    .map((node) => ({
      name: String(node.name || node.phase || ''),
      connector: refOf('ConnectorOps', node.connector),
      rules: words([...words(spec.globalRuleRefs), ...words(node.globalRuleRefs), ...words(node.ruleRefs), ...words(node.refRules)]),
    }));
}

function link(ref, label = ref.name) {
  return '<a class="agent-reference" href="#/' + esc(objRoute(ref.kind, ref.scope, ref.name)) + '">' + esc(label) + '</a>';
}

function ruleRefs(rows) {
  return rows.map((rule) => '<code>' + esc(rule) + '</code>').join(' ');
}

function paintRelationships(host, agent, callers, state) {
  const callerList = callers.map((caller) => '<li>' + link({ ...caller, kind: 'Workflow' }) +
    '<span class="agent-caller-meta">' + callerMeta(caller) + '</span></li>').join('');
  const upstream = host.querySelector('[data-agent-upstream]');
  upstream.innerHTML = (callerList ? '<ul class="agent-callers">' + callerList + '</ul>' : '') +
    (state === 'loading' ? '<p role="status">' + esc(tr('正在读取调用关系…')) + '</p>' :
      state === 'partial' ? '<p>' + esc(tr('部分 Workflow 声明未能读取')) + '</p>' :
        !callerList ? '<p>' + esc(tr('当前没有查到引用此 Agent 的 Workflow 节点')) + '</p>' : '');

  const connectors = new Map();
  for (const caller of callers) {
    for (const node of caller.nodes) {
      const conn = node.connector;
      if (conn) connectors.set(conn.scope + '/' + conn.name, conn);
    }
  }
  const values = [
    [tr('模型 Provider'), refOf('Provider', agent.defaultProvider)],
    [tr('代理 Provider'), refOf('Provider', agent.proxyProvider)],
    [tr('执行机器'), refOf('Provider', agent.remote?.provider)],
    ...Array.from(connectors.values(), (connector) => ['ConnectorOps', connector]),
  ].filter(([, value]) => value);
  const deps = host.querySelector('[data-agent-downstream]');
  deps.innerHTML = values.length ? '<dl class="agent-dependencies">' + values.map(([label, ref]) =>
    '<div><dt>' + esc(label) + '</dt><dd>' + link(ref) + '</dd></div>').join('') + '</dl>' :
    '<p>' + esc(tr('Agent 暂未声明运行依赖')) + '</p>';

  const inherited = callers.flatMap((caller) => caller.nodes.flatMap((node) =>
    node.rules.length ? [{ label: caller.name + ' / ' + node.name, rules: node.rules }] : []));
  const rules = host.querySelector('[data-agent-inherited-rules]');
  rules.innerHTML = inherited.map((entry) => '<div class="agent-inherited-rule"><span>' + esc(entry.label) +
    '</span><div>' + ruleRefs(entry.rules) + '</div></div>').join('');
}

function callerMeta(caller) {
  return esc([caller.scope, ...caller.nodes.map((node) => node.name).filter(Boolean)].join(' · '));
}

export function agentOverviewHtml(ref, content, actions, back, body = '') {
  const spec = loadYaml(content)?.spec || {};
  const permission = permissionViewOf(content);
  const rules = words(spec.globalRuleRefs);
  const roles = words(spec.roles);
  return '<section class="agent-overview" data-agent-overview>' +
    '<header class="agent-object-header"><div>' +
    '<a class="agent-back" href="#/' + esc(back) + '">' + esc(tr('‹ 对象清单')) + '</a>' +
    '<h1>' + esc(ref.name) + '</h1><div class="agent-object-meta">' +
    '<code>' + esc('Agent / ' + ref.scope) + '</code><span>r' + esc(ref.rv || 0) + '</span>' +
    (spec.runtime ? '<span>' + esc(spec.runtime) + '</span>' : '') +
    '</div></div><div class="run-detail-actions">' + actions + '</div></header>' + body +
    '<div class="agent-topology">' +
    '<section class="agent-info-card"><h2>' + esc(tr('上游调用')) + '</h2><div data-agent-upstream></div></section>' +
    '<section class="agent-info-card"><h2>' + esc(tr('下游依赖')) + '</h2><div data-agent-downstream></div></section></div>' +
    '<section class="agent-info-card agent-rules-card"><header><h2>' + esc(tr('规则与权限')) + '</h2><div class="agent-card-actions">' +
    '<a class="btn btn-ghost sm" href="#/designdoc?q=rule">' + esc(tr('查看规则文档')) + '</a>' +
    '</div></header>' +
    '<div class="agent-rule-row"><span>' + esc(tr('Agent 专属规则')) + '</span><div>' +
    (rules.length ? ruleRefs(rules) : '<span>' + esc(tr('未绑定规则文档')) + '</span>') + '</div></div>' +
    '<div class="agent-rule-row" data-agent-inherited-rules></div>' +
    '<div class="agent-rule-row"><span>' + esc(tr('权限模式')) + '</span><div><code>' +
    esc(permission.mode + ' · ' + permission.authLevel + '/5') + '</code>' +
    (!permission.declared ? ' <span>' + esc(tr('默认配置')) + '</span>' : '') +
    (roles.length ? ' ' + ruleRefs(roles) : '') + '</div></div></section>' +
    (body ? '' : '<details class="agent-declaration"><summary>' + esc(tr('YAML 声明')) + '</summary>' +
      yamlTextView(content) + '</details>') + '</section>';
}

export async function bindAgentOverview(el, ctx, ref, content) {
  const host = el.querySelector('[data-agent-overview]');
  if (!host) return;
  const spec = loadYaml(content)?.spec || {};
  paintRelationships(host, spec, [], 'loading');
  try {
    const res = await ctx.api.related('Agent', ref.scope, ref.name);
    if (!host.isConnected) return;
    if (!res.ok) {
      paintRelationships(host, spec, [], 'partial');
      return;
    }
    const docs = res.data?.docs;
    const sources = (docs?.items || []).filter((row) => row.kind === 'Workflow');
    const reads = await Promise.allSettled(sources.slice(0, 20).map(async (row) => {
      const result = await ctx.api.object('Workflow', row.scope, row.name);
      if (!result.ok) throw new Error('Workflow lookup failed');
      return { ...row, nodes: agentCallerNodes(ref, result.data) };
    }));
    if (!host.isConnected) return;
    const callers = reads.flatMap((item) => item.status === 'fulfilled' && item.value.nodes.length ? [item.value] : []);
    const partial = docs?.note || docs?.truncated || sources.length > reads.length || reads.some((item) => item.status === 'rejected');
    paintRelationships(host, spec, callers, partial ? 'partial' : 'ready');
  } catch {
    if (host.isConnected) paintRelationships(host, spec, [], 'partial');
  }
}
