/* issue186-session-panel.test.mjs —— #186 会话编辑面板重排机械回归：
 * 单 tab 折叠（tab 条 chrome 不再出现）/ 输入全宽 / 发送=primary、停止=ghost danger 同排 /
 * 草稿计数带形态（0 条不占位，不出裸数字）/ 无变更 dock 收敛细条（disabled 通栏 Apply 退役）。 */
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
  assert.match(src, /class="inp w-100" data-objs-text/, '修改意图 textarea 全宽（inp w-100）');
  assert.match(m[0], /btn-primary sm" data-objs-send/, '发送=primary 同权重');
  assert.match(m[0], /btn-ghost btn-danger sm" data-objs-stop/, '停止=ghost danger 同排');
  assert.doesNotMatch(m[0], /data-objs-send[^>]*btn-chip/, '发送不再是裸 chip');
});

test('#186 草稿计数带形态；0 草稿整行不渲染（裸 0 退役）', () => {
  const withDraft = objEditScreenHtml(ref, base, gate, objSessionModelOf(rows, base, 0), '');
  assert.match(withDraft, /data-objs-draft-n>1 条草稿</, '计数=「N 条草稿」带单位形态');
  const noDraft = objEditScreenHtml(ref, base, gate, objSessionModelOf([], base), '');
  assert.doesNotMatch(noDraft, /data-objs-draft-n/, '0 条不出计数节点');
  assert.doesNotMatch(noDraft, /data-objs-apply>/, '无变更不渲染 Apply 主按钮');
  assert.match(noDraft, /data-objs-apply-empty/, '无变更=dock 收敛为提示细条');
  assert.match(noDraft, /无变更——编辑后 Apply/, '提示形态在场');
});

test('对象详情只展示编辑入口，独立编辑页才显示对话输入', () => {
  const ref = { kind: 'ChatMode', scope: 'global', name: 'example' };
  const edit = { editable: true };
  const detail = objEditScreenHtml(ref, '', edit, null, '', '', '', 'chat-design', true);
  assert.match(detail, /data-obj-chat-edit=.*ChatMode.*global.*example/, '编辑主钮=chat 对话编辑（staged 投递）；');
  assert.doesNotMatch(detail, /表单编辑|data-object-edit-form/, '独立表单编辑页已删（R-UX-18 再裁决：编辑统一会话内）');
  assert.doesNotMatch(detail, /data-objs-text|data-objs-send/);
  const editing = objEditScreenHtml(ref, '', edit);
  assert.match(editing, /data-objs-text/);
  assert.match(editing, /data-objs-session/);
  assert.doesNotMatch(editing, /data-object-edit/);
});

test('existing workflow revisions stay on the scoped object and include the selected draft', async () => {
  const { wireChatEditEntry } = await import('../src/screens/settings-scheme-view.js');
  const { objectRevisionPrompt } = await import('../src/screens/objects.js');
  const workflow = {kind:'Workflow', scope:'sandbox', name:'recover'};
  const prev = globalThis.location;
  try {
    globalThis.location = {hash:''};
    let click;
    wireChatEditEntry({contains:()=>true,addEventListener:(_type,fn)=>{click=fn;}});
    click({target:{closest:()=>({getAttribute:()=>JSON.stringify(workflow)})}});
    assert.equal(location.hash, '#/obj/Workflow/sandbox/recover/edit');
  } finally {
    if (prev === undefined) delete globalThis.location; else globalThis.location=prev;
  }
  const state = {cur:'original', rows:[{kind:'user',text:'try again'}]};
  assert.match(objectRevisionPrompt(workflow,state,'retry'), /original/);
  state.saved='saved draft';
  const prompt = objectRevisionPrompt(workflow,state,'retry');
  assert.match(prompt, /saved draft/);
  assert.doesNotMatch(prompt,/original/);
});

test('object chat previews a full JSON declaration but ignores ordinary JSON and fragments', async () => {
  const { extractYamlBlock } = await import('../src/screens/doc-chat.js');
  const doc = JSON.stringify({apiVersion:'core/v1',kind:'Workflow',metadata:{name:'recover'}});
  for (const format of ['yaml','json']) assert.equal(extractYamlBlock('```'+format+'\n'+doc+'\n```'), doc);
  assert.equal(extractYamlBlock('```json\n{"kind":"Workflow"}\n```'), '');
});
