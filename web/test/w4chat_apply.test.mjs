// w4chat_apply.test.mjs —— #68 ④ 确认视图 / scheme 红绿差异 / 手调重算（纯函数锚，零 DOM）。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  applyModelOf, schemePathOf, schemeFieldsOf, applySchemeValues,
  schemeDiffHtml, applyViewHtml, detectApplyIntent,
} from '../src/screens/chat.js'
import { diffLines } from '../src/render/diff.js'

const MODEL = applyModelOf({
  count: 2,
  sessionId: 'session-1',
  items: [
    { repo: 'core_design', path: 'concepts/cli.md', status: 'review', summary: '改说法',
      draft: { present: true }, oldLines: 4, newLines: 5, ts: '2026-11-29T00:00:00Z' },
    { repo: 'core_system', path: 'core/scheme.yaml', status: 'review', summary: '加字段',
      draft: { present: true }, oldLines: 10, newLines: 12, ts: '2026-11-29T00:01:00Z' },
  ],
}, 'session-1')

test('applyModelOf/schemePathOf：清单归一，scheme 文件显式识别；面缺席不冒充空清单', () => {
  assert.equal(MODEL.present, true)
  assert.equal(MODEL.files.length, 2)
  assert.equal(MODEL.files[0].key, 'core_design::concepts/cli.md')
  assert.equal(MODEL.files[0].scheme, false)
  assert.equal(MODEL.files[1].scheme, true)
  assert.equal(applyModelOf({}, 's').present, false)
  assert.equal(schemePathOf('core/scheme.yaml'), true)
  assert.equal(schemePathOf('core/schemes/ux.yaml'), true)
  assert.equal(schemePathOf('concepts/cli.md'), false)
})

test('schemeFieldsOf/applySchemeValues：只取真标量、手调后重算；不造字段不改容器行', () => {
  const yaml = 'spec:\n  version: core/v1\n  maxChars: 5000\n  tags: [a, b]\n  # note\n  - item: x\n'
  const fields = schemeFieldsOf(yaml)
  assert.deepEqual(fields.map((f) => f.key), ['version', 'maxChars'])
  const next = applySchemeValues(yaml, { version: 'core/v2', maxChars: '6000', ghost: 'x' })
  assert.match(next, /version: core\/v2/)
  assert.match(next, /maxChars: 6000/)
  assert.match(next, /tags: \[a, b\]/, '容器行不动')
  assert.doesNotMatch(next, /ghost/, '不造字段')
  assert.deepEqual(schemeFieldsOf(''), [])
})

test('schemeDiffHtml：红绿差异词形 + 展开手调锚（复用 renderDiff）', () => {
  const html = schemeDiffHtml({ schemeLines: diffLines('  version: core/v1\n', '  version: core/v2\n') })
  assert.match(html, /chat-scheme/)
  assert.match(html, /data-cc-scheme-expand/, 'modal 展开锚')
  assert.match(html, /diff-line add/, '新增=绿')
  assert.match(html, /diff-line del/, '删除=红')
  assert.match(html, /version: core\/v2/)
})

test('applyViewHtml：文件列表 + 当前 diff + 确认/返回 + 右侧 expand；无草稿=诚实空态', () => {
  const diffs = {
    [MODEL.files[0].key]: { lines: diffLines('旧行\n', '新行\n') },
    [MODEL.files[1].key]: { lines: diffLines('version: core/v1\n', 'version: core/v2\n'),
      schemeLines: diffLines('version: core/v1\n', 'version: core/v2\n') },
  }
  const html = applyViewHtml(MODEL, diffs, MODEL.files[1].key)
  assert.match(html, /data-cc-apply-view/)
  assert.match(html, /data-cc-apply-file="core_design::concepts\/cli.md"/)
  assert.match(html, /data-cc-apply-ok/, '确认按钮')
  assert.match(html, /data-cc-apply-back/, '返回按钮')
  assert.match(html, /data-cc-apply-expand/, '右侧展开完整文档')
  assert.match(html, /data-cc-scheme-expand/, 'scheme modal 锚')
  assert.match(html, /concepts\/cli\.md/)
  assert.match(html, /diff-line add/)
  assert.match(html, /草稿待审/)
  const empty = applyViewHtml({ present: false, files: [] }, {}, '')
  assert.match(empty, /没有文档修改记录/)
  assert.match(applyViewHtml(MODEL, {}, MODEL.files[0].key), /没有可对比的草稿正文/)
})

test('detectApplyIntent：真转录里「确认修改」才切视图，按 seq 销账防轮询重入', () => {
  assert.equal(detectApplyIntent([{ kind: 'assistant', seq: 1, text: '确认修改' }]), false)
  assert.equal(detectApplyIntent([{ kind: 'user', seq: 7, text: '请确认修改这份文档' }]), true)
  assert.equal(detectApplyIntent([{ kind: 'user', seq: 7, text: '请确认修改这份文档' }]), false)
  assert.equal(detectApplyIntent([{ kind: 'user', seq: 8, text: '普通问题' }]), false)
})
