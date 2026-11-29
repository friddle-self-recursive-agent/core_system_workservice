/* w4vlm_frontend.test.mjs —— issue #69 verify 前端验证规则机械锚（2026-11-29）：
 * ① D 侧规则文档（截图+VLM 逐条判定、fail→retry-develop、纯后端豁免、AcceptanceDoc runtime）；
 * ② I 侧 workflow 声明模具（复用 verify/report-archive 通道，临时文档不入核心循环）；
 * ③ 全配 YAML 可解析；
 * ④ run 卡可点验收 doc 的数据面：既有 GET 对象面列键→读正文→labels/run 匹配→docRoute 深链。
 * 屏文件被其它 agent 占用，本测试只锚数据面，不修改任何 screens。 */
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync, readdirSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { loadAll } from 'js-yaml'
import { loadYaml } from '../src/render/md.js'
import { docRoute } from '../src/render/chips.js'
import { createApi } from '../src/core/api.js'

const D_RULE = new URL('../../../../core_system/systems/builtin/developer-system/', import.meta.url)
const I_WF = new URL('../../../core_system_instance/examples/workflows/', import.meta.url)
const read = (u) => readFileSync(fileURLToPath(u), 'utf8')
const RULES = read(new URL('verify-vlm-frontend.md', D_RULE))
const REPORT = read(new URL('verify-vlm-report.md', D_RULE))
const WF = loadYaml(read(new URL('verify-vlm-frontend.yaml', I_WF)))

test('#69 规则文档：前端改动命中即截图+VLM，fail 卡 verify 走 retry-develop，纯后端豁免', () => {
  const front = /^---\n([\s\S]*?)\n---/.exec(RULES)
  assert.ok(front, '规则文档有 frontmatter')
  assert.equal(loadYaml(front[1]).docType, 'Rule')
  for (const id of ['R-VLM-1', 'R-VLM-2', 'R-VLM-3', 'R-VLM-4', 'R-VLM-5']) {
    assert.ok(RULES.includes('## ' + id), id + ' 在册')
  }
  for (const token of ['web/src/**', 'core_system/web/**', '127.0.0.1:9223', 'chrome-driverless', 'VLM', 'ok|fail', 'retry-develop', '纯后端']) {
    assert.ok(RULES.includes(token), '规则锚 token 在场：' + token)
  }
  for (const id of ['R-VLM-7', 'R-VLM-8', 'R-VLM-9']) {
    assert.ok(REPORT.includes('## ' + id), id + ' 在册')
  }
  for (const token of ['acceptance-run<N>', 'core/origin: workflow-engine', 'run: <N>', '#/doc/AcceptanceDoc/global/acceptance-run<N>']) {
    assert.ok(REPORT.includes(token), '报告词形锚在场：' + token)
  }
  assert.match(RULES + REPORT, /exportDefault[:=]\s*false/, 'runtime 声明 exportDefault=false 在场')
  for (const f of ['verify-vlm-frontend.md.metadatainfo', 'verify-vlm-report.md.metadatainfo']) {
    assert.match(read(new URL(f, D_RULE)), /importance:\s*\d+/, f + ' 元数据侧车在册（R-DOC-6）')
  }
})

test('#69 workflow 模具：复用 verify + report-archive 相位，VLM fail 走既有 retry-develop', () => {
  assert.ok(WF, '新 workflow YAML 可解析')
  assert.equal(WF.apiVersion, 'core/v1')
  assert.equal(WF.kind, 'Workflow')
  assert.equal(WF.metadata.name, 'verify-vlm-frontend')
  assert.equal(WF.spec.enabled, false, '声明模具默认不启')
  assert.equal(WF.spec.verification.onFail, 'retry-develop')
  const ids = WF.spec.verification.conditions.map((c) => c.id)
  for (const id of ['vlm-screenshot', 'vlm-verdict', 'vlm-acceptance-doc']) {
    assert.ok(ids.includes(id), id + ' 验收条件在册')
  }
  assert.ok(WF.spec.verification.conditions.filter((c) => c.id.startsWith('vlm')).every((c) => c.required === true), 'VLM 条件 required=true 才卡 gate')
  const nodes = Object.fromEntries(WF.spec.phases.map((n) => [n.name, n]))
  assert.equal(nodes.verify.phase, 'Verifying')
  assert.equal(nodes.verify.op, 'acceptance', '复用既有验收 op')
  assert.equal(nodes['report-archive'].phase, 'Reporting')
  assert.equal(nodes['report-archive'].op, 'archive-report', '复用既有 report-archive 通道')
  assert.equal(nodes.verify.config.screenshot.channel, 'chrome-driverless')
  assert.equal(nodes.verify.config.screenshot.endpoint, '127.0.0.1:9223')
  assert.equal(nodes.verify.config.vlm.failMeans, 'verify-blocked')
  assert.ok(WF.spec.transitions.some((t) => t.from === 'Verifying' && t.on === 'retry-develop' && t.to === 'Executing'), 'fail 回路真实声明')
  assert.ok(WF.spec.globalRuleRefs.some((r) => r.endsWith('verify-vlm-frontend.md')), '规则文档被引用')
})

