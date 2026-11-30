// issue134-scheme-detail.test.mjs —— #134 验收：纯文本首屏行数 / 编辑 modal 分节紧凑细节 /
// 信息密度 CSS / 功能描述退场。零 DOM，纯函数 + 源码锚直测。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { yamlTextView, yamlToCards } from '../src/render/md.js'
import { defaultEditorView } from '../src/screens/editor.js'
import { schemeLineCount, parseScheme, schemeEditSections, schemeEditHtml, schemeApplyEdits } from '../src/screens/editor-detail.js'

const src = (p) => readFileSync(fileURLToPath(new URL(p, import.meta.url)), 'utf8')

const SAMPLE = 'apiVersion: core/v1\nkind: Workflow\nmetadata:\n  name: gh-issue-trigger\n  scope: global\nspec:\n  enabled: true\n  phases:\n    - name: build\n      op: develop\n'

test('yamlTextView：首屏投影「共 N 行」，高度有上限（不必全铺）', () => {
  const html = yamlTextView(SAMPLE, 'YAML 声明')
  assert.match(html, /<textarea[^>]*readonly/, '只读 textarea 纯文本')
  assert.match(html, /共 <\/span>|共 /, '行数徽标在场')
  assert.ok(html.includes('共 ') && html.includes(' 行'), '「共 N 行」词形')
  assert.match(html, /rows="12"/, '11 行原文→rows=12')
  const long = yamlTextView(Array.from({ length: 200 }, (_, i) => 'k' + i + ': v').join('\n'))
  const rows = Number(/rows="(\d+)"/.exec(long)[1])
  assert.ok(rows <= 48, '全文视图上限 48 行（#143 打开即全貌），实得 ' + rows)
  assert.match(long, /共 200 行/, '长文行数如实投影')
})

test('schemeLineCount / parseScheme：行数与空态诚实', () => {
  assert.equal(schemeLineCount('a\nb\nc'), 3)
  assert.equal(schemeLineCount(''), 0)
  assert.equal(schemeLineCount(null), 0)
  assert.deepEqual(parseScheme('kind: Workflow\nspec:\n  enabled: true'), { kind: 'Workflow', spec: { enabled: true } })
  assert.equal(parseScheme('bad: [unclosed'), null)
  assert.equal(parseScheme('- only\n- array'), null, '非映射=空态')
})

test('schemeEditSections：顶层分节 + 每行 label/input 同行，对象/数组=YAML 文本域', () => {
  const secs = schemeEditSections(SAMPLE)
  assert.deepEqual(secs.map((s) => s.title), ['apiVersion', 'kind', 'metadata', 'spec'], '顶层键=节')
  const spec = secs.find((s) => s.title === 'spec')
  assert.ok(spec.rows.some((r) => r.path === 'spec.enabled' && r.value === 'true' && !r.multiline), '标量=单行输入')
  assert.ok(spec.rows.some((r) => r.path === 'spec.phases' && r.multiline), '数组=文本域')
  const meta = secs.find((s) => s.title === 'metadata')
  assert.ok(meta.rows.some((r) => r.path === 'metadata.name' && r.value === 'gh-issue-trigger'))
  assert.deepEqual(schemeEditSections('bad: [unclosed'), [], '坏 YAML=空节（不装假）')
})

test('schemeEditHtml：紧凑结构 + 全 esc + data-scheme-path 写回锚', () => {
  const html = schemeEditHtml('kind: "<img src=x>"\nspec:\n  enabled: true\n  phases:\n    - name: build')
  assert.match(html, /scheme-row/, 'label 与 input 同行结构')
  assert.match(html, /data-scheme-path="spec\.enabled"/, '写回锚')
  assert.ok(!html.includes('<img src=x'), '零原文直插')
  assert.ok(html.includes('&lt;img src=x&gt;'), '注入 esc')
  assert.match(html, /<textarea[^>]*data-scheme-multiline="1"/, '对象/数组=文本域')
  assert.match(schemeEditHtml('bad: [unclosed'), /没有可编辑的结构化字段/, '空态诚实')
})

test('schemeApplyEdits：标量/文本域写回 + 坏 YAML 跳过 + 解析失败原样', () => {
  const next = schemeApplyEdits(SAMPLE, {
    'spec.enabled': { value: 'false', multiline: false },
    'metadata.name': { value: 'renamed', multiline: false },
  })
  assert.match(next, /enabled: false/, 'bool 还原')
  assert.match(next, /name: renamed/, '字符串写回')
  assert.equal(schemeLineCount(next) > 0, true, '仍为合法 YAML')
  const kept = schemeApplyEdits(SAMPLE, { 'spec.phases': { value: 'a: [unclosed', multiline: true } })
  assert.match(kept, /name: build/, '坏文本域=跳过该字段，不破坏其余')
  assert.equal(schemeApplyEdits('bad: [unclosed', { 'x': { value: '1', multiline: false } }), 'bad: [unclosed', '解析失败=原样')
  assert.equal(schemeApplyEdits(SAMPLE, {}), SAMPLE, '无编辑=原样')
})

test('editor.js：YAML 默认 raw + 编辑按钮→modal，草稿功能描述退场', () => {
  assert.equal(defaultEditorView('Workflow', 'gh-issue-trigger'), 'raw')
  assert.equal(defaultEditorView('Rule', 'r.md'), 'render')
  const editor = src('../src/screens/editor.js')
  assert.match(editor, /data-ed-detail/, '编辑按钮在场')
  assert.match(editor, /htmlModal\(\{ title: tr\('编辑对象细节'\)/, '点编辑进 modal')
  assert.match(editor, /schemeApplyEdits/, 'modal 保存写回工作副本')
  assert.match(editor, /data-ed-linecount/, '首屏行数徽标')
  assert.ok(!editor.includes('还没有草稿。切到「原文」做修改'), '功能描述已清（极简徽标）')
})

test('yamlToCards dropKeys：辅助视图去掉页面头重复标题（apiVersion/kind/短值），其余保留', () => {
  const srcYaml = 'apiVersion: core/v1\nkind: Workflow\nmetadata:\n  name: gh-issue-trigger\n  scope: global\n  labels:\n    team: dev\nspec:\n  enabled: true\n'
  const full = yamlToCards(srcYaml)
  assert.match(full, /apiVersion/, '默认调用零影响')
  const compact = yamlToCards(srcYaml, { dropKeys: ['apiVersion', 'kind'] })
  assert.doesNotMatch(compact, /apiVersion|kind/, '重复标题退场')
  assert.doesNotMatch(compact, /gh-issue-trigger|global/, '短值 name/scope 退场')
  assert.match(compact, /labels/, '其余元数据保留')
  assert.match(compact, /enabled/, '业务字段保留')
})

test('screens.css：字段卡多列网格 + 紧凑 padding', () => {
  const css = src('../styles/screens.css')
  assert.match(css, /\.md-cards \{ grid-template-columns: repeat\(auto-fill, minmax\(220px, 1fr\)\)/, '一行多列')
  assert.match(css, /\.md-card \{ padding: 8px 12px; \}/, 'padding 收紧')
})
