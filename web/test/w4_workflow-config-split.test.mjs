/* w4_ —— #55 / R-ENG-7 前端三文件拆分守护：
 * ① i18n-en.js / workflow-config.js / workflows.js 及拆分后新模块全部 ≤800 行；
 * ② 对外导出面与拆分前逐字一致（config 7 项、workflows 15 项）；
 * ③ 模块依赖单向、无循环（spec ← studio ← config；parts → workflows 单向）；
 * ④ 导出函数可调用、零语义变化冒烟。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const src = (rel) => readFileSync(new URL(rel, import.meta.url), 'utf8');
const lineCount = (rel) => src(rel).replace(/\n$/, '').split('\n').length;

const FILES = [
  '../src/core/i18n-en.js',
  '../src/screens/workflow-config.js',
  '../src/screens/workflow-spec.js',
  '../src/screens/workflow-studio.js',
  '../src/screens/workflows.js',
  '../src/screens/workflow-parts.js',
  '../src/screens/workflow-manage.js',
];

test('R-ENG-7：#55 涉及的六个 JS 文件全部 ≤800 行（含注释与空行）', () => {
  for (const rel of FILES) {
    const n = lineCount(rel);
    assert.ok(n <= 800, `${rel} = ${n} 行，超过 R-ENG-7 上限 800`);
  }
  // EN 词典 JSON 本体（非 JS，不入 lint 集合，仍记录行数供复核）
  assert.ok(lineCount('../src/core/locales/en.json') > 0, 'en.json 词典本体在场');
});

const sorted = (x) => (Array.isArray(x) ? [...x] : Object.keys(x)).sort();

test('workflow-config.js 对外导出面与拆分前一致（门面 re-export，#108 起含 bindWfGraphHover）', async () => {
  const cfg = await import('../src/screens/workflow-config.js');
  assert.deepEqual(sorted(cfg), sorted([
    'WF_TERMINAL_STATUS', 'defaultLoopSpec', 'buildWorkflowYaml', 'wfGraphHtml', 'bindWfGraphHover',
    'workflowStudioHtml', 'bindWorkflowStudio', 'openProviderDrawer',
  ]));
});

test('workflows.js 对外导出面与拆分前一致（20 项——含 involvedRefsHtml 涉及锚纪律原语，main/events/既有测试照旧 import）', async () => {
  const wf = await import('../src/screens/workflows.js');
  assert.deepEqual(sorted(wf), sorted([
    'wfAnchorOfRoute', 'wfClock', 'wfElapsed', 'wfAttention', 'phaseGraphHtml',
    'templatesSectionHtml', 'wfTaskKey', 'wfSessionAnchor', 'wfRealSession',
    'wfHeadlessChip', 'wfNodeGraphHtml', 'wfExecState', 'wfFlowNodesHtml',
    'wfRunNodesHtml', 'render', 'involvedRefsHtml',
    'phaseFilteredRuns', 'wfPhaseRunsHtml', 'paintPhaseTabsHtml', 'sessionLogTranscriptOf',
  ]));
});

test('拆分模块导出各自职责面，且依赖单向、无循环', async () => {
  const spec = await import('../src/screens/workflow-spec.js');
  const studio = await import('../src/screens/workflow-studio.js');
  const parts = await import('../src/screens/workflow-parts.js');
  assert.deepEqual(sorted(spec), sorted([
    'WF_TERMINAL_STATUS', 'defaultLoopSpec', 'buildWorkflowYaml', 'NODE_UNITS', 'UNIT_CHIP', 'wfGraphHtml', 'bindWfGraphHover',
  ]));
  assert.deepEqual(sorted(studio), sorted([
    'workflowStudioHtml', 'bindWorkflowStudio', 'openProviderDrawer',
  ]));
  for (const key of [
    'RUN_CLS', 'REG_CLS', 'PH_CLS', 'isTerminalRun', 'runChip', 'phChip', 'wfDesignRoute',
    'WF_ALIASES', 'wfApiRows', 'wfApiRuns', 'wfApiTasks', 'wfTaskIndex',
    'wfTaskKey', 'wfSessionAnchor', 'wfRealSession', 'wfHeadlessChip', 'wfSessionChip',
    'wfNodeStats', 'wfNodeGraphHtml', 'bindWfNodeGraph', 'wfExecState',
    'wfFlowNodesHtml', 'wfRunNodesHtml', 'wfTasksHtml', 'wfRunsHtml', 'wfEditActions',
  ]) assert.notEqual(parts[key], undefined, `workflow-parts 缺少 ${key}`);

  assert.doesNotMatch(src('../src/screens/workflow-spec.js'), /from ['"]\.\/workflow-(studio|config)\.js['"]/, 'spec 不得反向依赖 studio/config');
  assert.doesNotMatch(src('../src/screens/workflow-studio.js'), /from ['"]\.\/workflow-config\.js['"]/, 'studio 不得反向依赖门面');
  assert.doesNotMatch(src('../src/screens/workflow-parts.js'), /from ['"]\.\/workflows\.js['"]/, 'parts 不得反向依赖屏幕入口');
  assert.match(src('../src/screens/workflows.js'), /from ['"]\.\/workflow-parts\.js['"]/, '屏幕入口显式 import 共享 helper');
});

test('零语义变化冒烟：声明骨架 / YAML / 相位图 / 工作台 / 执行面判定跨门面一致', async () => {
  const cfg = await import('../src/screens/workflow-config.js');
  const spec = await import('../src/screens/workflow-spec.js');
  const studio = await import('../src/screens/workflow-studio.js');
  const wf = await import('../src/screens/workflows.js');

  assert.equal(cfg.defaultLoopSpec, spec.defaultLoopSpec, '门面与原模块同一函数引用');
  assert.equal(cfg.workflowStudioHtml, studio.workflowStudioHtml, '门面与 studio 同一函数引用');
  assert.equal(cfg.WF_TERMINAL_STATUS.has('Failed'), true);
  assert.match(cfg.buildWorkflowYaml(cfg.defaultLoopSpec('demo')), /kind: Workflow/);
  assert.match(cfg.wfGraphHtml([{ name: 'log-event', phase: 'Idle' }], []), /wf-graph-node/);
  assert.match(cfg.workflowStudioHtml({ spec: {}, primaryScope: 'global' }, 'demo'), /data-wf-studio/);
  assert.equal(wf.wfExecState({ execution: { state: 'bound', connector: 'c' } }, true).state, 'bound');
  assert.equal(wf.wfAnchorOfRoute('core-workflow'), 'core-workflow');
});
