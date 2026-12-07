// w5run_node_click.test.mjs —— #113 run 节点抽屉修复机械锚：
// ① 浏览器 click→抽屉 key 变更的状态等价（纯函数复现：默认跟随当前相位、点选 pinned、
//    paintLine 重绘/refreshFace 现读刷新不再被当前相位覆盖、刷新后节点消失才诚实回退）；
// ② 产物锚在册校验：推导名对象缺席即弃，不冒充产物；在册锚保留；缺席=诚实空态。
// ③ 源码锚：runScreen 的 click 接线与在册快照注入确实走上述单点（非只改 helper 不接线）。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import {
  wfNodeDocAnchorsInRegistry, wfNodeDrawerHtml,
  wfRunSpecNodes, wfNodeHistoryLinks, wfNodesByPhase,
} from '../src/screens/workflow-parts.js'
import { wfDrawerPick, wfDrawerClick } from '../src/screens/workflow-drawer.js'

const NODES = [
  { key: 'batch-judge', name: 'batch-judge', phase: 'Analyzing' },
  { key: 'fanout-fixes', name: 'fanout-fixes', phase: 'Planning' },
  { key: 'developer-system', name: 'developer-system', phase: 'Executing' },
]
const RUN = { workflow: 'gh-issue-trigger', run: 284, phase: 'Planning', status: 'suspended' }

const clickThrough = (sel, key) => wfDrawerPick(wfDrawerClick(sel, key), NODES, RUN)

test('#113 click→抽屉 key 变更：默认跟随当前相位，点任意节点后 pinned 且重绘不回弹', () => {
  const initial = wfDrawerPick({ key: '', pinned: false }, NODES, RUN)
  assert.equal(initial.key, 'fanout-fixes', '未点选=默认当前相位节点（旧行为保留）')
  assert.equal(initial.pinned, false)

  // 点 Analyzing 节点：抽屉 key 必须跟随点击（而非停在 fanout-fixes）。
  const picked = clickThrough(initial, 'batch-judge')
  assert.equal(picked.key, 'batch-judge', 'click 切到被点节点')
  assert.equal(picked.pinned, true, 'click 固定选中')
  // paintLine 重绘 / refreshFace 现读刷新走同一推进函数——pinned 不被当前相位覆盖。
  assert.equal(wfDrawerPick(picked, NODES, RUN).key, 'batch-judge', '重绘不回弹到当前相位')
  assert.equal(wfDrawerPick(picked, NODES, { ...RUN, phase: 'Executing' }).key, 'batch-judge', '相位推进也不抢选中')

  // 再点另一节点同样生效（12 节点任意切换的机械等价）。
  const second = clickThrough(picked, 'developer-system')
  assert.equal(wfDrawerPick(second, NODES, RUN).key, 'developer-system', '第二次点击仍切换')
})

test('#113 选中节点在刷新后消失=诚实回退，不挂死虚构 key', () => {
  const devPinned = wfDrawerClick({ key: '', pinned: false }, 'developer-system')
  const shrunk = NODES.filter((n) => n.key !== 'developer-system')
  const fallback = wfDrawerPick(devPinned, shrunk, RUN)
  assert.equal(fallback.key, 'fanout-fixes', '已选节点消失=回退当前相位')
  assert.equal(fallback.pinned, false, '回退后解除 pinned')
  const keep = wfDrawerPick(wfDrawerClick({ key: '', pinned: false }, 'batch-judge'), NODES, RUN)
  assert.equal(keep.key, 'batch-judge', '未被删的选中保持')
})

test('#113/#146 产物锚在册校验：引擎真名 plan-run<N> 在册可点，缺席旧推导名不冒充', () => {
  const plan = { phase: 'Planning', name: 'fanout-fixes' }
  // 快照在册：引擎落稿真名 plan-run<N>（fanout launcher 回读同一锚）。
  const objects = [{ kind: 'WorkflowPlan', scope: 'global', name: 'plan-run284', rv: 3 }]
  const kept = wfNodeDocAnchorsInRegistry(RUN, plan, objects)
  assert.ok(kept.some((d) => d.kind === 'WorkflowPlan' && d.name === 'plan-run284' && d.from === '推导'),
    '#146 引擎真名推导命中在册=可点回 WorkflowPlan')
  assert.ok(!kept.some((d) => d.name === 'workflowplan-gh-issue-trigger-r284'), '旧推导缺席名经在册校验剔除')
  const declared = { phase: 'Planning', refDocs: ['WorkflowPlan/global/plan-run284'] }
  const real = wfNodeDocAnchorsInRegistry(RUN, declared, objects)
  assert.ok(real.some((d) => d.kind === 'WorkflowPlan' && d.name === 'plan-run284'), '在册声明锚保留')
  assert.ok(!real.some((d) => d.from === '推导'), '同一节点推导锚仍被剔除')
  // 推导名恰好在册（真对象同名）=允许保留，但不再虚构。
  const derivedNamed = { kind: 'WorkflowPlan', scope: 'global', name: 'workflowplan-gh-issue-trigger-r284' }
  assert.ok(wfNodeDocAnchorsInRegistry(RUN, plan, [derivedNamed]).some((d) => d.from === '推导'),
    '推导名真实在册=可上屏（经校验）')
  // objects 未注入（纯函数直测旧口径）=不误删。
  assert.equal(wfNodeDocAnchorsInRegistry(RUN, plan, undefined).length > 0, true, 'objects 缺席=旧锚口径')
})

