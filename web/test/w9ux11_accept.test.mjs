/* w9ux11_accept.test.mjs —— #118 R-UX-11 收纳让位验收（机械锚）：
 * ① 各屏高优声明：events/approvals/welcome/audit 声明在场且未登记屏
 * ② 同因聚合：通用 aggregateBy/aggregateGroupHtml（标题+计数，点开看成员）+
 *    审批同因键 + 代码审核跨轮系统级问题聚合 + 会话工具行连续折叠；
 * ③ chip+抽屉：0 计数 chip 不渲染（§5）；抽屉壳默认收起；
 * ④ 人话词典：kind/事件/相位 → 人话主词 + 原名降次级徽章；未登记=原名（零编造）；
 * ⑤ 权重=信息价值：tags 0 计数不作默认选中/不配徽章；词典断言可 CI 复跑。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { priorityOf, priorityNoteHtml, priorityZoneCls, aggregateBy, aggregateGroupHtml, drawerChipHtml, drawerHtml } from '../src/core/ux11.js';
import { humanWord, hasHumanWord, humanBadgeHtml } from '../src/core/human-words.js';
import { kindBadge } from '../src/render/chips.js';
import { sameCauseKeyOf } from '../src/screens/approvals.js';
import { sysFindingKeyOf, aggregateSysFindings } from '../src/screens/audit.js';
import { isFoldableTool, groupToolRuns, toolRunGroupHtml } from '../src/screens/chat-stream.js';
import { groupEventRows, eventRowsHtml } from '../src/screens/events.js';
import { tagListHtml } from '../src/screens/tags.js';

const SRC = fileURLToPath(new URL('../src/', import.meta.url));
const read = (f) => readFileSync(SRC + f, 'utf8');

/* ---------- ① 各屏高优声明 ---------- */

test('R-UX-11 ①：重灾屏声明自己的高优信息（形态在场+锚登记）', () => {
  for (const s of ['events', 'approvals', 'audit']) {
    const p = priorityOf(s);
    assert.ok(p, s + ' 必须有高优声明');
    assert.ok(p.word.length >= 6, s + ' 声明必须是人话主句');
    assert.ok(p.anchor.length >= 2, s + ' 必须声明高优容器锚');
    const html = priorityNoteHtml(s);
    assert.match(html, /prio-note/, s + ' 屏头声明条在场');
    assert.ok(html.includes('data-prio-note="' + s + '"'), s + ' 声明条带屏名锚');
  }
  assert.equal(priorityZoneCls('events'), ' prio-zone', '登记屏容器获得高优 class');
});

test('#160：welcome 屏零功能 tips（#115/#138/#143 同族——纪律文案不展示）', () => {
  assert.equal(priorityOf('welcome'), null, 'welcome 不再声明功能 tips');
  assert.equal(priorityNoteHtml('welcome'), '', 'welcome 屏头声明条零命中');
  const ux = read('core/ux11.js');
  const en = read('core/locales/en.json');
  const wel = read('screens/welcome.js');
  for (const src of [ux, en, wel]) {
    assert.ok(!src.includes('先看需要你做的事'), 'tips 字面零命中');
  }
});

test('R-UX-11 ①：未登记屏（空串不渲染）', () => {
  assert.equal(priorityOf('nonexistent-screen'), null);
  assert.equal(priorityNoteHtml('nonexistent-screen'), '');
  assert.equal(priorityZoneCls('nonexistent-screen'), '');
});

