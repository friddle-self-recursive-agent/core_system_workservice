/* issue186-session-panel.test.mjs —— #186 会话编辑面板重排机械回归：
 * 单 tab 折叠（tab 条 chrome 不再出现）/ 输入全宽 / 发送=primary、停止=ghost danger 同排 /
 * 草稿计数带词形（0 条不占位，不出裸数字）/ 无变更 dock 收敛细条（disabled 通栏 Apply 退役）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { objEditScreenHtml, objSessionModelOf } from '../src/screens/objects.js';

const read = (p) => readFileSync(fileURLToPath(new URL('../src/' + p, import.meta.url)), 'utf8');
const ref = { kind: 'Goal', scope: 'global', name: 'demo', rv: 1 };
const gate = { editable: true, word: '可编辑', reason: '' };
const base = 'kind: Goal\nspec:\n  title: old\n';
const rows = [{ kind: 'assistant', seq: 1, text: '改\n```yaml\n' + base.replace('old', 'v1') + '\n```' }];

test('#186 单 tab 折叠：会话编辑面板不再渲染单 tab 条 chrome', () => {
  const m = objSessionModelOf(rows, base, 0);
  const html = objEditScreenHtml(ref, base, gate, m, '');
  assert.doesNotMatch(html, /collab-tabs/, '单一视图不出整条 tab chrome');
  assert.match(html, /data-objs-transcript/);
});

test('#186 输入全宽 + 发送/停止同排等高（primary / ghost danger）', () => {
  const src = read('screens/objects.js');
  const m = /data-objs-text[\s\S]{0,400}data-objs-stop/.exec(src);
  assert.ok(m, 'composer 区块在场');
  assert.match(m[0], /style="width:100%"/, '修改意图 textarea 全宽');
  assert.match(m[0], /btn-primary sm" data-objs-send/, '发送=primary 同权重');
  assert.match(m[0], /btn-ghost btn-danger sm" data-objs-stop/, '停止=ghost danger 同排');
  assert.doesNotMatch(m[0], /data-objs-send[^>]*btn-chip/, '发送不再是裸 chip');
});

test('#186 草稿计数带词形；0 草稿整行不渲染（裸 0 退役）', () => {
  const withDraft = objEditScreenHtml(ref, base, gate, objSessionModelOf(rows, base, 0), '');
  assert.match(withDraft, /data-objs-draft-n>1 条草稿</, '计数=「N 条草稿」带单位词形');
  const noDraft = objEditScreenHtml(ref, base, gate, objSessionModelOf([], base), '');
  assert.doesNotMatch(noDraft, /data-objs-draft-n/, '0 条不出计数节点');
  assert.doesNotMatch(noDraft, /data-objs-apply>/, '无变更不渲染 Apply 主按钮');
  assert.match(noDraft, /data-objs-apply-empty/, '无变更=dock 收敛为提示细条');
  assert.match(noDraft, /无变更——编辑后 Apply/, '提示词形在场');
});
