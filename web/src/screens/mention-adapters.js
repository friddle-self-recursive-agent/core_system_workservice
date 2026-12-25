import { esc } from '../core/format.js';
import { t } from '../core/i18n.js';
import { refRoute } from '../render/refs.js';
import { confirmModal, toast } from './modal.js';

// An adapter receives an identity, never a command from message text.
// Only a deliberate action on a selected result opens an operation.
const adapters = new Map();
const enc = encodeURIComponent;
export function registerMentionAdapter(kind, adapter) {
  if (adapters.has(kind)) throw new Error('Duplicate mention adapter: ' + kind);
  adapters.set(kind, adapter);
}

// Shortcuts are opt-in. The server resolves each selector against the
// caller's visible objects and rechecks the canonical ref at send time.
export function mentionFilter(query) {
  const types = [...adapters].filter(([, a]) => a.selector)
    .sort(([, a], [, b]) => (b.priority || 0) - (a.priority || 0));
  const [, head, rest] = query.trimStart().match(/^([^/:：\s]*)(?:[/:：\s]+(.*))?$/u) || [];
  const selected = types.find(([kind, a]) => [kind, a.selector, ...(a.aliases || [])]
    .some(word => word.toLowerCase() === head?.toLowerCase()));
  return {
    selectors: types.map(([, a]) => a.selector),
    kind: selected?.[0], selector: selected?.[1].selector || '',
    term: selected ? rest || '' : query,
  };
}

export function mentionModel(ref) {
  const kind = ref.split('/')[0];
  const adapter = adapters.get(kind) || adapters.get('*');
  const tail = ref.slice(kind.length + 1);
  const i = adapter.path ? tail.indexOf('/') : tail.lastIndexOf('/');
  if (i < 1 || i === tail.length - 1) return null;
  const key = { ref, kind, scope: tail.slice(0, i), name: tail.slice(i + 1) };
  return { ...key, label: t(adapter.label || kind), href: '#/' + adapter.route(key),
    selector: adapter.selector, recipient: adapter.recipient, action: adapter.action, open: adapter.open };
}

registerMentionAdapter('*', { route: x => refRoute(x.kind, x.scope, x.name) });
registerMentionAdapter('DesignDoc', { label: '设计文档', path: true,
  route: x => 'designdoc/' + enc(x.scope) + '/' + enc(x.name) });
registerMentionAdapter('WorkSession', { label: '工作会话', path: true, route: x => 'headless/' + enc(x.name) });
registerMentionAdapter('SessionLog', { label: '会话归档', route: x => refRoute(x.kind, x.scope, x.name) });
registerMentionAdapter('Approval', { label: '审批', path: true,
  route: x => x.scope === 'pending' ? 'approval/' + enc(x.name) : 'activity/approvals?q=' + enc(x.name.slice(x.name.indexOf('/') + 1)) });
registerMentionAdapter('Agent', { selector: 'agent', aliases: ['智能体'], priority: 4, recipient: true,
  label: 'Agent', route: x => refRoute(x.kind, x.scope, x.name),
  action: '发给此 Agent', open: ({ item, chooseAgent }) => chooseAgent(item) });
registerMentionAdapter('Run', { label: 'Run', route: x => 'wf/' + enc(x.scope) + '/r/' + enc(x.name), action: '操作运行', open: runPanel });
registerMentionAdapter('ServiceDesc', { selector: 'system', aliases: ['系统', 'sytem'], priority: 5,
  label: '系统', route: x => 'concepts?system=' + enc(x.name),
  action: '修改状态', open: systemPanel });

export function referenceLinks(sources, toAgent) {
  return (sources || []).map(src => {
    const m = mentionModel(String(src?.ref || ''));
    return m ? '<a class="mention-link" href="' + esc(m.href) + '" title="' + esc(src.ref + ' · ' + src.revision) +
      '">@' + esc((m.ref === toAgent ? t('本条发给') : m.label) + ' · ' + m.name) + '</a>' : '';
  }).join('');
}

async function runPanel({ item, ctx, panel, close }) {
  const { runActionsHtml, performRunAction } = await import('./run-actions.js');
  const result = await ctx.api.workflowRunTrace(Number(item.name));
  if (!panel.isConnected) return;
  const run = result?.data?.run;
  if (!result?.ok || String(run?.run) !== item.name || run.workflow !== item.scope) throw new Error(t('运行不可用'));
  panel.innerHTML = '<strong>' + esc('#' + run.run + ' · ' + run.workflow + ' · ' + run.status) + '</strong>' +
    (runActionsHtml(run) || '<span>' + esc(t('当前没有可用操作')) + '</span>') +
    '<a class="lk" href="' + esc(item.href) + '">' + esc(t('查看运行')) + '</a>';
  for (const button of panel.querySelectorAll('[data-run-action]')) button.onclick = async () => {
    if (!panel.isConnected || ctx.signal?.aborted) return;
    if (['pause', 'resume'].includes(button.dataset.runAction) && run.status !== 'failed') {
      const label = button.textContent.trim();
      if (!await confirmModal({ title: label + ' · #' + run.run, body: esc(run.workflow + ' · ' + run.status), confirmText: label })) return;
    }
    await performRunAction(button, run, ctx, close);
  };
}

async function systemPanel({ item, ctx, panel, close }) {
  const { planHTML } = await import('./concepts.js');
  const result = await ctx.api.concepts(ctx.signal);
  if (!panel.isConnected) return;
  const system = result?.data?.systems?.find(x => x.name === item.name);
  if (!result?.ok || !system) throw new Error(t('系统不可用'));
  const rules = result.data.lifecycle?.states || [];
  const next = rules.find(r => r.state === system.state)?.next || [];
  panel.innerHTML = '<strong>' + esc(system.name + ' · ' + system.state) + '</strong>' +
    next.map(state => '<button type="button" class="btn btn-secondary sm" data-transition="' + esc(state) + '">' +
      esc(rules.find(r => r.state === state)?.action || state) + '</button>').join('') +
    '<a class="lk" href="' + esc(item.href) + '">' + esc(t('系统管理')) + '</a>';
  const buttons = panel.querySelectorAll('[data-transition]');
  for (const button of buttons) button.onclick = async () => {
    const body = { operation: 'state', system: item.name, state: button.dataset.transition };
    buttons.forEach(b => { b.disabled = true; });
    try {
      const result = await ctx.api.lifecycle(body);
      if (!panel.isConnected || ctx.signal?.aborted) return;
      const plan = result?.data;
      if (!result?.ok || !plan?.digest || plan.blockers?.length) {
        throw new Error(plan?.blockers?.join(' · ') || result?.error || t('无法执行此变更'));
      }
      const ok = await confirmModal({ title: item.name + ' · ' + system.state + ' → ' + body.state,
        body: planHTML(plan), confirmText: t('确认执行此计划') });
      if (!ok || ctx.signal?.aborted || !panel.isConnected) return;
      const applied = await ctx.api.lifecycle({ ...body, confirm: plan.digest });
      if (!applied?.ok) throw new Error(applied?.error || t('变更失败，请重新预览'));
      close();
      toast(esc(t('已提交变更计划')), 'accent');
      await ctx.refreshVisibility?.();
    } catch (error) { toast(esc(error.message), 'error'); }
    finally { buttons.forEach(b => { b.disabled = false; }); }
  };
}
