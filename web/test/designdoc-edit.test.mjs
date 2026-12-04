/* designdoc-edit.test.mjs —— 修改文档详情页（2026-12-04 用户令：标准 chat 三栏）。
 *
 * 用户原话：「修改文档点击到修改文档详情页。chat的标准界面。左中右 左边是原文件。
 * 中间是对话。右边是metadata ref 相关性信息 其中左有按钮expand 右边右按钮expand」
 *
 * 机械验收：①左/中/右三栏各就位；②左右各有 expand 按钮（切 class 不重绘中栏）；
 * ③左侧原文件 HEAD 只读；④右侧 metadata/ref/相关性三块，相关性取服务端 score 不前端造；
 * ⑤引用锚只收明确词形，不把自然语言猜成 ref。
 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { setLocale } from '../src/core/i18n.js';
import {
  focusClass, refsOfDoc, docRefsHtml, relevanceHtml, originalHtml, shellHtml, sideHtml,
} from '../src/screens/designdoc-edit.js';

setLocale('zh');

const DOC = `---
apiVersion: core/v1
kind: DesignDoc
metadata:
  name: impl/self-recursive-core.md
  tags: [design, impl]
  refs:
    - id: Provider/global/feishu
      type: core
    - Workflow/global/gh-issue-trigger
spec: {}
---
# 自递归核心

用 Provider/global/feishu 发通知；也提到 standalone 单词 provider 不应算引用。
`;

test('focusClass：左/右焦点词形闭合，未知值=默认三栏', () => {
  assert.equal(focusClass('left'), 'focus-left');
  assert.equal(focusClass('right'), 'focus-right');
  assert.equal(focusClass(''), '');
  assert.equal(focusClass('middle'), '');
  assert.equal(focusClass(undefined), '');
});

test('refsOfDoc：frontmatter refs + 正文显式对象键，去重、不猜自然语言', () => {
  const refs = refsOfDoc(DOC);
  assert.ok(refs.includes('Provider/global/feishu'), 'refs 块的 id 要收');
  assert.ok(refs.includes('Workflow/global/gh-issue-trigger'), 'refs 块标量要收');
  assert.equal(refs.filter((r) => r === 'Provider/global/feishu').length, 1, '重复只留一条');
  assert.equal(refs.some((r) => r.toLowerCase() === 'provider'), false, '自然语言单词不算引用');
  assert.deepEqual(refsOfDoc('# 没有 frontmatter 也没有对象键'), []);
});

test('docRefsHtml / relevanceHtml：可解析=可点，score 用服务端值，空态诚实', () => {
  const refs = docRefsHtml(refsOfDoc(DOC));
  assert.ok(refs.includes('data-go="obj/Provider/global/feishu"'), '明确对象键可点进对象页');
  assert.match(docRefsHtml([]), /未声明可解析的引用锚/);
  const rel = relevanceHtml([
    { kind: 'ServiceDesc', scope: 'self-recursive-core', name: 'self-recursive-core', score: 25, why: '标题/关键词重合' },
  ]);
  assert.match(rel, /25\.0/, 'score 显示一位小数（服务端 B2 标度）');
  assert.match(rel, /标题\/关键词重合/);
  assert.ok(rel.includes('data-go="obj/ServiceDesc/self-recursive-core/self-recursive-core"'));
  assert.match(relevanceHtml([]), /不编造相关度/);
});

test('originalHtml：HEAD 只读原文件 + markdown 正文 + 原文折叠', () => {
  const html = originalHtml(DOC, 'abcdef123456');
  assert.match(html, /abcdef12/, 'HEAD sha 截断显示');
  assert.match(html, /只读原文/);
  assert.match(html, /自递归核心/, 'markdown 正文要渲染');
  assert.match(html, /<details/, '原文（含 frontmatter）可折叠');
  assert.match(originalHtml('', ''), /正文暂不可读/);
});

test('shellHtml：三栏 + 左右 expand 按钮 + 返回深链（repo/path 整段编码）', () => {
  const html = shellHtml('core_system_instance', 'impl/self-recursive-core.md', '');
  for (const pane of ['ddedit-left', 'ddedit-mid', 'ddedit-right']) {
    assert.ok(html.includes(pane), pane + ' 缺失');
  }
  assert.equal((html.match(/data-dde-expand=/g) || []).length, 2, '左右各一个 expand');
  assert.ok(html.includes('data-go="designdoc/core_system_instance/impl%2Fself-recursive-core.md"'), '返回工作台深链');
  assert.match(html, /ddedit-grid/, '默认三栏 class');
  assert.match(shellHtml('r', 'p.md', 'left'), /focus-left/);
  assert.match(shellHtml('r', 'p.md', 'right'), /focus-right/);
  assert.match(sideHtml(), /data-dde-meta/);
  assert.match(sideHtml(), /data-dde-refs/);
  assert.match(sideHtml(), /data-dde-rel/);
});

test('CSS 与接线断言：展开只切 class；中栏挂载 doc-chat；相关性走 context/find', () => {
  const css = readFileSync(new URL('../styles/screens.css', import.meta.url), 'utf8');
  assert.match(css, /\.ddedit-grid\.focus-left/, '左展开布局在册');
  assert.match(css, /\.ddedit-grid\.focus-right/, '右展开布局在册');
  assert.match(css, /\.ddedit-grid\.focus-left \.ddedit-right/, '左展开时右栏收起');
  assert.match(css, /\.ddedit-grid\.focus-right \.ddedit-right \{ grid-column: 3/, '右展开时右栏显式占第 3 列（display:none 不占位）');
  assert.match(css, /\.ddedit-grid\.focus-right \.ddedit-mid \{ grid-column: 2/, '右展开时中栏留在第 2 列');
  assert.match(css, /\.ddedit-rel-row \.tiny\.faint/, '只有因由行换行——score/链接 chip 不再被撑满整行');
  assert.match(css, /\.dc-acts \[hidden\] \{ display: none/, '未运行的停止按钮必须真隐藏');
  assert.match(css, /\.ddedit-left table \{ min-width:/, '窄栏表格横向滚动，不把中文挤成单字行');
  const src = readFileSync(new URL('../src/screens/designdoc-edit.js', import.meta.url), 'utf8');
  assert.match(src, /grid\.className = 'ddedit-grid ' \+ focusClass/, '展开只切 class，不重绘中栏 DOM');
  assert.match(src, /openDocChat\(\{[\s\S]*?mount: mid/, '中栏复用对话管线');
  assert.match(src, /contextFind\(/, '相关性走服务端 context 索引');
  const api = readFileSync(new URL('../src/core/api.js', import.meta.url), 'utf8');
  assert.match(api, /contextFind: \(q, limit/, 'api 面有 contextFind');
});
