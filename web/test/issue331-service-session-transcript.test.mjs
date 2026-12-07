/* issue331-service-session-transcript.test.mjs —— #331 service 会话 transcript 落稿+消费机械锚：
 * ① wfNodeRawSessionRef 按 node.key/node.name 取 run.rawSessions 落稿锚（非 session-* 锚亦命中）；
 * ② wfNodeDrawerHtml 有落稿锚即渲染「会话正文现读中」骨架（不再恒「本节点未拉起会话」）；
 * ③ sessionLogTranscriptOf 优先 spec.transcript → spec.raw → spec.transcriptNote（未捕获不冒充正文）。
 */
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { wfNodeRawSessionRef, wfNodeDrawerHtml } from '../src/screens/workflow-parts.js'
import { sessionLogTranscriptOf } from '../src/screens/workflows.js'
import { llmPanelHtml, normalizeLLMSnapshots } from '../src/screens/llmpanel.js'

const NODE = { key: 'developer-system', name: 'developer-system', phase: 'Executing', unit: 'service', service: 'developer-system' }
const RUN = {
  run: 331, workflow: 'builtin-devops-core', phase: 'Executing', status: 'suspended',
  sessionId: 'pid:999', // 服务会话锚是 pid 降级词形（G-08），非 session-*
  rawSessions: [
    { node: 'developer-system', sessionId: 'pid:134822', docKind: 'SessionLog', docScope: 'global', docName: 'session-raw-run331-developer-system', bytes: 4200 },
    { node: 'verify', sessionId: 'session-verify', docKind: 'SessionLog', docScope: 'global', docName: 'session-raw-run331-verify', bytes: 1000 },
  ],
}
const LINKS = { sessionOf: new Map(), lastAt: new Map(), hit: new Set() }

test('#331 ① wfNodeRawSessionRef 按 node.key 命中落稿锚（pid 锚服务会话）', () => {
  const ref = wfNodeRawSessionRef(RUN, NODE)
  assert.equal(ref && ref.docName, 'session-raw-run331-developer-system')
  assert.equal(ref && ref.sessionId, 'pid:134822', '非 session-* 锚同样命中')
})

test('#331 ① wfNodeRawSessionRef 无落稿锚/其他节点=诚实缺席', () => {
  assert.equal(wfNodeRawSessionRef(RUN, { key: 'plan-doc', name: 'plan-doc' }), null, '其他节点不串味')
  assert.equal(wfNodeRawSessionRef({ run: 331 }, NODE), null, '无 rawSessions 不编造')
  assert.equal(wfNodeRawSessionRef(null, NODE), null)
})

test('#331 ① wfNodeRawSessionRef node.name 兜底（key 缺席）', () => {
  const ref = wfNodeRawSessionRef(RUN, { key: '', name: 'developer-system' })
  assert.equal(ref && ref.docName, 'session-raw-run331-developer-system')
})

test('#331 ② 有落稿锚：抽屉「只读会话」出会话正文现读骨架，不再恒显未拉起或会话未记录', () => {
  const html = wfNodeDrawerHtml(RUN, NODE, LINKS)
  assert.match(html, /会话正文现读中/, '有 SessionLog artifact → 正文现读骨架')
  assert.match(html, /data-rn-sess="developer-system"/, '注水锚在场（hydrate 据此拉 artifact）')
  assert.doesNotMatch(html, /本节点未拉起会话/, '不再冒充未拉起')
  assert.doesNotMatch(html, /会话未记录/, '有落稿锚不再显示会话未记录')
  // run 已切到后续相位且 rawRef 无 sessionId 时，仍出「会话记录」深链而非「会话未记录」
  const movedRun = {
    run: 331, workflow: 'builtin-devops-core', phase: 'Verifying', status: 'running',
    rawSessions: [{ node: 'developer-system', docKind: 'SessionLog', docScope: 'global', docName: 'session-raw-run331-developer-system' }],
  }
  const htmlMoved = wfNodeDrawerHtml(movedRun, NODE, LINKS)
  assert.match(htmlMoved, /会话记录/, '无 sessionId 但有落稿锚 → 出会话记录 chip')
  assert.match(htmlMoved, /会话正文现读中/, '已走过的 service 节点照样渲染正文现读骨架')
  assert.doesNotMatch(htmlMoved, /会话未记录/, '不再显示会话未记录')
  assert.doesNotMatch(htmlMoved, /本节点未拉起会话/, '不再显示本节点未拉起会话')
})

