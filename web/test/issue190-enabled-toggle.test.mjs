/* issue190-enabled-toggle.test.mjs —— #190 enabled 物理开关机械回归：
 * spec.enabled 识别/翻转草稿（其余声明逐字保留）/ 开关按钮在场 / 无直改通路（走草稿栈+Apply）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { Window } from 'happy-dom';
import { mountFields } from '../src/screens/object-fields.js';

import { enabledToggleModelOf, draftWithEnabledToggled, objEditScreenHtml, objSessionModelOf } from '../src/screens/objects.js';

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

test('#190 在结构中点开关只生成本地修改，确认前不提交', t => {
  const w = new Window();
  t.after(() => w.close());
  const root = w.document.body;
  root.innerHTML = objEditScreenHtml(ref, base, gate, objSessionModelOf([], base));
  let preview;
  const current = mountFields(root.querySelector('[data-of-editor]'), base, '', true, read => { preview = read(); });
  const button = root.querySelector('[data-objs-enabled]');
  assert.equal(button.checked, false);
  button.click();
  assert.equal(preview, undefined);
  assert.equal(current(), draftWithEnabledToggled(base));
  root.querySelector('[data-of-review]').click();
  assert.equal(preview, current());
  root.querySelector('[data-of-reset]').click();
  assert.equal(current(), base);
  mountFields(root.querySelector('[data-of-editor]'), base, '', false);
  assert.equal(root.querySelector('[data-objs-enabled]'), null);
});
