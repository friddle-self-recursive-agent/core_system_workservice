/* w5appr_probe_isolation.test.mjs —— 批次5 / #85 验收探针草稿隔离验收：
 * ①探针来源词形（labels/fieldManager/reasonRef/summary/正文），agent:probe 夹具命名不误杀；
 * ②run 锚只认显式声明且在册，误挂别的 Workflow 不冒充；
 * ③pendingItems / runApprovalInfoOf 同口径过滤，正常稿仍在账；
 * ④render DOM「探针自述」不出现 + 空态诚实 + 正文级核验出队 + 判决正文隔离。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  pendingItems, draftKey, probeMarkOf, isProbeDraft, draftRunAnchorOf,
  draftRunAnchorInLedger, draftProdExcludeReason, isProdDraft,
  runApprovalInfoOf, runApprovalInfoHtml, verdictBodyOf, render as approvalsRender,
} from '../src/screens/approvals.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');

/** 复刻 #85 现场：稿正文/小结自述「验收探针」，且带 enabled: false（误批会改工作流开关）。 */
function probeDraft() {
  return {
    kind: 'Workflow', scope: 'global', name: 'gh-issue-trigger',
    fieldManager: 'ops_core_inner_agent',
    summary: '审批判决通路验证稿（ops_core_inner_agent）：本行 2026-11-28 由验收探针加入',
    content: '# 审批判决通路验证稿：本行由验收探针加入\n新增注释自述用于审批判决通路验证/验收探针；基线无\nenabled: false\n',
  };
}

function normalDraft() {
  return {
    kind: 'Workflow', scope: 'global', name: 'dev-delivery',
    fieldManager: 'agent:editor', summary: '修正发布步骤', content: 'enabled: true\n',
  };
}

function liveStore(drafts, runs = []) {
  return {
    drafts: () => drafts, runs: () => runs,
    proposals: () => [], events: () => [], inbox: () => null,
  };
}

function ctxOf(store) {
  return {
    store, params: {}, go() {},
    api: {
      draft: async (_kind, name) => {
        const d = store.drafts().find((x) => x && x.name === name);
        return { ok: true, data: { content: d ? String(d.content || '') : '' } };
      },
      object: async () => ({ ok: false, status: 404 }),
      approvals: async () => ({ ok: true, data: { approvals: [] } }),
    },
  };
}

/** 最小 DOM 桩：只满足 diff/判决注水与计数回填，不引入 jsdom。 */
function fakeDom() {
  const prev = { document: globalThis.document, CSS: globalThis.CSS, location: globalThis.location };
  const boxes = new Map();
  globalThis.document = {
    querySelector(sel) {
      if (!boxes.has(sel)) boxes.set(sel, {
        innerHTML: '', isConnected: true, remove() { this.isConnected = false; },
      });
      return boxes.get(sel);
    },
    querySelectorAll() { return []; },
  };
  globalThis.CSS = { escape: (s) => String(s) };
  globalThis.location = { hash: '#/approvals' };
  return {
    boxes,
    restore() {
      if (prev.document === undefined) delete globalThis.document; else globalThis.document = prev.document;
      if (prev.CSS === undefined) delete globalThis.CSS; else globalThis.CSS = prev.CSS;
      if (prev.location === undefined) delete globalThis.location; else globalThis.location = prev.location;
    },
  };
}

function fakeEl() {
  return {
    innerHTML: '', isConnected: true,
    querySelector: () => null, querySelectorAll: () => [],
    addEventListener() {}, getAttribute: () => null,
  };
}

const flush = () => new Promise((resolve) => setTimeout(resolve, 0));

