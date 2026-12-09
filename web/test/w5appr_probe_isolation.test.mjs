/* w5appr_probe_isolation.test.mjs —— 批次5 / #85 验收探针草稿隔离 + #146 结构化纠偏验收：
 * ①隔离只认 labels + writer/fieldManager 白名单；正文词形只做提示不隔离；
 * ②run 锚只认显式声明且在册，误挂别的 Workflow 不冒充；
 * ③pendingItems / runApprovalInfoOf 同口径过滤，正常稿与「正文引用探针字样的真稿」仍在账；
 * ④render DOM 结构化探针稿出队；判决字段级隔离证据上屏，正文-only 真判决照常显示。
 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  pendingItems, draftKey, probeMarkOf, probeEvidenceOf, probeEvidenceTextOf, probeHintOf,
  isProbeDraft, draftRunAnchorOf, draftRunAnchorInLedger, draftProdExcludeReason, isProdDraft,
  runApprovalInfoOf, runApprovalInfoHtml, verdictBodyOf, render as approvalsRender,
} from '../src/screens/approvals.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');

/** 真·探针稿：结构化来源标记 + 自述正文（命中隔离，证据来自结构字段）。 */
function probeDraft() {
  return {
    kind: 'Workflow', scope: 'global', name: 'gh-issue-trigger',
    fieldManager: 'core/probe:ui', labels: ['验收探针'],
    summary: '审批判决通路验证稿（core/probe:ui）：本行由验收探针加入',
    content: '# 审批判决通路验证稿：本行由验收探针加入\nenabled: false\n',
  };
}

/** #146 误伤现场：真实判决正文引用「探针自述」做核对说明——无结构化来源标记，不得隔离。 */
function bodyOnlyDraft() {
  return {
    kind: 'Workflow', scope: 'global', name: 'dev-review',
    fieldManager: 'ops_core_inner_agent',
    summary: '修正权限默认值（核对说明：引用探针自述词形以确认排除范围）',
    content: 'enabled: true\n# 核对：正文含「探针自述」字样仅为说明，不是来源标记\n',
  };
}

function normalDraft() {
  return {
    kind: 'Workflow', scope: 'global', name: 'dev-delivery',
    fieldManager: 'agent:editor', summary: '修正发布步骤', content: 'enabled: true\n',
  };
}