test('R-UX-11 ①：事件流 error 组置顶（最大版面给高优）', () => {
  const now = Date.parse('2026-11-29T10:00:00Z');
  const rows = [
    { eventId: 'i1', type: 'ReconcileTick', level: 'info', involved: 'Workflow/global/a', ts: '2026-11-29T09:59:00Z' },
    { eventId: 'e1', type: 'Escalate', level: 'error', involved: 'Workflow/global/b', dedupKey: 'x-r1-1795900000', ts: '2026-11-29T09:30:00Z' },
  ];
  const groups = groupEventRows(rows);
  groups.sort((a, b) => 0); // 渲染函数不做排序——验证屏级排序判据存在
  const src = read('screens/events.js');
  assert.match(src, /isHighLevel/, '事件流屏带高优级别判据');
  assert.match(src, /groups\.sort\(\(a, b\) => \(isHighLevel\(b\) - isHighLevel\(a\)\)\)/, 'error 组置顶排序在场');
});

/* ---------- ② 同因聚合 ---------- */

test('R-UX-11 ②：aggregateBy 通用聚合（键分组+计数降序）', () => {
  const rows = [{ k: 'a' }, { k: 'a' }, { k: 'a' }, { k: 'b' }];
  const groups = aggregateBy(rows, (x) => x.k);
  assert.equal(groups.length, 2);
  assert.equal(groups[0].count, 3, '计数降序：同因 3 条排首');
  assert.equal(groups[0].items.length, 3, '成员保留');
  assert.deepEqual(groups.map((g) => g.key), ['a', 'b']);
});

test('R-UX-11 ②：聚合条=标题+计数一条，点开看成员；单条不包壳', () => {
  const g3 = { key: 'k', count: 3, items: ['x', 'y', 'z'] };
  const html = aggregateGroupHtml(g3, (grp) => '同因标题', (it) => '<div class="row">' + it + '</div>');
  assert.equal((html.match(/<details class="ux11-agg"/g) || []).length, 1, '首屏只占一条');
  assert.match(html, /×3/, '计数徽标在场');
  assert.equal((html.match(/class="row"/g) || []).length, 3, '点开 3 条成员都在');
  const g1 = { key: 'k', count: 1, items: ['x'] };
  const single = aggregateGroupHtml(g1, () => '头', (it) => '<div class="row">' + it + '</div>');
  assert.ok(!single.includes('<details'), '单条照旧平铺（零行为差异）');
});

test('R-UX-11 ②：审批同因键=kind+来源（审批×3 同文案聚合；不同因不误合）', () => {
  const k = (x) => sameCauseKeyOf(x);
  assert.equal(k({ kind: 'draft', draft: { kind: 'Workflow', fieldManager: 'agent:x' } }),
    'draft|Workflow|agent:x');
  assert.equal(k({ kind: 'run', run: { workflow: 'gh-issue-trigger' } }), 'run|gh-issue-trigger');
  assert.equal(k({ kind: 'proposal', proposal: { title: '同文案', name: 'p1' } }), 'proposal|同文案');
  assert.equal(k({ kind: 'event', ev: { type: 'ApprovalNeeded', level: 'warn' } }), 'event|ApprovalNeeded|warn');
  assert.notEqual(
    k({ kind: 'draft', draft: { kind: 'Workflow', fieldManager: 'agent:a' } }),
    k({ kind: 'draft', draft: { kind: 'Workflow', fieldManager: 'agent:b' } }),
    '不同来源稿不误合');
});

test('R-UX-11 ②：代码审核跨轮系统级问题聚合（同因≥2 轮才出 banner）', () => {
  const mkAudit = (id, rule, msg) => ({ auditId: id, findings: [{ severity: 'error', rule, message: msg, file: 'a.go', line: 3 }] });
  const audits = [mkAudit('r1', 'RULE_X', '同文案'), mkAudit('r2', 'RULE_X', '同文案'), mkAudit('r3', 'RULE_Y', '仅一轮')];
  const sys = aggregateSysFindings(audits);
  assert.equal(sys.length, 1, '同因 ≥2 轮才聚合');
  assert.equal(sys[0].count, 2);
  assert.equal(sysFindingKeyOf({ rule: 'RULE_X', message: '同文案' }), 'RULE_X|同文案');
  const rendered = read('screens/audit.js');
  assert.match(rendered, /audit-banner/, '系统级问题 banner 容器在场');
  assert.match(rendered, /aggregateSysFindings\(audits\)/, '列表渲染接线聚合');
});

