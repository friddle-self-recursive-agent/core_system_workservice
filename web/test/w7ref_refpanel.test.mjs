/* w7ref_refpanel.test.mjs —— #101 结构化 ref 关联面前端验收：
 * ①type 规范化与 id 唯一（散装词形不混进 type、裸 issue 不编造 URL）；
 * ②frontmatter+yaml 投影的六字段；③issue↔doc↔workflow 双向 chip；
 * ④DocApplied 锚可点且下钻组合 apply_log 六列 + doc_history rev。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  w7refCanonicalType, w7refFromScalar, w7refNormalize, w7refRouteOf,
  refsOfContent, refRowsOf, refPanelHtml, refChipHtml, docAppliedRowsOf, applyDetailHtml,
} from '../src/screens/objects.js';

const ISSUE_URL = 'https://github.com/friddle-self-recursive-agent/core_system_workservice/issues/101';
const ISSUE_ID = 'gh:friddle-self-recursive-agent/core_system_workservice#101';
const REF = { kind: 'Task', scope: 'self-recursive-core', name: 'concept-visibility-20261126', rv: 3 };

const CONTENT = `---
apiVersion: core/v1
kind: Task
metadata:
  name: concept-visibility-20261126
  scope: self-recursive-core
  refs:
    - type: gh.issue
      url: ${ISSUE_URL}
      id: ${ISSUE_ID}
      openType: browser
      at: 2026-11-29T06:00:00Z
      summary: 修正 issue-judge 安全闸
      coreRef: Workflow/global/gh-issue-trigger
    - type: github session
      summary: 触发会话
    - ref/jenkins-docs
---

# 正文
事务正文不参与 ref 抽取。
`;

const HISTORY = [
  { ts: '2026-11-29T06:01:00Z', rv: 3, result: 'ok', fieldManager: 'agent:gh-issue-trigger', subject: 'agent:core-agent', reasonRef: ISSUE_ID },
  { ts: '2026-11-29T06:02:00Z', rv: 2, result: 'ok', fieldManager: 'console:editor', subject: 'u=tester', reasonRef: 'issue:102' },
];
const EVENTS = [
  { type: 'DocApplied', eventId: 'ev-101', ts: '2026-11-29T06:01:00Z', involved: 'Task/self-recursive-core/concept-visibility-20261126', dedupKey: 'apply:Task/self-recursive-core/concept-visibility-20261126:3' },
  { type: 'DocApplied', eventId: 'ev-other', ts: '2026-11-29T06:03:00Z', involved: 'Task/global/other', dedupKey: 'apply:Task/global/other:1' },
  { type: 'TaskStateChanged', eventId: 'ev-9', ts: '2026-11-29T06:04:00Z', involved: 'Task/self-recursive-core/concept-visibility-20261126', dedupKey: ISSUE_URL },
];
const RUNS = [{ workflow: 'gh-issue-trigger', run: 7, phase: 'Planning', status: 'running', involved: 'Task/self-recursive-core/concept-visibility-20261126' }];

test('type 规范化词形：自然语言不进 type，内置同表', () => {
  assert.equal(w7refCanonicalType('github session'), 'gh.session');
  assert.equal(w7refCanonicalType('GH-Issue'), 'gh.issue');
  assert.equal(w7refCanonicalType('Workflow'), 'workflow');
  assert.equal(w7refCanonicalType('文档'), 'builtin:ref');
  assert.equal(w7refCanonicalType('builtin:Workflow'), 'builtin:workflow');
});

test('散装 ref：URL 有真实锚才有 url，裸 issue 不编造 github 地址', () => {
  const fromURL = w7refFromScalar(ISSUE_URL);
  assert.deepEqual([fromURL.type, fromURL.id, fromURL.openType], ['gh.issue', ISSUE_ID, 'browser']);
  const bare = w7refFromScalar('issue:102');
  assert.equal(bare.type, 'gh.issue');
  assert.equal(bare.id, 'gh.issue:102');
  assert.equal(bare.url, undefined, '裸 issue id 不得拼造 URL');
  assert.equal(w7refFromScalar('github session').type, 'gh.session');
  assert.equal(w7refFromScalar(''), null);
});

test('frontmatter+yaml 投影：六字段齐、去重、内置同索引', () => {
  const refs = refsOfContent(CONTENT);
  assert.equal(refs.length, 3);
  const issue = refs[0];
  assert.equal(issue.type, 'gh.issue');
  assert.equal(issue.url, ISSUE_URL);
  assert.equal(issue.id, ISSUE_ID);
  assert.equal(issue.openType, 'browser');
  assert.equal(issue.at, '2026-11-29T06:00:00Z');
  assert.ok(issue.summary.length > 0);
  assert.equal(issue.coreRef, 'Workflow/global/gh-issue-trigger');
  assert.equal(refs[1].type, 'gh.session');
  assert.equal(refs[2].type, 'builtin:ref');
  assert.equal(new Set(refs.map((r) => r.id)).size, 3, 'id 唯一');
  assert.deepEqual(refsOfContent('kind: Task\nspec: {title: 没有 refs}\n'), []);
  assert.equal(w7refNormalize({ type: 'gh.issue', url: ISSUE_URL, id: ISSUE_ID }).openType, 'browser');
});

test('三账投影到同一索引：reason_ref/event 锚补入，同 id 不重复', () => {
  const rows = refRowsOf(CONTENT, HISTORY, EVENTS);
  const ids = rows.map((r) => r.id);
  assert.equal(new Set(ids).size, ids.length, '同 ref id 去重');
  assert.ok(ids.includes(ISSUE_ID));
  assert.ok(ids.includes('gh.issue:102'), 'reason_ref=issue:102 进入同一索引');
  assert.ok(ids.length >= 4);
  const bare = rows.find((r) => r.id === 'gh.issue:102');
  assert.equal(bare.url, '', '裸 id 的 url 为空字符串诚实缺席');
});

test('双向 chip：外链浏览器打开、coreRef 内部路由、run 行可见', () => {
  const rows = refRowsOf(CONTENT, HISTORY, EVENTS);
  const html = refPanelHtml(rows, REF, HISTORY, EVENTS, RUNS);
  assert.match(html, /关联来源与追溯/);
  assert.match(html, /触发我的 issue/);
  assert.match(html, /修正 issue-judge 安全闸/);
  assert.match(html, new RegExp('data-w7ref-url="' + ISSUE_URL.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + '"'));
  const routed = rows.find((r) => r.coreRef);
  assert.equal(w7refRouteOf(routed), 'obj/Workflow/global/gh-issue-trigger');
  assert.match(html, /data-go="obj\/Workflow\/global\/gh-issue-trigger"/);
  assert.match(html, /关联的工作流运行/);
  assert.match(html, /gh-issue-trigger/);
  assert.match(refChipHtml({ type: 'gh.issue', id: 'gh.issue:9', summary: '无地址' }), /无地址/);
});

test('DocApplied 锚只取本对象的真实事件，rv 来自 dedupKey', () => {
  const rows = docAppliedRowsOf(EVENTS, REF);
  assert.equal(rows.length, 1);
  assert.equal(rows[0].eventId, 'ev-101');
  assert.equal(rows[0].rv, 3);
  const html = refPanelHtml(refRowsOf(CONTENT, HISTORY, EVENTS), REF, HISTORY, EVENTS, RUNS);
  assert.match(html, /文档修改（DocApplied）下钻/);
  assert.match(html, /data-w7ref-apply="0"/);
  assert.match(html, /看这次 apply/);
});

test('下钻明细六列 + doc_history rev；缺席列诚实标注', () => {
  const html = applyDetailHtml(HISTORY[0], [{ rev: 3, at: '2026-11-29T06:01:00Z', fieldManager: 'agent:gh-issue-trigger', bytes: 128 }], null);
  for (const k of ['obj', 'resource_version', 'field_manager', 'result', 'policy_decisions', 'reason_ref']) {
    assert.match(html, new RegExp(k), `下钻缺 ${k}`);
  }
  assert.match(html, /agent:gh-issue-trigger/);
  assert.match(html, />3</, 'doc_history rev=3 对齐');
  assert.match(html, /既有 \/v1\/history 读面未投影该列/, '新下钻面未接线时不编造判定摘要');
  const rich = applyDetailHtml(HISTORY[0], [], {
    obj: 'Task/self-recursive-core/concept-visibility-20261126', resourceVersion: 3,
    fieldManager: 'agent:gh-issue-trigger', result: 'ok', policyDecisions: 'allow:apply',
    reasonRef: ISSUE_ID, ts: '2026-11-29T06:01:00Z', subject: 'agent:core-agent', docRev: 3,
  });
  assert.match(rich, /allow:apply/);
  assert.match(rich, /无对应逐次正文版本/);
});

test('工作台挂点在场：ref 面板槽与现读接线存在（不改 api.js/main.js）', () => {
  const src = readFileSync(new URL('../src/screens/objects.js', import.meta.url), 'utf8');
  assert.match(src, /data-obj-refs/, '对象页必须挂 ref 面板槽');
  assert.match(src, /hydrateRefPanel\(el, ctx, ref\)/, '面板必须现读 history/doc-history');
  assert.match(src, /v1\/refs\/apply/, 'DocApplied 锚必须尝试新下钻读面（缺席时回退既有 history）');
  assert.match(src, /v1\/history\//, '既有 /v1/history 仍为回退读面');
});