test('#331 ② 无落稿锚且非 session-* 锚：仍诚实空态（不因本次改动误报）', () => {
  const html = wfNodeDrawerHtml({ run: 1, phase: 'Executing' }, NODE, LINKS)
  assert.match(html, /本节点未拉起会话/, '无 artifact 保持旧口径')
})

test('#331 ③ sessionLogTranscriptOf 优先 spec.transcript（侧车解码正文）', () => {
  const yaml = 'spec:\n  transcript: |\n    【user】请修复 #331\n    【assistant】已补 service 会话落稿\n  raw: |-\n    宿主日志原始行\n'
  const out = sessionLogTranscriptOf(yaml)
  assert.match(out, /【user】请修复 #331/)
  assert.match(out, /已补 service 会话落稿/)
  assert.doesNotMatch(out, /宿主日志原始行/, 'transcript 在场优先，不被 raw 覆盖')
})

test('#331 ③ spec.transcript 缺席回落 spec.raw（旧代宿主日志）', () => {
  const out = sessionLogTranscriptOf('spec:\n  raw: "宿主日志原始行"\n')
  assert.equal(out, '宿主日志原始行')
})

test('#331 ③ 全缺席出显式未捕获词形（不冒充正文、不空态）', () => {
  const out = sessionLogTranscriptOf('spec:\n  transcriptNote: "transcript 未捕获（原因：宿主侧车缺席）"\n')
  assert.match(out, /未捕获/, '未捕获因由可见')
  assert.equal(sessionLogTranscriptOf('spec: {}\n'), '', '真全空=空串，读侧显式空态词形')
  assert.equal(sessionLogTranscriptOf('not yaml'), '')
})

test('#331 ④ LLM 透明面板：service-session 快照渲染 prompt + 回复 + SessionLog ref 锚', () => {
  const snap = {
    node: 'developer-system', phase: 'Executing', op: 'develop', kind: 'service-session',
    at: '2026-12-07T16:40:00Z',
    prompt: '开发作业首轮 prompt #331', promptHash: 'aaaa1111bbbb',
    response: '【assistant】已修复 #331 并全绿', responseHash: 'cccc2222dddd', responseTruncated: false,
    refs: ['SessionLog/global/session-raw-run331-developer-system', 'session-abc'],
  }
  const [norm] = normalizeLLMSnapshots([snap])
  assert.equal(norm.response, '【assistant】已修复 #331 并全绿')
  assert.equal(norm.responseHash, 'cccc2222dddd')
  const html = llmPanelHtml([snap])
  assert.match(html, /service-session/, 'service-session 徽标在场')
  assert.match(html, /开发作业首轮 prompt #331/, '首轮 prompt 在场')
  assert.match(html, /回复/, '回复块标题在场')
  assert.match(html, /已修复 #331 并全绿/, '回复正文在场')
  assert.doesNotMatch(html, /未留快照/, 'service 会话快照不再显示未留快照')
})

test('#331 ⑤ 宿主脚本锚：service-session.mjs 随 ServiceSessionCompleted 携带 sessionId 与 transcriptPath', () => {
  const src = readFileSync(new URL('../../connectors/dsh/service-session.mjs', import.meta.url), 'utf8')
  assert.match(src, /sessionId:\s*dshSessionId/, 'ServiceSessionCompleted 携带真实 dsh sessionId')
  assert.match(src, /transcriptPath:\s*transcriptPath/, 'ServiceSessionCompleted 携带 transcriptPath')
})
