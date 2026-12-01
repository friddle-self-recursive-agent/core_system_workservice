/* issue188-obj-brief.test.mjs —— #188 对象工作台 YAML 上方简介机械回归：
 * 简介区位于 YAML 上方、rv 缓存键、诚实降级（seed 词形标注来源）、Apply 末步失效钩子接线。 */
import { test } from 'node:test';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import assert from 'node:assert/strict';

import { objEditScreenHtml, objSessionModelOf } from '../src/screens/objects.js';
import { summaryCacheKey, seedBriefOf, briefStateHtml, isYamlBriefEligible, invalidateBrief } from '../src/screens/objsum.js';

const read = (p) => readFileSync(fileURLToPath(new URL('../src/' + p, import.meta.url)), 'utf8');
const ref = { kind: 'Workflow', scope: 'global', name: 'demo', rv: 3 };
const gate = { editable: true, word: '可编辑', reason: '' };
const base = '# 人话注释一行\nkind: Workflow\nspec:\n  title: demo\n';
const rows = [{ kind: 'assistant', seq: 1, text: 'x\n```yaml\n' + base + '\n```' }];

test('#188 缓存键含 rv：rv 不变同键命中，rv 变即失配', () => {
  assert.equal(summaryCacheKey(ref.kind, ref.scope, ref.name, ref.rv), summaryCacheKey('Workflow', 'global', 'demo', 3));
  assert.notEqual(summaryCacheKey(ref.kind, ref.scope, ref.name, ref.rv), summaryCacheKey(ref.kind, ref.scope, ref.name, 4));
});

test('#188 诚实降级：LLM 缺席=seed 词形带「来自声明注释」标注，不冒充生成结果', () => {
  const seed = seedBriefOf(base);
  assert.equal(seed, '人话注释一行', 'seed 取自声明头部注释');
  const html = briefStateHtml({ brief: seed, from: 'seed' });
  assert.match(html, /来自声明注释/, '来源标注在场');
  assert.match(html, /data-brief-state="seed"/, 'seed 状态词形（不冒充 llm）');
  assert.match(briefStateHtml({ brief: '', from: 'llm' }), /data-brief-state="empty"/, '无词可垫=诚实空态');
});

test('#188 简介区插位于 YAML 上方 + Apply 末步失效钩子接线', () => {
  const html = objEditScreenHtml(ref, base, gate, objSessionModelOf(rows, base, 0), '', briefStateHtml({ pending: true }));
  const brief = html.indexOf('obj-brief');
  const yaml = html.indexOf('doc-render-wrap');
  assert.ok(brief > -1 && yaml > -1 && brief < yaml, '简介区在 YAML 展示之前');
  const src = read('screens/objects.js');
  assert.match(src, /invalidateBrief\(ref\.kind/, 'Apply 成功后清简介缓存（末步失效）');
  assert.match(src, /hydrateBrief\(el, ref, content\)/, '渲染后异步回填接线');
  assert.match(src, /bindBriefRetry\(el, ref, content\)/, '失败重试接线');
  assert.ok(isYamlBriefEligible(ref.kind, ref.name, base), 'YAML 对象简介资格');
  invalidateBrief(ref.kind, ref.scope, ref.name); // 冒烟：清键不抛
});
