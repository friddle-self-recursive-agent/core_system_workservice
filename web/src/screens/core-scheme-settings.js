import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { listRoute, listStateOf } from '../core/paged-list.js';
import { objRoute } from '../render/chips.js';
import { filterRail } from '../render/list-filters.js';
import { CORE_SCHEME_REF, schemeButton, schemeValue, showSettingsScheme } from './settings-scheme-view.js';

export const groupsOfSettings = {
  taskScheduler: ['任务调度', '配置任务调度器是否运行、可以同时执行多少任务，以及失败重试的上限。'],
  scheduler: ['工作流调度', '控制定时巡检、工作流推进和巡检发现转议题的频率与门槛。'],
  runGovernance: ['运行治理', '控制工作流运行的受理速度、节点超时和历史归档。'],
  nodeExecute: ['节点执行', '控制工作流能否使用 NodeExecute 执行单元。'],
  connectops: ['连接执行', '控制工作流能否调用连接层执行交付操作。'],
  approval: ['审批', '设置审批等待时间，以及哪些低风险提案允许自动通过。'],
  innerJudge: ['事件判定', '选择负责判定的 Agent，并限制单次调用时间。'],
  verify: ['验证产物', '选择页面审计产生的验收报告和工作流计划是否保存，以及如何命名。'],
  sessionWatch: ['会话监控', '设置会话的心跳、停滞判定和自愈升级条件。'],
  ghIssueWatch: ['议题监控', '设置议题变化是否转成事件，以及扫描时每页取多少条。'],
  notify: ['通知', '设置通知的等级、去重、推送范围和事件唤醒。'],
  outbound: ['出站请求', '限制每次出站请求可以等待多久。'],
  metrics: ['指标', '设置指标采样窗口，以及阈值命中时是否发出事件。'],
  pageAudit: ['页面巡检', '设置巡检证据保存位置。'],
  surfaces: ['远程界面', '设置远程终端、网页、屏幕与文件界面的到期、票据、控制权与打开方式策略。'],
};

