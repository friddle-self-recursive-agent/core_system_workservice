// w6ident_suspend.test.mjs —— #91 挂起原因分流机械锚：
// ① suspendWhy=service/fanout/connectops/inner-agent/nodeExecute/unknown ≠ 审批，不给审批按钮；
// ② 只有 AwaitingApproval（审批族+suspended/闸相位）才给「去处理这条审批」；
// ③ service 挂起给会话活性+悬挂时长+恢复入口，不伪造 ServiceSessionCompleted/ApprovalGranted。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  suspendKindOf, isApprovalGate, runStatusWord, suspendWordOf,
  suspendRecoveryOf, suspendAgeOf, suspendDiagHtml, suspendSummary,
} from '../src/screens/run-identity.js'
import { setLocale } from '../src/core/i18n.js'

setLocale('zh')

const SUSPENDED = (why, extra = {}) => ({
  workflow: 'gh-issue-trigger', run: 253, phase: 'Executing', status: 'suspended',
  suspendWhy: why, sessionId: 'session-20-40', ...extra,
})

test('w6ident ①suspendKindOf：空=人审，service/fanout 等各自成族，未知不冒充', () => {
  assert.equal(suspendKindOf(SUSPENDED('')), 'approval', '空 suspendWhy=人审')
  assert.equal(suspendKindOf(SUSPENDED('self-approve')), 'approval')
  assert.equal(suspendKindOf(SUSPENDED('SERVICE')), 'service')
  assert.equal(suspendKindOf(SUSPENDED(' fanout ')), 'fanout')
  assert.equal(suspendKindOf(SUSPENDED('connectops')), 'connectops')
  assert.equal(suspendKindOf(SUSPENDED('inner-agent')), 'inner-agent')
  assert.equal(suspendKindOf(SUSPENDED('nodeExecute')), 'nodeExecute')
  assert.equal(suspendKindOf(SUSPENDED('mystery')), 'unknown', '未标注原因不冒充审批')
})

test('w6ident ②isApprovalGate：只有审批族闸相位才给审批入口', () => {
  assert.equal(isApprovalGate(SUSPENDED('')), true, '人审挂起可批')
  assert.equal(isApprovalGate({ phase: 'AwaitingApproval', status: 'running', suspendWhy: '' }), true)
  for (const why of ['service', 'fanout', 'connectops', 'inner-agent', 'nodeExecute', 'mystery']) {
    assert.equal(isApprovalGate(SUSPENDED(why)), false, why + ' 挂起不是审批闸')
    // 即便相位写成 AwaitingApproval，非审批原因也不放行（防冒充续行）
    assert.equal(isApprovalGate(SUSPENDED(why, { phase: 'AwaitingApproval' })), false,
      why + ' 带 AwaitingApproval 相位仍不可批')
  }
  assert.equal(isApprovalGate({ phase: 'AwaitingApproval', status: 'converged' }), false, '终态不批')
  assert.equal(isApprovalGate(null), false)
})

test('w6ident ②service 挂起无审批按钮：诊断片段无 approvals / 批准 / 驳回', () => {
  const run = SUSPENDED('service', { sessionId: 'task-123', suspendedFor: '9h26m0s', sessionState: 'disposed' })
  const v = suspendSummary(run)
  assert.equal(v.canGate, false)
  assert.equal(v.hasApprovalAction, false)
  assert.equal(v.route, 'welcome', '会话锚非 session-* 时不伪造会话深链')
  assert.match(v.html, /会话已死/)
  assert.match(v.html, /9h26m0s/, '悬挂时长可见')
  assert.match(v.html, /ServiceSessionCompleted/, '写明真实续行条件')
  assert.doesNotMatch(v.html, /data-go="approvals"/)
  assert.doesNotMatch(v.html, /去处理这条审批|批准继续|驳回终止/)
  assert.doesNotMatch(v.html, /ApprovalGranted/, '不产生伪造审批事件入口')

  const live = suspendDiagHtml(SUSPENDED('service', { sessionId: 'session-abc', suspendedFor: '31m' }))
  assert.match(live, /data-go="session\/session-abc"/, '真会话锚可下钻核活性')
})

