// issue383-welcome-relayout.test.mjs —— #383 总览页重排版验收锚（用户裁决优先级序）：
// ① 审批区置顶放大（第一屏主体）；② 在跑 Workflows（任务名+相位+耗时）与
// ③ workflow metric 看板同栅格；④ 旧三卡（Agent 辅助/收件箱/任务中心）降级为顶部窄条计数胶囊。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { render as welcomeRender } from '../src/screens/welcome.js';

const SRC = (rel) => readFileSync(new URL(rel, import.meta.url), 'utf8');

function fakeDom() {
  const prev = { document: globalThis.document, CSS: globalThis.CSS, location: globalThis.location };
  globalThis.document = { querySelector: () => null, querySelectorAll: () => [] };
  globalThis.CSS = { escape: (s) => String(s) };
  globalThis.location = { hash: '#/welcome' };
  return () => { for (const k of Object.keys(prev)) { if (prev[k] === undefined) delete globalThis[k]; else globalThis[k] = prev[k]; } };
}

function ctxOf() {
  const store = {
    objects: () => [], events: () => [], drafts: () => [], proposals: () => [],
    tasks: () => [], runs: () => [{ workflow: 'wf-a', run: 1, status: 'suspended', involved: 'Workflow/global/wf-a' }],
    sessions: () => [], attention: () => [], inbox: () => null,
  };
  return { store, api: {}, params: {}, go: () => {} };
}

test('#383 版式优先级：窄条胶囊 → 审批置顶 → 在跑 Workflows/metric 看板同栅格 → 核心 Agent', () => {
  const restore = fakeDom();
  try {
    const el = { innerHTML: '', isConnected: true, querySelector: () => null, querySelectorAll: () => [], addEventListener: () => {} };
    welcomeRender(el, ctxOf());
    const html = el.innerHTML;
    const at = (needle) => { const i = html.indexOf(needle); assert.ok(i >= 0, needle + ' 在场'); return i; };
    assert.ok(at('dash-action-strip') < at('prio-first'), '窄条入口在审批区之前');
    assert.ok(at('prio-first') < at('dash-grid dash-grid-prio'), '审批区置顶放大（第一屏主体）');
    const grid = html.slice(html.indexOf('dash-grid dash-grid-prio'));
    assert.ok(grid.indexOf('正在跑的 Workflows') < grid.indexOf('data-wf-metrics-box'), '左栏=在跑 Workflows、右栏=metric 看板');
    assert.ok(html.indexOf('dash-grid dash-grid-prio') < html.indexOf('zone-t">核心 Agent'), '核心 Agent 退居其后');
    assert.ok(!html.includes('dash-entry-row') && !html.includes('dash-stats compact'), '重复计数大卡退役（#383）');
  } finally { restore(); }
});

test('#383 总览保留指标入口，详细汇总在指标页读取', () => {
  const src = SRC('../src/screens/welcome.js');
  assert.match(src, /data-wf-metrics-box/);
  assert.match(src, /btnGo\(tr\('查看工作流耗时与用量'\), 'metrics\/workflows', \{ variant: 'secondary'/);
  const wel = src.slice(src.indexOf('export function render('), src.indexOf('export function workflowMetricsCardHtml('));
  assert.doesNotMatch(wel, /hydrateWorkflowMetrics\(el, ctx\)/);
});