const fieldCopy = {
  'taskScheduler.enabled': ['启用任务调度', '控制任务调度器是否派发新任务。'],
  'taskScheduler.maxConcurrent': ['全局并行任务上限', '整个系统可同时运行的任务数。还要满足服务及仓库限额。'],
  'taskScheduler.perService': ['同一服务的并行上限', '同一服务可同时运行的任务数。'],
  'taskScheduler.perRepo': ['同一仓库的并行上限', '同一代码仓库可同时运行的任务数。设为 1 时，该仓库内的任务逐个运行。'],
  'taskScheduler.maxAttempts': ['任务尝试次数上限', '任务达到尝试次数上限后进入失败状态。'],
  'scheduler.reconcileInterval': ['定时巡检间隔', '多久发出一次定时巡检事件。设为 0 会关闭该事件源。'],
  'scheduler.advanceInterval': ['工作流推进间隔', '多久检查并推进一次工作流的当前阶段。设为 0 会关闭定时推进。'],
  'scheduler.autoAudit.interval': ['问题巡检间隔', '多久运行一次自动问题巡检。设为 0 会关闭自动巡检。'],
  'scheduler.autoAudit.max': ['单轮巡检可提交的议题数', '每轮自动巡检中允许提交的议题数量。'],
  'scheduler.autoAudit.minCount': ['合并成议题的最少样本数', '同类问题至少出现多少次，才会形成一条议题。'],
  'scheduler.autoAudit.dedup': ['重复问题的合并窗口', '在这段时间内合并相同的问题。'],
  'scheduler.autoAudit.repo': ['接收议题的仓库', '指定自动巡检生成议题的目标仓库。'],
  'scheduler.autoAudit.owner': ['议题仓库的所有者', '指定目标仓库所属的组织或所有者。'],
  'scheduler.autoAudit.publish': ['提交议题后发出事件', '在成功提交议题后发出对应事件。'],
  'scheduler.autoAudit.dryRun': ['仅生成议题草稿', '开启后生成巡检结果供核对，不会向目标仓库提交议题。'],
  'scheduler.autoAudit.state': ['议题去重记录位置', '保存已经处理过的问题签名，用于后续巡检去重。'],
  'runGovernance.sweep.apply': ['自动处理超时运行', '开启后允许清查流程处理超时运行。关闭时只汇总候选。'],
  'runGovernance.sweep.archiveDays': ['终态运行清理天数', '默认 0，保留运行和专属工作区，便于复用。设为正数后，按启动时间清理超过该天数的已结束运行及其专属资源。'],
  'runGovernance.sweep.stuckTTL': ['运行无进展判定时间', '运行超过这段时间未推进时，列入清查候选。'],
  'runGovernance.runRate.max': ['每个限速窗口受理的运行数', '每个限速窗口内允许受理的运行数。设为 0 会关闭限速。'],
  'runGovernance.runRate.window': ['运行限速窗口', '用来计算已受理运行数的时间窗口。'],
  'runGovernance.nodeExecute.timeout': ['单个节点执行超时', '单个节点一次执行可用的时间。'],
  'runGovernance.ingest.semanticDedup': ['相似升级事件去重', '合并含义相近的升级事件。'],
  'nodeExecute.run': ['启用节点执行单元', '控制工作流是否可以通过 NodeExecute 执行节点。'],
  'connectops.run': ['启用连接交付执行', '控制工作流是否可以调用连接层执行交付操作。'],
  'approval.timeout': ['审批等待上限', '全局审批等待时限，具体工作流可以单独覆盖。'],
  'approval.proposalAutoApprove': ['可自动通过的提案优先级', '填写允许自动通过的提案优先级。留空时由人工审批。'],
  'innerJudge.agent': ['负责事件判定的 Agent', '指定处理事件判断请求时使用的 Agent。'],
  'innerJudge.timeout': ['单次事件判定超时', '设置每次事件判断请求的等待时间。'],
  'verify.report.write': ['保存验收报告', '开启后，页面巡检结果会保存为 VerifyReport 对象。'],
  'verify.report.name': ['验收报告命名模板', '用来命名验收报告，{run} 会替换为工作流运行编号。'],
  'verify.plan.write': ['保存工作流计划', '开启后，将巡检判断产生的计划保存为 WorkflowPlan 对象。'],
  'verify.plan.name': ['工作流计划命名模板', '用来命名同一次运行产生的工作流计划。'],
  'sessionWatch.interval': ['会话扫描间隔', '监控程序多久检查一次会话。设为 0 会关闭定时检查。'],
  'sessionWatch.heartbeat': ['心跳发出间隔', '多久发出一次底层心跳事件。设为 0 会关闭定时心跳。'],
  'sessionWatch.stallThreshold': ['会话无进展判定时间', '会话多久没有进展后，判为停滞。'],
  'sessionWatch.healRetryLimit': ['触发升级前的自愈次数', '同一会话连续自愈失败达到该次数后，升级处理。'],
  'sessionWatch.healWord': ['首次自愈指令', '会话停滞时，首次自愈使用的提示文本。'],
  'ghIssueWatch.watchSource': ['将议题变化转为事件', '开启后，监听到的议题变化会进入事件流。'],
  'ghIssueWatch.perPage': ['每页扫描议题数', '每一页扫描多少条议题。'],
  'notify.dedupWindow': ['通知合并时间', '这段时间内相同通知合并，避免重复发送。'],
  'notify.minLevel': ['最低通知等级', '至少达到这个级别才发送通知。留空时不按级别过滤。'],
  'notify.pushEvents': ['允许推送的事件', '列出允许推送给用户的事件类型。留空时默认不推送。'],
  'notify.wake.cooldown': ['事件唤醒冷却时间', '控制两次事件唤醒的最短间隔。设为 0 会关闭节流。'],
  'notify.wake.types': ['允许唤醒任务的事件', '决定哪些事件可以唤醒任务。留空时使用事件类型的唤醒配置。'],
  'outbound.timeout': ['单次出站请求超时', '一次出站请求最多等待多久。'],
  'metrics.source': ['将指标阈值命中转为事件', '开启后，超过阈值的指标会发出事件。'],
  'metrics.window': ['指标采样窗口', '用这段时间的采样计算指标。'],
  'pageAudit.evidenceDir': ['巡检证据目录', '保存巡检截图和证据的目录。'],
  'surfaces.enabled': ['启用远程界面', '关闭后不再受理新的远程界面请求。'],
  'surfaces.ttl': ['界面有效期', '界面超过这个时间自动过期并释放执行机资源。'],
  'surfaces.ticketTTL': ['访问票据有效期', '打开界面使用的票据最长有效时间。'],
  'surfaces.maxActivePerRun': ['单次运行活动界面上限', '同一次运行最多同时打开多少个界面。'],
  'surfaces.singleController': ['单一控制者', '同一界面同一时刻只允许一个用户操作，其他用户只读观察。'],
  'surfaces.allowTakeover': ['允许接管控制权', '允许用户在助手与本人之间交接界面控制权。'],
  'surfaces.open.default': ['默认打开方式', '远程页面默认显示为卡片、弹窗、新标签或拒绝。'],
  'surfaces.open.autoPopup': ['自动弹窗策略', '决定哪些来源的新界面请求可以自动弹出，外部来源默认不自动弹。'],
  'surfaces.open.requireUserGesture': ['需要用户点击', '打开外部页面或弹窗前要求用户主动点击。'],
  'surfaces.open.blockPrivateNetwork': ['禁止私有网段外跳', '拒绝跳转到回环地址或内网地址。'],
  'surfaces.open.displayDestination': ['显示目标域名', '跳转前向用户显示真实目标域名。'],
  'surfaces.trust.externalConnector.autoPopup': ['外部来源自动弹窗', '默认关闭；关闭时外部连接器界面请求只出卡片。'],
};

