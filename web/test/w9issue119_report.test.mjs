/* w9issue119_report.test.mjs —— #119 关注报告验收：
 * ① 同因 Escalate 6 条 → 1 行「升级告警 ×6」，Escalate 降次级徽章，成员可展开；
 * ② 每条证据可点且 ref/hash 同源（R-UX-6 §5：无可点证据不显示）；
 * ③ 紧凑行含相对时间（hover 绝对）+ 一句人话说明；④ 首屏零重复标题。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  eventLabelZh, refHash, evidenceOfEvent,
  reportRowsFromEvents, reportRowsFromAttention, reportRowsHtml, reportRowHtml,
} from '../src/screens/tasks.js';

const involved = 'Workflow/global/gh-issue-trigger';
const reason = 'escalate:Escalate:' + involved + ':service-hang';
const escalates = (n) => Array.from({ length: n }, (_, i) => ({
  eventId: 'evt-hash-' + i, type: 'Escalate', level: 'error', involved, dedupKey: reason,
  ts: new Date(Date.parse('2026-11-29T09:00:00Z') + i * 60000).toISOString(),
}));

test('① 同因 Escalate 聚合：1 行 ×6，中文主标题 + Escalate 次级徽章，成员可展开', () => {
  const rows = reportRowsFromEvents(escalates(6));
  assert.equal(rows.length, 1, '同因六条聚成一行');
  assert.equal(rows[0].label, '升级告警', '事件名中文化为主标题');
  assert.equal(rows[0].badge, 'Escalate', '原文降次级徽章');
  assert.equal(rows[0].count, 6);
  assert.equal(rows[0].members.length, 6, '六条成员都留在明细里');
  const html = reportRowsHtml(rows);
  assert.equal((html.match(/<div class="att-row /g) || []).length, 1 + 6, '首屏 1 行 + 明细 6 行');
  assert.equal((html.match(/<details class="att-members"/g) || []).length, 1, '折叠壳 1 个');
  assert.match(html, /×6/, '计数上屏');
  assert.match(html, /<summary>查看成员 6 条<\/summary>/, '点开看成员');
  const firstScreen = html.slice(0, html.indexOf('<details class="att-members"'));
  assert.equal((firstScreen.match(/<b>升级告警<\/b>/g) || []).length, 1, '首屏零重复标题');
});

test('② 每条证据可点且 ref/hash 一致；无可点证据不得显示', () => {
  const ev = escalates(1)[0];
  const evd = evidenceOfEvent(ev);
  assert.ok(evd.length >= 2, '事件 id + involved 都成可点证据');
  assert.equal(evd[0].route, 'event/evt-hash-0');
  assert.equal(evd[1].ref, involved, 'involved 原样作证据 ref（hash 同源可核）');

  const html = reportRowHtml(reportRowsFromEvents([ev])[0]);
  const chips = [...html.matchAll(/data-go="([^"]+)" data-ref="([^"]+)" data-hash="([^"]+)"/g)];
  assert.ok(chips.length >= 2, '证据 chip 带 data-go（可点）');
  for (const [, route, ref, hash] of chips) {
    assert.ok(route, 'chip 有真实路由');
    assert.ok(hash === ref || hash === refHash(ref), 'chip 的 hash 即事件 id 或由 ref 派生，ref/hash 一致');
  }
  assert.equal(reportRowsFromEvents([{ type: 'Escalate', summary: '没有可点证据' }]).length, 0,
    'R-UX-6 §5 硬线：无可点证据的行不显示');
});

test('③ 紧凑行：相对时间 + hover 绝对时刻 + 一句人话说明', () => {
  const row = reportRowsFromEvents(escalates(1))[0];
  const html = reportRowHtml(row);
  assert.match(html, /class="att-row sev-high"/);
  assert.match(html, /<time class="mono" datetime="[^"]+" title="[^"]+">/, '相对时间 + hover 绝对时刻');
  assert.match(html, /<div class="att-row-sub">/, '一句人话说明在位');
  assert.match(html, /触发人工介入，需要看一下/, '说明是人话不是实现腔');
});

test('④ 不同因同名不合并：补因由后缀，首屏标题零重复', () => {
  const a = escalates(2);
  const b = a.map((e, i) => ({ ...e, eventId: 'other-' + i, dedupKey: 'escalate:Escalate:' + involved + ':fanout-hang' }));
  const rows = reportRowsFromEvents([...a, ...b]);
  assert.equal(rows.length, 2, '不同因两组');
  const html = reportRowsHtml(rows);
  const firstScreen = html.slice(0, html.indexOf('<details class="att-members"'));
  const titles = [...firstScreen.matchAll(/<b>([^<]+)<\/b>/g)].map((m) => m[1]);
  assert.equal(new Set(titles).size, titles.length, '首屏标题无重复');
  assert.ok(titles.every((t) => t.startsWith('升级告警')), '中文主标题保留');
});

test('⑤ attention 行同样受可点证据硬线：run 深链可点，无证据剔除', () => {
  const rows = reportRowsFromAttention([
    { workflow: 'gh-issue-trigger', run: 253, phase: 'verify', status: 'suspended' },
    { title: '没有证据的关注项' },
  ]);
  assert.equal(rows.length, 1, '无可点证据的 attention 行被剔除');
  assert.equal(rows[0].evidence[0].route, 'wf/gh-issue-trigger/r/253');
  assert.match(reportRowsHtml(rows), /停留过久，需要看一下/, '一句人话说明');
  assert.equal(eventLabelZh('UnknownType'), 'UnknownType', '词典未收录不编造译名');
});