test('w6ident ②fanout 挂起显示「等待子链」而不是「已收束」', () => {
  const run = SUSPENDED('fanout', { phase: 'Planning', suspendedFor: '2h' })
  const v = suspendSummary(run)
  assert.equal(v.kind, 'fanout')
  assert.equal(v.word, '等待子链')
  assert.equal(v.canGate, false)
  assert.equal(v.hasApprovalAction, false)
  assert.match(v.html, /等待子链回执/)
  assert.doesNotMatch(v.html, /已收束/)
  assert.doesNotMatch(v.html, /等审批|去处理这条审批/)
})

test('w6ident ③AwaitingApproval 才有审批入口；终态与运行中不给', () => {
  const approval = suspendSummary(SUSPENDED(''))
  assert.equal(approval.canGate, true)
  assert.equal(approval.word, '等审批')
  assert.equal(approval.hasApprovalAction, true)
  assert.equal(approval.route, 'approvals')
  assert.match(approval.html, /去处理这条审批/)

  const converged = suspendSummary({ status: 'converged', phase: 'Feedback', run: 255 })
  assert.equal(converged.canGate, false)
  assert.equal(converged.word, '已收束')
  assert.equal(converged.html, '', '非挂起不渲染挂起诊断')
  assert.equal(runStatusWord({ status: 'converged', phase: 'Feedback' }), '已收束')
  assert.doesNotMatch(runStatusWord({ status: 'running', phase: 'Executing' }), /已收束/)
})

test('w6ident ③其它非审批族：连接器/内部 agent/节点执行/unknown 均无审批动作', () => {
  for (const [why, word] of [
    ['connectops', '等待连接器操作'], ['inner-agent', '等待内部 agent'], ['nodeExecute', '等待节点执行'],
  ]) {
    const run = SUSPENDED(why)
    assert.equal(suspendWordOf(run), word)
    assert.equal(isApprovalGate(run), false)
    const v = suspendSummary(run)
    assert.equal(v.hasApprovalAction, false, why + ' 不渲染审批动作')
    assert.doesNotMatch(v.html, /data-go="approvals"/)
    assert.match(v.html, /没有审批闸|不提供审批动作/)
  }
  const mystery = suspendSummary(SUSPENDED('mystery'))
  assert.equal(mystery.canGate, false)
  assert.equal(mystery.hasApprovalAction, false)
  assert.match(mystery.word, /^挂起原因待查/, '未知原因显式标注，不冒充审批')
  assert.match(mystery.html, /不提供审批动作/)
})

test('w6ident 悬挂时长：只取后端投影，缺席不编造', () => {
  assert.equal(suspendAgeOf(SUSPENDED('fanout', { suspendedFor: '9h26m0s' })), '9h26m0s')
  assert.equal(suspendAgeOf(SUSPENDED('fanout', { attentionReasons: ['相位 Planning 停留 1h', '悬挂 35m0s（阈值 30m）'] })), '悬挂 35m0s（阈值 30m）')
  assert.equal(suspendAgeOf(SUSPENDED('fanout')), '')
  assert.doesNotMatch(suspendDiagHtml(SUSPENDED('fanout')), /悬挂：\s*9h/, '无投影不造时长')
})

test('w6ident 恢复入口词形：service 说明重挂/失败收口，不给伪造续行交互', () => {
  const rec = suspendRecoveryOf(SUSPENDED('service', { sessionId: 'task-123', sessionState: 'disposed' }))
  assert.equal(rec.gate, false)
  assert.match(rec.note, /重挂|失败收口/)
  assert.match(rec.note, /不发布审批事件/)
  assert.equal(rec.route, 'welcome', '无真会话锚时给总览核活性，不伪造会话深链')
})