export function coreFieldsOf(data, group) {
  // A path can appear in multiple server lists (e.g. pageAudit.evidenceDir) but has only one value.
  const fields = new Map();
  for (const field of data.fields || []) {
    if (field.path.startsWith(group + '.')) fields.set(field.path, field);
  }
  return Array.from(fields.values(), (field) => {
    const [label, help] = fieldCopy[field.path] || [
      field.path.split('.').at(-1), String(field.desc || '').replace(/（兼容 (?:flag|env) [^）]+）/g, ''),
    ];
    const format = { int: '整数', bool: '开关', duration: '时长，例如 30s 或 5m', string: '文本' }[field.type];
    const minimum = Number.isInteger(field.min) ? ' · ' + tr('最小值') + ' ' + String(field.min) : '';
    return {
      path: 'spec.runtime.' + field.path, label,
      help: [tr(help), format ? tr(format) + minimum : ''].filter(Boolean).join(' · '),
      value: data.values?.[group]?.[field.path.slice(group.length + 1)],
      hotReload: field.hotReload,
    };
  });
}

function runtimeProjection(fields) {
  const runtime = Object.create(null);
  for (const field of fields) {
    const parts = field.path.split('.').slice(2);
    const leaf = parts.pop();
    const target = parts.reduce((item, part) => item[part] ??= Object.create(null), runtime);
    target[leaf] = field.value ?? null;
  }
  return { spec: { runtime } };
}

const route = objRoute('Scheme', 'builtin', 'default');

