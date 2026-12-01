// issue137-session-scheme.test.mjs —— #137 三段式会话落地/scheme 全景可配机械验收。
// ① 词形：背景装配/任务执行/整理复盘；旧「预算执行/属性回整」前端清零；
// ② scheme 可见可编辑：composer/canEditDoc/LLM/结构/特殊要求/独立会话 id；
// ③ 表现由 scheme 驱动：段标签 + composer 显隐（S1/S3 off、S2 on）；
// ④ S1 结构化上下文文档三块（基础命令/Index/TagCtxShard）；S3 DocDiff 改前→改后；
// ⑤ 跨 scope 覆盖：builtin 基线 + scope 增量（后端 Validate/Merge 单测同族）。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import path from 'node:path'
import {
  DEFAULT_STAGE_SCHEME, normalizeSessionConfig, normalizeStageSchemeList, stageLabelsOf,
  stageComposerOf, stageSchemeEditorHtml, renderContextDoc, renderDocDiff, renderStagesCard,
} from '../src/screens/session-stages.js'
import { stageTabModel, stageBodyHtml } from '../src/screens/chat-stage.js'

const here = path.dirname(fileURLToPath(import.meta.url))
const read = (p) => readFileSync(path.join(here, '..', p), 'utf8')

test('① 词形清零：三段=背景装配/任务执行/整理复盘；旧词前端源码不再出现', () => {
  assert.deepEqual(DEFAULT_STAGE_SCHEME.map((s) => s.label), ['背景装配', '任务执行', '整理复盘'])
  for (const f of ['src/screens/chat-stage.js', 'src/screens/session-stages.js', 'src/screens/chat.js']) {
    const src = read(f)
    assert.doesNotMatch(src, /预算执行/, f + ' 旧「预算执行」未清零')
    assert.doesNotMatch(src, /属性回整/, f + ' 旧「属性回整」未清零')
  }
})

test('② scheme 可见可编辑：三段字段全量入表单', () => {
  for (const n of [1, 2, 3]) {
    const html = stageSchemeEditorHtml(DEFAULT_STAGE_SCHEME[n - 1], n)
    for (const attr of ['label', 'session', 'composer', 'editdoc', 'provider', 'tier', 'prompt', 'rules', 'structure', 'adapters', 'outputs', 'special']) {
      assert.match(html, new RegExp('data-stage-scheme-' + attr + '="' + n + '"'), `段 ${n} 缺 ${attr} 编辑面`)
    }
  }
  const html = stageSchemeEditorHtml(DEFAULT_STAGE_SCHEME[0], 1)
  assert.match(html, /off（禁插对话）/, 'composer 开关词形')
  assert.match(html, /允许改文档/, 'canEditDoc 开关在册')
  assert.match(html, /系统提示词/)
  assert.match(html, /特殊要求/)
  const card = renderStagesCard(normalizeSessionConfig({ config: { scheme: DEFAULT_STAGE_SCHEME } }),
    [{ n: 1, name: '第一段·背景装配', done: true, chunks: [] }], [], true, new Set([1]))
  assert.match(card, /data-stage-scope-scheme/, 'scope 覆盖 JSON 编辑面在册（business-scope 增量）')
  assert.match(card, /scope 覆盖（JSON/, 'scope 覆盖词形可读')
  assert.match(card, />Scheme</, 'Agent 流程卡=Scheme 编辑面显式标注')
})

