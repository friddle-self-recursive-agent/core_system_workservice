// w5run_nodes.test.mjs —— #80 run 详情重构机械锚（节点对齐编辑声明层）：
// ① 节点链按 spec.nodes 富声明渲染（name/phase/title/unit 保序）——非 run.phases 一维词链；
// ② 同相位多节点全入图（分组头=相位、组内节点堆叠——6e433f9 词形对齐）；
// ③ 富声明缺席=run.phases 词链诚实回退；终态词 Failed 不占节点位（#25 同款）；
// ④ 点节点=三层抽屉骨架（①结果文档 ②只读会话 ③日志叠加共存——三层互不 data 取代）；
// ⑤ 文档锚=声明 outputs/refDocs ∪ 相位词形推导（PlanDoc/WorkflowPlan/DocumentDiff/AcceptanceDoc）。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  wfRunSpecNodes, wfNodesByPhase, wfNodeHistoryLinks, wfNodeDocAnchors,
  wfNodeDrawerHtml, wfRunNodesGraphHtml,
} from '../src/screens/workflow-parts.js'

const RICH_NODES = [
  { name: 'log-event', phase: 'Idle', title: '1. 监听日志与 Event', unit: 'connectops' },
  { name: 'agent-judge', phase: 'Analyzing', title: '2. Agent 判断', unit: 'agent', op: 'judge-issue' },
  { name: 'plan-doc', phase: 'Planning', title: '4a. Plan 文档', unit: 'agent', outputs: ['PlanDoc'] },
  { name: 'doc-apply', phase: 'Planning', title: '4b. Doc Apply', unit: 'agent', op: 'apply-doc' },
  { name: 'developer-system', phase: 'Executing', title: '5. 研发', unit: 'service', service: 'developer-system' },
  { name: 'report-archive', phase: 'Reporting', title: '8. 总结归档', unit: 'agent', op: 'archive-report' },
]
const RUN = {
  workflow: 'gh-issue-trigger', run: 255, phase: 'Planning', status: 'running',
  history: [
    { from: 'Idle', to: 'Analyzing', at: '2026-11-29T01:00:00Z' },
    { from: 'Analyzing', to: 'Planning', at: '2026-11-29T01:05:00Z', sessionId: 'session-plan-1' },
  ],
}

test('w5run ①wfRunSpecNodes：富声明保序全量投影，name/phase/title/unit 逐字段保真', () => {
  const nodes = wfRunSpecNodes(RUN, { spec: { phases: RICH_NODES } })
  assert.deepEqual(nodes.map((n) => n.key), ['log-event', 'agent-judge', 'plan-doc', 'doc-apply', 'developer-system', 'report-archive'],
    '声明顺序=节点顺序（非相位平坦链）')
  const plan = nodes.find((n) => n.key === 'plan-doc')
  assert.equal(plan.phase, 'Planning')
  assert.equal(plan.unit, 'agent')
  assert.deepEqual(plan.outputs, ['PlanDoc'])
  assert.equal(nodes.find((n) => n.key === 'developer-system').service, 'developer-system')
  assert.equal(nodes.length, 6, '同相位多节点全保留（不按相位折叠）')
})

test('w5run ①wfRunSpecNodes：run.nodes 优先 → spec.phases 兜底 → 词链退化；Failed 不占节点位', () => {
  const viaRun = wfRunSpecNodes({ nodes: [{ name: 'n1', phase: 'Idle' }, { name: 'n2', phase: 'Executing' }] }, null)
  assert.deepEqual(viaRun.map((n) => n.key), ['n1', 'n2'], 'run.nodes 投影优先于 spec 兜底')
  const fallback = wfRunSpecNodes(null, { phases: ['Analyzing', 'Executing', 'Reporting'] })
  assert.equal(fallback.length, 3, '富声明缺席=phases 词链回退（诚实降级）')
  assert.equal(fallback[0].name, 'Analyzing', '词链节点名=相位词（无编造细节）')
  const noFailed = wfRunSpecNodes(null, { phases: ['Planning', 'Failed', 'Reporting'] })
  assert.ok(!noFailed.some((n) => n.phase === 'Failed'), '终态词不作节点（#25 同款）')
  assert.deepEqual(wfRunSpecNodes(null, null), [], '双缺席=空数组（不抛不编造）')
})

test('w5run ②wfNodesByPhase：分组头=相位保序、组内节点堆叠；③history 关联=相位词命中组内全部节点', () => {
  const groups = wfNodesByPhase(wfRunSpecNodes(RUN, { spec: { phases: RICH_NODES } }))
  assert.deepEqual(groups.map((g) => g.phase), ['Idle', 'Analyzing', 'Planning', 'Executing', 'Reporting'])
  assert.equal(groups.find((g) => g.phase === 'Planning').nodes.length, 2, '同相位两节点同组')
  const links = wfNodeHistoryLinks(RUN, groups)
  assert.ok(links.hit.has('plan-doc') && links.hit.has('doc-apply'), '当前相位组内节点全标记')
  assert.ok(!links.hit.has('log-event'), '未走过的组不误标')
  assert.equal(links.sessionOf.get('plan-doc'), 'session-plan-1', 'history.sessionId 回填到组内节点')
  assert.ok(links.lastAt.get('Planning'), '组相位携带迁移时刻')
})

