import { esc } from '../core/format.js';
import { t } from '../core/i18n.js';

const working = { document:'同步文档中', bootstrap:'初始化中', development:'开发中', operations:'维护中', deployment:'部署中', verification:'验证中' };
const waiting = {
  Planned:'待确认', AwaitingRecovery:'失败待恢复', AwaitingEvidence:'等待退出回执', NeedsReview:'等待审核',
  AwaitingApproval:'等待审核', AwaitingBinding:'等待绑定', Dispatching:'派发中', Blocked:'已阻塞',
};

// The lifecycle goal stays in effect while a stopped run awaits a decision.
export function activityLabel(system) {
  if (system.state !== 'syncing') return '';
  if (system.waitingFor?.startsWith('system_capacity/')) return t('等待并发名额');
  const stage = system.stageState;
  if (system.preapproved && system.planPhase==='NeedsReview') return t('已审核，等待执行');
  if (system.planPhase==='Planned') return t(waiting.Planned);
  if (Object.hasOwn(waiting, stage)) return t(waiting[stage]);
  if (Object.hasOwn(waiting, system.planPhase)) return t(waiting[system.planPhase]);
  if (stage === 'Running' && system.planPhase === 'Running') return t(working[system.stageKind] || '执行中');
  return t('等待推进');
}

export function activityPanel(systems, selected) {
  if (!systems) return '';
  const groups = new Map();
  for (const [name, s] of Object.entries(systems)) {
    if (selected && name !== selected) continue;
    const label = activityLabel(s);
    if (!label) continue;
    const links = groups.get(label) || [];
    const run = Number(s.stageRun);
    const route = run > 0 ? 'workflows?run=' + run : 'concepts?tab=plans&system=' + encodeURIComponent(name);
    links.push(`<a class="lk" href="#/${route}">${esc(name)}${run > 0 ? ' #' + run : ''}</a>`);
    groups.set(label, links);
  }
  if (!groups.size) return '';
  return `<div class="wf-system-activity">${Array.from(groups, ([label, links]) =>
    `<details${selected ? ' open' : ''}><summary>${esc(label)} · ${links.length}</summary><div>${links.join(' · ')}</div></details>`
  ).join('')}</div>`;
}
