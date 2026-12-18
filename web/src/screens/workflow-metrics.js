import { esc } from '../core/format.js';
import { t } from '../core/i18n.js';
import { screenHead, skeletonRows } from '../render/chips.js';
import { devopsTabsHtml } from './devops-tabs.js';
import { runStatusWord } from './run-identity.js';

const route = 'metrics/workflows';
const apiPath = 'v1/metrics/workflows';
const datePattern = /^\d{4}-\d{2}-\d{2}$/;
const zones = ['UTC', 'Asia/Shanghai', 'America/Los_Angeles', 'Europe/Berlin'];
const defaults = { range: '7d', sort: 'runs' };
const ranges = { '24h': '最近 24 小时', '7d': '最近 7 天', '30d': '最近 30 天', custom: '自选日期' };
const results = { '': '全部结果', completed: '已结束', succeeded: '已完成', failed: '失败',
  canceled: '已取消', active: '在途', waiting: '等待中' };
const sorts = { runs: '运行次数', duration: 'P95 耗时', token: '已记录 Token', coverage: '用量覆盖率', name: '名称' };
const coverageNames = { '': '全部覆盖状态', complete: '已记录', partial: '部分记录', missing: '无记录' };
const usageNames = { complete: '已记录', partial: '部分记录', limited: '保留片段', pending: '待回执', missing: '无记录' };
const phaseNames = {
  Idle: '排队', Planning: '规划', Analyzing: '分析', AwaitingApproval: '等待审批',
  Executing: '执行', Verifying: '验收', Reporting: '报告', Deploying: '部署',
  Failed: '失败', InSync: '已完成', Paused: '等待恢复',
};
const viewCache = new WeakMap();
const dateNumber = (d) => Number(new Date(d));
const numeric = (value) => value !== null && value !== undefined && Number.isFinite(Number(value));
const number = (value) => numeric(value) ? Number(value).toLocaleString() : '—';
const phaseLabel = (phase) => t(phaseNames[phase] || phase || '无记录');
const scopeLabel = (scope) => t(({ unknown: '范围未知', builtin: '内置', global: '全局' })[scope] || scope);
const timestamp = (value, zone) => value && numeric(dateNumber(value))
  ? new Intl.DateTimeFormat(undefined, { dateStyle: 'short', timeStyle: 'short', timeZone: zone }).format(new Date(value)) : '—';

function timezone(value) {
  try {
    const parts = new Intl.DateTimeFormat('en', { timeZone: value || undefined }).resolvedOptions();
    return parts.timeZone || 'UTC';
  } catch {
    return 'UTC';
  }
}

function shiftedDate(day, offset) {
  const date = new Date(day + 'T00:00:00Z');
  if (!numeric(+date)) return '';
  date.setUTCDate(date.getUTCDate() + offset);
  return date.toISOString().slice(0, 10);
}

function dateInZone(now, zone) {
  const parts = new Intl.DateTimeFormat('en', { timeZone: zone, year: 'numeric', month: '2-digit', day: '2-digit' })
    .formatToParts(now);
  const values = Object.fromEntries(parts.map(({ type, value }) => [type, value]));
  return [values.year, values.month, values.day].join('-');
}

export function metricOptions(hash, now = new Date()) {
  const q = new URLSearchParams(String(hash || '').split('?')[1] || '');
  const zone = timezone(q.get('tz'));
  const today = dateInZone(now, zone);
  const range = Object.hasOwn(ranges, q.get('range')) ? q.get('range') :
    datePattern.test(q.get('from') || '') && datePattern.test(q.get('to') || '') ? 'custom' : defaults.range;
  const from = q.get('from') || shiftedDate(today, -6);
  const to = q.get('to') || today;
  const sort = Object.hasOwn(sorts, q.get('sort')) ? q.get('sort') : defaults.sort;
  return {
    range, zone, today, from, to, sort, now, search: q.get('q') || '',
    scope: q.get('scope') || '', wf: q.get('wf') || '',
    status: Object.hasOwn(results, q.get('status')) ? q.get('status') : '',
    coverage: Object.hasOwn(coverageNames, q.get('coverage')) ? q.get('coverage') : '',
    day: datePattern.test(q.get('day') || '') ? q.get('day') : '',
    run: /^\d+$/.test(q.get('run') || '') ? q.get('run') : '',
  };
}