function liveStore(drafts, runs = [], events = []) {
  return {
    drafts: () => drafts, runs: () => runs,
    proposals: () => [], events: () => events, inbox: () => null,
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

test('w5appr ①：隔离只认 labels + writer/fieldManager；正文词形只提示不隔离；agent:probe 夹具命名不误杀', () => {
  for (const d of [{ labels: ['core/probe:ui'] }, { labels: ['probe'] }, { labels: { 'core/probe': 'verify' } }]) {
    assert.equal(probeMarkOf(d), 'label:labels', '显式探针 label 隔离：' + JSON.stringify(d));
  }
  assert.equal(probeMarkOf({ fieldManager: 'core/probe:ui' }), 'source:fieldManager');
  assert.equal(probeMarkOf({ writer: 'core/probe:ui' }), 'source:writer');
  assert.match(probeEvidenceTextOf({ fieldManager: 'core/probe:ui' }), /fieldManager=core\/probe:ui/, '隔离给出字段证据');
  // #146：正文-only（含 reasonRef/summary/content）不再隔离，只留加分提示。
  assert.equal(probeMarkOf({ reasonRef: 'self-test:approval' }), '');
  assert.equal(probeMarkOf(bodyOnlyDraft()), '');
  assert.equal(isProbeDraft(bodyOnlyDraft()), false, '正文引用探针字样不隔离真稿');
  assert.ok(probeHintOf(bodyOnlyDraft()), '正文词形命中=加分提示在场');
  for (const d of [
    { fieldManager: 'agent:probe', summary: '修正步骤', content: 'enabled: true' },
    { labels: ['prod'], fieldManager: 'agent:editor' },
    { kind: 'Workflow', name: 'detail-probe', summary: '正常修改' },
  ]) {
    assert.equal(isProbeDraft(d), false, '非结构化来源标记不误杀：' + JSON.stringify(d));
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
  assert.match(draftProdExcludeReason(probeDraft(), store), /来源标记非生产（.*=.*）/, '隔离原因带具体字段证据而非只给结论');
  assert.equal(draftProdExcludeReason(normalDraft(), store), '', '无锚正常稿恒在账');
});

test('w5appr ③：pendingItems 排除结构化探针/误挂稿，正文引用探针字样的真稿仍在账', () => {
  const valid = { ...normalDraft(), name: 'wf-live', run: 7, workflow: 'wf-live' };
  const orphan = { ...normalDraft(), name: 'orphan-run', run: 999 };
  const store = liveStore([probeDraft(), bodyOnlyDraft(), valid, orphan, normalDraft()], [
    { workflow: 'wf-live', run: 7, status: 'suspended' },
  ]);
  const keys = pendingItems({ store }).map((x) => x.key);
  assert.ok(keys.includes(draftKey(normalDraft())), '正常稿在账');
  assert.ok(keys.includes(draftKey(bodyOnlyDraft())), '正文引用探针字样的真稿仍在账（#146 不误隔离）');
  assert.ok(keys.includes(draftKey(valid)), '在册 run 锚稿在账');
  assert.equal(keys.includes(draftKey(probeDraft())), false, '结构化探针稿出队');
  assert.equal(keys.includes(draftKey(orphan)), false, '误挂 run 稿出队');
});

test('w5appr ④：run 卡「待审草稿」只数生产稿；判决结构化来源才隔离且带字段证据', () => {
  const store = liveStore([probeDraft(), bodyOnlyDraft(), normalDraft()]);
  const info = runApprovalInfoOf(store, 'wf-live', 'global', '7', '');
  assert.deepEqual(info.drafts, ['Workflow/global/dev-review', 'Workflow/global/dev-delivery'], '结构化探针稿不计入待审草稿，正文引用稿计入');
  assert.match(runApprovalInfoHtml(info), /待审草稿 2 份/);
  assert.doesNotMatch(runApprovalInfoHtml(info), /gh-issue-trigger/);
  // #146：正文-only 判决（哪怕引用「验收探针」）不再隔离；结构化来源才隔离。
  assert.equal(verdictBodyOf({ content: 'verdict: |\n  审批判决通路验证稿：本行引用探针自述做核对说明\n' }).isolated, false);
  assert.equal(verdictBodyOf('verdict: |\n  修正了权限默认值\n').isolated, false);
  const iso = verdictBodyOf({ content: 'verdict: |\n  修正了权限默认值\n', fieldManager: 'core/probe:ui' });
  assert.equal(iso.isolated, true);
  assert.match(iso.evidence, /fieldManager=core\/probe:ui/, '判决隔离给出具体字段证据');
});

test('w5appr ⑤：render DOM 结构化探针稿出队，正常稿在册，空态诚实', async () => {
  const dom = fakeDom();
  try {
    const el = fakeEl();
    approvalsRender(el, ctxOf(liveStore([probeDraft(), normalDraft()])));
    assert.doesNotMatch(el.innerHTML, /gh-issue-trigger/, '结构化探针稿不进清单');
    assert.match(el.innerHTML, /dev-delivery/, '正常草稿仍在待审清单');
    assert.match(el.innerHTML, /<b>1<\/b>/, '计数剔除结构化探针稿');
    await flush();

    const onlyProbe = fakeEl();
    approvalsRender(onlyProbe, ctxOf(liveStore([probeDraft()])));
    assert.match(onlyProbe.innerHTML, /暂无待审事项/, '全是探针稿=诚实空态');
    assert.doesNotMatch(onlyProbe.innerHTML, /待审草稿/);
  } finally { dom.restore(); }
});

test('w5appr ⑥：现读才暴露的结构化来源字段即出队；正文-only 探针词形稿不出队', async () => {
  const dom = fakeDom();
  try {
    const hidden = {
      kind: 'DocReview', scope: 'global', name: 'hidden-probe-note',
      fieldManager: 'agent:editor', summary: '正常小结',
      // 清单层无来源标记——labels 探针标记只在 GET /v1/drafts/{kind}/{name} 正文现读里
    };
    const store = liveStore([hidden]);
    const ctx = ctxOf(store);
    ctx.api.draft = async () => ({ ok: true, data: { content: '# 正常正文\n', labels: ['core/probe:ui'] } });
    assert.equal(pendingItems(ctx).length, 1, '清单层无标记时在册');
    approvalsRender(fakeEl(), ctx);
    await flush();
    assert.match(draftProdExcludeReason(hidden, store), /核验/, '现读结构化来源核验命中');
    assert.equal(pendingItems(ctx).length, 0, '现读核验后出队');

    // 正文-only 词形（无结构化来源）不清退——#146 不因引用字样误伤真稿。
    const bodyOnly = { kind: 'DocReview', scope: 'global', name: 'body-only-note', fieldManager: 'agent:editor' };
    const s2 = liveStore([bodyOnly]);
    const c2 = ctxOf(s2);
    c2.api.draft = async () => ({ ok: true, data: { content: '# 本行引用探针自述做核对说明\n' } });
    approvalsRender(fakeEl(), c2);
    await flush();
    assert.equal(pendingItems(c2).length, 1, '正文-only 词形不出队（只提示）');
  } finally { dom.restore(); }
});

test('w5appr ⑦：判决结构化来源→隔离+字段证据；正文-only 探针字样→判决照常显示', async () => {
  const dom = fakeDom();
  try {
    const store = liveStore([], [
      { workflow: 'gh-issue-trigger', run: 262, status: 'suspended', involved: 'Workflow/global/gh-issue-trigger' },
    ]);
    const ctx = ctxOf(store);
    ctx.api.object = async (kind) => kind === 'DocumentDiff'
      ? { ok: true, data: { content: 'verdict: |\n  修正了权限默认值\n', fieldManager: 'core/probe:ui' } }
      : { ok: false, status: 404 };
    approvalsRender(fakeEl(), ctx);
    await flush();
    const vb = Array.from(dom.boxes.entries()).find(([k]) => k.startsWith('[data-apverdict='));
    assert.ok(vb, 'run 卡判决容器在册');
    assert.match(vb[1].innerHTML, /已隔离/);
    assert.match(vb[1].innerHTML, /fieldManager=core\/probe:ui/, '字段证据上屏');

    // 正文-only 探针字样（真实判决引用做核对）→不隔离，判决正文显示+提示徽章。
    const store2 = liveStore([], [
      { workflow: 'gh-issue-trigger', run: 263, status: 'suspended', involved: 'Workflow/global/gh-issue-trigger' },
    ]);
    const ctx2 = ctxOf(store2);
    ctx2.api.object = async (kind) => kind === 'DocumentDiff'
      ? { ok: true, data: { content: 'verdict: |\n  已核对探针自述字样，确认不属本批\n', fieldManager: 'ops_core_inner_agent' } }
      : { ok: false, status: 404 };
    const dom2 = fakeDom();
    try {
      approvalsRender(fakeEl(), ctx2);
      await flush();
      const vb2 = Array.from(dom2.boxes.entries()).find(([k]) => k.startsWith('[data-apverdict='));
      assert.ok(vb2, 'run 卡判决容器在册');
      assert.doesNotMatch(vb2[1].innerHTML, /已隔离/);
      assert.match(vb2[1].innerHTML, /已核对探针自述字样/, '真实判决正文照常显示');
    } finally { dom2.restore(); }
  } finally { dom.restore(); }
});
