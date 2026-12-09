/* issue168-approval-anchor.test.mjs —— #168 审批锚/去审批定位/幂等回归：
 * ①同锚多 run（#484/#492）不因别号已批事件误出队 ②approvals/492 焦点直选 #492 卡
 * ③重挂后以最新判定为准（旧 Granted/Rejected 不挡新审批）④判据按 run 号取 ⑤源码锚。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  pendingItems, runGrantedInLedger, runApprovalInfoOf, matchesApprovalFocus,
  apHumanTitleOf, render as approvalsRender,
} from '../src/screens/approvals.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');
const WF = 'gh-issue-trigger';
const ANCHOR = 'Workflow/global/' + WF;
const run484 = { workflow: WF, run: 484, status: 'suspended', phase: 'Planning', suspendWhy: '', owner: 'global', involved: 'Repository/global/core_system_workservice#159', startedAt: '2026-11-30T10:00:00Z' }; // 2026-12-02：执行期挂起（inner-agent/connectops）已不算待批，本用例句按「无挂起原因」构造（断言文案同口径）
const run492 = { workflow: WF, run: 492, status: 'suspended', phase: 'AwaitingApproval', suspendWhy: '', owner: 'global', involved: 'Repository/global/core_system_workservice', startedAt: '2026-11-30T11:00:00Z' };

function storeOf(runs, events = []) {
  return {
    drafts: () => [], runs: () => runs, proposals: () => [], events: () => events,
    inbox: () => null,
  };
}
function ctxOf(store, focus = '') {
  return {
    store, params: focus ? { focus } : {}, go() {},
    api: {
      draft: async () => ({ ok: false, status: 404 }),
      object: async () => ({ ok: false, status: 404 }),
      approvals: async () => ({ ok: true, data: { approvals: [] } }),
    },
  };
}
function fakeDom() {
  const prev = { document: globalThis.document, CSS: globalThis.CSS, location: globalThis.location };
  globalThis.document = {
    querySelector: () => null, querySelectorAll: () => [],
  };
  globalThis.CSS = { escape: (s) => String(s) };
  globalThis.location = { hash: '#/approvals/492' };
  return {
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

test('#168 ①：同 Workflow 多 run——别号 ApprovalGranted（缺 run 键）不误杀 #492 卡', () => {
  const store = storeOf([run484, run492], [
    { type: 'ApprovalGranted', involved: ANCHOR, dedupKey: 'approval:' + ANCHOR }, // 窗口内 #484 老事件无 run 键
  ]);
  const keys = pendingItems({ store }).map((x) => x.key);
  assert.ok(keys.includes('run|' + WF + '#492'), 'involved 无 issue 号、suspendWhy 空、owner=global 仍出卡');
  assert.ok(keys.includes('run|' + WF + '#484'), '同锚别号缺键事件不冒充本 run 已批');
  const precise = storeOf([run484, run492], [{ type: 'ApprovalGranted', involved: ANCHOR, run: 484 }]);
  const preciseKeys = pendingItems({ store: precise }).map((x) => x.key);
  assert.ok(!preciseKeys.includes('run|' + WF + '#484'), '带 run=484 的事件精确出队 #484');
  assert.ok(preciseKeys.includes('run|' + WF + '#492'), '#492 不受影响');
});

test('#168 ②：approvals/492 焦点直选 #492 卡（不是同锚 #484）', () => {
  const dom = fakeDom();
  try {
    const el = fakeEl();
    const store = storeOf([run484, run492], [{ type: 'ApprovalNeeded', involved: ANCHOR, run: 492, summary: '审批计划：修 #168' }]);
    approvalsRender(el, ctxOf(store, '492'));
    const html = el.innerHTML;
    assert.equal((html.match(/data-ap-focused="1"/g) || []).length, 1, '焦点命中唯一高亮');
    assert.match(html, /data-ap-run="492"/, '批闸按钮携带 #492 run 锚');
    assert.doesNotMatch(html, /data-ap-run="484"/, '详情不落到 #484');
    assert.match(html, /Issue 触发器 #492/, '标题带 run 号可辨');
    assert.match(html, /审批计划：修 #168/, '展示本 run 的 ApprovalNeeded 判断摘要');
    assert.match(html, /data-apverdict="Workflow_global_gh_issue_trigger-run492"/, '判决文档容器按 run 号隔离');
  } finally { dom.restore(); }
});

test('#168 ③：最新判定为准——重挂后旧 Granted/Rejected 不挡新审批', () => {
  const granted = { type: 'ApprovalGranted', involved: ANCHOR, run: 492 };
  const rejected = { type: 'ApprovalRejected', involved: ANCHOR, run: 492 };
  const needed = { type: 'ApprovalNeeded', involved: ANCHOR, run: 492, dedupKey: 'approval-needed:492' };
  assert.equal(runGrantedInLedger(storeOf([run492], [granted]), run492), true, '已批在账→出队');
  assert.equal(runGrantedInLedger(storeOf([run492], [needed, granted]), run492), false, '重挂（最新 ApprovalNeeded）→旧 Granted 不挡新审批');
  assert.equal(runGrantedInLedger(storeOf([run492], [needed, rejected]), run492), false, '旧 Rejected 也不冒充已批');
  assert.equal(matchesApprovalFocus({ kind: 'run', key: 'x', run: run492 }, '492'), true, '纯 run 号定位命中');
});

test('#168 ④：同一 Workflow 多 run 的判决摘要按 run 号精确取，不被 #484 老事件抢占', () => {
  const store = storeOf([], [
    { type: 'ApprovalNeeded', involved: ANCHOR, summary: '旧 run 判断', run: 484 },
    { type: 'ApprovalNeeded', involved: ANCHOR, summary: '本 run 判断', run: 492 },
  ]);
  assert.equal(runApprovalInfoOf(store, WF, 'global', '492', '').judge, '本 run 判断');
  assert.equal(apHumanTitleOf({ kind: 'run', run: run492 }), 'Issue 触发器 #492');
});

test('#168 ⑤：run 页去审批带 run 号 + 批闸稳定 dedup 键源码锚', () => {
  const src = readFileSync(new URL('../src/screens/workflows.js', import.meta.url), 'utf8');
  const body = src.slice(src.indexOf('function runScreen'), src.indexOf('export function render'));
  assert.match(body, /'approvals\/' \+ encodeURIComponent\(runNo\)/, '去审批 chip=approvals/<runNo>');
  assert.match(body, /console-' \+ \(grant \? 'grant' : 'reject'\) \+ '-run'/, 'run 页批闸稳定幂等键');
  assert.match(body, /\{\s*run: runNo\s*\}/, '批闸事件携带 run 锚');
});
