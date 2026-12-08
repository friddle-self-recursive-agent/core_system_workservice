/* issue351-approval-wire.test.mjs —— #351 审批断路修复验收（前端可判定面）：
 * ① api.eventPub 双通路——直连部署先打 POST v1/events（主体随请求体声明）；404/405
 *   才回退宿主 /core-console/event-pub；权限拒绝/载荷错误不换通道（不静默）。
 * ② escalate-pause 挂起 run（suspendWhy=escalate ∧ phase=Paused）被审批面认领：
 *   isApprovalGate=true → pendingItems 计数含该态 → run 详情审批区出待批词形+批准按钮，
 *   不再写「本 run 没有审批闸」误导词形。
 * ③ welcome 批闸动作显式回执：成功=行翻转+已决台账指引；失败=红字+引擎因由（源码锚）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { createApi } from '../src/core/api.js';
import { isApprovalGate, suspendKindOf } from '../src/screens/run-identity.js';
import { runApprovalStateOf, runApprovalSectionHtml } from '../src/screens/run-approval.js';
import { pendingItems } from '../src/screens/approvals-model.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');
const read = (p) => readFileSync(new URL('../src/' + p, import.meta.url), 'utf8');

/* escalate-pause 挂起 run（run 29100 词形：builtin-devops-core 升级挂起等人工裁决）。 */
const escRun = {
  run: 29100, workflow: 'builtin-devops-core', owner: 'global',
  status: 'suspended', phase: 'Paused', suspendWhy: 'escalate',
};

function storeOf(events = [], runs = [escRun]) {
  return {
    events: () => events, runs: () => runs, drafts: () => [], proposals: () => [],
    inbox: () => null,
  };
}

test('#351 eventPub 直连部署：POST v1/events 主体随请求体，source 服务端判定', async () => {
  const seen = [];
  const orig = globalThis.fetch;
  globalThis.fetch = async (url, opts) => {
    seen.push({ url: String(url), body: opts && opts.body ? JSON.parse(opts.body) : null });
    return { ok: true, status: 200, text: async () => '{"id":"e1"}' };
  };
  try {
    const api = createApi();
    const r = await api.eventPub({ type: 'ApprovalGranted', involved: 'Workflow/global/wf', run: 29100, dedupKey: 'k1' });
    assert.equal(r.ok, true);
    assert.deepEqual(seen.map((s) => s.url), ['/v1/events'], '直连部署不再打不存在的 /core-console/event-pub');
    assert.equal(seen[0].body.subject.user, 'console:operator', '主体随请求体声明（server subjectFrom 采纳）');
    assert.equal(seen[0].body.type, 'ApprovalGranted');
    assert.equal(seen[0].body.run, 29100, '定向 run 号随载荷（引擎按序号定位 escalate-pause run）');
  } finally { globalThis.fetch = orig; }
});

test('#351 eventPub 插件代理部署：v1/events 404/405 → 回退宿主 event-pub；403 不换通道', async () => {
  const orig = globalThis.fetch;
  // 404 回退
  const urls404 = [];
  globalThis.fetch = async (url) => {
    urls404.push(String(url));
    if (String(url).endsWith('/v1/events')) return { ok: false, status: 404, text: async () => '{"error":"nope"}' };
    return { ok: true, status: 200, text: async () => '{"id":"e2"}' };
  };
  try {
    const api = createApi();
    const r = await api.eventPub({ type: 'ApprovalGranted' });
    assert.equal(r.ok, true);
    assert.deepEqual(urls404, ['/v1/events', '/core-console/event-pub']);
  } finally { globalThis.fetch = orig; }
  // 403（权限拒绝）不换通道——错误原样呈现
  const urls403 = [];
  globalThis.fetch = async (url) => {
    urls403.push(String(url));
    return { ok: false, status: 403, text: async () => '{"error":"写面关断"}' };
  };
  try {
    const api = createApi();
    const r = await api.eventPub({ type: 'ApprovalGranted' });
    assert.equal(r.ok, false);
    assert.equal(r.status, 403);
    assert.deepEqual(urls403, ['/v1/events'], '权限拒绝不静默换通道');
  } finally { globalThis.fetch = orig; }
});

test('#351 escalate-pause 挂起被审批面认领：isApprovalGate=true + pendingItems 计数含该态', () => {
  assert.equal(suspendKindOf(escRun), 'escalate');
  assert.equal(isApprovalGate(escRun), true, 'escalate-pause 挂起=审批闸（人批 ApprovalGranted → EscalateResume）');
  assert.equal(isApprovalGate({ ...escRun, phase: 'CodeAudit' }), false, '非 Paused 相位不认领');
  assert.equal(isApprovalGate({ ...escRun, status: 'running' }), false, '非挂起态不认领');
  const items = pendingItems({ store: storeOf() });
  const runItems = items.filter((x) => x.kind === 'run');
  assert.equal(runItems.length, 1, 'escalate-pause run 进待审清单（welcome 与 approvals 同源计数）');
  assert.equal(String(runItems[0].run.run), '29100');
});

test('#351 run 详情审批区：escalate-pause 出待批词形+批准按钮，不再写「没有审批闸」', () => {
  const a = runApprovalStateOf(escRun, storeOf());
  assert.equal(a.state, 'pending');
  assert.equal(a.canAct, true);
  const html = runApprovalSectionHtml(escRun, storeOf());
  assert.match(html, /批准继续/);
  assert.equal(html.includes('本 run 没有审批闸'), false, '误导词形只对真无闸 run 显示');
  assert.match(html, /升级挂起待批/, 'escalate 词形给出「批准后会发生什么」指引');
  // 非闸 run 仍如实显示无闸词形
  const plain = { run: 1, workflow: 'timer-wf', owner: 'global', status: 'running', phase: 'Plan' };
  assert.match(runApprovalSectionHtml(plain, storeOf([], [plain])), /没有审批闸/);
});

test('#351 源码锚：welcome 批闸成功=行翻转+台账指引、失败=红字因由；api 双通路接线', () => {
  const welcome = read('screens/welcome.js');
  assert.match(welcome, /已批准（ApprovalGranted 已发布）/, '成功回执=行翻转');
  assert.match(welcome, /批准失败/, '失败=显式红词形，禁止静默');
  assert.match(welcome, /ctx\.api\.eventPub\(\{\s*type,\s*involved/, '批闸动作走 eventPub（双通路已接线）');
  const api = read('core/api.js');
  assert.match(api, /request\('v1\/events'/, 'eventPub 直连 v1/events 优先');
  assert.match(api, /\/core-console\/event-pub/, '404/405 回退宿主路由保留');
});
