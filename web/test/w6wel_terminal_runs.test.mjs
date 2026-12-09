/* w6wel_terminal_runs.test.mjs —— #94 总览「正在跑的 Workflows」终态幽灵收口（welcome 大屏）：
 * ① 在跑判定=非终态闭合集 isTerminalRun（workflow-parts 单点——不再裸排 done/failed/canceled
 *   漏 converged；实测 run255-261 七条 converged 冒充在跑）；
 * ② 徽章=真实 status 词 + 相位注记——相位名（Executing/Feedback）不再冒充运行状态；
 * ③ slice(0,8) 前在途优先排序（suspended→running→其余）——挂死 run 不被终态/新行挤出；
 * ④ converged/cancelled 词形、status|state 双词域零终态混入；
 * ⑤ 区二随行收口：Escalate 不再当「最近需要的审批」主行（审批中心 pendingItems 同口径）、
 *   终态 run 的挂起卡/ApprovalNeeded 归档行 join 现势出队（#57 案 B 同款）。 */
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runningWorkflowsHtml, pendingApprovalsHtml } from '../src/screens/welcome.js'

const WELCOME_SRC = readFileSync(new URL('../src/screens/welcome.js', import.meta.url), 'utf8')

/** 造 ctx：runs/events/drafts/proposals 全由用例注入（store 零自建状态同形）。 */
function ctxOf(runs, events = [], opts = {}) {
  const store = {
    runs: () => runs,
    events: () => events,
    drafts: () => opts.drafts || [],
    proposals: () => opts.proposals || [],
    objects: () => [],
    sessions: () => [],
    tasks: () => [],
    inbox: () => null,
  }
  return { store }
}

/** 复刻 issue 实测：7 条 converged（相位 Feedback/Executing）+1 条 suspended(service)。 */
function issueRuns(tag) {
  const ghosts = Array.from({ length: 7 }, (_, i) => ({
    workflow: tag + '-gh-issue-trigger', run: 255 + i,
    status: 'converged', phase: i % 2 ? 'Feedback' : 'Executing',
    startedAt: '2026-11-29T02:10:00Z',
  }))
  ghosts.push({
    workflow: tag + '-gh-issue-trigger', run: 262,
    status: 'suspended', phase: 'Executing', suspendWhy: 'service',
    startedAt: '2026-11-29T02:10:00Z',
  })
  return ghosts
}

