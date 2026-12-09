/* docs-workflows.test.mjs —— 文档库「工作流」维锚测（issue #312 第二项）。
 *
 * 用户双点：「文档库的分类/类型过滤没有 workflow 入口，想看有哪些核心的 workflow 无处可看；
 * 而 /v1/workflows 明明有 13 个在册。」
 *
 * 机械验收：
 *   ① 维 tab 两面（文档默认 | 工作流），工作流面列出 /v1/workflows 在册行（名称/最新 run/状态/时间）；
 *   ② 核心 workflow（developer-loop/devops-core/gh-issue-trigger/session-analysis）置顶且带「核心」标记；
 *   ③ 每行可下钻 #/wf/<name>（data-go=wf/<name>）；
 *   ④ 坏响应/空册=诚实空态，不冒充清单。
 */
import { test } from 'node:test';
import assert from 'node:assert/strict';

import {
  CORE_DOCS_WORKFLOWS, docsViewTabsHtml, docsWorkflowRows, sortDocsWorkflowRows,
  workflowStatusChip, docsWorkflowListHtml,
} from '../src/screens/docs-workflows.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');

const apiRes = {
  count: 13,
  workflows: [
    { name: 'agent-release', latest: null },
    { name: 'workflow-session-analysis', latest: { run: 27672, phase: 'Reporting', status: 'converged', startedAt: '2026-12-06T16:05:33Z' } },
    { name: 'default-task', latest: null },
    { name: 'gh-issue-trigger', latest: { run: 27668, phase: 'Feedback', status: 'converged', startedAt: '2026-12-06T16:02:03Z' } },
    { name: 'builtin-devops-core', latest: { run: 27675, phase: 'Verifying', status: 'suspended', startedAt: '2026-12-06T16:13:03Z' } },
    { name: 'daily-page-audit', latest: null },
    { name: 'core-system-developer-loop', latest: { run: 27674, phase: 'Executing', status: 'suspended', startedAt: '2026-12-06T16:11:03Z' } },
    { name: 'runtime-artifact-cleanup', latest: null },
    { name: 'dev-delivery', latest: null },
    { name: 'devops-patrol', latest: null },
    { name: 'devops-respond', latest: null },
    { name: 'verify-vlm-frontend', latest: null },
    { name: 'builtin-developer-core', latest: null },
  ],
};

test('docsWorkflowRows：/v1/workflows 响应投影（13 在册、latest 字段映射、坏响应=空）', () => {
  const rows = docsWorkflowRows(apiRes);
  assert.equal(rows.length, 13, '在册 workflow 计数必须 = 13');
  const loop = rows.find((r) => r.name === 'core-system-developer-loop');
  assert.equal(loop.run, 27674);
  assert.equal(loop.phase, 'Executing');
  assert.equal(loop.status, 'suspended');
  assert.equal(loop.startedAt, '2026-12-06T16:11:03Z');
  assert.equal(rows.find((r) => r.name === 'agent-release').run, null, '无 run=不伪造编号');
  assert.equal(docsWorkflowRows(null).length, 0);
  assert.equal(docsWorkflowRows({}).length, 0);
  assert.equal(docsWorkflowRows({ workflows: 'no' }).length, 0);
  // 顶层裸数组响应同形兼容
  assert.equal(docsWorkflowRows(apiRes.workflows).length, 13);
  // 无名条目不入投影（不产空行）
  assert.equal(docsWorkflowRows([{ name: '' }, { latest: { run: 1 } }]).length, 0);
});

test('置顶：核心 workflow 恒排最前（声明序），其余字母序殿后', () => {
  const sorted = sortDocsWorkflowRows(docsWorkflowRows(apiRes));
  assert.deepEqual(sorted.slice(0, 4).map((r) => r.name), CORE_DOCS_WORKFLOWS.slice());
  const rest = sorted.slice(4).map((r) => r.name);
  assert.deepEqual(rest, rest.slice().sort(), '非核心段必须字母序');
  assert.equal(sorted[0].name, 'core-system-developer-loop');
  assert.equal(sorted[3].name, 'workflow-session-analysis');
  // 空/坏输入不炸
  assert.deepEqual(sortDocsWorkflowRows(null), []);
});

test('docsWorkflowListHtml：13 行全渲染 + 每行 data-go=wf/<name> 下钻 + 核心带置顶标记', () => {
  const html = docsWorkflowListHtml(docsWorkflowRows(apiRes), { loaded: true });
  assert.ok(html.includes('data-docs-wf-list'), '工作流清单容器缺席');
  for (const name of CORE_DOCS_WORKFLOWS) {
    assert.ok(html.includes('data-go="wf/' + name + '"'), '缺下钻锚 wf/' + name);
  }
  assert.ok(html.includes('data-go="wf/agent-release"'), '非核心在册 workflow 也必须可下钻');
  const coreMarks = html.match(/data-docs-wf-core/g) || [];
  assert.equal(coreMarks.length, 4, '核心标记必须恰好 4 个（置顶四面）');
  assert.ok(html.includes('在册 13'), '清单头必须写明在册总数');
  assert.ok(html.includes('#27675') && html.includes('Verifying') && html.includes('2026-12-06 16:13:03'), '最新 run/相位/终态时间必须在行内');
  // 行序=核心置顶
  assert.ok(html.indexOf('core-system-developer-loop') < html.indexOf('agent-release'), '核心必须排在非核心前');
});

test('docsWorkflowListHtml：空态诚实二分（未读到 vs 真空册），不冒充清单', () => {
  const loading = docsWorkflowListHtml([], { loaded: false });
  assert.ok(loading.includes('data-docs-wf-empty'));
  assert.ok(loading.includes('现读中'), '未读到必须显式「现读中/读失败」');
  const empty = docsWorkflowListHtml([], { loaded: true });
  assert.ok(empty.includes('在册 workflow 为空'), '真空册必须显式空态');
  assert.ok(!empty.includes('data-go='), '空态不得伪造可下钻行');
});

test('状态 chip 词形：converged=acc、suspended=warn、failed=esc、无 run=mute「无 run」', () => {
  assert.ok(workflowStatusChip('converged').includes('chip acc'));
  assert.ok(workflowStatusChip('suspended').includes('chip warn'));
  assert.ok(workflowStatusChip('failed').includes('chip esc'));
  const none = workflowStatusChip('');
  assert.ok(none.includes('chip mute') && none.includes('无 run'));
});

test('docsViewTabsHtml：文档默认面 + 工作流两面可切（data-docs-view）', () => {
  const def = docsViewTabsHtml('docs');
  assert.ok(def.includes('data-docs-view="docs"') && def.includes('data-docs-view="workflows"'));
  assert.ok(/data-docs-view="docs"[^>]*>/.test(def));
  assert.ok(!/class="fchip on" data-docs-view="workflows"/.test(def), '默认面工作流 tab 不得标 on');
  const wf = docsViewTabsHtml('workflows');
  assert.ok(/class="fchip on" data-docs-view="workflows"/.test(wf), '工作流面工作流 tab 必须标 on');
  assert.ok(def.includes('data-docs-view-row'), 'tab 行缺容器锚');
});

test('docsWorkflowRows：api.request 包装词形 {ok,data:{workflows}} 同形兼容（#312 实测 115 生产 API）', () => {
  const wrapped = { ok: true, data: apiRes };
  assert.equal(docsWorkflowRows(wrapped).length, 13);
  assert.equal(docsWorkflowRows({ ok: true, data: apiRes.workflows }).length, 13);
  assert.equal(docsWorkflowRows({ ok: false, error: 'x' }).length, 0, '失败回执=空行不冒充');
});
