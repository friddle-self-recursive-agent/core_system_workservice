/* run-approval-section.test.mjs —— 2026-12-02 用户令：运行详情页常驻「审批」区
 * （此前只在 suspended+审批闸时于 hero 冒一个 chip，已批/已驳/无闸/终态全页看不到审批二字）。 */
import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  runApprovalLedgerOf, runApprovalStateOf, runApprovalSectionHtml,
} from '../src/screens/run-approval.js'

const ev = (type, run, extra = {}) => ({ type, run, ts: `2026-12-02T15:0${run % 10}:00Z`, involved: `Workflow/global/wf`, ...extra })
const storeOf = (events, runs = []) => ({ events: () => events, runs: () => runs })

test('runApprovalLedgerOf：按 run 号取本 run 的审批族事件，别的 run 不掺', () => {
  const events = [
    ev('ApprovalNeeded', 7),
    ev('ApprovalGranted', 7),
    ev('ApprovalGranted', 8),
    { type: 'ApprovalNeeded', run: 7, ts: '2026-12-02T15:09:00Z', involved: 'Workflow/global/wf' },
  ]
  const got = runApprovalLedgerOf(events, { run: 7, workflow: 'wf' })
  assert.equal(got.length, 3, '只留 run 7 的三条')
  assert.equal(got[0].ts, '2026-12-02T15:09:00Z', '新→旧排序')
  assert.ok(got.every((e) => String(e.run) === '7'), 'run 8 不进账')
  const none = runApprovalLedgerOf(events, { run: 99, workflow: 'wf' })
  assert.equal(none.length, 0, '无账=空数组，不冒充')
})

test('runApprovalLedgerOf：老事件缺 run 号时按闸锚兜底（同锚不同 workflow 不掺）', () => {
  const events = [
    { type: 'ApprovalGranted', ts: '2026-12-02T15:00:00Z', involved: 'Workflow/global/wf' },
    { type: 'ApprovalGranted', ts: '2026-12-02T15:01:00Z', involved: 'Workflow/global/other' },
  ]
  const got = runApprovalLedgerOf(events, { run: 7, workflow: 'wf', owner: 'global' })
  assert.equal(got.length, 1)
  assert.equal(got[0].involved, 'Workflow/global/wf')
})

test('runApprovalStateOf：无闸 run（定时触发）→ none，不给动作', () => {
  const run = { run: 1191, status: 'failed', phase: 'Analyzing', workflow: 'gh-issue-trigger', owner: 'global' }
  const st = runApprovalStateOf(run, storeOf([]))
  assert.equal(st.state, 'none')
  assert.equal(st.gate, false)
  assert.equal(st.canAct, false, '无闸不给批准按钮')
  assert.equal(st.anchor, 'Workflow/global/gh-issue-trigger')
})

test('runApprovalStateOf：审批闸挂起 → pending + 可操作；拿到 Granted → granted + 不可操作', () => {
  const run = { run: 7, status: 'suspended', phase: 'AwaitingApproval', suspendWhy: '', workflow: 'wf', owner: 'global' }
  const pending = runApprovalStateOf(run, storeOf([]))
  assert.equal(pending.state, 'pending')
  assert.equal(pending.canAct, true)

  const granted = runApprovalStateOf(run, storeOf([ev('ApprovalGranted', 7)]))
  assert.equal(granted.state, 'granted')
  assert.equal(granted.canAct, false, '已批不再给按钮')
})

test('runApprovalSectionHtml：待批=状态词+闸锚+去审批+两个按钮；无闸=说明「不等人批」', () => {
  const pendingRun = { run: 7, status: 'suspended', phase: 'AwaitingApproval', suspendWhy: '', workflow: 'wf', owner: 'global' }
  const html = runApprovalSectionHtml(pendingRun, storeOf([]))
  assert.match(html, /data-run-approvals/, '审批区常驻容器在册')
  assert.match(html, /审批/)
  assert.match(html, /待审批/)
  assert.match(html, /Workflow\/global\/wf/, '闸锚上屏')
  assert.match(html, /data-go="approvals\/7"/, '去审批深链')
  assert.match(html, /data-gate-act="grant"/)
  assert.match(html, /data-gate-act="reject"/)

  const timerRun = { run: 1191, status: 'failed', phase: 'Analyzing', workflow: 'gh-issue-trigger', owner: 'global' }
  const plain = runApprovalSectionHtml(timerRun, storeOf([]))
  assert.match(plain, /无审批闸/, '无闸也说话，不留空')
  assert.match(plain, /不等人批/)
  assert.doesNotMatch(plain, /data-gate-act/, '无闸不给按钮')
})

test('runApprovalSectionHtml：事件账渲染 + 原文转义（不直插）', () => {
  const run = { run: 7, status: 'suspended', suspendWhy: '', workflow: 'wf', owner: 'global' }
  const html = runApprovalSectionHtml(run, storeOf([
    ev('ApprovalRejected', 7, { involved: 'Workflow/global/<img src=x onerror=alert(1)>' }),
  ]))
  assert.match(html, /驳回/)
  assert.doesNotMatch(html, /<img/, '原文必须转义')
  assert.match(html, /&lt;img/)
})
