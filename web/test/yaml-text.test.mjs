// yaml-text.test.mjs —— scheme 展示纯文本优先（2026-11-28 用户裁决）：
// 看=text-area 纯文本 YAML 全文，结构化只留编辑态显式切换；markdown 散文不受影响。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { yamlLayeredHtml, yamlTextView, dumpYaml } from '../src/render/md.js'
import { contentPanel, documentRefRenderer } from '../src/screens/objects.js'
import { objectDocumentHtml, objectDocumentOf } from '../src/screens/object-document.js'

test('yamlTextView：只读 textarea 全文，esc 注入，行数有界', () => {
  const html = yamlTextView('kind: Provider\nmetadata:\n  name: "<img src=x>"', 'YAML 声明')
  assert.match(html, /<textarea[^>]*readonly/, '只读 textarea')
  assert.match(html, /&lt;img/, '注入以实体出现')
  assert.ok(!html.includes('<img src=x'), '零原文直插')
  const long = yamlTextView(Array.from({ length: 200 }, (_, i) => 'k' + i + ': v').join('\n'))
  const rows = Number(/rows="(\d+)"/.exec(long)[1])
  assert.ok(rows <= 48, '行数上界 48，实得 ' + rows)
  assert.match(yamlTextView('a: 1'), /rows="4"/, '行数下界 4')
})

test('单行 Scheme 按块排版，保留版本精度、引号和注释，行数以预览为准', () => {
  const text = '{"kind": "Workflow", "metadata": {resourceVersion: 9007199254740997}, "spec": {"nodes": [{"name": "001"}]}}\r\n'
  const html = yamlLayeredHtml(text, { dropKeys: ['kind', 'metadata'] })
  assert.match(html, /共 6 行/)
  assert.match(html, /rows="7"/)
  assert.match(html, /\n  resourceVersion: 9007199254740997\n/)
  assert.match(html, /\n    - &quot;name&quot;: &quot;001&quot;/)
  assert.match(html, /class="md-layers"/)
  assert.match(yamlTextView('spec: {steps: [a, b]} # keep'), /spec:\n  steps:\n    - a\n    - b\n  # keep/)
  assert.match(yamlTextView('{"spec":{"name":"</textarea>"}}'), /\n  &quot;name&quot;: &quot;&lt;\/textarea&gt;&quot;/)
})

test('已排版的 YAML 保留原文，损坏的声明也可只读查看', () => {
  const original = '# keep\nspec:\n  flags: [a, b]\n'
  assert.ok(yamlTextView(original).includes(original))
  assert.match(yamlLayeredHtml('spec: {bad: [1, 2'), /readonly[^>]*>spec: \{bad: \[1, 2<\/textarea>/)
})

test('dumpYaml：对象 → YAML 文本；null/异常=空串', () => {
  const s = dumpYaml({ name: 'Provider', spec: { auth: { account: 'a' } } })
  assert.match(s, /^name: Provider/m)
  assert.match(s, /account: a/m)
  assert.equal(dumpYaml(null), '')
  assert.equal(dumpYaml(undefined), '')
})

test('contentPanel：YAML 对象默认纯文本 textarea（结构化卡退役），markdown 保持渲染', () => {
  const yamlHtml = contentPanel('Provider', 'openai-2', 'apiVersion: core/v1\nkind: Provider\nmetadata:\n  name: openai-2\n')
  assert.match(yamlHtml, /<textarea[^>]*readonly/, 'YAML 默认=只读 textarea 纯文本')
  assert.ok(!yamlHtml.includes('md-cards') && !yamlHtml.includes('scheme-chip'), '看态零结构化')
  const mdHtml = contentPanel('Rule', 'r-doc.md', '---\ntags: [a]\n---\n# 规则正文\n')
  assert.match(mdHtml, /data-md-render/, 'markdown 保持渲染（散文=文本形态）')
  assert.match(mdHtml, /md-raw/, '原文折叠保留')
  assert.match(contentPanel('Goal', 'g', '   \n'), /暂无正文/, '空正文诚实空态')
})

test('object detail renders a YAML Proposal by fields and keeps the source collapsed', () => {
  const source = 'apiVersion: core/v1\nkind: Proposal\nmetadata: {name: example}\nspec:\n  title: Example\n  summary: Details\n  acceptance: [Verify the result]\n  priority: high\n';
  const html = objectDocumentHtml(objectDocumentOf(source, true));
  assert.match(html, /<h3>摘要<\/h3>[\s\S]*Details/);
  assert.match(html, /<li>Verify the result<\/li>/);
  assert.match(html, /class="md-card-k">priority/);
  assert.match(html, /<details class="md-raw">/);
  assert.doesNotMatch(html, /<textarea/);
  assert.match(objectDocumentHtml(objectDocumentOf('---\ntags: [test]\n---\n# Heading', true)), /<h1[^>]*>Heading<\/h1>/);
})

test('runtime document links resolve named and imported objects in the current scope', () => {
  const resolve = documentRefRenderer({ name: 'resource-catalog', scope: 'company/dev' })
  assert.equal(resolve('doc:dependency-guide', 'link'), '#/obj/Doc/company%2Fdev/dependency-guide')
  assert.equal(resolve('doc:import-02e3204f317931de7958ef8b', 'link'), '#/obj/Doc/company%2Fdev/import-02e3204f317931de7958ef8b')
  assert.equal(resolve('provider:Provider/company/dev/primary.cluster', 'link'), '#/obj/Provider/company%2Fdev/primary.cluster')
  assert.equal(resolve('provider:Provider/company/prod/primary.cluster', 'link'), 'provider:Provider/company/prod/primary.cluster')
  assert.equal(resolve('doc:../dependency-guide', 'link'), 'doc:../dependency-guide')
  assert.equal(resolve('doc:dependency-guide', 'image'), '')
})