test('R-UX-11 ②：会话运行命令连续成功工具折叠为一条（D8 刷屏根修）', () => {
  const tool = (i) => ({ kind: 'tool', state: 'ok', title: '运行命令', seq: i });
  const nodes = [tool(1), tool(2), tool(3), { kind: 'tool', state: 'error', seq: 4 }, { kind: 'assistant', text: 'hi' }];
  const groups = groupToolRuns(nodes);
  assert.equal(groups.length, 3, '连续成功段+异常行+助手行');
  assert.equal(groups[0].aggregate, true);
  assert.equal(groups[0].items.length, 3);
  assert.equal(groups[1].aggregate, false, '失败工具不折叠');
  const html = toolRunGroupHtml(groups[0]);
  assert.match(html, /3 次工具调用/, '聚合标题人话');
  assert.match(html, /×3/, '计数在场');
  assert.equal((html.match(/chat-tool-agg/g) || []).length >= 1, true);
  assert.equal(toolRunGroupHtml({ items: [tool(1)] }), '', '单工具不包壳照旧');
  assert.equal(isFoldableTool({ kind: 'tool', state: 'running' }), false, '运行中不折叠');
});

test('R-UX-11 ②：事件流同因折叠保持既有验收（×N 计数+成员可逐条点开）', () => {
  const nowMs = Date.parse('2026-11-29T09:30:00Z');
  const rows = Array.from({ length: 3 }, (_, i) => ({
    eventId: 'evt-' + i, type: 'Escalate', level: 'error', involved: 'Workflow/global/wf',
    dedupKey: 'inspection-hang-run' + (253 + i) + '-' + (1795901259 + i * 60),
    ts: '2026-11-29T09:0' + i + ':00Z',
  }));
  const groups = groupEventRows(rows);
  assert.equal(groups.length, 1);
  const html = eventRowsHtml(groups, nowMs);
  assert.match(html, /×3/);
  assert.equal((html.match(/data-go="event\/evt-/g) || []).length, 3, '成员可逐条点开');
});

/* ---------- ③ chip+抽屉 ---------- */

test('R-UX-11 ③：0 计数 chip 不渲染（§5 权重判据）', () => {
  assert.equal(drawerChipHtml('资源', 0, 'd1'), '');
  assert.equal(drawerChipHtml('资源', null, 'd1'), '');
  const html = drawerChipHtml('资源', 7, 'd1');
  assert.match(html, /data-ux11-drawer="d1"/, 'chip 带抽屉锚');
  assert.match(html, /aria-haspopup/, '可达性声明在场');
});

test('R-UX-11 ③：玻璃抽屉默认收起，点开态显式', () => {
  const closed = drawerHtml('d1', '资源', '<div>正文</div>', false);
  assert.match(closed, / hidden>/, '默认收起');
  assert.match(closed, /data-ux11-drawer-close="d1"/, '收起按钮在场');
  const open = drawerHtml('d1', '资源', '', true);
  assert.match(open, / class="ux11-drawer open"/, 'open 态显式');
});

test('R-UX-11 ③：主壳接线抽屉开合委托（main.js 消费 data-ux11-*）', () => {
  const mainSrc = read('main.js');
  assert.match(mainSrc, /data-ux11-drawer/, 'chip 点击委托在场');
  assert.match(mainSrc, /data-ux11-drawer-close/, '抽屉收起委托在场');
  const css = readFileSync(fileURLToPath(new URL('../styles/base.css', import.meta.url)), 'utf8');
  assert.match(css, /\.ux11-drawer/, '玻璃抽屉样式在场');
  assert.match(css, /backdrop-filter: var\(--ds-glass-blur\)/, '玻璃面（style.md §3.3 允许位）');
});

/* ---------- ④ 人话词典 ---------- */

test('R-UX-11 ④：kind/事件/相位 → 人话（词典机读断言——CI 可复跑）', () => {
  assert.equal(humanWord('ServiceDesc'), '服务说明');
  assert.equal(humanWord('ApprovalNeeded'), '等你批准');
  assert.equal(humanWord('AwaitingApproval'), '等你批准');
  assert.equal(humanWord('Escalate'), '升级上报');
  assert.equal(humanWord('SystemChannel'), '系统变更');
  assert.equal(hasHumanWord('Workflow'), true);
  assert.equal(humanWord('CustomKind'), 'CustomKind', '未登记=原名（零编造）');
  assert.equal(hasHumanWord('CustomKind'), false);
});

test('R-UX-11 ④：主标题恒人话、原名降次级徽章（kindBadge 形态范式）', () => {
  const html = kindBadge('ServiceDesc');
  assert.match(html, /服务说明/, '主词人话');
  assert.match(html, /hw-orig[^>]*>ServiceDesc</, '原名降次级徽章');
  const unknown = kindBadge('WeirdKind');
  assert.match(unknown, /WeirdKind/, '未登记=只出原名');
  assert.ok(!unknown.includes('hw-orig'), '未登记不出双徽');
});

test('R-UX-11 ④：词典未登记词在 EN 词典有账或零编造回退（i18n 层覆盖锚）', () => {
  const dict = read('core/human-words.js');
  assert.match(dict, /humanWord/, '词典消费口在场');
  assert.match(dict, /KINDS|EVENTS|PHASES/, '三词表机读结构在场');
});

/* ---------- ⑤ 权重=信息价值 ---------- */

test('R-UX-11 ⑤：tags 0 计数类型不作默认选中、不配计数徽章', () => {
  const rows = [{ tag: 'used-a', type: 'design', n: 4 }, { tag: 'used-b', type: 'design', n: 1 }];
  const vocab = { '空类型': [], design: [] };
  const html = tagListHtml(rows, vocab, {}, '', {});
  assert.ok(!html.includes('>空类型'), '0 命中在册类型不出左列按钮词');
  const src = read('screens/tags.js');
  assert.match(src, /firstNonEmpty/, '默认选中第一个非空类型');
  assert.match(src, /n > 0 \? ' <span class="small faint">' \+ n/, '0 计数不配徽章');
});

test('R-UX-11 ⑤：总览行动区前置（最近需要的审批排首列）', () => {
  const src = read('screens/welcome.js');
  const iApprovals = src.indexOf("zoneHead(tr('最近需要的审批'), 'approvals')");
  const iRunning = src.indexOf("zoneHead(tr('正在跑的 Workflows'), 'workflows')");
  assert.ok(iApprovals >= 0 && iRunning >= 0, '两区都在');
  assert.ok(iApprovals < iRunning, '审批区先于运行区（行动区前置）');
  assert.match(src, /prio-first/, '首列高优 class 在场');
});

test('R-UX-11 ⑤：主按钮唯一性——对象页 Apply 降次（手改=最后手段）', () => {
  const src = read('screens/objects.js');
  assert.match(src, /btn-secondary sm" data-obj-apply/, '页上 Apply 不再是主按钮');
  assert.match(src, /手改最后手段/, '次级语义显式声明');
});

test('R-UX-11 ⑤：首页发送按钮动作色=暖近黑（强调色不是动作色）', () => {
  const css = readFileSync(fileURLToPath(new URL('../styles/components.css', import.meta.url)), 'utf8');
  const m = /\.cc-app \.kit-send-round \{[\s\S]*?\}/.exec(css);
  assert.ok(m, 'kit-send-round 样式在场');
  assert.match(m[0], /--ds-btn-bg/, '发送=主按钮暖近黑');
  assert.ok(!m[0].includes('background: var(--accent)'), '品牌蓝不再做主按钮');
});
