/* issue164-events-filter.test.mjs —— #164 三改验收：
 * ① 事件归档按 15 条分页；
 * ② type/scope/level 组合过滤 + 三态排序，过滤态进 URL query 可深链回放；
 * ③ 事件详情「触发了」区按 eventId/dedupKey/involved+history 反查 runs，零命中不编造。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  parseEventQuery, eventListRoute, eventPageQuery, eventPageResultsHtml, filterEventRows, sortEventGroups,
  eventTypeOptions, eventScopeOptions, triggeredRunsOf, triggeredHtml, detailBodyHtml,
} from '../src/screens/events.js';

const SRC = readFileSync(new URL('../src/screens/events.js', import.meta.url), 'utf8');

test('事件列表每页请求 15 条归档，并保留条件及上页、下页链接', () => {
  const first = parseEventQuery('#/events?level=error&scope=global');
  const path = new URL(eventPageQuery(first), 'http://test.invalid/');
  assert.equal(path.pathname, '/v1/events');
  assert.equal(path.searchParams.get('limit'), '15');
  assert.equal(path.searchParams.get('view'), 'catalog');
  assert.equal(path.searchParams.get('level'), 'error');
  const rows = Array.from({ length: 15 }, (_, index) => ({
    eventId: 'evt-' + index, type: 'SystemChannel', level: 'error', involved: 'Rule/global/r',
  }));
  const html = eventPageResultsHtml({ ok: true, data: { events: rows, hasMore: true, nextCursor: 'next' } }, first);
  assert.match(html, /data-ev-page-count="15"/);
  assert.match(html, /scope=global&amp;level=error&amp;sort=level&amp;cursor=next"[^>]* data-list-next/);
  const next = parseEventQuery('#/events?scope=global&level=error&sort=level&cursor=next');
  assert.equal(new URL(eventPageQuery(next), path).searchParams.get('cursor'), 'next');
  const last = eventPageResultsHtml({ ok: true, data: { events: rows.slice(0, 2) } }, next);
  assert.match(last, /data-ev-page-count="2"/);
  assert.match(last, /scope=global&amp;level=error&amp;sort=level"[^>]* data-list-previous/);
  assert.doesNotMatch(last, /data-list-next/);
  assert.doesNotMatch(SRC, /events\(500\)/);
});

test('#164 ②：URL query 状态往返（深链回放，默认 sort 不落串）', () => {
  const state = parseEventQuery('#/events?type=Escalate&scope=global&level=error&sort=time-asc&q=hang&object=Workflow%2Fglobal%2Fw');
  assert.deepEqual(state, {
    type: 'Escalate', scope: 'global', level: 'error', source: '', q: 'hang',
    object: 'Workflow/global/w', sort: 'time-asc', cursor: '',
  });
  assert.equal(eventListRoute(state),
    'events?type=Escalate&scope=global&level=error&q=hang&object=Workflow%2Fglobal%2Fw&sort=time-asc');
  assert.equal(parseEventQuery('#/events').sort, 'level', '默认级别优先');
  assert.equal(eventListRoute(parseEventQuery('#/events')), 'events', '默认态深链=裸 events');
  assert.equal(parseEventQuery('#/events?sort=bogus').sort, 'level', '未知排序回落默认');
});

const rows = [
  { eventId: 'e1', type: 'Escalate', scope: 'global', level: 'error', involved: 'Workflow/global/w', ts: '2026-11-30T01:00:00Z' },
  { eventId: 'e2', type: 'Escalate', scope: 'systems/ops', level: 'warn', involved: 'Task/global/t', ts: '2026-11-30T02:00:00Z' },
  { eventId: 'e3', type: 'SystemChannel', scope: 'global', level: 'info', involved: 'Workflow/global/w', ts: '2026-11-30T03:00:00Z' },
  { eventId: 'e4', type: 'ReconcileTick', scope: 'global', level: 'info', involved: 'Agent/global/a', ts: '2026-11-30T04:00:00Z' },
];

test('#164 ②：type/scope/level 组合过滤即时生效', () => {
  assert.deepEqual(filterEventRows(rows, {}).map((e) => e.eventId), ['e1', 'e2', 'e3', 'e4']);
  assert.deepEqual(filterEventRows(rows, { type: 'Escalate' }).map((e) => e.eventId), ['e1', 'e2']);
  assert.deepEqual(filterEventRows(rows, { type: 'Escalate', scope: 'global' }).map((e) => e.eventId), ['e1']);
  assert.deepEqual(filterEventRows(rows, { type: 'Escalate', scope: 'global', level: 'error' }).map((e) => e.eventId), ['e1']);
  assert.deepEqual(filterEventRows(rows, { object: 'Workflow/global/w' }).map((e) => e.eventId), ['e1', 'e3']);
  assert.deepEqual(filterEventRows(rows, { q: 'SystemChannel' }).map((e) => e.eventId), ['e3']);
  assert.deepEqual(filterEventRows(rows, { level: 'critical' }), [], '零命中=空集不编造');
});

test('#164 ②：排序三态（级别优先 / 时间倒序 / 时间正序）', () => {
  const groups = [
    { key: 'a', level: 'info', latestMs: 400, earliestMs: 400 },
    { key: 'b', level: 'error', latestMs: 200, earliestMs: 200 },
    { key: 'c', level: 'warn', latestMs: 300, earliestMs: 300 },
  ];
  assert.deepEqual(sortEventGroups(groups, 'level').map((g) => g.key), ['b', 'a', 'c'], 'error 置顶，其余按时间倒序');
  assert.deepEqual(sortEventGroups(groups, 'time-desc').map((g) => g.key), ['a', 'c', 'b']);
  assert.deepEqual(sortEventGroups(groups, 'time-asc').map((g) => g.key), ['b', 'c', 'a']);
  assert.equal(groups[0].key, 'a', '排序不改原数组');
});

test('#164 ②：类型 tab 按注册类型表 + 频次排，scope tab global 首位', () => {
  assert.deepEqual(eventTypeOptions(rows), ['Escalate', 'ReconcileTick', 'SystemChannel'], '频次降序');
  assert.deepEqual(eventTypeOptions(rows, ['SystemChannel', 'ReconcileTick', 'Escalate', 'NeverSeen']),
    ['Escalate', 'ReconcileTick', 'SystemChannel', 'NeverSeen'], '注册类型全投影，同频次按名');
  assert.deepEqual(eventScopeOptions(rows, [{ scope: 'systems/dev' }]),
    ['global', 'systems/ops', 'systems/dev'], 'global 恒首位');
});

const event = {
  eventId: 'evt-Escalate-1796027582942864070', type: 'Escalate', level: 'error',
  involved: 'Workflow/global/gh-issue-trigger', dedupKey: 'escalate:Escalate:Workflow/global/gh-issue-trigger:inspection-hang',
};
const runs = [
  { run: 253, workflow: 'gh-issue-trigger', status: 'suspended', phase: 'Verifying', involved: 'Workflow/global/gh-issue-trigger', dedupKey: event.dedupKey, history: [{ from: 'Idle', on: 'entry:Escalate', to: 'Planning' }] },
  { run: 252, workflow: 'core-workflow', status: 'running', involved: 'Agent/global/other', history: [] },
  { run: 254, workflow: 'gh-issue-trigger', status: 'triggered', eventId: event.eventId, involved: '', history: [] },
];

test('#164 ③：eventId/dedupKey/involved+history 反查，零命中不编造', () => {
  const hits = triggeredRunsOf(event, runs);
  assert.deepEqual(hits.map((h) => h.run.run), [254, 253], 'run# 倒序，去重');
  assert.equal(hits[1].why, 'dedupKey', 'dedupKey 锚优先于弱 involved');
  assert.deepEqual(triggeredRunsOf({ ...event, dedupKey: '', eventId: 'other' }, [{ run: 9, workflow: 'w', involved: 'Agent/global/no' }]), [], '无锚不凑数');
  assert.deepEqual(triggeredRunsOf({ ...event, dedupKey: '', eventId: 'other' }, [{ run: 9, workflow: 'w', involved: 'Workflow/global/gh-issue-trigger', history: [{ on: 'entry:Escalate' }] }]).map((h) => h.why),
    ['involved+entry'], 'involved + entry:Escalate 命中');
});

test('#164 ③：「触发了」区可点直达 wf/r/N + status，零命中显式', () => {
  const html = triggeredHtml(event, runs);
  assert.match(html, /class="card ev-triggered"/);
  assert.match(html, /data-go="wf\/gh-issue-trigger\/r\/254"/);
  assert.match(html, /data-go="wf\/gh-issue-trigger\/r\/253"/);
  assert.match(html, /suspended/, '当前 status 在场');
  const empty = triggeredHtml({ type: 'Orphan' }, []);
  assert.match(empty, /未触发任何 run/);
  assert.doesNotMatch(empty, /data-go=/);
});

test('#164 ③：详情页正文接线反查区（既有详情契约零变化）', () => {
  const html = detailBodyHtml(event, runs);
  assert.match(html, /class="card ev-triggered"/);
  assert.match(html, /data-go="wf\/gh-issue-trigger\/r\/253"/);
  assert.match(html, /<details class="md-raw">/, '原始 JSON 折叠仍在');
  assert.match(detailBodyHtml({ type: 'Orphan' }), /未触发任何 run/, '零 runs 显式空账');
});