export function metricQuery(options) {
  const { range, today, zone, now } = options;
  const query = new URLSearchParams({ tz: zone, exclusive: '1' });
  if (range === '24h') {
    query.set('from', new Date(+now - 86400000).toISOString());
    query.set('to', now.toISOString());
  } else {
    const first = range === 'custom' ? options.from : shiftedDate(today, range === '30d' ? -29 : -6);
    const last = range === 'custom' ? options.to : today;
    if (!datePattern.test(first) || !datePattern.test(last) || shiftedDate(first, 0) !== first ||
      shiftedDate(last, 0) !== last || first > last || numeric(dateNumber(last)) && dateNumber(last) - dateNumber(first) > 366 * 86400000) {
      return null;
    }
    query.set('from', first);
    query.set('to', shiftedDate(last, 1));
  }
  if (options.status) query.set('status', options.status);
  return query;
}

function calendarDays(days, options, query) {
  const indexed = new Map(days.map(day => [day.day, day]));
  const from = options.range === '24h' ? dateInZone(new Date(query.get('from')), options.zone) : query.get('from');
  const to = options.range === '24h' ? options.today : shiftedDate(query.get('to'), -1);
  const result = [];
  for (let day = from; day && day <= to; day = shiftedDate(day, 1)) {
    result.push(indexed.get(day) || { day, runs: 0, durationSamples: 0, recordedCalls: 0 });
  }
  return result;
}

function numberTime(value) {
  if (!numeric(value)) return '—';
  const ms = Math.max(0, Number(value));
  if (ms < 1000) return number(Math.round(ms)) + ' ms';
  if (ms < 60000) return number(Math.round(ms / 100) / 10) + ' s';
  if (ms < 3600000) return number(Math.floor(ms / 60000)) + ' min ' + number(Math.floor(ms / 1000) % 60) + ' s';
  return number(Math.floor(ms / 3600000)) + ' h ' + number(Math.floor(ms / 60000) % 60) + ' min';
}

function timeCell(stats, kind) {
  const value = stats[kind + 'DurationMs'];
  if (!numeric(value)) return '—';
  const lowSample = kind === 'p95' && stats.durationSamples < 20;
  return '<span' + (lowSample ? ' class="faint"' : '') +
    ' title="' + esc(t('已结束且有时长的运行') + ' ' + number(stats.durationSamples)) + '">' +
    esc(numberTime(value)) + '</span>';
}

function optionsHtml(map, selected) {
  return Object.entries(map).map(([key, label]) =>
    '<option value="' + esc(key) + '"' + (key === selected ? ' selected' : '') + '>' + esc(t(label)) + '</option>').join('');
}

function header(options) {
  return screenHead(t('指标'), '', '<span data-wm-updated class="small faint"></span>') +
    devopsTabsHtml(route) +
    '<form class="workflow-metrics-controls" data-wm-form>' +
      '<label>' + esc(t('时间范围')) + '<select name="range">' + optionsHtml(ranges, options.range) + '</select></label>' +
      (options.range === 'custom'
        ? '<label>' + esc(t('开始日期')) + '<input type="date" name="from" required value="' + esc(options.from) + '"></label>' +
          '<label>' + esc(t('结束日期')) + '<input type="date" name="to" required value="' + esc(options.to) + '"></label>'
        : '') +
      '<label>' + esc(t('时区')) + '<select name="tz">' +
        optionsHtml(Object.fromEntries([...new Set([options.zone, ...zones])].map(zone => [zone, zone])), options.zone) + '</select></label>' +
      '<label>' + esc(t('运行结果')) + '<select name="status">' + optionsHtml(results, options.status) + '</select></label>' +
      '<label>' + esc(t('用量覆盖')) + '<select name="coverage">' + optionsHtml(coverageNames, options.coverage) + '</select></label>' +
      '<label>' + esc(t('排序')) + '<select name="sort">' + optionsHtml(sorts, options.sort) + '</select></label>' +
      '<label>' + esc(t('搜索工作流')) + '<input type="search" name="q" value="' + esc(options.search) + '"></label>' +
      '<button type="submit" class="btn btn-secondary sm">' + esc(t('查询')) + '</button>' +
    '</form>';
}