test('w5appr ①：探针自述词形命中 labels/来源/小结/正文；agent:probe 夹具命名不误杀', () => {
  assert.equal(probeMarkOf(probeDraft()), 'self-note', '现场稿小结+正文双命中');
  assert.equal(probeMarkOf({ labels: ['core/probe:ui'] }), 'label');
  assert.equal(probeMarkOf({ labels: ['probe'] }), 'label');
  assert.equal(probeMarkOf({ labels: { 'core/probe': 'verify' } }), 'label');
  assert.equal(probeMarkOf({ fieldManager: 'core/probe:ui' }), 'self-note');
  assert.equal(probeMarkOf({ reasonRef: 'self-test:approval' }), 'self-note');
  assert.equal(isProbeDraft({ content: '新增注释自述用于验收探针；基线无' }), true);
  for (const d of [
    { fieldManager: 'agent:probe', summary: '修正步骤', content: 'enabled: true' },
    { labels: ['prod'], fieldManager: 'agent:editor' },
    { kind: 'Workflow', name: 'detail-probe', summary: '正常修改' },
  ]) {
    assert.equal(isProbeDraft(d), false, '非来源标记不误杀：' + JSON.stringify(d));
  }
});

test('w5appr ②：run 锚只认显式声明且在册；误挂别的 Workflow 不冒充', () => {
  const store = liveStore([], [
    { workflow: 'gh-issue-trigger', run: 262, status: 'suspended' },
    { workflow: 'wf-live', run: 7, status: 'suspended' },
  ]);
  assert.equal(draftRunAnchorOf(normalDraft()), null, '无声明=不猜「最新挂起 run」');
  const valid = { ...normalDraft(), name: 'wf-live', run: 7, workflow: 'wf-live' };
  assert.equal(draftRunAnchorInLedger(store, draftRunAnchorOf(valid), valid), true);
  assert.equal(isProdDraft(valid, store), true);

  const orphan = { ...normalDraft(), run: 999 };
  assert.equal(draftRunAnchorInLedger(store, draftRunAnchorOf(orphan), orphan), false);
  assert.match(draftProdExcludeReason(orphan, store), /在册/);

  const labelAnchored = { ...normalDraft(), name: 'wf-live', labels: { run: 'Workflow/global/wf-live#7' } };
  assert.equal(draftRunAnchorInLedger(store, draftRunAnchorOf(labelAnchored), labelAnchored), true);

  const mismatched = { kind: 'Workflow', scope: 'global', name: 'dev-delivery', runRef: 'Workflow/global/wf-live#7' };
  const anchor = draftRunAnchorOf(mismatched);
  assert.equal(anchor.workflow, 'wf-live');
  assert.equal(draftRunAnchorInLedger(store, anchor, mismatched), false, '稿是 dev-delivery 却挂 wf-live=误挂');
  assert.equal(isProdDraft(mismatched, store), false, '误挂 run 不冒充生产待审');
  assert.equal(draftProdExcludeReason(normalDraft(), store), '', '无锚正常稿恒在账');
});

test('w5appr ③：pendingItems 排除探针/误挂稿，正常稿与在册锚稿仍在账', () => {
  const valid = { ...normalDraft(), name: 'wf-live', run: 7, workflow: 'wf-live' };
  const orphan = { ...normalDraft(), name: 'orphan-run', run: 999 };
  const store = liveStore([probeDraft(), valid, orphan, normalDraft()], [
    { workflow: 'wf-live', run: 7, status: 'suspended' },
  ]);
  const keys = pendingItems({ store }).map((x) => x.key);
  assert.ok(keys.includes(draftKey(normalDraft())), '正常稿在账');
  assert.ok(keys.includes(draftKey(valid)), '在册 run 锚稿在账');
  assert.equal(keys.includes(draftKey(probeDraft())), false, '探针自述稿出队');
  assert.equal(keys.includes(draftKey(orphan)), false, '误挂 run 稿出队');
});