test('w6wel #94：7 条 converged + 1 条 suspended(service)——列表只剩 1 条真在途', () => {
  const html = runningWorkflowsHtml(ctxOf(issueRuns('t-live')), '')
  const rows = html.match(/class="dash-row"/g) || []
  assert.equal(rows.length, 1, '终态幽灵全出队——只剩 #262 一条')
  assert.match(html, /#262/, '在途 run 在列')
  assert.doesNotMatch(html, /#25[5-9]|#26[01]/, 'converged 终态行不再冒充在跑')
  assert.doesNotMatch(html, /converged/, '全卡零 converged 词形')
  assert.match(html, /service 会话执行中/, 'service 挂起徽章仍在')
})

test('w6wel #94：徽章=真实 status 词，相位降为注记（不再拿相位名当状态）', () => {
  const runs = [{ workflow: 't-badge-wf', run: 262, status: 'suspended', phase: 'Executing', suspendWhy: 'service' }]
  const html = runningWorkflowsHtml(ctxOf(runs), '')
  assert.match(html, /<span class="chip mute tiny">suspended<\/span>/, '徽章出真实 status 词')
  assert.match(html, /<span class="small faint">Executing<\/span>/, '相位只作注记')
})

test('w6wel #94：running/suspended 算在跑，挂起稳定排前（slice 前在途优先排序）', () => {
  const runs = [
    { workflow: 't-run-b', run: 2, status: 'running', phase: 'Verifying', startedAt: '2026-11-29T09:00:00Z' },
    { workflow: 't-exec-c', run: 3, status: 'executing', phase: 'Executing', startedAt: '2026-11-29T09:01:00Z' },
    { workflow: 't-susp-a', run: 1, status: 'suspended', phase: 'AwaitingApproval', startedAt: '2026-11-29T01:00:00Z' },
  ]
  const html = runningWorkflowsHtml(ctxOf(runs), '')
  const rows = html.match(/class="dash-row"/g) || []
  assert.equal(rows.length, 3, '非终态三条全在')
  assert.match(html, /<span class="small faint">Verifying<\/span>/, 'running 行相位注记仍在')
  const iSusp = html.indexOf('t-susp-a')
  const iRun = html.indexOf('t-run-b')
  const iExec = html.indexOf('t-exec-c')
  assert.ok(iSusp < iRun && iRun < iExec, '排序 suspended→running→其余（挂死 run 稳定在前）')
})

test('w6wel #94：全部引擎终态词（done/converged/failed/canceled/ok/success）零混入', () => {
  const words = ['done', 'converged', 'failed', 'canceled', 'ok', 'success']
  const runs = words.map((st, i) => ({
    workflow: 't-dead-' + st, run: i + 1, status: st, phase: 'Feedback',
  }))
  const html = runningWorkflowsHtml(ctxOf(runs), '')
  assert.match(html, /当前无进行中循环/, '全终态=诚实空态')
  assert.equal((html.match(/class="dash-row"/g) || []).length, 0, '零终态行')
})

test('w6wel #94：state 词域同样排除（status 缺席时 state=converged 不冒充在跑）', () => {
  const runs = [
    { workflow: 't-state-cv', run: 1, state: 'converged', phase: 'Feedback' },
    { workflow: 't-state-cancel', run: 2, state: 'canceled', phase: 'Executing' },
    { workflow: 't-state-live', run: 3, state: 'running', phase: 'Verifying' },
  ]
  const html = runningWorkflowsHtml(ctxOf(runs), '')
  const rows = html.match(/class="dash-row"/g) || []
  assert.equal(rows.length, 1, '只剩 state=running 一条')
  assert.match(html, /t-state-live/, '在途行在列')
  assert.doesNotMatch(html, /t-state-cv|t-state-cancel/, 'state 终态词域同样出队')
})

test('w6wel #94：8+ 名额竞争——挂起 run 不被新在途行挤出 slice(0,8)', () => {
  const runs = Array.from({ length: 9 }, (_, i) => ({
    workflow: 't-crowd-' + i, run: i + 1, status: 'running', phase: 'Executing',
    startedAt: '2026-11-29T09:0' + i + ':00Z',
  }))
  runs.push({ workflow: 't-crowd-susp', run: 99, status: 'suspended', phase: 'AwaitingApproval', startedAt: '2026-11-28T01:00:00Z' })
  const html = runningWorkflowsHtml(ctxOf(runs), '')
  const rows = html.match(/class="dash-row"/g) || []
  assert.equal(rows.length, 8, '名额仍为 8')
  assert.match(html, /t-crowd-susp/, '挂起 run 稳定占首位不被挤出')
})

test('w6wel #94：判定不双源——welcome 复用共享 isTerminalRun，不再裸排词表', () => {
  assert.match(WELCOME_SRC, /import \{ isTerminalRun, RUN_CLS \} from '\.\/workflow-parts\.js'/, '终态判据从 workflow-parts 单点 import')
  assert.doesNotMatch(WELCOME_SRC, /!== 'done' &&/, '旧的裸排 done/failed/canceled 词表已退场')
})

test('w6wel #94 区二：Escalate 不再当「最近需要的审批」主行，ApprovalNeeded 仍在', () => {
  const runs = [
    { workflow: 't-appr-wf', run: 7, status: 'suspended', phase: 'AwaitingApproval', involved: 'Workflow/global/t-appr-wf' },
  ]
  const events = [
    { id: 't-ev-esc-1', type: 'Escalate', involved: 'Service/global/core_system', ts: '2026-11-29T09:00:00Z' },
    { id: 't-ev-esc-2', type: 'Escalate', involved: 'Service/global/core_system', ts: '2026-11-29T09:01:00Z' },
    { id: 't-ev-esc-3', type: 'Escalate', involved: 'Service/global/core_system', ts: '2026-11-29T09:02:00Z' },
    { id: 't-ev-appr-1', type: 'ApprovalNeeded', involved: 'Workflow/global/t-appr-wf', ts: '2026-11-29T08:00:00Z' },
  ]
  const html = pendingApprovalsHtml(ctxOf(runs, events), '')
  assert.match(html, /data-appr-wf="t-appr-wf"/, '挂起 run 一等审批行仍在')
  assert.match(html, /data-go="approval\/ev%7Ct-ev-appr-1"/, 'ApprovalNeeded 归档行保留（#160 直达审批详情）')
  assert.doesNotMatch(html, /Escalate/, 'Escalate 升级行不再进审批区（事件页的事）')
})

test('w6wel #94 区二：终态 run 的挂起卡与 ApprovalNeeded 归档行 join 现势出队（#57 案 B 同口径）', () => {
  const runs = [
    { workflow: 't-dead-appr', run: 9, status: 'converged', phase: 'AwaitingApproval', involved: 'Workflow/global/t-dead-appr' },
    { workflow: 't-dead-ev', run: 10, status: 'converged', phase: 'Feedback', involved: 'Workflow/global/t-dead-ev' },
    { workflow: 't-live-appr', run: 11, status: 'suspended', phase: 'AwaitingApproval', involved: 'Workflow/global/t-live-appr' },
  ]
  const events = [
    { id: 't-ev-dead', type: 'ApprovalNeeded', involved: 'Workflow/global/t-dead-ev', ts: '2026-11-29T08:00:00Z' },
    { id: 't-ev-live', type: 'ApprovalNeeded', involved: 'Workflow/global/t-live-appr', ts: '2026-11-29T08:30:00Z' },
  ]
  const html = pendingApprovalsHtml(ctxOf(runs, events), '')
  assert.doesNotMatch(html, /t-dead-appr/, '终态 run 不再挂「待批」不可能决策')
  assert.doesNotMatch(html, /t-ev-dead/, '终态 run 关联的 ApprovalNeeded 归档行出队')
  assert.match(html, /data-appr-wf="t-live-appr"/, '活体挂起行保留')
  assert.match(html, /data-go="approval\/ev%7Ct-ev-live"/, '活体关联归档行保留（直达审批详情）')
})

test('w6wel #94 区二：Proposal 行随审批中心同口径浮出（scope 收窄同形）', () => {
  const events = [
    { id: 't-ev-svca', type: 'ApprovalNeeded', involved: 'Workflow/svc-a/t-wf', scope: 'svc-a', ts: '2026-11-29T08:00:00Z' },
    { id: 't-ev-other', type: 'ApprovalNeeded', involved: 'Workflow/other/t-wf', scope: 'other', ts: '2026-11-29T08:10:00Z' },
  ]
  const proposals = [
    { name: 't-prop-a', scope: 'svc-a', status: 'submitted' },
  ]
  const html = pendingApprovalsHtml(ctxOf([], events, { proposals }), 'svc-a')
  assert.match(html, /data-go="approval\/ev%7Ct-ev-svca"/, 'svc-a 归档行在列（直达审批详情）')
  assert.doesNotMatch(html, /t-ev-other/, '他 scope 归档行被收窄')
  assert.match(html, /data-go="approval\/proposal%7Csvc-a%7Ct-prop-a"/, 'Proposal 行直达审批详情（item.key 整段编码）')
})

test('w6wel #94 区二：全终态+零事件=待审区诚实空态', () => {
  const runs = [{ workflow: 't-empty-wf', run: 1, status: 'converged', phase: 'Feedback' }]
  const html = pendingApprovalsHtml(ctxOf(runs, []), '')
  assert.match(html, /待审区为空/, '空态显式不冒充')
  assert.doesNotMatch(html, /data-appr-grant/, '终态 run 零批闸按钮')
})
