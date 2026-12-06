/* design-facet.test.mjs —— issue #277 scheme 设计分面前端面（界面面机械锚）：
 * 分面卡骨架（设计态/运行时态 tab）、设计态三面（设计文档正文/template/示例）、
 * 覆盖盘点表（缺哪补哪：补齐按钮=designdoc 编辑器按建议路径起草）、
 * scheme-tunable 屏挂载点（data-scheme-coverage / data-st-designack）。 */
import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  designFacetCardHtml, designFaceHtml, runtimeFaceHtml, facetBodyHtml, coverageTableHtml,
} from '../src/screens/design-facet.js'
import { schemeTunableScreenHtml } from '../src/screens/scheme-tunable.js'

const PAYLOAD = {
  kind: 'Workflow',
  design: {
    designDoc: { repo: 'core_design', path: 'concepts/workflow.md', sha: 'abc', content: '# Workflow 设计\n三段式说明。' },
    template: { storage: 'global/workflows/<name>.yaml', spec: { enabled: '?bool', designRef: '?string' }, fields: {} },
    example: null,
  },
  runtime: { count: 2, names: ['global/night-audit', 'global/other'] },
  object: { name: 'night-audit', scope: 'global', designRef: 'core_design/systems/devops/docs/night-audit-design.md', designDoc: { content: '# night-audit 专档' } },
  missing: [{ face: 'example', suggestedPath: 'examples/Workflow.md' }],
}

test('#277 分面卡骨架：设计态/运行时态双 tab + 正文槽', () => {
  const h = designFacetCardHtml('Workflow', 'night-audit')
  assert.match(h, /data-design-facet="1"/)
  assert.match(h, /data-df-tab="design"/)
  assert.match(h, /data-df-tab="runtime"/)
  assert.match(h, /data-df-body/)
  assert.match(h, /night-audit/)
})

test('#277 设计态三面：设计文档正文 + template 声明 + 示例缺席诚实词形', () => {
  const h = designFaceHtml(PAYLOAD)
  assert.match(h, /concepts\/workflow\.md/)
  assert.match(h, /三段式说明/)
  assert.match(h, /designRef/) // template=KindReg 声明直出（全部参数可见）
  assert.match(h, /global\/workflows\/&lt;name&gt;\.yaml/)
  assert.match(h, /示例实例缺席|缺席/) // 无示例=诚实缺席，不冒充
})

test('#277 运行时态：现势清点 + 对象级 designRef 正文直显', () => {
  const h = runtimeFaceHtml(PAYLOAD)
  assert.match(h, /2/)
  assert.match(h, /global\/night-audit/)
  assert.match(h, /night-audit-design\.md/)
  assert.match(h, /night-audit 专档/)
})

test('#277 facetBodyHtml：tab 词形切换投影', () => {
  assert.match(facetBodyHtml('runtime', PAYLOAD), /现势对象|2/)
  assert.match(facetBodyHtml('design', PAYLOAD), /三段式说明/)
})

test('#277 覆盖盘点：缺哪补哪——missing 行携 designdoc 编辑器补齐链；齐备行诚实词形', () => {
  const data = {
    summary: { kinds: 2, designDocs: 1, examples: 0 },
    kinds: [
      { kind: 'Workflow', designDoc: { repo: 'core_design', path: 'concepts/workflow.md' }, template: true, example: null, missing: [{ face: 'example', suggestedPath: 'examples/Workflow.md' }], ok: false },
      { kind: 'Task', designDoc: null, template: true, example: { repo: 'core_design', path: 'examples/task.example.md' }, missing: [{ face: 'designDoc', suggestedPath: 'concepts/Task.md' }], ok: false },
      { kind: 'Proposal', designDoc: { repo: 'core_design', path: 'concepts/proposal.md' }, template: true, example: { repo: 'core_design', path: 'examples/Proposal.md' }, missing: [], ok: true },
    ],
  }
  const h = coverageTableHtml(data)
  assert.match(h, /data-scheme-coverage-table="1"/)
  assert.match(h, /designdoc\/core\_?design\//) // chip 词形含仓与路径（encodeURIComponent 后 core_design）
  assert.match(h, /examples%2FWorkflow\.md/)
  assert.match(h, /concepts%2FTask\.md/)
  assert.match(h, /齐备/)
  assert.match(h, /examples%2Ftask\.example\.md/)
  // 注入转义：kind 词形不被直插
  const evil = coverageTableHtml({ kinds: [{ kind: '<img src=x>', missing: [], ok: true }] })
  assert.ok(!/<img src=x>/.test(evil))
})

test('#277 scheme-tunable 屏挂载点：覆盖盘点槽 + design 先行确认勾选', () => {
  const h = schemeTunableScreenHtml({ writable: true, values: { taskScheduler: {} }, fields: [] })
  assert.match(h, /data-scheme-coverage>/)
  assert.match(h, /data-st-designack/)
  assert.match(h, /design 先行/)
})
