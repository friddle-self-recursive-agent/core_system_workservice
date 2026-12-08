/* issue378-docpane-frontmatter.test.mjs —— #378 文档页 frontmatter 属性与正文混排修复。
 *
 * 实证（2026-12-08 用户截图，rule_ctx.md 文档页）：frontmatter（name/docType/scope/ownerRefs）
 * 平铺在正文上方与正文混在一起没有分隔；正文长段落连排无分页/分隔。
 *
 * 机械验收（与 issue 验收行一一对应）：
 *   ① 属性卡独立：frontmatter 不进正文流——docPaneHtml 出 data-doc-pane-meta 属性区
 *     （meta-header 公用组件），frontmatter 词形（name:/docType:/scope:/ownerRefs:）零上屏于正文区；
 *   ② 正文 markdown 渲染：正文区从一级标题开始，标题/粗体/代码按 markdown 词形（<h1>/<strong>/<pre><code>）；
 *   ③ 长文可读：正文标题 ≥3 节出锚点目录（doc-toc，data-toc-go ↔ 正文 data-h 一一对应）；
 *     短文（<3 节）零目录噪声；无 frontmatter 文档=零属性区、正文照常。
 */
import { test } from 'node:test';
import assert from 'node:assert/strict';

import { docPaneHtml, headingsOf, headingAnchorId, injectHeadingAnchors, tocHtml, bindDocPaneToc } from '../src/screens/docs-pane.js';
import { renderMarkdown } from '../src/render/md.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');

const row = { kind: 'Rule', scope: 'core_system', name: 'rule_ctx.md', rv: 7 };
const FM_DOC = [
  '---',
  'name: rule-ctx',
  'docType: Rule',
  'scope: core_system',
  'ownerRefs: [{kind: ServiceDesc, name: core_system}]',
  '---',
  '# Rule — 上下文与记忆（R-CTX）',
  '',
  '**记忆规则。**正文一段带**粗体**词形。',
  '',
  '## 一、会话',
  '会话正文。',
  '## 二、工作记忆',
  '工作记忆正文，`inline code` 词形。',
  '## 三、ctx 与 session',
  'ctx 正文。',
].join('\n');

test('#378① 属性卡独立：frontmatter 出属性区、零混排进正文流', () => {
  const html = docPaneHtml(row, FM_DOC, new Map(), { tags: ['ctx'] });
  assert.match(html, /data-doc-pane-meta/, '属性区结构锚必须在场');
  assert.match(html, /meta-header/, '属性卡走 meta-header 公用组件');
  const metaZone = (html.split('data-doc-pane-meta')[1] || '').split('data-doc-pane-body')[0] || '';
  assert.match(metaZone, /scope: core_system/, '属性卡里可见 scope 属性');
  assert.match(metaZone, /归属/, '属性卡里可见 ownerRefs 归属引用');
  const bodyZone = html.split('data-doc-pane-body')[1] || '';
  assert.ok(!bodyZone.includes('docType:'), '正文区不得平铺 frontmatter 词形');
  assert.ok(!bodyZone.includes('ownerRefs:'), '正文区不得平铺 ownerRefs 词形');
  assert.ok(!bodyZone.startsWith('name:'), '正文区首行不得是 frontmatter 平铺');
});

test('#378② 正文 markdown 渲染：正文区从一级标题开始，标题/粗体/代码是词形不是裸文本', () => {
  const html = docPaneHtml(row, FM_DOC, new Map(), { tags: [] });
  const bodyZone = html.split('data-doc-pane-body')[1] || '';
  assert.match(bodyZone, /<h1[^>]*>/, '正文区第一个块=一级标题');
  assert.match(bodyZone, /<strong>粗体<\/strong>/, '粗体走 markdown 词形');
  assert.match(bodyZone, /<code[^>]*>inline code<\/code>/, '行内代码走 markdown 词形');
});

test('#378③ 长文锚点目录：≥3 节出目录，目录项与正文锚一一对应；短文零目录', () => {
  const long = docPaneHtml(row, FM_DOC, new Map(), { tags: [] });
  assert.match(long, /data-doc-toc/, '长文（4 节）出锚点目录');
  const tocIds = Array.from(long.matchAll(/data-toc-go="([^"]+)"/g)).map((m) => m[1]);
  assert.ok(tocIds.length >= 3, '目录项 ≥3');
  const bodyZone = long.split('data-doc-pane-body')[1] || '';
  for (const id of tocIds) assert.ok(bodyZone.includes('id="' + id + '"'), '目录锚 ' + id + ' 必须在正文有一一对应的 id');
  const short = docPaneHtml(row, '# 短文\n\n只有一段，无多节标题。', new Map(), { tags: [] });
  assert.ok(!short.includes('data-doc-toc'), '短文不出目录（零噪声）');
});

test('#378 无 frontmatter 文档=零属性区、正文照常（零回归）', () => {
  const html = docPaneHtml(row, '# 纯正文文档\n\n没有 frontmatter。', new Map(), { tags: [] });
  assert.ok(!html.includes('data-doc-pane-meta'), '无 frontmatter 不出属性区');
  assert.match(html, /<h1[^>]*>.*纯正文文档/, '正文照常渲染');
});

test('#378 helper：headingsOf 跳过围栏内 #；headingAnchorId 重名去重；injectHeadingAnchors 渲染产物配 id；bindDocPaneToc 无 DOM 安全', () => {
  const body = '# A\n```\n# not-a-heading\n```\n## A\n正文';
  const hs = headingsOf(body);
  assert.deepEqual(hs.map((h) => h.text), ['A', 'A'], '围栏内 # 不算标题');
  const used = new Set();
  assert.equal(headingAnchorId('A', used), 'a');
  assert.equal(headingAnchorId('A', used), 'a-2', '重名标题自动去重');
  const out = injectHeadingAnchors(renderMarkdown(body), hs);
  assert.ok(out.includes('id="a"') && out.includes('id="a-2"'), '渲染产物标题逐一配 id');
  const doc = docPaneHtml(row, body, new Map(), { tags: [] });
  const zone = doc.split('data-doc-pane-body')[1] || '';
  assert.ok(zone.includes('id="a"') && zone.includes('id="a-2"'), 'docPaneHtml 出口锚与目录一一对应');
  assert.equal(tocHtml([{ level: 1, text: 'x' }]), '', '单节不出目录');
  bindDocPaneToc(null); // 无 DOM=安全 no-op 不抛
});