export async function mountCoreScheme(host, ctx, admin) {
  host.innerHTML = '<p class="workspace-document small faint" role="status">' + esc(tr('读取中…')) + '</p>';
  const [scheme, tunable] = (await Promise.allSettled([
    ctx.api.object('Scheme', 'builtin', 'default', { editor: true, signal: ctx.signal }),
    ctx.api.request('v1/scheme/tunable', { signal: ctx.signal }),
  ])).map((result) => result.value);
  if (!host.isConnected || ctx.signal?.aborted) return;
  const data = tunable?.ok ? tunable.data || {} : {};
  const values = data.values || {};
  const groups = [...Object.keys(groupsOfSettings).filter((group) => Object.hasOwn(values, group)),
    ...Object.keys(values).filter((group) => !Object.hasOwn(groupsOfSettings, group))];
  const editable = admin && scheme?.data?.editable !== false;
  const objectRoute = scheme?.ok ? listRoute(route, { from: 'system/scheme' }) : '';
  const editRoute = editable && objectRoute ? listRoute(route + '/edit', { from: 'system/scheme' }) : '';
  const action = editRoute ? '<a class="btn btn-primary sm" href="#/' + esc(editRoute) + '">' + esc(tr('编辑核心 Scheme')) + '</a>' : '';
  const heading = '<div class="workspace-section-heading"><div class="workspace-row-line"><h2>' + esc(tr('运行配置')) +
    '</h2><code class="settings-ref tiny faint">' + esc(CORE_SCHEME_REF) + '</code></div>' +
    '<div class="settings-core-actions">' + (groups.length ? schemeButton('查看本组 Scheme') : '') + action + '</div></div>';
  if (!groups.length) {
    host.innerHTML = heading + '<p class="workspace-document small faint">' +
      esc(tr(tunable?.ok ? '暂无可调配置' : '运行配置暂不可读')) + '</p>';
    return;
  }
  const modules = groups.map(group => {
    const [label, description] = Object.hasOwn(groupsOfSettings, group) ? groupsOfSettings[group] : [group, ''];
    return { group, label: tr(label), description: tr(description), settings: coreFieldsOf(data, group) };
  });
  const { location, history } = host.ownerDocument.defaultView;
  const query = { ...listStateOf(location.hash), ...ctx.query };
  let active = Math.max(0, groups.indexOf(query.group));
  const rail = filterRail({
    name: 'group', label: tr('运行模块'), value: groups[active],
    route: group => listRoute('system/scheme', { ...query, group }),
    options: modules.map(({ group, label, settings }) => [group, label, settings.length]),
  });
  host.innerHTML = heading + '<div class="settings-core-layout">' + rail + '<div data-core-fields></div></div>';
  const links = host.querySelectorAll('.list-filter-rail nav a');
  const picker = host.querySelector('select[name="group"]');
  const fields = host.querySelector('[data-core-fields]');
  function renderFields() {
    const { label, description, settings } = modules[active];
    fields.innerHTML = '<div class="settings-group-heading"><h3>' + esc(label) + '</h3>' +
      (description ? '<p>' + esc(description) + '</p>' : '') + '</div><ul class="workspace-list">' +
      settings.map((field) => '<li class="workspace-list-row"><div class="workspace-list-copy">' +
        '<div class="workspace-row-title">' + esc(tr(field.label)) + '</div><code class="settings-ref tiny faint">' + esc(field.path) + '</code>' +
        (field.help ? '<p>' + esc(field.help) + '</p>' : '') + '</div><div class="workspace-row-tags"><span>' +
        esc(schemeValue(field.value)) + '</span><span class="chip tiny ' + (field.hotReload ? 'ok' : 'warn') + '">' +
        esc(tr(field.hotReload ? '保存后自动生效' : '重启后生效')) + '</span></div></li>').join('') + '</ul>';
  }
  // The response already includes every module. Switch in place and keep the deep link shareable.
  function select(index) {
    if (!modules[index] || index === active) return;
    links[active].removeAttribute('aria-current');
    active = index;
    links[active].setAttribute('aria-current', 'page');
    picker.value = groups[active];
    renderFields();
    history.replaceState(history.state, '', links[active].hash);
    host.querySelector('.workspace-section-heading').scrollIntoView({ block: 'nearest' });
  }
  links.forEach((link, index) => link.addEventListener('click', event => {
    if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    select(index);
  }));
  picker.addEventListener('change', () => select(picker.selectedIndex));
  host.querySelector('[data-settings-scheme]').addEventListener('click', () => {
    const { label, description, settings } = modules[active];
    void showSettingsScheme({
      title: tr(label) + ' Scheme', description: tr(description), ref: CORE_SCHEME_REF,
      fields: settings, document: runtimeProjection(settings), route: objectRoute, editable: false,
    });
  });
  renderFields();
}
