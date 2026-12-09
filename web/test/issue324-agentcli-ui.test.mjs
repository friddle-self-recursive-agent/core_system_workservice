// issue324-agentcli-ui.test.mjs —— issue #324 feat(agent) openai CLI provider 前端机械锚：
// ① agent-cli 挂起独立成族（不是审批闸、不给批准/驳回入口）；
// ② 登录 URL 透出（run.loginUrl）在挂起诊断里渲染为可点链接（rel=noopener，不冒充审批）；
// ③ run 事件流 OpenAILoginRequired（note=登录 URL）映射成 agent-cli-login 介入点，
//    非 http 词形不编造链接。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  suspendKindOf, isApprovalGate, suspendWordOf, suspendRecoveryOf, suspendDiagHtml, suspendSummary,
} from '../src/screens/run-identity.js'
import { runInterventionsOf } from '../src/screens/run-trace.js'
import { setLocale } from '../src/core/i18n.js'

setLocale('zh')

const SUSPENDED = (extra = {}) => ({
  workflow: 'agentcli-wf', run: 324, phase: 'Analyzing', status: 'suspended',
  suspendWhy: 'agent-cli', sessionId: 'session-324', ...extra,
})

test('issue324 ①agent-cli 挂起独立成族：不是审批闸、无审批动作', () => {
  const run = SUSPENDED()
  assert.equal(suspendKindOf(run), 'agent-cli')
  assert.equal(suspendKindOf(SUSPENDED({ suspendWhy: 'AGENTCLI' })), 'agent-cli', '大小写/连字符归一')
  assert.equal(isApprovalGate(run), false)
  assert.equal(isApprovalGate(SUSPENDED({ phase: 'AwaitingApproval' })), false, '即便相位写成闸锚也不冒充审批')
  assert.match(suspendWordOf(run), /openai CLI/)
  const v = suspendSummary(run)
  assert.equal(v.canGate, false)
  assert.equal(v.hasApprovalAction, false)
  assert.doesNotMatch(v.html, /data-go="approvals"|data-gate-act|ApprovalGranted/)
  assert.match(v.html, /OpenAICLISessionCompleted/, '写明真实续行条件')
})

test('issue324 ②登录 URL 透出：挂起诊断渲染可点链接（rel=noopener 防钓鱼）', () => {
  const url = 'https://auth.openai.com/device?user_code=ABCD'
  const run = SUSPENDED({ loginUrl: url })
  const html = suspendDiagHtml(run)
  assert.match(html, /data-login-url="1"/)
  assert.match(html, /href="https:\/\/auth\.openai\.com\/device\?user_code=ABCD"/)
  assert.match(html, /rel="noopener noreferrer"/)
  assert.match(html, /打开登录链接完成认证/)
  // URL 缺席=诚实不渲染链接（不编造）。
  const noUrl = suspendDiagHtml(SUSPENDED())
  assert.doesNotMatch(noUrl, /data-login-url/)
})

test('issue324 ③run 事件流 OpenAILoginRequired→agent-cli-login 介入点（非 http 不编造链接）', () => {
  const run = { run: 324, phase: 'Analyzing', status: 'suspended', suspendWhy: 'agent-cli' }
  const url = 'https://auth.openai.com/device'
  const store = { events: () => [
    { type: 'OpenAILoginRequired', run: 324, note: url, ts: '2026-12-07T00:00:00Z', eventId: 'evt-login' },
  ] }
  const list = runInterventionsOf(run, store, {})
  const hit = list.find((x) => x.kind === 'agent-cli-login')
  assert.ok(hit, '登录事件应映射为介入点')
  assert.equal(hit.loginUrl, url)
  assert.equal(hit.actor, 'openai-cli')
  // 非 http 词形（退化 note）=诚实处只有文本，loginUrl 空不编造链接。
  const bad = runInterventionsOf(run, { events: () => [
    { type: 'OpenAILoginRequired', run: 324, note: 'not-a-url', ts: '2026-12-07T00:00:01Z', eventId: 'evt-bad' },
  ] }, {})
  const badHit = bad.find((x) => x.kind === 'agent-cli-login')
  assert.ok(badHit)
  assert.equal(badHit.loginUrl, '')
  // 别 run 的事件不串台。
  const other = runInterventionsOf(run, { events: () => [
    { type: 'OpenAILoginRequired', run: 999, note: url, ts: '2026-12-07T00:00:02Z' },
  ] }, {})
  assert.equal(other.find((x) => x.kind === 'agent-cli-login'), undefined)
})