function statLine(summary) {
  const labels = [['运行次数', summary.runs], ['已结束', summary.completeRuns], ['等待中', summary.waitingRuns],
    ['平均完成耗时', numberTime(summary.avgDurationMs)], ['P95 完成耗时', timeCell(summary, 'p95')],
    ['已记录 Token', summary.recordedCalls > 0 ? number(summary.totalTokens) : '—']];
  return '<dl class="workflow-metrics-summary">' + labels.map(([label, value]) =>
    '<div class="card"><dt>' + esc(t(label)) + '</dt><dd>' +
    (label === 'P95 完成耗时' ? value : esc(typeof value === 'number' ? number(value) : value)) + '</dd></div>').join('') + '</dl>';
}

function coverageText(stats) {
  if (!stats.eligibleCalls) return t('无记录');
  return number(stats.recordedCalls) + ' / ' + number(stats.eligibleCalls) +
    (stats.coverageStatus === 'partial' ? ' · ' + t('部分记录') : '');
}

function overviewTable(rows, options) {
  const sortKey = { duration: 'p95DurationMs', token: 'totalTokens', coverage: 'coverage', runs: 'runs' }[options.sort];
  const sorted = [...rows].sort((a, b) =>
    (sortKey ? (Number(b[sortKey] ?? -1) - Number(a[sortKey] ?? -1)) : 0) ||
    String(a.workflow).localeCompare(String(b.workflow)));
  const table = sorted.map(row =>
    '<tr><th scope="row"><button type="button" class="btn btn-ghost sm" data-wm-action="workflow" data-wm-workflow="' + esc(row.workflow) +
      '" data-wm-scope="' + esc(row.scope) + '">' + esc(row.workflow) + '</button>' +
      '<span class="small faint"> ' + esc(scopeLabel(row.scope)) + '</span></th>' +
    '<td>' + number(row.runs) + '</td><td>' + number(row.waitingRuns) + '</td>' +
    '<td>' + timeCell(row, 'p50') + '</td><td>' + timeCell(row, 'p95') + '</td>' +
    '<td>' + (row.recordedCalls > 0 ? number(row.totalTokens) : '—') + '</td>' +
    '<td title="' + esc(t('已回执调用 / 已识别调用')) + '">' + esc(coverageText(row)) + '</td></tr>').join('');
  return '<div class="workflow-metrics-table table-responsive"><table class="table table-hover"><thead><tr>' +
    ['工作流', '运行次数', '等待中', 'P50 耗时', 'P95 耗时', '已记录 Token', '用量覆盖'].map(label =>
      '<th scope="col">' + esc(t(label)) + '</th>').join('') +
    '</tr></thead><tbody>' + table + '</tbody></table></div>';
}

function metricChart(daily, type, selectedDay) {
  const time = type === 'time';
  const title = time ? '完成耗时' : '已记录 Token';
  const marker = (v, max) => numeric(v) ? Math.min(100, Math.max(2, (v / max) * 100)) : 0;
  const amounts = daily.map(day => time ? day.p95DurationMs : day.recordedCalls > 0 ? day.totalTokens : null);
  const max = Math.max(1, ...amounts.map(v => Number(v) || 0));
  const ticks = daily.map((day, i) => {
    const total = amounts[i];
    const first = time ? day.p50DurationMs : day.recordedCalls > 0 ? day.promptTokens : null;
    const secondary = time ? total : day.recordedCalls > 0 ? day.completionTokens : null;
    const detail = time ? 'P50 ' + numberTime(first) + ' · P95 ' + numberTime(total) :
      t('输入') + ' ' + number(first) + ' · ' + t('输出') + ' ' + number(secondary);
    return '<button type="button" data-wm-action="day" data-wm-day="' + esc(day.day) + '" aria-pressed="' + (selectedDay === day.day) +
      '" title="' + esc(day.day + ' ' + detail) + '" class="workflow-metrics-bar">' +
      '<span class="workflow-metrics-bar-stack ' + (time ? 'side-by-side' : '') + '" aria-hidden="true">' +
        '<i data-height="' + marker(first, max) + '"></i><i data-height="' + marker(secondary, max) + '"></i>' +
      '</span><span>' + esc(day.day.slice(5)) + '</span></button>';
  }).join('');
  return '<section class="card workflow-metrics-chart"><h3>' + esc(t(title)) + '</h3>' +
    '<div class="workflow-metrics-legend small faint">' +
      esc(time ? 'P50 / P95' : t('输入 / 输出')) + '</div>' +
    '<div class="workflow-metrics-bars">' + ticks + '</div></section>';
}

