/* issue283-readonly.test.mjs —— issue #283 审批只读会话如实呈现：
 * ① 403/405 错误带原因词形（writeDeniedWordOf——空 body 不再静默失败）；
 * ② 探针回执→写权态映射（writeCapOf：403/405/401=只读，校验层词形=可写，网络=unknown）；
 * ③ 只读会话审批卡不再渲染可点击假按钮（readonlyGateHtml 替代批准/驳回）；
 * ④ 计数同源（后端口径）由 Go 侧单测覆盖（flowbind.InboxPendingCount）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { writeDeniedWordOf, createApi } from '../src/core/api.js';
import {
  writeCapOf, sessionReadonly, sessionWriteCap, readonlyGateHtml, itemHtml,
} from '../src/screens/approvals.js';

test('403/405 空 body 错误带原因词形（不裸传 HTTP 403）', () => {
  assert.match(writeDeniedWordOf(403, ''), /403.*只读会话无批准权|权限不足/);
  assert.match(writeDeniedWordOf(405, ''), /405.*--allow-apply|方法不允许/);
  // 服务端已给词形时原样透传（不覆盖更具体原因）。
  assert.equal(writeDeniedWordOf(403, 'denied write on global'), 'denied write on global');
  assert.equal(writeDeniedWordOf(500, ''), 'HTTP 500');
});

test('writeCapOf 探针回执→写权态（403/405/401=只读；400 校验词形=可写；0=unknown）', () => {
  assert.equal(writeCapOf({ ok: false, status: 403 }).state, 'readonly');
  assert.equal(writeCapOf({ ok: false, status: 405 }).state, 'readonly');
  assert.equal(writeCapOf({ ok: false, status: 401 }).state, 'readonly');
  assert.equal(writeCapOf({ ok: false, status: 400 }).state, 'ok'); // 校验层拒绝=写通路在
  assert.equal(writeCapOf({ ok: false, status: 404 }).state, 'ok');
  assert.equal(writeCapOf({ ok: true, status: 200 }).state, 'ok');
  assert.equal(writeCapOf({ ok: false, status: 0 }).state, 'unknown');
  assert.match(writeCapOf({ ok: false, status: 403 }).reason, /403/);
});

test('只读会话审批卡不出可点击假按钮（run 闸卡=提示词形）', () => {
  const ctx = {
    store: {
      drafts: () => [], runs: () => [], proposals: () => [],
      events: () => [], objects: () => [], inbox: () => null,
    },
  };
  const it = { kind: 'run', key: 'run|wf-a#7', run: { workflow: 'wf-a', run: 7, status: 'suspended', phase: 'AwaitingApproval', owner: 'global', involved: 'Workflow/global/wf-a' } };
  sessionWriteCap.state = 'ok';
  const writableHtml = itemHtml(ctx, it, 0, false, true);
  assert.match(writableHtml, /data-ap-grant/);
  sessionWriteCap.state = 'readonly';
  const roHtml = itemHtml(ctx, it, 0, false, true);
  assert.doesNotMatch(roHtml, /data-ap-grant|data-ap-reject/);
  assert.match(roHtml, /只读会话无批准权/);
  assert.match(readonlyGateHtml(), /登录或使用读写凭据/);
  sessionWriteCap.state = 'unknown';
  assert.equal(sessionReadonly(), false);
});

test('createApi 写面 403/405 回执带原因词形（fetch 桩）', async () => {
  const orig = globalThis.fetch;
  globalThis.fetch = async () => ({ ok: false, status: 403, text: async () => '' });
  try {
    const api = createApi('');
    const r = await api.apply({ kind: 'Workflow', scope: 'global', name: 'x', content: 'y' });
    assert.equal(r.ok, false);
    assert.equal(r.status, 403);
    assert.match(r.error, /403.*只读会话无批准权|权限不足/);
  } finally {
    globalThis.fetch = orig;
  }
});
