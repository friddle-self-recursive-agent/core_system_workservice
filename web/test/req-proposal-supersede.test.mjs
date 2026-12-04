// req-proposal-supersede.test.mjs —— 提案第三条动线后端闭环（req-proposal-discuss-and-reapply）：
// 对话改稿 → 落草稿(anchor) → supersede 同 anchor 其余稿 → fromDraft apply；
// 旧后端（草稿写面 405/503）回退直写；提案卡显式展示改稿 summary/stale。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { applyWithDraftSupersede } from '../src/core/draft-apply.js';
import { proposalDraftHtml } from '../src/screens/misc.js';

const ref = { kind: 'Proposal', scope: 'global', name: 'p', rv: 1 };

function fakeApi(overrides = {}) {
  const calls = [];
  const api = {
    object: async () => ({ ok: true, data: { resourceVersion: 7 } }),
    saveDraft: async (p) => { calls.push(['draft', p]); return { ok: true, data: { action: 'staged' } }; },
    supersedeDrafts: async (p) => { calls.push(['supersede', p]); return { ok: true, data: { count: 2 } }; },
    apply: async (p) => { calls.push(['apply', p]); return { ok: true, data: { rv: 8, action: 'update' } }; },
    ...overrides,
  };
  return { api, calls };
}

test('同源多稿：落稿带 anchor → supersede keep=自身 → fromDraft apply（不直写内容）', async () => {
  const { api, calls } = fakeApi();
  const r = await applyWithDraftSupersede({ api }, ref, 'kind: Proposal\n', { fieldManager: 'console:doc-chat' });
  assert.equal(r.ok, true);
  assert.deepEqual(calls.map((c) => c[0]), ['draft', 'supersede', 'apply']);
  const draft = calls[0][1];
  assert.equal(draft.anchor, 'Proposal/global/p');
  assert.equal(draft.baseResourceVersion, 7);
  assert.equal(draft.content, 'kind: Proposal\n');
  const sup = calls[1][1];
  assert.equal(sup.anchor, 'Proposal/global/p');
  assert.equal(sup.keep, 'Proposal/global/p');
  const apply = calls[2][1];
  assert.equal(apply.fromDraft, true);
  assert.equal(apply.content, undefined, 'fromDraft 不携 content（差异以草稿为准）');
});

test('旧后端兼容：草稿写面 405/503 → 回退直写 content+rv，不假装已作废', async () => {
  const { api, calls } = fakeApi({
    saveDraft: async (p) => { calls.push(['draft', p]); return { ok: false, status: 405, error: '写面未开启' }; },
  });
  const r = await applyWithDraftSupersede({ api }, ref, 'kind: Proposal\n', {});
  assert.equal(r.ok, true);
  assert.deepEqual(calls.map((c) => c[0]), ['draft', 'apply']);
  assert.equal(calls[1][1].content, 'kind: Proposal\n');
  assert.equal(calls[1][1].resourceVersion, 7);
});

test('提案卡：真实草稿 summary 上屏；stale 显式 superseded by X；无稿=空串', () => {
  const live = proposalDraftHtml(ref, [{ kind: 'Proposal', scope: 'global', name: 'p', summary: '补上验收标准第 3 条' }]);
  assert.match(live, /补上验收标准第 3 条/);
  assert.match(live, /会话草稿待批/);
  const stale = proposalDraftHtml(ref, [{ kind: 'Proposal', scope: 'global', name: 'p', summary: '旧稿', stale: true, supersededBy: 'Proposal/global/p' }]);
  assert.match(stale, /已作废（superseded by Proposal\/global\/p）/);
  assert.equal(proposalDraftHtml(ref, []), '');
  // 真实提案行（/v1/proposals / 对象枚举）可能没有 kind 字段：缺省 Proposal，仍要看到真稿。
  const realRow = { scope: 'global', name: 'p', title: '提案' };
  const liveRow = proposalDraftHtml(realRow, [{ kind: 'Proposal', scope: 'global', name: 'p', summary: '补验收' }]);
  assert.match(liveRow, /补验收/);
  assert.match(liveRow, /会话草稿待批/);
});