function detailedMetrics(row, selectedDay, days) {
  const b = row.business;
  return '<section data-wm-workflow-selected="' + esc(row.workflow) + '"><h2>' + esc(row.workflow) + '</h2>' +
    '<div class="small faint">' + esc(scopeLabel(row.scope) + ' · ' + t('耗时样本') + ' ' + number(row.durationSamples) +
      ' / ' + number(row.completeRuns) + ' · ' + t('完整用量样本') + ' ' + number(row.completeUsageRuns) +
      ' / ' + number(row.observedUsageRuns) + ' · ' + t('已回执调用 / 已识别调用') + ' ' + coverageText(row)) + '</div>' +
    (row.unknownUsageRuns || row.limitedUsageRuns
      ? '<p class="small faint">' + esc(t('无调用证据') + ' ' + number(row.unknownUsageRuns || 0) +
          ' · ' + t('快照保留受限') + ' ' + number(row.limitedUsageRuns || 0)) + '</p>' : '') +
    '<div class="workflow-metrics-charts">' + metricChart(days, 'time', selectedDay) + metricChart(days, 'token', selectedDay) + '</div>' +
    '<details><summary>' + esc(t('按日数据')) + '</summary>' +
      '<div class="workflow-metrics-table table-responsive"><table class="table table-hover"><thead><tr>' +
        ['日期', '运行', '耗时样本', 'P50 耗时', 'P95 耗时', '输入 Token', '输出 Token', '用量覆盖'].map(label =>
          '<th scope="col">' + esc(t(label)) + '</th>').join('') +
      '</tr></thead><tbody>' +
      days.map(d => '<tr><th scope="row"><button type="button" class="btn btn-ghost sm" data-wm-action="day" data-wm-day="' +
        esc(d.day) + '" aria-pressed="' + (d.day === selectedDay) + '">' + esc(d.day) + '</button></th><td>' +
        number(d.runs) + '</td><td>' + number(d.durationSamples) + '</td><td>' + timeCell(d, 'p50') + '</td><td>' +
        timeCell(d, 'p95') + '</td><td>' + (d.recordedCalls ? number(d.promptTokens) : '—') + '</td><td>' +
        (d.recordedCalls ? number(d.completionTokens) : '—') + '</td><td>' + esc(coverageText(d)) + '</td></tr>').join('') +
      '</tbody></table></div></details>' +
    (b || row.contextBytes || row.gaps?.length ? '<details><summary>' + esc(t('更多指标')) + '</summary>' +
      (row.contextBytes ? '<p>' + esc(t('上下文大小') + ' ' + number(row.contextBytes) + ' B') + '</p>' : '') +
      (numeric(row.lowShare) ? '<p>' + esc(t('低相关占比') + ' ' + number(row.lowShare * 100) + '%') + '</p>' : '') +
      (numeric(row.reuseRate) ? '<p>' + esc(t('产物引用复用') + ' ' + number(row.reuseRate * 100) + '%') + '</p>' : '') +
      (b?.verifySamples ? '<p>' + esc(t('一次通过') + ' ' + number(b.firstPassRuns || 0) + ' / ' + number(b.verifySamples)) + '</p>' : '') +
      (b?.verifyBlocks ? '<p>' + esc(t('人工复核推翻') + ' ' + number(b.falsePositives || 0) + ' / ' + number(b.verifyBlocks)) + '</p>' : '') +
      (b?.issueCount && numeric(b.avgTokensPerIssue) ? '<p>' + esc(t('每项 Issue 平均已记录 Token') + ' ' + number(b.avgTokensPerIssue)) + '</p>' : '') +
      (b?.failureClusters?.length ? '<ul>' + b.failureClusters.map(one => '<li>' + esc(one.reason + ' · ' + number(one.count)) + '</li>').join('') + '</ul>' : '') +
      (row.gaps?.length ? '<ul class="small faint">' + row.gaps.map(gap => '<li>' + esc(gap) + '</li>').join('') + '</ul>' : '') +
      '</details>' : '') + '</section>';
}

