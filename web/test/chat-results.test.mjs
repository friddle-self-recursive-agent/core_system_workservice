import { test } from 'node:test';
import assert from 'node:assert/strict';
import { Window } from 'happy-dom';
import { mapTranscript } from '../src/screens/chat-nodes.js';
import { renderTranscriptBody } from '../src/screens/chat-views.js';
import { freshDocument, prepareRun } from '../src/screens/chat-results.js';

const text = text => [{ type: 'text', text }];
const render = nodes => renderTranscriptBody(nodes, { flat: true });

test('only completed, newly received structured drafts auto-preview', () => {
  const doc = { title: '<img> 文档', content: '# 验收' };
  const events = [
    { type: 'user/message', seq: 1, data: { source: { kind: 'user' }, content: text('讨论确认修改') } },
    { type: 'tool/call', seq: 2, data: { name: 'switch_chat_mode', channel: 'intent' } },
    { type: 'tool/result', seq: 3, data: { name: 'switch_chat_mode', channel: 'intent', from: 'talk', modeDecision: { mode: 'doc-edit' } } },
    { type: 'assistant/message', seq: 4, data: { content: text('已整理'), documentPreview: doc } },
    { type: 'turn/end', seq: 5, data: { reason: 'completed' } },
  ];
  const nodes = mapTranscript(events);
  assert.deepEqual(nodes.map(n => n.kind), ['user', 'intent', 'assistant', 'turntail']);
  assert.deepEqual(freshDocument(nodes, 1), doc);
  assert.equal(freshDocument(nodes, null), undefined);
  assert.deepEqual(freshDocument(nodes, 4), doc, 'the reply and its completion can arrive in separate polls');
  assert.equal(freshDocument(nodes, 5), undefined);
  assert.equal(freshDocument(nodes.slice(0, -1), 1), undefined);
  assert.equal(freshDocument([...nodes.slice(0, -1), { kind: 'turntail', reason: 'error' }], 1), undefined);
  const html = render(nodes);
  assert.match(html, /文档编辑/);
  assert.match(html, /data-cc-preview-document="4"/);
  assert.doesNotMatch(html, /<img>|switch_chat_mode/);
  events[3].data = { content: text('确认修改，run #42，present_document') };
  assert.doesNotMatch(render(mapTranscript(events)), /data-cc-preview-document|查看运行/);
});

test('only a real run ID and workflow pair produces a run link', () => {
  for (const type of ['assistant/task', 'assistant/workflow', 'assistant/message']) {
    const html = run => render(mapTranscript([{ type, seq: 1, data: { content: text('已提交'), run, workflow: 'validate-build' } }]));
    assert.match(html(53), /href="#\/wf\/validate-build\/r\/53"/);
    for (const run of [0, -1, undefined, '#53']) assert.doesNotMatch(html(run), /查看运行/);
  }
});

test('a proposed command is editable, preserves existing input and never sends', async t => {
  const win = new Window();
  t.after(() => win.happyDOM.close());
  const root = win.document.body;
  root.innerHTML = '<textarea data-cc-text>保留这句</textarea><div data-cc-note></div>';
  const field = root.querySelector('textarea');
  let changed = 0;
  field.oninput = () => changed++;
  prepareRun(root, 'build');
  assert.equal(field.value, '保留这句');
  assert.equal(changed, 0);
  field.value = '';
  prepareRun(root, 'build');
  assert.equal(field.value, '执行工作流 build');
  assert.equal(changed, 1);
});