test('#69 AcceptanceDoc runtime 词形：不入 doc-apply/核心循环/发布导出，注册状态显式留痕', () => {
  const ac = WF.spec.phases.find((n) => n.name === 'verify').config.acceptanceDoc
  assert.equal(ac.kind, 'AcceptanceDoc')
  assert.equal(ac.name, 'acceptance-run<N>')
  assert.deepEqual(ac.labels, { 'core/origin': 'workflow-engine', run: '<N>' })
  assert.equal(ac.category, 'runtime')
  assert.equal(ac.mandatory, 'optional')
  assert.equal(ac.exportDefault, false)
  assert.deepEqual(ac.writers, ['agent'])
  assert.equal(ac.appliesTo, 'ServiceInstance')
  assert.equal(ac.admission, 'normal')
  assert.equal(ac.coreCycle, false)
  assert.equal(WF.spec.phases.find((n) => n.name === 'report-archive').config.acceptanceDoc.coreCycle, false)
  assert.ok(!WF.spec.entryPoints.some((e) => (e.docTypes || []).includes('AcceptanceDoc')), '不进 doc-apply 入口')
  assert.ok(!WF.spec.regression.reports.includes('AcceptanceDoc'), '不占常规 reports')
  assert.ok(!WF.spec.regression.postActions.some((a) => a.targetDocType === 'AcceptanceDoc'), '不进核心循环 postActions')
  const scheme = read(new URL('../../../../core_system/core/scheme.yaml', import.meta.url))
  const registered = /(?:kind|name):\s*AcceptanceDoc\b/.test(scheme)
  if (!registered) {
    assert.ok(/全局禁改|待主 agent|未在该文件注册/.test(RULES + REPORT), '未注册时规则文档显式标注禁改/待注册（不谎报已生效）')
  }
})

test('#69 全配校验：新增规则侧车 + I/workflows 与 D/builtin 下全部 YAML 可解析', () => {
  for (const dir of [I_WF, new URL('../../../../core_system/systems/builtin/developer-system/', import.meta.url)]) {
    for (const f of readdirSync(fileURLToPath(dir)).filter((n) => n.endsWith('.yaml'))) {
      assert.ok(loadAll(read(new URL(f, dir))).length >= 1, f + ' YAML 可解析')
    }
  }
  for (const f of ['verify-vlm-frontend.md', 'verify-vlm-report.md']) {
    const m = /^---\n([\s\S]*?)\n---/.exec(read(new URL(f, D_RULE)))
    assert.ok(m && loadYaml(m[1]), f + ' frontmatter 可解析')
  }
})

test('#69 run 卡验收 doc 数据面：既有 GET 面列键→读正文→labels/run 匹配→深链；错 run 不冒充', async () => {
  const N = 42
  const name = 'acceptance-run' + N
  const content = [
    'apiVersion: core/v1',
    'kind: AcceptanceDoc',
    'metadata:',
    '  name: ' + name,
    '  scope: global',
    '  labels: {core/origin: workflow-engine, run: ' + N + '}',
    'spec:',
    '  workflow: gh-issue-trigger',
    '  run: ' + N,
    '  changed: [{id: c1, paths: [web/src/screens/chat.js], kind: frontend}]',
    '  screenshots: [{id: s1, changeId: c1, url: "#/chat/session-1", src: "shots/' + name + '.png", size: "1440x900", at: "2026-11-29T09:00:00Z"}]',
    '  verdicts: [{id: v1, changeId: c1, result: ok, reason: "截图里不再出现实现腔词", evidence: [s1]}]',
    '  summary: {ok: 1, fail: 0, decision: pass, at: "2026-11-29T09:01:00Z"}',
  ].join('\n')
  const calls = []
  const prev = globalThis.fetch
  globalThis.fetch = async (url) => {
    calls.push(String(url))
    if (String(url) === '/v1/objects/AcceptanceDoc?scope=global') {
      return { ok: true, status: 200, text: async () => JSON.stringify({ count: 1, kind: 'AcceptanceDoc', scope: 'global', objects: [{ kind: 'AcceptanceDoc', scope: 'global', name, resourceVersion: 3 }] }) }
    }
    if (String(url).includes('/v1/objects/AcceptanceDoc/') && String(url).includes(name)) {
      return { ok: true, status: 200, text: async () => JSON.stringify({ kind: 'AcceptanceDoc', scope: 'global', name, resourceVersion: 3, content }) }
    }
    return { ok: false, status: 404, text: async () => '{"error":"not found"}' }
  }
  try {
    const api = createApi()
    const listed = await api.listObjects('AcceptanceDoc', 'global')
    assert.equal(listed.ok, true)
    assert.deepEqual(calls[0], '/v1/objects/AcceptanceDoc?scope=global')
    const row = (listed.data.objects || []).find((o) => o.name === name)
    assert.ok(row, 'run 号对应的验收报告在清单里')
    const got = await api.object(row.kind, row.scope, row.name)
    assert.equal(got.ok, true)
    assert.deepEqual(calls[1], '/v1/objects/AcceptanceDoc/acceptance-run42?scope=global')
    const doc = loadYaml(got.data.content)
    const labels = (doc.metadata && doc.metadata.labels) || {}
    assert.equal(labels['core/origin'], 'workflow-engine')
    assert.equal(String(labels.run), String(N))
    assert.ok(doc.spec.screenshots.length >= 1, '每屏截图引用在场')
    assert.ok(doc.spec.verdicts.every((v) => ['ok', 'fail'].includes(v.result)), '逐条判定只有 ok|fail')
    assert.equal('#/' + docRoute(doc.kind, doc.scope, doc.metadata.name), '#/doc/AcceptanceDoc/global/acceptance-run42')

    // 数据面负例：别的 run 的同族报告不能顶替本 run 的链接。
    const wrongLabel = { ...labels, run: '43' }
    assert.notEqual(String(wrongLabel.run), String(N))
    assert.notEqual(docRoute(doc.kind, doc.scope, 'acceptance-run43'), docRoute(doc.kind, doc.scope, doc.metadata.name))
    const missing = await api.object('AcceptanceDoc', 'global', 'acceptance-run99')
    assert.equal(missing.ok, false, '缺席不伪造报告')
  } finally {
    globalThis.fetch = prev
  }
})