test('③ 表现由 scheme 驱动：标签/composer 显隐零硬编码', () => {
  const scheme = normalizeStageSchemeList([
    { id: 's1', label: '装配自定义', composer: 'off', canEditDoc: true },
    { id: 's2', label: '执行自定义', composer: 'on', canEditDoc: true },
    { id: 's3', label: '复盘自定义', composer: 'off', canEditDoc: false },
  ])
  assert.deepEqual(stageLabelsOf(scheme), ['装配自定义', '执行自定义', '复盘自定义'])
  assert.equal(stageComposerOf(scheme, 1), false)
  assert.equal(stageComposerOf(scheme, 2), true)
  assert.equal(stageComposerOf(scheme, 3), false)
  const tabs = stageTabModel({ labels: stageLabelsOf(scheme), scheme, ctxReady: true, running: true, writebacks: [] })
  assert.deepEqual(tabs.map((x) => x.label), ['装配自定义', '执行自定义', '复盘自定义'])
  assert.equal(tabs[0].canEditDoc, true, 'S1 canEditDoc=true 进 tab 模型')
  assert.equal(tabs[0].sessionId, '', '缺省未派生独立会话=诚实空锚')
  const cfg = normalizeSessionConfig({ config: { scheme } })
  assert.deepEqual(cfg.scheme.map((x) => x.label), ['装配自定义', '执行自定义', '复盘自定义'])
  const main = read('src/screens/chat.js')
  assert.match(main, /data-cc-composer/, 'composer 有 scheme 策略锚')
  assert.match(main, /stageComposerOf\(CHAT\.stageScheme/, '策略读 scheme，不硬编码')
  assert.match(main, /data-stages-panel/, '右栏 Agent 流程/scheme 面板挂载点')
  assert.match(read('src/main.js'), /会话/, '路由/导航可进会话')
})

test('④ S1 结构化上下文三块 + S3 DocDiff 复盘账（缺席诚实空态）', () => {
  const chunks = [
    { kind: 'Tool/command', scope: 'global', name: 'rg', score: 88, why: '基础命令' },
    { kind: 'Doc', scope: 'global', name: 'cli', score: 70, why: '入口文档' },
    { kind: 'TagCtxShard', scope: 'global', name: 'ctx-tag', score: 65, why: 'tag 缓存' },
  ]
  const doc = renderContextDoc(chunks)
  for (const h of ['基础命令', 'Index', 'TagCtxShard', '结构化上下文文档']) assert.match(doc, new RegExp(h), h + ' 块在册')
  assert.match(doc, /data-cc-stage-ref-name="rg"/, '逐行可点')
  const tab1 = stageBodyHtml(stageTabModel({ ctxReady: true, chunks, labels: ['背景装配', '任务执行', '整理复盘'] })[0])
  assert.match(tab1, /结构化上下文文档/, 'S1 tab body 底部结构化终态在场')
  const diff = renderDocDiff([], [{ resource: 'Doc/global/cli', importanceDelta: 5, tagsAdded: ['audit'], verdict: 'done' }])
  assert.match(diff, /DocDiff/)
  assert.match(diff, /importance/)
  assert.match(diff, /\+5/)
  assert.match(diff, /audit/)
  assert.match(renderDocDiff([], []), /暂无 DocDiff/, '缺席=诚实空态')
  const tab3 = stageBodyHtml(stageTabModel({ ctxReady: true, writebacks: [{ resource: 'Doc/global/cli', importanceDelta: 5 }] })[2])
  assert.match(tab3, /暂无 Document|DocDiff|复盘/, 'S3 复盘区在场')
})

test('⑤ 跨 scope 覆盖与显式拒绝：后端 Validate/Merge 函数在册（API 面同源）', () => {
  const repo = read('../internal/repository/session_config.go')
  assert.match(repo, /func ValidateSessionScheme/)
  assert.match(repo, /func MergeSessionScheme/)
  assert.match(repo, /func \(c SessionConfig\) SchemeForScope/)
  assert.match(repo, /scope sessionScheme 不得新增段/, '新增段显式拒绝')
  assert.match(repo, /scope sessionScheme 覆盖后非法/, '覆盖后越界显式拒绝')
  const routes = read('../internal/apiserver/routes_session_config.go')
  assert.match(routes, /GET \/v1\/session-scheme/, 'scope 生效面只读路由')
  assert.match(routes, /StatusBadRequest/, '非法 scheme=400 不静默')
  assert.match(read('src/core/api.js'), /sessionScheme:/, '前端 API 读面')
})


test('⑥ S1 可改文档锚 + 独立段会话诚实标注（不冒充三条 session）', () => {
  const scheme = normalizeStageSchemeList([{ id: 's1', label: '背景装配', composer: 'off', canEditDoc: true, sessionId: 'sess-s1' }])
  const tab = stageTabModel({
    ctxReady: true,
    chunks: [{ kind: 'ContextPack', scope: 'global', name: 'ctx-run412', score: 90 }],
    scheme,
  })[0]
  const body = stageBodyHtml(tab)
  assert.match(body, /本段会话：sess-s1/, 'scheme.sessionId 上屏')
  assert.match(body, /编辑上下文文档（草稿→Apply）/, 'S1 允许改文档=真链接')
  assert.match(body, /data-go="doc\/ContextPack\/global\/ctx-run412"/, '深链到文档编辑路由')
  const noSessScheme = scheme.map((x) => ({ ...x, sessionId: '' }))
  const noSession = stageBodyHtml(stageTabModel({ ctxReady: true, scheme: noSessScheme })[0])
  assert.match(noSession, /未派生独立会话/, '空 sessionId=诚实残余标注，不冒充')
  const noDoc = stageBodyHtml(stageTabModel({ ctxReady: true, scheme: normalizeStageSchemeList([{ id: 's1', label: '背景装配', composer: 'off', canEditDoc: true }]) })[0])
  assert.match(noDoc, /尚无 ContextPack 文档可打开/, '无稿=显式空态，不旁路造稿')
  // 真实 ContextPack chunks 多为来源对象（Doc/ServiceDesc），并非 ContextPack 类型——首块来源仍可打开编辑。
  const generic = stageBodyHtml(stageTabModel({
    ctxReady: true,
    chunks: [{ kind: 'Doc', scope: 'global', name: 'cli', score: 70 }],
    scheme,
  })[0])
  assert.match(generic, /data-go="doc\/Doc\/global\/cli"/, '来源块可打开文档工作台（草稿→Apply 闸）')
  assert.match(generic, /草稿→Apply/, 'S1 改文档锚在册')
})
