/* issue186-session-panel.test.mjs —— #186 会话编辑面板重排机械回归：
 * 单 tab 折叠（tab 条 chrome 不再出现）/ 输入全宽 / 发送=primary、停止=ghost danger 同排 /
 * 草稿计数带形态（0 条不占位，不出裸数字）/ 无变更 dock 收敛细条（disabled 通栏 Apply 退役）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { consoleDom } from './helpers/console-dom.mjs';

import { objEditScreenHtml, objChatScreenHtml, objSessionModelOf } from '../src/screens/objects.js';

const ref = { kind: 'Goal', scope: 'global', name: 'demo', rv: 1 };
const gate = { editable: true, word: '可编辑', reason: '' };
const base = 'kind: Goal\nspec:\n  title: old\n';
const rows = [{ kind: 'assistant', seq: 1, text: '改\n```yaml\n' + base.replace('old', 'v1') + '\n```' }];

test('#186 单 tab 折叠：会话编辑面板不再渲染单 tab 条 chrome', () => {
  const m = objSessionModelOf(rows, base, 0);
  const html = objChatScreenHtml(ref, m, 'obj', 'obj/edit');
  assert.doesNotMatch(html, /collab-tabs/, '单一视图不出整条 tab chrome');
  assert.match(html, /data-objs-transcript/);
});

test('#186 输入全宽 + 发送/停止同排等高（primary / ghost danger）', () => {
  const src = objChatScreenHtml(ref, objSessionModelOf([], base), 'obj', 'obj/edit');
  const m = /data-objs-text[\s\S]{0,650}data-objs-stop/.exec(src);
  assert.ok(m, 'composer 区块在场');
  assert.match(src, /class="inp w-100" data-objs-text/, '修改意图 textarea 全宽（inp w-100）');
  assert.match(m[0], /btn-primary sm" data-objs-send/, '发送=primary 同权重');
  assert.match(m[0], /btn-ghost btn-danger sm" data-objs-stop/, '停止=ghost danger 同排');
  assert.doesNotMatch(m[0], /data-objs-send[^>]*btn-chip/, '发送不再是裸 chip');
});

test('#186 草稿计数带形态；0 草稿整行不渲染（裸 0 退役）', () => {
  const withDraft = objChatScreenHtml(ref, objSessionModelOf(rows, base, 0), 'obj', 'obj/edit');
  assert.match(withDraft, /data-objs-draft-n>1 条草稿</, '计数=「N 条草稿」带单位形态');
  const noDraft = objChatScreenHtml(ref, objSessionModelOf([], base), 'obj', 'obj/edit');
  assert.doesNotMatch(noDraft, /data-objs-draft-n/, '0 条不出计数节点');
  assert.doesNotMatch(noDraft, /data-objs-apply>/, '无变更不渲染 Apply 主按钮');
  assert.match(noDraft, /想怎么改这份文档/);
  assert.doesNotMatch(noDraft, /无变更|data-objs-apply-empty/);
});

test('详情与直接编辑不嵌入聊天，独立对话页绑定当前对象', () => {
  const detail = objEditScreenHtml(ref, base, gate, null, '', '', '', 'objlist', true);
  assert.doesNotMatch(detail, /data-obj-chat-edit|data-of-open/);
  assert.match(detail, /data-of-direct href="#\/obj\/Goal\/global\/demo\/edit/);
  assert.doesNotMatch(detail, /data-objs-text|data-objs-send/);
  const editing = objEditScreenHtml(ref, base, gate);
  assert.match(editing, /data-of-editor/);
  assert.match(editing, /data-obj-chat-edit=.*Goal.*global.*demo/);
  assert.doesNotMatch(editing, /data-objs-text|doc-collab/);
  const chat = objChatScreenHtml(ref, objSessionModelOf([], base), 'obj', 'obj/edit');
  assert.match(chat, /data-objs-text/);
  assert.match(chat, /data-objs-session/);
  assert.match(chat, /Goal · global · demo/);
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
    click({preventDefault(){},target:{closest:()=>({getAttribute:()=>JSON.stringify(workflow)})}});
    assert.equal(location.hash, '#/chat_edit?kind=Workflow&scope=sandbox&name=recover');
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

test('每个对象的详情只在页头展示一次编辑，分区编辑页集中提供起草和粘贴', t => {
  const { app } = consoleDom(t);
  for (const kind of ['Goal', 'Scheme', 'Workflow', 'ChatMode', 'Agent']) {
    for (const viewing of [true, false]) {
      app.innerHTML = objEditScreenHtml({ ...ref, kind }, 'kind: ' + kind + '\nspec:\n  enabled: true\n',
        gate, null, '', '', '', 'objlist', viewing);
      const count = selector => app.querySelectorAll(selector).length;
      assert.equal(count('[data-of-direct]'), viewing ? 1 : 0, kind);
      assert.equal(count('[data-obj-chat-edit]'), viewing ? 0 : 1, kind);
      assert.equal(count('[data-of-open]'), viewing ? 0 : 1, kind);
      assert.equal(count('header [data-of-direct],header [data-obj-chat-edit]'), 1, kind);
      assert.equal(count('details.md-raw,details.of-original'), 1, kind);
      assert.equal(count('.object-document-tracking [data-meta-header-slot]'), 1, kind);
      assert.equal(count('[data-object-history]'), 1, kind);
      assert.doesNotMatch(app.innerHTML, /对话编辑|编辑原文|data-agent-edit-rules|data-objs-text|data-scheme-edit/);
    }
  }
});
