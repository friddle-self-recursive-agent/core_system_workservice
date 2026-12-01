// run-canvas.test.mjs —— #147 run 详情单画布工作台机械锚：
// ① 整条链一画布：相位分组→列、组内节点→行，确定性布局；11 相位节点全入模型；
// ② 边沿用 #108 四型分型（advance/judge/loop/fanout），on 词形取声明 transitions；
// ③ 产物 chip 只挂真实在册对象（#146/#143/#113 口径），点击直达 doc 深链；
// ④ 状态色随 run 现势（done/active/pending/terminal）+ attention 警示；
// ⑤ 缩放平移接线 + 列表兜底（aria 可达）+ prefers-reduced-motion 禁动画；
// ⑥ 源码锚：runScreen 默认走画布，相位卡网格退役（仅 helper 保留给旧测试）。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import {
  RC_NODE_W, RC_NODE_H, RC_PAD_X, RC_PAD_Y, RC_STEP_GAP, RC_COL_GAP, RC_ROW_GAP, rcEdgeKind, rcNodeStatus, rcEdgePath,
  runCanvasModel, runCanvasHtml,
} from '../src/screens/run-canvas.js'
import { wfRunSpecNodes, wfNodesByPhase, wfNodeHistoryLinks } from '../src/screens/workflow-parts.js'

const PHASES = ['Idle', 'Analyzing', 'AwaitingApproval', 'Planning', 'Executing', 'Verifying', 'Deploying', 'Reporting', 'Feedback']
const NODES = PHASES.map((p, i) => ({
  name: 'node-' + i, phase: p, title: 'step ' + i, unit: i % 2 ? 'agent' : 'service',
  ...(p === 'Planning' ? { refDocs: ['WorkflowPlan/global/plan-run412'] } : {}),
}))
const RUN = {
  workflow: 'gh-issue-trigger', run: 412, phase: 'Executing', status: 'running',
  history: [
    { from: 'Idle', to: 'Analyzing', at: '2026-11-30T01:00:00Z' },
    { from: 'Analyzing', to: 'AwaitingApproval', at: '2026-11-30T01:05:00Z' },
    { from: 'AwaitingApproval', to: 'Planning', at: '2026-11-30T01:10:00Z' },
  ],
  transitions: [
    { from: 'Idle', on: 'advance', to: 'Analyzing' },
    { from: 'Analyzing', on: 'worth_fixing', to: 'AwaitingApproval' },
    { from: 'AwaitingApproval', on: 'advance', to: 'Planning' },
    { from: 'Planning', on: 'fanout', to: 'Executing' },
    { from: 'Executing', on: 'retry', to: 'Verifying' },
  ],
}
const specNodes = wfRunSpecNodes(RUN, { spec: { phases: NODES } })
const links = wfNodeHistoryLinks(RUN, wfNodesByPhase(specNodes))

test('#147 ①runCanvasModel（2026-12-01 纵向 TB）：相位分行/组内横向并排，bounds 覆盖全部节点', () => {
  const m = runCanvasModel(RUN, specNodes, links, [])
  assert.equal(m.nodes.length, PHASES.length, '全链相位节点全在模型（非一屏 6-8 张卡）')
  assert.deepEqual(m.groups, PHASES, '相位分组保声明顺序')
  assert.equal(m.nodes[0].y, RC_PAD_Y, '首行 y=留白')
  assert.equal(m.nodes[1].y, RC_PAD_Y + RC_NODE_H + RC_STEP_GAP, '次相位按行高+步距下移（纵向主向）')
  assert.equal(m.nodes[1].x, RC_PAD_X, '组内首节点 x=留白')
  assert.ok(m.bounds.h >= m.nodes[m.nodes.length - 1].y + RC_NODE_H, 'bounds 覆盖末节点底缘')
  assert.ok(m.bounds.w >= RC_PAD_X + RC_NODE_W, 'bounds 覆盖节点右缘')
  const multi = runCanvasModel(RUN, [
    { key: 'a', name: 'a', phase: 'Planning' }, { key: 'b', name: 'b', phase: 'Planning' },
  ], null, [])
  assert.equal(multi.nodes[1].x, RC_PAD_X + RC_NODE_W + RC_COL_GAP, '同相位第二节点右移一列（横向并排不折叠）')
  assert.ok(multi.bounds.w > RC_PAD_X + RC_NODE_W * 2, '多节点相位拓宽画布宽度')
})

test('#147 ④rcNodeStatus：done/active/pending/terminal 随 run 现势，终态不写进行中', () => {
  assert.equal(rcNodeStatus(RUN, specNodes[1], links, 1, specNodes.length), 'done', 'history 走过=已走过')
  assert.equal(rcNodeStatus(RUN, specNodes[4], links, 4, specNodes.length), 'active', '当前相位且非终态=进行中')
  assert.equal(rcNodeStatus(RUN, specNodes[8], links, 8, specNodes.length), 'pending', '未走过=待运行')
  const done = { ...RUN, status: 'converged' }
  assert.equal(rcNodeStatus(done, specNodes[4], links, 4, specNodes.length), 'terminal', '终态 run 当前相位=终态灯')
  const attn = runCanvasModel({ ...RUN, attentionReasons: ['dwell'] }, specNodes, links, [])
  assert.ok(attn.nodes.some((n) => n.warn), 'attention 命中=警示色（不改状态词）')
})