function runLabel(run) {
  if (run.status === 'triggered') return t('排队中');
  if (run.status === 'failed' || run.status === 'error') return t('失败');
  if (run.status === 'cancelled' || run.status === 'canceled') return t('已取消');
  if (run.status === 'suspended') return run.phase === 'AwaitingApproval' || run.suspendWhy === 'approval'
    ? t('等待审批') : t('等待回执');
  return runStatusWord(run);
}

function usageText(run) {
  return (run.recordedCalls ? number(run.totalTokens) + ' · ' : '') + t(usageNames[run.usageStatus] || '无记录');
}

function runsTable(items, options) {
  return '<div class="workflow-metrics-table table-responsive"><table class="table table-hover"><thead><tr>' +
    ['任务', '开始', '结果', '总经过时间', '最长阶段', 'Token'].map(label => '<th scope="col">' + esc(t(label)) + '</th>').join('') +
    '</tr></thead><tbody>' +
    items.map(run => '<tr><th scope="row"><button type="button" class="btn btn-ghost sm" data-wm-action="run" data-wm-run="' + esc(run.run) + '">' +
      esc(run.title || '#' + run.run) + '</button></th><td>' + esc(timestamp(run.startedAt, options.zone)) +
      '</td><td>' + esc(runLabel(run)) + '</td><td>' + esc(numberTime(run.elapsedMs)) + '</td><td>' +
      (run.longestPhase ? esc(phaseLabel(run.longestPhase) + ' · ' + numberTime(run.longestPhaseMs)) : '—') +
      '</td><td>' + esc(usageText(run)) + '</td></tr>').join('') +
    '</tbody></table></div>';
}

export function metricTimeline(data, now = Date.now()) {
  const start = dateNumber(data.run.startedAt || '');
  const elapsed = data.run.elapsedMs;
  const end = data.run.endedAt ? dateNumber(data.run.endedAt) : numeric(elapsed) ? start + elapsed : now;
  if (!Number.isFinite(start) || !Number.isFinite(end) || end < start ||
    !numeric(elapsed) && !['running', 'suspended', 'triggered'].includes(data.run.status)) return [];
  const segments = [];
  let prev = start;
  let phase = '';
  let label = '';
  for (const h of data.history || []) {
    const at = dateNumber(h.at);
    if (!Number.isFinite(at) || at < prev || at > end) continue;
    if (at > prev) {
      const earlierGap = data.historyLimited && segments.length === 0 && !phase && prev === start;
      const current = phase || h.from;
      segments.push({ from: prev, to: at, phase: earlierGap ? '' : current,
        label: earlierGap ? t('较早阶段无记录') : label || phaseLabel(current), missing: earlierGap });
    }
    prev = at;
    phase = h.to || phase;
    label = /retry|backoff/i.test(h.on || '') ? t('重试等待') : '';
  }
  if (end > prev) {
    segments.push({ from: prev, to: end, phase: phase || data.run.phase,
      label: label || phaseLabel(phase || data.run.phase), current: !data.run.endedAt });
  }
  return segments;
}