test('w5appr ④：run 卡「待审草稿」只数生产稿；判决正文自述探针被隔离不冒名', () => {
  const store = liveStore([probeDraft(), normalDraft()]);
  const info = runApprovalInfoOf(store, 'wf-live', 'global', '7', '');
  assert.deepEqual(info.drafts, ['Workflow/global/dev-delivery'], '探针稿不计入待审草稿');
  const html = runApprovalInfoHtml(info);
  assert.match(html, /待审草稿 1 份/);
  assert.doesNotMatch(html, /gh-issue-trigger/);
  assert.equal(verdictBodyOf('verdict: |\n  审批判决通路验证稿：本行由验收探针加入\n').isolated, true);
  assert.equal(verdictBodyOf('verdict: |\n  修正了权限默认值\n').isolated, false);
});

test('w5appr ⑤：render DOM 零「探针自述」/零误挂稿，正常稿在册，空态诚实', async () => {
  const dom = fakeDom();
  try {
    const el = fakeEl();
    approvalsRender(el, ctxOf(liveStore([probeDraft(), normalDraft()])));
    assert.doesNotMatch(el.innerHTML, /探针自述|验收探针|gh-issue-trigger/);
    assert.match(el.innerHTML, /dev-delivery/, '正常草稿仍在待审清单');
    assert.match(el.innerHTML, /<b>1<\/b>/, '计数剔除探针稿');
    await flush();
    assert.doesNotMatch(el.innerHTML, /探针自述/, 'diff/判决注水后仍不露出探针自述');

    const onlyProbe = fakeEl();
    approvalsRender(onlyProbe, ctxOf(liveStore([probeDraft()])));
    assert.match(onlyProbe.innerHTML, /暂无待审事项/, '全是探针稿=诚实空态');
    assert.doesNotMatch(onlyProbe.innerHTML, /待审草稿/);
  } finally { dom.restore(); }
});

test('w5appr ⑥：正文现读才暴露的探针自述稿即时出队，不注水 diff', async () => {
  const dom = fakeDom();
  try {
    const hidden = {
      kind: 'DocReview', scope: 'global', name: 'hidden-probe-note',
      fieldManager: 'agent:editor', summary: '正常小结',
      // 清单层无来源标记——探针自述只在 GET /v1/drafts/{kind}/{name} 正文里
    };
    const store = liveStore([hidden]);
    const ctx = ctxOf(store);
    ctx.api.draft = async () => ({ ok: true, data: { content: '# 本行由验收探针加入\n' } });
    assert.equal(pendingItems(ctx).length, 1, '清单层无标记时在册');
    approvalsRender(fakeEl(), ctx);
    await flush();
    assert.match(draftProdExcludeReason(hidden, store), /核验/, '正文级来源核验命中');
    assert.equal(pendingItems(ctx).length, 0, '正文级核验后出队');
    assert.equal(Array.from(dom.boxes.keys()).filter((k) => k.includes('data-apdiff')).length, 0, '未注水 diff');
  } finally { dom.restore(); }
});

test('w5appr ⑦：run 卡判决正文含探针自述→中性隔离注记，不冒充生产判决', async () => {
  const dom = fakeDom();
  try {
    const store = liveStore([], [
      { workflow: 'gh-issue-trigger', run: 262, status: 'suspended', involved: 'Workflow/global/gh-issue-trigger' },
    ]);
    const ctx = ctxOf(store);
    ctx.api.object = async (kind) => kind === 'DocumentDiff'
      ? { ok: true, data: { content: 'verdict: |\n  审批判决通路验证稿：本行由验收探针加入\n' } }
      : { ok: false, status: 404 };
    approvalsRender(fakeEl(), ctx);
    await flush();
    const vb = Array.from(dom.boxes.entries()).find(([k]) => k.startsWith('[data-apverdict='));
    assert.ok(vb, 'run 卡判决容器在册');
    assert.match(vb[1].innerHTML, /已隔离/);
    assert.doesNotMatch(vb[1].innerHTML, /验收探针|探针自述|验证稿/, '自述原文不上生产审批卡');
  } finally { dom.restore(); }
});