test('#147 ②rcEdgeKind/③edges：#108 四型分型 + on 词形来自声明 transitions', () => {
  assert.equal(rcEdgeKind('advance', 0, 1), 'advance')
  assert.equal(rcEdgeKind('worth_fixing', 0, 1), 'judge')
  assert.equal(rcEdgeKind('retry', 0, 1), 'loop')
  assert.equal(rcEdgeKind('fanout', 0, 1), 'fanout')
  assert.equal(rcEdgeKind('fan-in', 0, 1), 'fanout', 'join 收敛到四型之 fanout')
  assert.equal(rcEdgeKind('entry:doc', 0, 1), 'advance', 'entry 收敛到四型之 advance')
  const m = runCanvasModel(RUN, specNodes, links, [])
  assert.equal(m.edges[0].kind, 'advance', 'Idle→Analyzing advance')
  assert.equal(m.edges[1].kind, 'judge', 'Analyzing→AwaitingApproval 判断边')
  assert.equal(m.edges[3].kind, 'fanout', 'Planning→Executing 扇出边')
  assert.equal(m.edges[4].kind, 'loop', 'Executing→Verifying 回退边')
  assert.equal(m.edges.length, specNodes.length - 1, '相邻声明节点各一条边（整链连通）')
  assert.match(rcEdgePath(m.edges[4]), /C 70 612/, 'loop 走左侧独立通道（纵向布局 dip=min(x)-56）')
  const noTrans = runCanvasModel({ ...RUN, transitions: [] }, specNodes, links, [])
  assert.ok(noTrans.edges.every((e) => e.kind === 'advance'), 'transitions 缺席=诚实 advance 降级（不编造型）')
})

test('#147 ③产物 chip：只在册对象上屏，点击直达 doc 原文；缺席不编造', () => {
  const withReal = runCanvasModel(RUN, specNodes, links, [
    { kind: 'WorkflowPlan', scope: 'global', name: 'plan-run412', rv: 3 },
  ])
  const plan = withReal.nodes.find((n) => n.phase === 'Planning')
  assert.equal(plan.docs.length, 1, '声明锚在册=1 个 chip')
  assert.equal(plan.docs[0].go, 'doc/WorkflowPlan/global/plan-run412', 'chip 深链=doc/<kind>/<scope>/<name>')
  const html = runCanvasHtml(withReal)
  assert.match(html, /data-rc-doc="1" data-go="doc\/WorkflowPlan\/global\/plan-run412"/, 'chip 可点达在册文档原文')
  const none = runCanvasModel(RUN, specNodes, links, [])
  assert.equal(none.nodes.find((n) => n.phase === 'Planning').docs.length, 0, '不在册=零 chip（不编造）')
  assert.doesNotMatch(runCanvasHtml(none), /data-rc-doc="1"/, '无在册对象=画布不出产物 chip')
})

test('#147 ⑤画布默认 + 列表兜底（aria 可达）+ 缩放平移/fit/视图切换接线', () => {
  const html = runCanvasHtml(runCanvasModel(RUN, specNodes, links, []))
  assert.match(html, /data-rc-stage/, '画布视口在场（默认）')
  assert.match(html, /data-rc-world/, 'transform world 在场（缩放平移只改 transform）')
  assert.match(html, /data-rc-zoom-label/, '右上角缩放比例在场')
  assert.match(html, /data-rc-fit/, 'fit 一屏按钮在场')
  assert.match(html, /data-rc-view="canvas" aria-pressed="true"/, '画布默认选中')
  assert.match(html, /data-rc-view="list" aria-pressed="false"/, '列表视图可切')
  assert.match(html, /data-rc-list hidden/, '列表默认隐藏（画布默认）')
  assert.equal((html.match(/role="button" tabindex="0"/g) || []).length, PHASES.length * 2,
    '画布+列表双份节点均 role=button/tabindex=0（无鼠标可达）')
  assert.match(html, /aria-label="node-4 · Executing · 进行中"/, 'aria 标签含节点/相位/状态')
  const css = readFileSync(new URL('../styles/components.css', import.meta.url), 'utf8')
  assert.match(css, /\.cc-app \.rc-stage\s*\{[\s\S]*?touch-action: none/, '触控板/触屏手势兼容（touch-action）')
  assert.match(css, /@media \(prefers-reduced-motion: reduce\)[\s\S]*?\.cc-app \.rc-world, \.cc-app \.rc-node \{ transition: none/,
    'prefers-reduced-motion 禁动画')
  assert.match(css, /\.cc-app \.rc-node-far \.rc-node-docs \{ display: none/, '视口外节点简化')
})

test('#147 ⑥源码锚：runScreen 默认画布，相位卡网格 wfRunNodesGraphHtml 在 runScreen 退役', () => {
  const src = readFileSync(new URL('../src/screens/workflows.js', import.meta.url), 'utf8')
  const body = src.slice(src.indexOf('function runScreen'), src.indexOf('export function render'))
  assert.match(body, /runCanvasModel\(run, sel\.nodes, links, objects, \{ transitions: declTransitions\(\) \}\)/, '画布模型用现读声明 transitions')
  assert.match(body, /lineEl\.innerHTML = runCanvasHtml\(model\)/, '默认渲染画布 HTML')
  assert.match(body, /bindRunCanvas\(lineEl\.querySelector\('\[data-rc-root\]'\), ctx\)/, '缩放平移接线在场')
  assert.doesNotMatch(body, /wfRunNodesGraphHtml\(/, '相位卡网格不再在 runScreen 铺 DOM（降为 helper 保留）')
  const checker = readFileSync(new URL('../check-deploy-sync.mjs', import.meta.url), 'utf8')
  assert.match(checker, /issue: 147[\s\S]*?token: 'data-rc-stage', expect: 'present'/, 'dist 同步闸含 #147 判据')
})