function refinedDetail(data, options) {
  const run = data.run;
  const duration = data.metrics?.duration || {};
  const cells = metricTimeline(data);
  const start = dateNumber(run.startedAt);
  const width = Math.max(1, run.elapsedMs || 1);
  const position = (value) => Math.min(100, Math.max(0, ((value - start) * 100) / width));
  const bar = (left, right) => ' data-start="' + position(left) + '" data-width="' + (position(right) - position(left)) + '"';
  const spans = cells.map(segment => '<li><button class="btn btn-ghost sm" type="button" data-wm-action="phase" data-wm-phase="' +
    esc(segment.phase || '') + '"><b>' + esc(segment.label) + '</b> ' +
    esc(numberTime(segment.to - segment.from)) + '</button><div class="workflow-metrics-track" aria-hidden="true"><i' +
    (segment.current ? ' class="active"' : segment.missing ? ' class="missing"' : '') +
    bar(segment.from, segment.to) + '></i></div>' +
    '<span class="small faint">' + esc(timestamp(segment.from, options.zone) + ' – ' +
    timestamp(segment.to, options.zone)) + '</span></li>').join('');
  const children = (data.children || []).map(child => {
    const left = dateNumber(child.startedAt);
    const right = child.endedAt ? dateNumber(child.endedAt) : left + Number(child.elapsedMs);
    const known = numeric(start) && numeric(left) && numeric(right) && numeric(child.elapsedMs);
    return '<li><button type="button" class="btn btn-ghost sm" data-wm-action="run" data-wm-run="' + esc(child.run) + '">' +
      esc(child.title || '#' + child.run) + '</button> ' + esc(runLabel(child)) +
      (known ? '<div class="workflow-metrics-track" aria-hidden="true"><i' + bar(left, right) + '></i></div>' :
        ' <span class="small faint">' + esc(t('区间无记录')) + '</span>') + '</li>';
  }).join('');
  const calls = (data.calls || []).map(call => '<tr data-wm-call-phase="' + esc(call.phase || '') + '"><th scope="row">' +
    esc(call.node || '—') + '</th><td>' + number(call.ordinal) + '</td><td>' +
    esc(call.model || t('无记录')) + (call.provider ? '<span class="small faint"> ' + esc(call.provider) + '</span>' : '') +
    '</td><td>' + number(call.usage?.promptTokens) + '</td><td>' + number(call.usage?.completionTokens) +
    '</td><td>' + number(call.usage?.totalTokens) + '</td><td>' + esc(call.usage ? t('已回执') : t('无回执')) +
    (call.usage?.cacheReadTokens ? '<span class="small faint"> ' + esc(t('缓存命中') + ' ' + number(call.usage.cacheReadTokens)) + '</span>' : '') +
    (call.usage?.cacheWriteTokens ? '<span class="small faint"> ' + esc(t('缓存写入') + ' ' + number(call.usage.cacheWriteTokens)) + '</span>' : '') + '</td></tr>').join('');
  const trace = run.workflow ? '<a class="btn btn-secondary sm" href="#/wf/' +
    esc(encodeURIComponent(run.workflow) + '/r/' + encodeURIComponent(run.run)) + '">' + esc(t('查看完整追踪')) + '</a>' : '';
  return '<article class="card workflow-metrics-detail"><div class="card-h"><h2>' +
    esc(run.title || t('运行') + ' #' + run.run) + '</h2><div class="h-right">' + trace +
    ' <button type="button" class="btn btn-ghost sm" data-wm-action="close">' + esc(t('收起详情')) + '</button></div></div>' +
    '<div class="card-b"><p>' + esc(runLabel(run) + ' · ' + numberTime(run.elapsedMs)) + '</p>' +
    (duration.startSource === 'history' ? '<p class="small faint">' + esc(t('耗时从首条记录计')) + '</p>' : '') +
    (duration.endSource === 'transition' ? '<p class="small faint">' + esc(t('结束时间取最后一次已记录的阶段迁移')) + '</p>' : '') +
    '<div class="workflow-metrics-detail-grid"><section><h3>' + esc(t('运行时间线')) + '</h3>' +
    (spans ? '<ol class="workflow-metrics-timeline">' + spans + '</ol>' : '<p>' + esc(t('阶段耗时无记录')) + '</p>') +
    (children ? '<h3>' + esc(t('并行子运行')) + ' · ' + number(data.childCount) +
      '</h3><ul class="workflow-metrics-timeline">' + children + '</ul>' +
      (data.childCount > (data.children || []).length ? '<p class="small faint">' + esc(t('完整子运行列表见追踪详情')) + '</p>' : '') : '') +
    '</section><section><h3>' + esc(t('模型用量')) + '</h3><p>' + esc(usageText(run)) + '</p>' +
    '<p class="small faint">' + esc(t('输入') + ' ' + (run.recordedCalls ? number(run.promptTokens) : '—') +
      ' · ' + t('输出') + ' ' + (run.recordedCalls ? number(run.completionTokens) : '—') +
      ' · ' + t('已回执调用 / 已识别调用') + ' ' + number(run.recordedCalls) + ' / ' + number(run.eligibleCalls)) + '</p>' +
    (calls ? '<button type="button" class="btn btn-ghost sm" data-wm-action="phase" data-wm-phase="">' + esc(t('全部调用')) + '</button>' +
      '<div class="workflow-metrics-table table-responsive"><table class="table table-hover"><thead><tr>' + ['节点', '序号', '模型', '输入', '输出', '合计', '回执'].map(label =>
        '<th scope="col">' + esc(t(label)) + '</th>').join('') +
      '</tr></thead><tbody>' + calls + '</tbody></table></div>' : '') + '</section></div></div></article>';
}

