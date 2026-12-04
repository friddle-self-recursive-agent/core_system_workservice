/* task-related.test.mjs —— 任务详情「相关文档 / 运行 / 决策」反向关联（2026-12-04 用户令）。
 *
 * 用户原话：「其中提交 chat 的 session：task/global%2Freq-approval-bind-user-feishu
 * 其中相关文档/运行/决策。怎么一个都没有。是不是没有反向关联上去」
 *
 * 机械验收：
 *   ① 状态词（source: manual）不冒充关联锚；
 *   ② 文档组带分母（scanned/matched）与按类型计数，空态写明已扫份数；
 *   ③ 运行组只取 involved 精确匹配（含 workflow/run 深链），决策组映射 granted/rejected；
 *   ④ 三组总装显示计数 chip + 来源注脚，不把「没扫到」说成「没有」；
 *   ⑤ 页面确实调用 /related 读面注水（源码断言，防回归回「只画正向声明」）。
 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  refLike, taskRefsOf, taskRelatedHtml, relDocsHtml, relRunsHtml, relDecisionsHtml, relatedGroupsHtml,
} from '../src/screens/tasks.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');

test('声明锚：状态词不是引用（manual/agent 被滤），真对象键/issue 保留', () => {
  assert.equal(refLike('manual'), false);
  assert.equal(refLike('agent'), false);
  assert.equal(refLike(''), false);
  assert.equal(refLike('Task/global/x'), true);
  assert.equal(refLike('Repository/global/repo#12'), true);
  assert.equal(refLike('issue/16'), true);
  assert.deepEqual(taskRefsOf({ spec: { source: 'manual', agent: 'agent/builtinRoot' } }), []);
  assert.deepEqual(
    taskRefsOf({ spec: { source: 'manual', sourceRef: 'Proposal/global/p-1', touches: { objects: ['Task/global/x'] } } }),
    ['Proposal/global/p-1', 'Task/global/x'],
  );
});

test('文档组：分母/分子/按类型计数与明细同源，空态带已扫份数', () => {
  const docs = {
    scanned: 8114, matched: 579, byKind: { DocumentDiff: 579 },
    items: [{ kind: 'DocumentDiff', scope: 'global', name: 'inneragent-doc-apply-run3910', rv: 3, mentions: 2 }],
  };
  const html = relDocsHtml(docs);
  assert.match(html, /文档/);
  assert.match(html, /579/);
  assert.ok(html.includes('8114'), '分母必须可见');
  assert.ok(html.includes('data-go="obj/DocumentDiff/global/inneragent-doc-apply-run3910"'), '文档可点进对象页');
  assert.match(html, /按类型/);
  assert.match(html, /DocumentDiff 579/);

  const empty = relDocsHtml({ scanned: 8114, matched: 0, items: [] });
  assert.match(empty, /没有在册对象在正文里提到本任务/);
  assert.match(empty, /8114/, '空态要给分母，不能只说没有');
});

const decisionItems = (n) => Array.from({ length: n }, (_, i) => ({
  approvalId: 'draft:Task/global/x-' + i, obj: 'Task/global/x', decision: 'granted', judgedBy: 'tester', rv: i + 1,
}));

test('运行组与决策组：只展示 involved/obj 精确匹配的行，空态诚实', () => {
  const runs = relRunsHtml({
    total: 3, withWorkflow: 2, eventOnly: 1, items: [
      { run: 11005, workflow: 'gh-issue-trigger', phase: 'Analyzing', status: 'suspended' },
      { run: 10245, workflow: 'gh-issue-trigger', phase: 'Analyzing', status: 'failed' },
      { run: 11013, workflow: '', phase: '', status: 'triggered' },
    ],
  });
  assert.ok(runs.includes('data-go="wf/gh-issue-trigger/r/11005"'), '运行可点进 run 详情');
  assert.match(runs, /10245/);
  assert.match(runs, /其中工作流运行 2 条、事件受理记录 1 条/, '两类 run 分开计数，不混成一句');
  assert.ok(!runs.includes('#11013 · 事件受理'), '有工作流运行时，事件受理记录不抢第一屏');
  assert.match(relRunsHtml({ total: 0, items: [] }), /没有以本任务为 involved 的运行/);

  const decisions = relDecisionsHtml({
    total: 1, truncated: false,
    items: [{ approvalId: 'draft:Task/global/x', obj: 'Task/global/x', decision: 'granted', judgedBy: 'console-operator', rv: 9 }],
  });
  assert.match(decisions, /已批准/);
  assert.match(decisions, /console-operator/);
  assert.ok(decisions.includes('data-go="approvals"'), '审批判定可点回审批面');
  assert.match(relDecisionsHtml({ total: 0, items: [] }), /没有以本任务为主体的审批判定/);
  const truncated = relDecisionsHtml({ total: 9, truncated: true, items: decisionItems(6) });
  assert.match(truncated, /审批账共 9 条/, '截断必须写出来，不能把 6 条说成 9 条全部');
});

test('总装：三组计数 chip + 来源注脚；骨架先于异步注水', () => {
  const html = relatedGroupsHtml({
    docs: { matched: 579, scanned: 8114, items: [] },
    runs: { total: 56, items: [] },
    decisions: { total: 0, items: [] },
  });
  assert.match(html, /文档 579/);
  assert.match(html, /运行 56/);
  assert.match(html, /决策 0/);
  assert.match(html, /来源：在册对象正文检索/);
  assert.match(html, /不把「没扫到」当「没有」/);
  assert.match(taskRelatedHtml({ scope: 'global', name: 'x' }), /data-task-related="global\/x"/);
});

test('源码断言：页面必须接 related 读面（防退回只看正向声明）', () => {
  const src = readFileSync(new URL('../src/screens/tasks.js', import.meta.url), 'utf8');
  const api = readFileSync(new URL('../src/core/api.js', import.meta.url), 'utf8');
  assert.match(api, /related: \(kind, scope, name\)/, 'api 要有 related 读面');
  assert.ok(api.includes("/related?scope="), '请求打到本地 /related 端点');
  assert.match(src, /hydrateTaskRelated\(/, '任务详情必须注水');
  assert.match(src, /relatedGroupsHtml\(/, '注水结果必须渲染成三组');
  assert.match(src, /ctx\.store\.isReady/, '直链首绘早于快照就绪时必须等快照，不能一次画成「任务不在册」');
});
