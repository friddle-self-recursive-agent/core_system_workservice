/* issue187-obj-workbench.test.mjs —— #187 对象工作台布局重排机械回归：
 * 标准 session 右栏（doc 左 / 会话右 doc-layout 双栏不回退）+ ContextPack 超长背景折叠 +
 * ref 点击=对象摘要卡（先看「这是啥」，卡内动作才跳转）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { objEditScreenHtml, objSessionModelOf, refSummaryCardHtml } from '../src/screens/objects.js';
import { rowsHtmlOf } from '../src/screens/doc-chat.js';

const read = (p) => readFileSync(fileURLToPath(new URL('../src/' + p, import.meta.url)), 'utf8');
const ref = { kind: 'Workflow', scope: 'global', name: 'demo', rv: 3 };
const gate = { editable: true, word: '可编辑', reason: '' };
const base = 'kind: Workflow\nspec:\n  title: demo\n';
const rows = [{ kind: 'assistant', seq: 1, text: '改\n```yaml\n' + base + '\n```' }];

test('#187 左文档/右会话双栏结构保持（标准 session 右栏不回退）', () => {
  const html = objEditScreenHtml(ref, base, gate, objSessionModelOf(rows, base, 0), '');
  assert.match(html, /class="doc-layout"/);
  assert.match(html, /class="doc-main"/, '左=文档成品');
  assert.match(html, /class="doc-collab"/, '右=标准 session');
  assert.match(html, /data-objs-transcript/, '会话气泡区在场');
  assert.match(html, /data-objs-text/, '修改意图 composer 在场');
});

test('#187 ContextPack 超长背景折叠：>600 字行只留摘要词形+details 全文', () => {
  const pack = '【系统装配背景·ContextPack rev=1】' + '背景条目。'.repeat(200);
  const html = rowsHtmlOf([{ kind: 'assistant', seq: 1, text: pack }]);
  assert.match(html, /背景长文（点开看全文）/, '折叠摘要词形在场');
  assert.match(html, /<details class="chat-fold dc-fold">/, 'details 折叠结构在场');
  assert.match(html, /【系统装配背景·ContextPack rev=1】/, '预览以摘要开头（trunc 截断在场）');
  assert.ok(!/背景条目。{120}/.test(html.replace(/<\/details>[\s\S]*$/, '')), 'details 之前正文不整段倾倒');
  const short = rowsHtmlOf([{ kind: 'assistant', seq: 1, text: '短回答' }]);
  assert.doesNotMatch(short, /背景长文/, '短回答不折叠');
});

test('#187 ref 点击=对象摘要卡：kind/scope/rv 徽标+成品头部，动作按钮才跳转', () => {
  const card = refSummaryCardHtml(ref, base);
  assert.match(card, /data-obj-summary-card/);
  assert.match(card, /demo/, '对象名在场');
  assert.match(card, /kind: Workflow/, '成品头部行在场');
  assert.match(card, /global/, 'scope 徽标在场');
  const empty = refSummaryCardHtml(ref, '');
  assert.match(empty, /成品尚未装载/, '未装载=诚实空态不编造');
  const src = read('screens/objects.js');
  assert.match(src, /bindRefSummaryModal/, '摘要卡绑定在场');
  assert.match(src, /data-obj-summary-go/, '跳转动作收进卡内按钮');
});