function go(ctx, values) {
  const q = new URLSearchParams(globalThis.location?.hash.split('?')[1] || '');
  for (const [key, value] of Object.entries(values)) {
    if (value) q.set(key, String(value));
    else q.delete(key);
  }
  ctx.router.go(route + (q.size ? '?' + q : ''));
}

export function render(el, ctx) {
  const options = metricOptions(globalThis.location?.hash);
  const key = metricQuery(options);
  el.innerHTML = '<div class="view-inner workspace-page workflow-metrics">' + header(options) +
    '<div data-wm-status role="status" class="small faint"></div><div data-wm-results>' + skeletonRows(4) + '</div>' +
    '<div data-wm-run-detail></div></div>';
  const view = el.querySelector('.workflow-metrics');
  const result = view.querySelector('[data-wm-results]');
  const detail = view.querySelector('[data-wm-run-detail]');
  const notice = view.querySelector('[data-wm-status]');
  const up = view.querySelector('[data-wm-updated]');
  const live = () => view.isConnected && !ctx.signal?.aborted;
  const query = (path) => ctx.api.request(path, { signal: ctx.signal });

  view.querySelector('[data-wm-form]').addEventListener('change', ({ target }) => {
    if (target.name === 'range') go(ctx, { range: target.value, day: '', run: '' });
  });
  view.querySelector('[data-wm-form]').addEventListener('submit', ev => {
    ev.preventDefault();
    const form = new FormData(ev.currentTarget);
    go(ctx, { range: form.get('range'), tz: form.get('tz'), sort: form.get('sort'), status: form.get('status'),
      coverage: form.get('coverage'), q: form.get('q'), from: form.get('from'), to: form.get('to'),
      day: '', run: '' });
  });
  view.addEventListener('click', ev => {
    const button = ev.target.closest('button[data-wm-action]');
    if (!button) return;
    const data = button.dataset;
    switch (data.wmAction) {
      case 'workflow': return go(ctx, { wf: data.wmWorkflow, scope: data.wmScope, day: '', run: '' });
      case 'all': return go(ctx, { wf: '', scope: '', day: '', run: '' });
      case 'day': return go(ctx, { day: data.wmDay === options.day ? '' : data.wmDay, run: '' });
      case 'run': return go(ctx, { run: data.wmRun });
      case 'close': return go(ctx, { run: '' });
      case 'more': return void loadRuns(data.wmMore);
      case 'phase': {
        const phase = data.wmPhase;
        detail.querySelectorAll('[data-wm-call-phase]').forEach(tr => { tr.hidden = !!phase && tr.dataset.wmCallPhase !== phase; });
        detail.querySelectorAll('[data-wm-phase]').forEach(control => {
          control.setAttribute('aria-pressed', String(control.dataset.wmPhase === phase));
        });
        break;
      }
    }
  });

  let selected;
  let runRows = [];
  let listing = false;
  async function loadRuns(before) {
    const list = view.querySelector('[data-wm-runs]');
    if (!list || listing || !selected) return;
    listing = true;
    const q = new URLSearchParams(key);
    q.set('wf', selected.workflow);
    q.set('scope', selected.scope);
    if (options.day) q.set('day', options.day);
    if (before) q.set('before', before);
    list.setAttribute('aria-busy', 'true');
    const response = await query(apiPath + '/runs?' + q);
    listing = false;
    if (!live()) return;
    list.removeAttribute('aria-busy');
    if (!response.ok || !response.data) {
      list.innerHTML = (runRows.length ? runsTable(runRows, options) : '') + '<p role="status">' +
        esc(t('运行记录读取失败') + ' · ' + (response.error || '')) + '</p>';
      return;
    }
    if (response.data.degraded) notice.textContent = t('持久记录暂不可用，当前显示引擎内存记录。');
    runRows = runRows.concat(response.data.items || []);
    list.innerHTML = (runRows.length ? runsTable(runRows, options) : '<p>' + esc(t('时段内没有运行记录')) + '</p>') +
      (response.data.hasMore ? '<button type="button" class="btn btn-secondary sm" data-wm-action="more" data-wm-more="' +
        esc(response.data.nextCursor) + '">' + esc(t('加载更早运行')) + '</button>' : '');
  }

  function show(data) {
    const rows = Array.isArray(data.workflows) ? data.workflows : [];
    const search = options.search.trim().toLocaleLowerCase();
    const filtered = rows.filter(row => (!options.coverage || row.coverageStatus === options.coverage) &&
      (!search || String(row.workflow).toLocaleLowerCase().includes(search) ||
        String(row.scope).toLocaleLowerCase().includes(search)));
    selected = filtered.find(row => options.wf === row.workflow && (!options.scope || options.scope === row.scope));
    const choice = filtered.map(row => '<li><button type="button" class="btn sm ' +
      (selected === row ? 'btn-secondary' : 'btn-ghost') + '" data-wm-action="workflow" data-wm-workflow="' +
      esc(row.workflow) + '" data-wm-scope="' + esc(row.scope) + '" aria-pressed="' + (selected === row) +
      '">' + esc(row.workflow) + ' <span class="small faint">' + esc(scopeLabel(row.scope)) +
      ' · ' + number(row.runs) + '</span></button></li>').join('');
    result.innerHTML = statLine(data.summary || {}) + '<div class="workflow-metrics-layout">' +
      '<aside class="workflow-metrics-side" aria-label="' + esc(t('按工作流查看')) + '">' +
      '<button type="button" class="btn btn-secondary sm" data-wm-action="all">' + esc(t('所有工作流')) + '</button><ul>' +
      choice + '</ul></aside><div class="workflow-metrics-main">' +
      (selected ? detailedMetrics(selected, options.day, calendarDays(selected.days || [], options, key)) +
        '<h3>' + esc(t('运行记录') + (options.day ? ' · ' + options.day : '')) +
        '</h3><div data-wm-runs>' + skeletonRows(2) + '</div>' :
        filtered.length ? overviewTable(filtered, options) : '<p role="status">' + esc(t('时段内没有符合条件的工作流')) + '</p>') +
      '</div></div>';
    if (data.generatedAt) up.textContent = t('更新于') + ' ' + timestamp(data.generatedAt, options.zone);
    if (data.degraded) notice.textContent = t('持久记录暂不可用，当前显示引擎内存记录。');
    if (selected) void loadRuns('');
  }

  if (!key) {
    result.innerHTML = '<p role="alert">' + esc(t('日期范围无效，请选择起止日期，最长 367 天。')) + '</p>';
    return;
  }
  const cached = viewCache.get(el);
  query(apiPath + '?' + key).then(response => {
    if (!live()) return;
    if (response.ok && response.data) {
      viewCache.set(el, { key: String(key), data: response.data });
      show(response.data);
    } else if (cached?.key === String(key)) {
      show(cached.data);
      notice.textContent = t('读取失败，保留最近一次成功的结果。');
    } else {
      result.innerHTML = '<p role="alert">' + esc(t('指标读取失败') + ' · ' + (response.error || '')) + '</p>';
    }
  });
  if (options.run) {
    detail.innerHTML = skeletonRows(3);
    query(apiPath + '/runs/' + encodeURIComponent(options.run)).then(response => {
      if (!live()) return;
      if (response.ok && response.data?.run) {
        detail.innerHTML = refinedDetail(response.data, options);
        detail.scrollIntoView({ block: 'nearest' });
      } else {
        detail.innerHTML = '<div role="alert"><p>' + esc(t('运行详情读取失败') + ' · ' + (response.error || '')) +
          '</p><button type="button" class="btn btn-ghost sm" data-wm-action="close">' + esc(t('收起详情')) + '</button></div>';
      }
    });
  }
}
