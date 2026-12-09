// workflow-detail.test.mjs —— 工作流详情真实数据机械锚（2026-11-27 用户目标）：
// ① Task involved 解析；② 节点会话只认真实 session-*（旧 task.agentSession=taskId 不当 session）；
// ③ history/run/task-journal 三级锚；④ 无运行=不伪造任务/会话；⑤ ConnectorOps 骨架真实投影。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { wfTaskKey, wfRealSession, wfRunNodesHtml, wfNodeGraphHtml, wfFlowNodesHtml } from '../src/screens/workflows.js'
import { defaultLoopSpec, buildWorkflowYaml, workflowStudioHtml, wfGraphHtml } from '../src/screens/workflow-config.js'
import { setLocale, ensureLocale } from '../src/core/i18n.js'

/* #260：EN 词典按需装载——先预载再跑原有断言。 */
await ensureLocale('en')

test('wfTaskKey：只解析 Task/scope/name 三段 involved', () => {
  assert.equal(wfTaskKey('Task/self-recursive-core/console-audit-20261126'), 'self-recursive-core/console-audit-20261126')
  assert.equal(wfTaskKey('Proposal/global/x'), '')
  assert.equal(wfTaskKey(''), '')
})

test('wfRunNodesHtml：history→run→task journal 真实 session；旧 taskId 不冒充 session', () => {
  const task = { agentSession: 'self-recursive-core/console-audit-20261126' }
  const rows = [{ taskId: 'self-recursive-core/console-audit-20261126', sessionId: 'session-real-1' }]
  const run = {
    phase: 'Executing', phases: ['Analyzing', 'Executing'],
    involved: 'Task/self-recursive-core/console-audit-20261126',
    history: [{ from: 'Analyzing', to: 'Executing', on: 'advance', at: '2026-11-27T00:00:00Z', sessionId: 'session-hist-1' }],
  }
  const html = wfRunNodesHtml(run, task, rows)
  assert.match(html, /session-hist-1/, 'history.sessionId 优先')
  assert.match(html, /data-go="session\/session-hist-1"/, '真实 session 深链在册')
  assert.doesNotMatch(html, /self-recursive-core\/console-audit-20261126/, '旧 taskId 不当 session 展示')
  assert.match(html, /Task journal 反查/, '锚来源注记在册')

  const run2 = { phase: 'Analyzing', phases: ['Analyzing', 'Executing'], involved: 'Task/self-recursive-core/console-audit-20261126', history: [] }
  const html2 = wfRunNodesHtml(run2, task, rows)
  assert.match(html2, /session-real-1/, 'history 缺席时回退 task journal 反查')
  assert.doesNotMatch(html2, /data-go="chat\//, '不把 taskId 当 agent 会话面')
})

test('wfRunNodesHtml：无真实会话=会话未记录（不编造）', () => {
  const html = wfRunNodesHtml({ phase: 'Idle', phases: ['Idle'], involved: 'Task/a/b' }, { agentSession: 'a/b' }, [])
  assert.match(html, /会话未记录/)
  assert.doesNotMatch(html, /session-/)
})

test('wfNodeGraphHtml：声明相位+真实运行统计；零运行仍展示定义链', () => {
  const wf = { phases: ['Idle', 'Analyzing', 'AwaitingApproval', 'Executing'] }
  const empty = wfNodeGraphHtml(wf, [])
  assert.match(empty, /data-wf-node="Idle"/)
  assert.match(empty, /data-wf-node="Executing"/)
  assert.doesNotMatch(empty, /当前 [1-9]/, '零运行不伪造当前节点')
  const runs = [{ phase: 'Executing', status: 'running', history: [{ to: 'Analyzing' }, { to: 'AwaitingApproval' }, { to: 'Executing' }] }]
  const html = wfNodeGraphHtml(wf, runs)
  assert.match(html, /当前 1/)
  assert.match(html, /到过 1/)
  assert.match(html, /当前 1/)
})

test('wfNodeGraphHtml：Failed 终态词不冒充相位——出链徽标 failed ×N，当前/到过不跨词域混入 (#25)', () => {
  const wf = { phases: ['log-event', 'agent-judge', 'approval-gate', 'doc-apply', 'developer-system', 'verify', 'deploy-system', 'report-archive'] }
  const runs = Array.from({ length: 21 }, (_, i) => ({
    status: 'failed', phase: 'Failed',
    history: [{ to: 'log-event' }, ...(i < 19 ? [{ to: 'agent-judge' }] : [])],
  }))
  const html = wfNodeGraphHtml(wf, runs)
  assert.doesNotMatch(html, /data-wf-node="Failed"/, 'Failed 不作相位链节点')
  assert.doesNotMatch(html, /pg-name">Failed/, 'Failed 不作链上末站')
  assert.match(html, /failed ×21/, '终态计数以独立徽标出链展示')
  assert.match(html, /wf-terminal-badge/, '徽标与相位链分离')
  assert.match(html, /data-wf-node="log-event"/, '相位链仍按 spec.phases 渲染')
  assert.match(html, /data-wf-node="report-archive"/, '链上末站是真实相位而非 Failed')
  assert.doesNotMatch(html, /当前 21/, '终态 run 数不冒充某相位的「当前」计数')
  assert.match(html, /到过 19/, '到过计数仍只按相位 history 词域统计')
})

test('wfGraphHtml：builtin 老 Failed 边不在相位链图上生成 Failed 节点 (#25)', () => {
  const cfg = defaultLoopSpec('core-system-developer-loop', {})
  assert.ok(cfg.transitions.some((t) => String(t.to) === 'Failed'), '声明仍保留驳回终态边（引擎语义不丢）')
  const graph = wfGraphHtml(cfg.phases, cfg.transitions)
  assert.doesNotMatch(graph, /data-graph-node="Failed"/, '相位链图不画 Failed 终态节点')
  assert.doesNotMatch(graph, /ApprovalRejected/, '终态边不画在图上（YAML 声明仍可查）')
  assert.match(graph, /data-graph-node="approval-gate"/, '其它相位节点照常渲染')
})

test('wfFlowNodesHtml：ConnectorOps 骨架真实节点；缺席=显式未绑定', () => {
  const wf = { executionFlow: [{ name: 'analyze', title: 'Analyze', unit: 'session' }, { name: 'verify', title: 'Verify', unit: 'session', op: 'audit/run' }] }
  const html = wfFlowNodesHtml(wf)
  assert.match(html, /analyze/)
  assert.match(html, /verify/)
  assert.match(html, /audit\/run/)
  const empty = wfFlowNodesHtml({ executionFlow: null })
  assert.match(empty, /执行面未绑定/)
  assert.doesNotMatch(empty, /执行面 unbound/, '执行面态注记锁人话「未绑定」，不回退引擎黑话 unbound (#56)')
  assert.doesNotMatch(empty, /wf-flow-node/)
})

test('wfFlowNodesHtml：unbound 注记 EN 词卡——保留引擎术语并挂人话注记（R-UX-2 / #56）', () => {
  setLocale('en')
  try {
    const empty = wfFlowNodesHtml({ executionFlow: null })
    assert.match(empty, /Execution unbound/, '引擎术语作保留词')
    assert.match(empty, /no ConnectorOps declaration/, '挂人话注记，非裸黑话')
  } finally {
    setLocale('zh')
  }
})


test('wfRealSession：同 Task 多次重跑按 startedAt 匹配最近真实会话', () => {
  const run = { involved: 'Task/dev/x', startedAt: '2026-11-27T00:00:12Z' }
  const rows = [
    { taskId: 'dev/x', sessionId: 'session-old', startedAt: Date.parse('2026-11-27T00:00:00Z') },
    { taskId: 'dev/x', sessionId: 'session-new', startedAt: Date.parse('2026-11-27T00:00:20Z') },
  ]
  assert.equal(wfRealSession(run, { agentSession: 'dev/x' }, rows), 'session-new')
  assert.equal(wfRealSession({ involved: 'Task/dev/x', startedAt: '2026-11-27T00:00:01Z' }, null, rows), 'session-old')
  assert.equal(wfRealSession({ involved: 'Task/dev/x' }, null, []), '')
})


test('wfRealSession：Task 多会话但 run 时刻与候选差>10m=不猜', () => {
  const run = { involved: 'Task/dev/x', startedAt: '2026-11-27T01:00:00Z' }
  const rows = [
    { taskId: 'dev/x', sessionId: 'session-old', startedAt: Date.parse('2026-11-26T23:00:00Z') },
    { taskId: 'dev/x', sessionId: 'session-new', startedAt: Date.parse('2026-11-27T00:30:00Z') },
  ]
  assert.equal(wfRealSession(run, null, rows), '')
})

test('wfRunNodesHtml：未到达节点不挂 Task 会话', () => {
  const run = { phase: 'Idle', phases: ['Idle', 'Executing'], involved: 'Task/dev/x', startedAt: '2026-11-27T00:00:00Z' }
  const rows = [{ taskId: 'dev/x', sessionId: 'session-real', startedAt: Date.parse('2026-11-27T00:00:01Z') }]
  const html = wfRunNodesHtml(run, null, rows)
  assert.match(html, /无会话（未到达）/)
  assert.equal((html.match(/data-go="session\/session-real"/g) || []).length, 1, '只有当前/已到节点挂会话深链')
})

test('workflowStudioHtml & buildWorkflowYaml：执行单元三型、节点可加删、双入口 DocApplied、自动审批、BugDoc 收尾可增删、OpenAIProvider 点击即配（2026-11-27 用户裁决）', () => {
  const cfg = defaultLoopSpec('core-system-developer-loop', {})
  assert.equal(cfg.enabled, false, '出厂默认不自动启动')
  assert.equal(cfg.immutableNodes, false, '节点拓扑可加删（我要加节点/去掉验收节点）')
  assert.equal(cfg.undeletable, true, '内置禁止删除')
  assert.equal(cfg.bugDocPolicy, 'invalidate', '临时 BugDoc 默认策略为标记失效归档')
  // 执行单元三型（connectops/agent/service + gate 控制节点；旧 session 词形退役）
  const byName = Object.fromEntries(cfg.phases.map((n) => [n.name, n]))
  assert.equal(byName['doc-apply'].unit, 'agent', 'doc-apply=判断执行单元 agent')
  assert.equal(byName['developer-system'].unit, 'service', 'developer-system=service 调目标系统')
  assert.equal(byName['verify'].unit, 'service', '验收=developer-system 的 Agent 验收 session')
  assert.equal(byName['verify'].op, 'acceptance')
  assert.equal(byName['deploy-system'].unit, 'service')
  assert.equal(byName['report-archive'].unit, 'agent', 'Report 也是 agent')
  assert.ok(byName['report-archive'].tools.length, 'Report 随身工具')
  assert.ok(byName['developer-system'].contextPassing.previousRound, 'service 节点传上一轮详细上下文')
  assert.ok(byName['doc-apply'].refDocs.length && byName['doc-apply'].refTags.length, 'agent 节点 ref 文档/ref tag 配置')
  const yaml = buildWorkflowYaml(cfg, 'global')
  assert.match(yaml, /name: core-system-developer-loop/)
  assert.match(yaml, /on: "entry:DocApplied", to: Planning/)
  assert.match(yaml, /bugDocPolicy: invalidate/)
  assert.match(yaml, /provider: openai-default/)
  assert.match(yaml, /unit: service/, 'YAML 含 service 执行单元')
  assert.match(yaml, /op: acceptance/, '验收 op=acceptance')
  assert.match(yaml, /contextPassing: \{previousRound: true/, '上下文透传声明')
  assert.match(yaml, /permissionRole: role\/developer-system-ops/, '权限 Role 随文档授予')
  const html = workflowStudioHtml({}, 'core-system-developer-loop')
  assert.match(html, /data-open-provider="openai-default"/)
  assert.match(html, /data-develop-collector/)
  assert.match(html, /data-cond-add/)
  assert.match(html, /data-act-add/)
  assert.match(html, /data-node-add/, '节点可加：添加节点按钮')
  assert.match(html, /data-node-edit/, '节点=list 行点击弹窗编辑（2026-11-27 三次裁决）')
  assert.match(html, /data-node-tbody/, '设计表行集可重渲染')
  // 相位链图（多起点/条件分叉边/侧轨虚线）
  assert.match(html, /wf-graph/, '相位链=图渲染')
  assert.match(html, /wf-graph-elabel/, '条件分叉边带 on 词形标签')
  assert.match(html, /entry:DocApplied/, '入口条件边标签')
  assert.match(html, /worth_fixing/, 'LLM 判断分支标签')
  assert.match(html, /retry-develop/, '验收打回分支标签')
  assert.match(html, /data-graph-node="doc-apply"/, '图节点盒=弹窗编辑锚')
  assert.match(html, /入口1/, '多起点：入口 1 徽章')
  assert.match(html, /入口2/, '多起点：入口 2 徽章')
  assert.ok(!/data-graph-node="Analyzing"/.test(html.replace(/data-graph-node="log-event"/, '')), '相位词汇不作重复侧轨节点（图键=相位，节点=对象名）')
})

