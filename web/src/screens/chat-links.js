/* chat-links.js —— 会话屏关联任务背景卡（R-UX-10 2026-11-28 用户裁决：session 能看到相应的
 * 任务——workflow 节点的描述背景；R-UX-9 双向链接同口径）。快照反查 Task.agentSession ∪
 * 事件 agentSession → 任务背景卡（title/phase/summary/来源 workflow）+事件 chips；
 * 无关联=诚实空态。纯函数零 DOM（node 单测直测）；一切动态文本过 esc——零原文直插。 */
import { esc, trunc } from '../core/format.js';
import { safeLink } from '../render/chips.js';
import { runGrantedInLedger, runTerminalIn } from './approvals-model.js';
import { t as tr } from '../core/i18n.js';

/** 会话 → 关联任务行（纯函数）。 */
export function sessionTasksOf(store, sessionId) {
  const sid = String(sessionId || '');
  if (!sid) return [];
  return (store.tasks() || []).filter((t) =>
    String((t && t.status && (t.status.agentSession || t.status.sessionId)) || '') === sid
  ).slice(0, 3).map((t) => ({
    id: String((t && t.scope) || 'global') + '/' + String((t && t.name) || ''),
    title: String((t && t.spec && t.spec.title) || (t && t.name) || ''),
    phase: String((t && t.status && (t.status.phase || t.status)) || ''),
    summary: String((t && t.spec && (t.spec.summary || t.spec.title)) || ''),
    source: String((t && t.spec && (t.spec.source || t.spec.sourceRef)) || ''),
  }));
}

export function sessBacklinksHtml(store, sessionId, opts) {
  const sid = String(sessionId || '');
  if (!sid) return '';
  const tasks = sessionTasksOf(store, sid);
  const runs = (typeof store.runs === 'function' ? store.runs() || [] : [])
    .filter((run) => String(run?.sessionId || run?.agentSession || '') === sid || run?.involved === 'Session/cored/' + sid);
  const runNumbers = new Set(runs.map((run) => String(run.run ?? run.no ?? '')).filter(Boolean));
  const relatedEvents = (store.events() || []).filter((event) => {
    if (!event) return false;
    return String(event.agentSession || event.session || '') === sid ||
      event.involved === 'Session/cored/' + sid || runNumbers.has(String(event.run ?? event.targetRun ?? ''));
  });
  const evs = relatedEvents.slice(0, 4);
  const auditRuns = runs.filter((run) => run.workflow === 'chat-page-self-check' && Number(run.run) > 0)
    .sort((a, b) => Number(b.run) - Number(a.run));
  const auditLink = auditRuns.length ? '<div class="small" data-session-visual-audit><a class="chip acc tiny" href="#/wf/chat-page-self-check/r/' +
    encodeURIComponent(auditRuns[0].run) + '">' + esc(tr('最近一次页面自检')) + '</a></div>' : '';
  const runActions = runs.filter((run) => run.workflow && Number(run.run) > 0 &&
    run.phase === 'Paused' && (run.status || run.state) === 'suspended' &&
    run.suspendWhy === 'escalate' && !runGrantedInLedger(store, run) && !runTerminalIn(store, run))
    .map((run) => {
      const key = 'run|' + run.workflow + '#' + run.run;
      return '<div class="small" data-session-escalation>' +
        esc(tr('非内容审批。继续将放行这次暂停的运行。')) + ' ' +
        '<a class="chip acc tiny" href="#/approval/' + encodeURIComponent(key) + '">' +
        esc(tr('处理暂停')) + '</a></div>';
    }).join('');
  const waitingRuns = new Set(runs.filter((run) => (run.status || run.state) === 'suspended' &&
    run.suspendWhy === 'agent-cli').map((run) => String(run.run ?? run.no ?? '')).filter(Boolean));
  const login = relatedEvents.find((event) => event.type === 'OpenAILoginRequired' &&
    waitingRuns.has(String(event.run ?? event.targetRun ?? '')));
  const loginUrl = String(login?.note || '').trim();
  const loginHelp = /^https?:\/\//i.test(loginUrl)
    ? '<div class="small" data-session-provider-login>' + esc(tr('此运行正在等待授权。')) + ' ' +
      safeLink(tr('打开登录链接'), loginUrl) + '</div>' : '';
  // 任务背景卡（R-UX-10：任务 title/相位/summary/来源 workflow 节点描述——不是裸 id 词形）
  const taskCards = tasks.map((t) =>
    '<div class="mini-row"><div class="mr-main"><div>' +
    (t.phase ? '<span class="chip acc tiny">' + esc(t.phase) + '</span> ' : '') +
    '<b>' + esc(trunc(t.title || t.id, 44)) + '</b></div>' +
    '<div class="mr-sub small">' +
    (t.summary && t.summary !== t.title ? esc(trunc(t.summary, 120)) + '<br>' : '') +
    (t.source ? esc(tr('来源：')) + '<span class="mono">' + esc(trunc(t.source, 64)) + '</span> · ' : '') +
    esc(tr('id ')) + '<span class="mono">' + esc(trunc(t.id, 48)) + '</span></div></div>' +
    '<span class="w-ev-time">' +
    '<span class="chip acc tiny click" data-go="task/' + encodeURIComponent(t.id) + '" title="' + esc(t.id) + tr('——任务详情') + '">' + esc(tr('任务详情')) + '</span></span></div>'
  ).join('');
  const evChips = evs.map((e) =>
    '<span class="chip mute tiny click" data-go="event/' + encodeURIComponent(String(e.eventId ?? e.id ?? '')) + '" title="' + esc(tr('事件详情')) + '">' +
    esc(trunc(String(e.type || ''), 26)) + '</span>').join(' ');
  if (!taskCards && !evChips && !runActions && !loginHelp && !auditLink) {
    /* #232：会话详情头部已有可操作的目标对象入口（未绑定 · 点此选择），不再叠加
     * 「无在册关联」死词形；其他调用面（无 opts）保持既有诚实空态。 */
    if (opts && opts.unbound === false) return '';
    return '<div class="small faint" data-sess-backlinks="1">' + esc(tr('无在册关联——这是独立会话。')) + '</div>';
  }
  return '<div data-sess-backlinks="1">' + runActions + loginHelp + auditLink +
    (taskCards ? '<div class="small faint" style="margin-bottom:4px">' + esc(tr('执行的任务（本会话由任务拉起——背景如下）')) + '</div>' + taskCards : '') +
    (evChips ? '<div class="small" style="margin-top:' + (taskCards ? '8' : '0') + 'px"><span class="faint">' + esc(tr('关联事件：')) + '</span> ' + evChips + '</div>' : '') +
    '</div>';
}

export function reviewIssueURL(rawRepo, gaps) {
  const repo = String(rawRepo || '').trim();
  if (!/^[A-Za-z0-9][A-Za-z0-9-]*\/[A-Za-z0-9_.-]+$/.test(repo) || !gaps.length) return '';
  const [owner, name] = repo.split('/');
  if (name === '.' || name === '..') return '';
  const title = trunc(String(gaps[0].requirement || ''), 100);
  if (!title) return '';
  const url = new URL('https://github.com/' + encodeURIComponent(owner) + '/' + encodeURIComponent(name) + '/issues/new');
  url.searchParams.set('title', title);
  const body = gaps.map((row) => '- ' + row.requirement + '\n  ' + row.evidence).join('\n');
  url.searchParams.set('body', body.slice(0, 2400));
  return url.toString();
}
