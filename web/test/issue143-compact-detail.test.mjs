// issue143-compact-detail.test.mjs —— #143 验收：对象文档默认 textarea 纯文本全文（打开即全貌，
// 「共 N 行」如实投影）；点「详情」才展开字段卡且紧凑多列（短值合并同行、多列网格、零逐字段大卡）。
// 全 kind 通用口径（#/doc/ConnectorOps/global/connectops-jev 实测 = #134 的泛化收口）。
// 零 DOM：纯函数 + 源码锚直测。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { yamlTextView, yamlToCards } from '../src/render/md.js'
import { contentPanel, schemeCardsHtml, isMarkdownDoc } from '../src/screens/objects.js'

const src = (p) => readFileSync(fileURLToPath(new URL(p, import.meta.url)), 'utf8')

// 真 workflow 声明形态（全 kind 同口径——Workflow/ServiceDesc/Provider… 都走这一条通路）
const SAMPLE = 'apiVersion: core/v1\nkind: Workflow\nmetadata:\n  name: gh-issue-trigger\n  scope: global\n  resourceVersion: "7"\nspec:\n  workservice: gh-issue-trigger\n  mode: watch\n  trustLevel: owner\n  ops:\n    - job: develop\n'

test('默认视图=纯文本 textarea 全文 + 「共 N 行」投影（打开即全貌）', () => {
  for (const [kind, name] of [['Workflow', 'gh-issue-trigger'], ['ServiceDesc', 'connectops-jev'], ['Provider', 'openai-2']]) {
    const html = contentPanel(kind, name, SAMPLE)
    assert.match(html, /<textarea[^>]*readonly/, kind + ' 默认=只读 textarea 纯文本全文')
    assert.match(html, /doc-linecount/, kind + ' 行数徽标在场')
    assert.ok(html.includes('共 ') && (html.includes(' 行')), kind + ' 「共 N 行」词形')
    assert.ok(html.includes('apiVersion: core/v1'), kind + ' scheme 原文全文在场（滚动看全）')
    assert.ok(html.includes('data-obj-detail'), kind + ' 「详情」入口在场（结构化降级为按需）')
  }
  const n = SAMPLE.split('\n').length
  assert.match(yamlTextView(SAMPLE), new RegExp('共 ' + n + ' 行'), '行数如实（不虚报）')
  const long = yamlTextView(Array.from({ length: 200 }, (_, i) => 'k' + i + ': v').join('\n'))
  assert.match(long, /共 200 行/, '长文行数如实投影')
})

test('看态零字段卡拆行：默认首屏无 md-cards（结构化只在详情弹窗）', () => {
  const html = contentPanel('Workflow', 'gh-issue-trigger', SAMPLE)
  assert.ok(!html.includes('md-cards') && !html.includes('md-card'), '默认视图零字段卡（信息密度=纯文本）')
  assert.ok(!html.includes('scheme-chip'), '零 scheme-chip 残留')
})

test('schemeCardsHtml：详情=紧凑行卡（短值合并同行，label: value 行内展示）', () => {
  const html = schemeCardsHtml(SAMPLE)
  assert.match(html, /data-scheme-cards/, '详情字段卡容器（多列网格锚）')
  assert.match(html, /md-card-inline/, '紧凑行卡（非大卡）')
  assert.match(html, /md-inline-kv/, '子键拍平同行：name/scope/resourceVersion 一行')
  assert.match(html, /md-inline-k[^>]*>name</, 'metadata.name 行内键')
  assert.match(html, /gh-issue-trigger/, '值在场')
  assert.ok(!html.includes('<img src=x'), '零原文直插')
  assert.match(schemeCardsHtml('kind: "<img src=x>"'), /&lt;img/, '注入 esc')
})

test('schemeCardsHtml：全 kind 通用 + 诚实空态（解析失败不冒充结构化）', () => {
  for (const content of [
    SAMPLE,
    'apiVersion: core/v1\nkind: ServiceDesc\nmetadata:\n  name: connectops-jev\n',
    'kind: Provider\nmetadata:\n  name: p1\n',
  ]) {
    assert.match(schemeCardsHtml(content), /data-scheme-cards/, '结构化 YAML → 字段卡（kind 无关）')
  }
  assert.match(schemeCardsHtml('bad: [unclosed'), /不可解析/, '坏 YAML=诚实空态')
  assert.match(schemeCardsHtml(''), /不可解析/, '空=诚实空态')
  assert.equal(schemeCardsHtml(''), schemeCardsHtml('bad: [unclosed'), '空态词形统一')
})

test('yamlToCards 默认形态不变（editor 辅助视图等调用点零影响）', () => {
  const full = yamlToCards(SAMPLE)
  assert.match(full, /md-cards/, '默认仍是卡片组')
  assert.match(full, /md-card/, '默认卡片结构不变')
  assert.ok(!full.includes('md-card-inline'), '默认形态不启用紧凑行卡')
})

test('screens.css：详情字段卡多列网格 + 紧凑 padding（同屏可见字段数 ≥ 3 倍）', () => {
  const css = src('../styles/screens.css')
  assert.match(css, /\[data-scheme-cards\][^}]*\{[^}]*grid-template-columns: repeat\(auto-fill, minmax\(220px, 1fr\)\)/, '多列网格')
  assert.match(css, /\[data-scheme-cards\] \.md-card \{ padding: 6px 10px; \}/, 'padding 收紧（旧 12px 16px）')
  assert.match(css, /\.md-inline-kv/, '行内 label: value 结构')
  assert.match(css, /\.ob-detail-row/, '详情按钮行')
})

test('markdown 散文不受影响（详情钮仅 YAML 对象），渲染默认不回退', () => {
  assert.equal(isMarkdownDoc('Rule', 'r-x.md'), true)
  const mdHtml = contentPanel('Rule', 'r-x.md', '---\ntags: [a]\n---\n# 正文\n')
  assert.match(mdHtml, /data-md-render/, 'markdown 保持渲染')
  assert.ok(!mdHtml.includes('data-obj-detail'), '散文无详情钮（无结构化字段）')
  const objects = src('../src/screens/objects.js')
  assert.match(objects, /bindDetailModal\(el, ref\.kind, ref\.name, content\)/, '详情钮绑定（YAML 对象限定）')
  assert.match(objects, /yamlToCards\(content, \{ flat: true \}\)/, '详情=紧凑 flat 形态')
})