test('w5run ④wfNodeDrawerHtml：三层叠加共存（文档锚/只读会话盒/日志盒各自在场——互不取代）', () => {
  const nodes = wfRunSpecNodes(RUN, { spec: { phases: RICH_NODES } })
  const plan = nodes.find((n) => n.key === 'plan-doc')
  const links = wfNodeHistoryLinks(RUN, wfNodesByPhase(nodes))
  const html = wfNodeDrawerHtml(RUN, plan, links)
  assert.match(html, /① 结果文档/, '第一层=结果文档')
  assert.match(html, /② 只读会话/, '第二层=只读会话（并列非取代）')
  assert.match(html, /③ 日志/, '第三层=日志')
  assert.match(html, /data-rn-sess="plan-doc"/, '会话注水锚在场（session-* 时）')
  assert.match(html, /data-rn-logs="plan-doc"/, '日志注水锚在场')
  assert.match(html, /doc\/PlanDoc\/global\//, '文档锚=文档渲染视图深链')
  // 非 session 锚/无锚=诚实「未拉起会话」
  const dev = nodes.find((n) => n.key === 'developer-system')
  const empty = wfNodeDrawerHtml(RUN, dev, links)
  assert.match(empty, /本节点未拉起会话/, '无会话节点=诚实空态（不编造）')
  // 锚词形兜底：session 深链在抽屉（复用 wfSessionChip）
  assert.match(html, /data-go="session\/session-plan-1"/, '节点会话锚=真实 session 深链')
})

test('w5run ⑤wfNodeDocAnchors：声明 outputs/refDocs 先行 + 相位词形推导（Planning/Reporting 各词族）', () => {
  const nodes = wfRunSpecNodes(RUN, { spec: { phases: RICH_NODES } })
  const plan = wfNodeDocAnchors(RUN, nodes.find((n) => n.key === 'plan-doc'))
  assert.equal(plan[0].from, '声明', '声明锚排前')
  assert.ok(plan.some((d) => d.kind === 'PlanDoc' && d.from === '推导'), 'Planning 推导 PlanDoc')
  assert.ok(plan.some((d) => d.kind === 'WorkflowPlan'), 'Planning 推导 WorkflowPlan')
  assert.ok(plan.some((d) => d.name === 'plandoc-gh-issue-trigger-r255'), '推导名带 run 号')
  const report = wfNodeDocAnchors(RUN, nodes.find((n) => n.key === 'report-archive'))
  assert.ok(report.some((d) => d.kind === 'DocumentDiff' && d.name === 'docdiff-gh-issue-trigger-run255'),
    'Reporting 推导 per-run DocumentDiff（#64/#69 verdict 同名）')
  assert.ok(report.some((d) => d.kind === 'AcceptanceDoc'), 'Reporting 推导 AcceptanceDoc')
  const verify = wfNodeDocAnchors(RUN, { phase: 'Verifying' })
  assert.ok(verify.some((d) => d.kind === 'AcceptanceDoc'), 'Verifying 推导 AcceptanceDoc')
  const refDocs = wfNodeDocAnchors(RUN, { phase: 'Other', refDocs: ['Goal/global/my-goal'] })
  assert.ok(refDocs.some((d) => d.kind === 'Goal' && d.scope === 'global' && d.name === 'my-goal'),
    'refDocs 三段词解析入锚')
  assert.equal(wfNodeDocAnchors(RUN, { phase: 'Idle' }).length, 0, '无产出相位=零锚（诚实空态）')
})

test('w5run ⑥wfRunNodesGraphHtml：声明节点全入图+当前组高亮；词链回退可渲染', () => {
  const nodes = wfRunSpecNodes(RUN, { spec: { phases: RICH_NODES } })
  const links = wfNodeHistoryLinks(RUN, wfNodesByPhase(nodes))
  const html = wfRunNodesGraphHtml(RUN, nodes, links)
  assert.equal((html.match(/data-rn-node/g) || []).length, 6, '声明节点全部可点（≠一维相位链 5 站）')
  assert.match(html, /data-rn-node="plan-doc"/, '点 Planning 有节点可看')
  assert.match(html, /data-rn-node="doc-apply"/, '同相位第二节点也在图上')
  assert.match(html, /w5run-node active/, '当前相位组内节点高亮')
  assert.match(html, /w5run-group done/, '走过组标已走过')
  assert.match(html, /点节点展开三层/, '三层说明在册')
  const fb = wfRunNodesGraphHtml({ phase: 'Analyzing', status: 'running', history: [] }, wfRunSpecNodes(null, { phases: ['Idle', 'Analyzing'] }), null)
  assert.match(fb, /data-rn-node="Analyzing"/, '词链回退仍出节点图')
  assert.equal(wfRunNodesGraphHtml(RUN, [], null), '', '零节点=空串（不画空链）')
})
