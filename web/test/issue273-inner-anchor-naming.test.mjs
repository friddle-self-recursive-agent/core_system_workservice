// issue273-inner-anchor-naming.test.mjs —— #273 run 视图节点产物推导与落稿命名对齐：
// ① 词形单测：slugKeyOf/anchorSlugOf/innerAgentAnchorDocName 与 Go 同源（runner.go slugKey/anchorSlug）；
// ② 推导面：inner 节点给落稿真值词形 inneragent-<node>-<slugKey(run.involved)>，在册即上屏
//    （#25946 实证：inneragent-report-archive-workflow-global-builtin-devops-core 在册）；
// ③ 前缀锚匹配：doc-apply 计划项稿 inneragent-<node>-<anchorSlug>-<slugKey(itemKey)>（itemKey
//    前端不可推导）经前缀兜底命中真在册对象；声明 refs 与非 inneragent 词形不外扩；
// ④ 抽屉与竖列共用同一解析（wfNodeDrawerHtml ∪ wfRunStepsArtifactsHtml 都出产物 chip）。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  wfNodeDocAnchorsInRegistry, wfNodeDrawerHtml, wfRunStepsArtifactsHtml,
  innerAgentAnchorDocName,
} from '../src/screens/workflow-parts.js'
import { slugKeyOf, anchorSlugOf, innerAgentPlanItemDocName } from '../src/screens/workflow-node-report.js'
import { wfArtifactsByOp, artifactsInRegistry } from '../src/screens/wf-artifacts.js'

const INVOLVED = 'Workflow/global/builtin-devops-core'
const RUN = { workflow: 'builtin-devops-core', run: 25946, involved: INVOLVED, phase: 'Reporting', status: 'converged' }

test('#273 ① slugKeyOf/anchorSlugOf 与 Go 同源词形', () => {
  assert.equal(slugKeyOf(INVOLVED), 'workflow-global-builtin-devops-core')
  assert.equal(slugKeyOf('Repository/global/gh-issue-trigger#267'), 'repository-global-gh-issue-trigger-267')
  assert.equal(slugKeyOf('  '), 'item', '空=Go item 兜底')
  assert.equal(slugKeyOf('--a__b c--'), 'a-b-c', '折叠单横线+首尾剔除')
  assert.ok(slugKeyOf('x'.repeat(100)).length <= 40, '40 字符闸')
  assert.equal(anchorSlugOf('', 25946), 'run25946', '空 involved=run<N> 词形')
  assert.equal(anchorSlugOf(INVOLVED, 25946), 'workflow-global-builtin-devops-core')
  assert.ok(anchorSlugOf('x'.repeat(200), 1).length <= 80, '80 截断')
  assert.equal(innerAgentAnchorDocName('report-archive', INVOLVED),
    'inneragent-report-archive-workflow-global-builtin-devops-core', '#25946 在册真名词形')
  assert.equal(innerAgentPlanItemDocName('doc-apply', 'Repository/global/gh-issue-trigger#267', 267, '267'),
    'inneragent-doc-apply-repository-global-gh-issue-trigger-267-267', 'issue 在册第二例词形')
})

test('#273 ② inner 节点落稿真值词形经在册校验上屏（#25946 实证词形）', () => {
  const node = { key: 'report-archive', name: 'report-archive', phase: 'Analyzing', op: 'report-archive', executor: 'inner' }
  const objects = [{ kind: 'DocumentDiff', scope: 'global', name: 'inneragent-report-archive-workflow-global-builtin-devops-core' }]
  const docs = wfNodeDocAnchorsInRegistry(RUN, node, objects)
  assert.ok(docs.some((d) => d.kind === 'DocumentDiff' &&
    d.name === 'inneragent-report-archive-workflow-global-builtin-devops-core'),
    '落稿真值词形推导命中在册=不再「暂无产物」')
  assert.ok(!docs.some((d) => d.name === 'inneragent-report-archive-run25946'),
    '-run<N> 旧词形缺席在册=剔除不冒充')
  // involved 缺席=不猜锚词形（只留 run 词形在册校验）。
  const docsNoInv = wfNodeDocAnchorsInRegistry({ ...RUN, involved: '' }, node, objects)
  assert.ok(!docsNoInv.length, 'involved 缺席且锚稿缺席=诚实空')
})

test('#273 ③ doc-apply 计划项稿前缀锚匹配 + 不外扩护栏', () => {
  const node = { key: 'doc-apply', name: 'doc-apply', phase: 'Planning', op: 'doc-apply', executor: 'inner' }
  const registry = 'inneragent-doc-apply-workflow-global-builtin-devops-core-workflow-global-builtin-devops-core'
  const objects = [{ kind: 'DocumentDiff', scope: 'global', name: registry }]
  const run = { ...RUN, involved: INVOLVED, run: 267, workflow: 'gh-issue-trigger' }
  const docs = wfNodeDocAnchorsInRegistry(run, node, objects)
  assert.ok(docs.some((d) => d.name === registry), '锚前缀 + 计划项后缀稿经前缀匹配上屏（itemKey 不可推导也不落空）')
  // 护栏：声明词形本身不前缀外扩（缺席声明名不上屏）；无 op/executor 节点无 inneragent 锚=不上。
  const declared = wfNodeDocAnchorsInRegistry(run, { ...node, op: '', executor: '', outputs: ['DocumentDiff/global/not-in-registry'] }, objects)
  assert.ok(!declared.some((d) => d.name === 'not-in-registry'), '缺席声明名不冒充')
  assert.ok(!declared.some((d) => d.name === registry), '无 inner 锚的节点不借前缀挂产物')
  const nonInner = artifactsInRegistry([{ kind: 'DocumentDiff', scope: 'global', name: 'docdiff-builtin-devops-core', from: '推导' }], run, objects)
  assert.ok(!nonInner.length, '非 inneragent 推导词形缺席=仍剔除')
})

test('#273 ④ wfArtifactsByOp apply 词形 + 抽屉/竖列共用解析同屏', () => {
  const node = { key: 'doc-apply', name: 'doc-apply', phase: 'Planning', op: 'doc-apply' }
  const pairs = wfArtifactsByOp(RUN, node)
  assert.ok(pairs.some(([k, n]) => k === 'DocumentDiff' && n === innerAgentAnchorDocName('doc-apply', INVOLVED)),
    'apply op 也给落稿真值词形')
  const objects = [{ kind: 'DocumentDiff', scope: 'global', name: innerAgentAnchorDocName('doc-apply', INVOLVED) }]
  const links = { hit: new Set(), lastAt: new Map(), sessionOf: new Map() }
  const drawer = wfNodeDrawerHtml(RUN, node, links, objects)
  assert.match(drawer, /inneragent-doc-apply-workflow-global-builtin-devops-core/, '抽屉①结果文档出真产物 chip')
  const col = wfRunStepsArtifactsHtml(RUN, [node], links, objects, {}, { events: () => [] })
  assert.match(col, /inneragent-doc-apply-workflow-global-builtin-devops-core/, '竖列出同一真产物 chip')
  assert.ok(!col.includes('暂无产物'), '不再是「暂无产物」')
})
