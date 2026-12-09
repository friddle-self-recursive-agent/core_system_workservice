// w6phase_chain.test.mjs —— #87 相位链拓扑机械锚（run255 活体）：
// ① 父/子 phases 顺序拼接按相位词去重保序（Planning 4/7 归一）；
// ② 终态相位（声明表最后相位）在链上并标（终态）；
// ③ 阶段序号连续、零重复编号；
// ④ 去重后 #31 边转移时刻契约不回退；
// ⑤ run 详情节点链同口径（终态补节点+序号连续）；Failed 状态词仍出链（#25 不回退）。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  wfPhaseChain, phaseGraphHtml, wfRunSpecNodes, wfRunNodesGraphHtml,
} from '../src/screens/workflow-parts.js'

// run255 观测：父链 6 站 ∪ 子链 4 站顺序拼接（Planning 重复两处），终态 Feedback 被截在 run.phases 之外。
const R255 = [
  'Idle', 'Analyzing', 'AwaitingApproval', 'Planning', 'Reporting', 'Releasing',
  'Planning', 'Executing', 'Verifying', 'Deploying',
]
const DECL = R255.concat(['Delivering', 'Feedback']).map((p) => ({ phase: p }))
const seqOf = (html, attr) => [...html.matchAll(new RegExp(attr + '="(\\d+)"', 'g'))].map((m) => Number(m[1]))

test('w6phase ①wfPhaseChain：父/子相位词去重保序（跨父/子 Planning 只留一次）', () => {
  const chain = wfPhaseChain(R255, 'Feedback', DECL, 'converged')
  const words = chain.map((x) => x.phase)
  assert.equal(words.filter((p) => p === 'Planning').length, 1, '重复编号 4/7 归一为一层')
  assert.deepEqual(words.slice(0, 6), ['Idle', 'Analyzing', 'AwaitingApproval', 'Planning', 'Reporting', 'Releasing'], '首次出现顺序不变')
  // 声明表末相位 Feedback 补链；路径中间未声明位（Delivering）不编造——只按 run.phases 已有词+终态落链。
  assert.deepEqual(words.slice(-2), ['Deploying', 'Feedback'], '末相位 Feedback 补在已有 Deploying 之后')
  assert.equal(chain.find((x) => x.phase === 'Feedback').terminal, true, '末相位=终态标记')
  assert.equal(chain.find((x) => x.phase === 'Planning').terminal, false, '普通相位不冒充终态')
})

test('w6phase ②phaseGraphHtml：零重复编号、编号连续、终态 Feedback 在链且标（终态）', () => {
  const run = { workflow: 'gh-issue-trigger', run: 255, phases: R255, phase: 'Feedback', status: 'converged', history: [] }
  const html = phaseGraphHtml(run, {})
  const seqs = seqOf(html, 'data-pg-seq')
  assert.ok(seqs.length > 0, '阶段序号在场')
  assert.equal(new Set(seqs).size, seqs.length, '零重复编号（重复编号=0）')
  assert.deepEqual(seqs, seqs.map((_, i) => i + 1), '编号连续 1..N')
  const nodes = [...html.matchAll(/data-pg-node="([^"]+)"/g)].map((m) => m[1])
  assert.equal(nodes.filter((p) => p === 'Planning').length, 1, '跨父/子去重后 Planning 单节点')
  assert.ok(nodes.includes('Feedback'), '终态在链上（非仅出链徽标）')
  assert.match(html, /class="[^"]*pg-terminal[^"]*" data-pg-node="Feedback"/, 'Feedback 节点带终态样式锚')
  assert.match(html, /data-pg-node="Feedback" data-pg-seq="\d+"[\s\S]{0,180}（终态）/, '终态节点显式标注（终态）')
})

test('w6phase ③去重后 #31 边转移时刻仍取 from→to 最近 history 行（契约不回退）', () => {
  const run = {
    phases: ['Planning', 'Executing', 'Planning', 'Verifying'], phase: 'Verifying', status: 'running',
    history: [
      { from: 'Planning', to: 'Executing', at: '2026-11-29T01:00:00Z' },
      { from: 'Executing', to: 'Verifying', at: '2026-11-29T01:05:00Z' },
    ],
    phaseElapsed: [{ phase: 'Planning', elapsed: '3m0s' }],
  }
  const html = phaseGraphHtml(run, {})
  assert.equal((html.match(/pg-edge-time/g) || []).length, 2, '去重后 3 相位=2 条边各标一次')
  assert.match(html, /title="2026-11-29T01:00:00Z"/)
  assert.match(html, /title="2026-11-29T01:05:00Z"/)
  assert.match(html, /title="停留 3m0s"/, '节点标题=相位停留仍保留')
})