test('#113 wfNodeDrawerHtml 注入快照后只渲染在册锚，缺席显示诚实空态', () => {
  const nodes = wfRunSpecNodes(RUN, { spec: { phases: NODES } })
  const fanout = nodes.find((n) => n.key === 'fanout-fixes')
  const links = wfNodeHistoryLinks(RUN, wfNodesByPhase(nodes))
  const empty = wfNodeDrawerHtml(RUN, fanout, links, [])
  assert.match(empty, /data-rn-drawer="fanout-fixes"/, '抽屉 key 跟随节点')
  assert.match(empty, /暂无产出文档/, '对象缺席=诚实空态（#326 单行灰字）')
  assert.doesNotMatch(empty, /plandoc-gh-issue-trigger-r284/, '虚构推导名不上屏')
  const withReal = wfNodeDrawerHtml(RUN, fanout, links, [{ kind: 'PlanDoc', scope: 'global', name: 'plandoc-gh-issue-trigger-r284' }])
  assert.match(withReal, /doc\/PlanDoc\/global\/plandoc-gh-issue-trigger-r284/, '在册锚可点开看原文')
})

test('#113 源码锚：runScreen click 接线走 wfDrawerClick + 抽屉注入在册快照', () => {
  const src = readFileSync(new URL('../src/screens/workflows.js', import.meta.url), 'utf8')
  const body = src.slice(src.indexOf('function runScreen'), src.indexOf('export function render'))
  assert.match(body, /wfDrawerPick\(sel, sel\.nodes, run\)/, 'paintLine 走选中推进单点')
  assert.match(body, /wfDrawerClick\(sel, n\.getAttribute\('data-rn-node'\)\)/, 'click 固定选中被点节点')
  assert.match(body, /wfNodeDrawerHtml\(run,[\s\S]*?\{ events: ctx\.store\.events\(\) \}/, '抽屉注入在册校验 + 类型化报告事件账')
  assert.doesNotMatch(body, /if \(curNode\) sel\.key = curNode\.key/, '旧「每次重绘强制跟随当前相位」已移除')
})

test('#146 doc-apply/report 相位卡锚回产物：plan-run<N> / inneragent-<node>-run<N> 在册可点', () => {
  const objects = [
    { kind: 'WorkflowPlan', scope: 'global', name: 'plan-run284' },
    { kind: 'DocumentDiff', scope: 'global', name: 'inneragent-doc-apply-run284' },
    { kind: 'DocumentDiff', scope: 'global', name: 'inneragent-merge-results-run284' },
  ]
  const docApply = { phase: 'Planning', name: 'doc-apply', executor: 'inner', op: 'apply-doc' }
  const planHtml = wfNodeDrawerHtml(RUN, docApply, { sessionOf: new Map(), lastAt: new Map(), hit: new Set() }, objects)
  assert.match(planHtml, /data-go="doc\/WorkflowPlan\/global\/plan-run284"/, 'WorkflowPlan 真名可点回')
  assert.match(planHtml, /data-go="doc\/DocumentDiff\/global\/inneragent-doc-apply-run284"/, 'doc-apply 产物锚可点回')
  const report = { phase: 'Reporting', name: 'merge-results', executor: 'inner', op: 'merge-results' }
  const reportHtml = wfNodeDrawerHtml(RUN, report, { sessionOf: new Map(), lastAt: new Map(), hit: new Set() }, objects)
  assert.match(reportHtml, /data-go="doc\/DocumentDiff\/global\/inneragent-merge-results-run284"/, '交叉汇总稿锚可点回')
  const empty = wfNodeDrawerHtml(RUN, report, { sessionOf: new Map(), lastAt: new Map(), hit: new Set() }, [])
  assert.match(empty, /暂无产出文档/, '产物缺席=显式空态（#326 单行灰字）')
})
