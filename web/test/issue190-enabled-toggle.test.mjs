/* issue190-enabled-toggle.test.mjs —— #190 enabled 物理开关机械回归：
 * spec.enabled 识别/翻转草稿（其余声明逐字保留）/ 开关按钮在场 / 无直改通路（走草稿栈+Apply）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { enabledToggleModelOf, draftWithEnabledToggled, objEditScreenHtml, objSessionModelOf } from '../src/screens/objects.js';

const read = (p) => readFileSync(fileURLToPath(new URL('../src/' + p, import.meta.url)), 'utf8');
const ref = { kind: 'Workflow', scope: 'global', name: 'demo', rv: 1 };
const gate = { editable: true, word: '可编辑', reason: '' };
const base = 'kind: Workflow\nspec:\n  enabled: false # 声明模具\n  steps:\n    - name: a\n  enabled2: x\n';

test('#190 spec.enabled 识别与翻转（嵌套同名键不误伤）', () => {
  const m = enabledToggleModelOf(base);
  assert.equal(m.has, true);
  assert.equal(m.value, false, '出厂默认关');
  const draft = draftWithEnabledToggled(base);
  assert.match(draft, /enabled: true/, '顶层 enabled 翻转为开');
  assert.match(draft, /enabled2: x/, '同名前缀键不动');
  assert.match(draft, /- name: a/, '其余声明逐字保留');
  assert.match(draft, /# 声明模具/, '行尾注释保留');
  assert.equal(draftWithEnabledToggled('kind: Goal\nspec:\n  title: x\n'), '', '无 enabled=无翻转草稿');
  assert.equal(enabledToggleModelOf('kind: Goal\nspec:\n  enabled: maybe\n').has, false, '非布尔不识别');
});

test('#190 工作台头行出开关；点按走草稿栈（无直改通路）', () => {
  const html = objEditScreenHtml(ref, base, gate, objSessionModelOf([], base), '');
  assert.match(html, /data-objs-enabled="false"/, '开关按钮在场（现值=关）');
  assert.match(html, /Enabled/, '开关词形在场');
  const src = read('screens/objects.js');
  assert.match(src, /draftWithEnabledToggled\(st\.cur/, '点按=翻转草稿进草稿栈');
  assert.match(src, /st\.drafts = \[draft\]; st\.active = 0;/, '经既有 Apply 通路生效');
  const ro = objEditScreenHtml(ref, base, { editable: false, word: '已归档', reason: '' }, objSessionModelOf([], base), '');
  assert.doesNotMatch(ro, /data-objs-enabled/, '只读对象不出开关');
});