test('w6phase ④声明表由 ctx.store.workflows() 兜底（run 不带声明时终态仍落链）', () => {
  const run = { workflow: 'gh-issue-trigger', run: 255, phases: R255, phase: 'Feedback', status: 'converged', history: [] }
  const ctx = { store: { workflows: () => [{ name: 'gh-issue-trigger', phases: DECL }] } }
  const html = phaseGraphHtml(run, ctx)
  assert.match(html, /data-pg-node="Feedback"/, '兜底声明末相位也在链上')
  assert.equal(new Set(seqOf(html, 'data-pg-seq')).size, seqOf(html, 'data-pg-seq').length, '兜底路径同样零重复编号')
})

test('w6phase ⑤声明缺席时仅终态 run 的当前相位兜底落链（运行中不冒充终态）', () => {
  assert.deepEqual(wfPhaseChain(['Idle', 'Executing'], 'Feedback', [], 'converged').map((x) => x.phase),
    ['Idle', 'Executing', 'Feedback'], '声明缺席但已收束=当前相位落链')
  assert.deepEqual(wfPhaseChain(['Idle', 'Executing'], 'Executing', [], 'running').map((x) => x.phase),
    ['Idle', 'Executing'], '运行中当前相位不冒充终态节点')
  const failed = wfPhaseChain(['Idle', 'Executing'], 'Failed', [{ phase: 'Idle' }, { phase: 'Failed' }], 'failed')
  assert.ok(!failed.some((x) => x.phase === 'Failed'), 'Failed 状态词仍出链（#25 不回退）')
})

test('w6phase ⑦终态相位已在 run.phases 中：标终态但不重复建节点', () => {
  const run = { phases: ['Idle', 'Planning', 'Feedback'], phase: 'Feedback', status: 'converged', history: [] }
  const html = phaseGraphHtml(run, {})
  const nodes = [...html.matchAll(/data-pg-node="([^"]+)"/g)].map((m) => m[1])
  assert.deepEqual(nodes, ['Idle', 'Planning', 'Feedback'], '不重复建反馈节点')
  assert.match(html, /class="[^"]*pg-terminal[^"]*" data-pg-node="Feedback"/, '既有节点也标终态')
  assert.equal(new Set(seqOf(html, 'data-pg-seq')).size, 3, '编号仍连续唯一')
})

test('w6phase ⑥run 详情节点链：run.nodes 截断按声明表末相位补终态节点，阶段序号连续零重复', () => {
  const run = { workflow: 'gh-issue-trigger', run: 255, phase: 'Feedback', status: 'converged', history: [] }
  const wf = { spec: { phases: DECL } }
  const truncated = wfRunSpecNodes({ ...run, nodes: [{ name: 'a', phase: 'Idle' }, { name: 'b', phase: 'Planning' }] }, wf)
  assert.ok(truncated.some((n) => n.phase === 'Feedback'), '子链落点缺席时按声明表补终态节点')
  assert.equal(truncated.find((n) => n.phase === 'Feedback').title, '终态', '仅相位词+终态标题，不编造节点细节')
  const html = wfRunNodesGraphHtml(run, truncated, null)
  const seqs = seqOf(html, 'data-rn-seq')
  assert.ok(seqs.length > 0, 'run 详情分组序号在场')
  assert.equal(new Set(seqs).size, seqs.length, 'run 详情零重复编号')
  assert.deepEqual(seqs, seqs.map((_, i) => i + 1), 'run 详情编号连续')
  assert.match(html, /data-rn-node="Feedback"/, '终态节点可点开三层抽屉')
  const noFailed = wfRunSpecNodes({ ...run, nodes: [{ name: 'a', phase: 'Idle' }] }, { phases: ['Idle', 'Executing', 'Failed'] })
  assert.ok(!noFailed.some((n) => n.phase === 'Failed'), '声明表末相位 Failed 不补链（#25）')
})
