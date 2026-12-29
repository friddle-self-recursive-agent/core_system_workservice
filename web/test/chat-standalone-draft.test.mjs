import { consoleDom, shownToast } from './helpers/console-dom.mjs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mapTranscript } from '../src/screens/chat-nodes.js';
import { CHAT } from '../src/screens/chat-state.js';
import { mergeTranscriptRead } from '../src/screens/chat-stream.js';
import { maybeAutoLand, finalizeTarget } from '../src/screens/chat-target.js';

test('a completed standalone turn stages one bound draft', async (t) => {
  const previousChat = { ...CHAT };
  const { window, app } = consoleDom(t);
  t.after(() => Object.assign(CHAT, previousChat));
  window.__CC = { chatFaces: { sessions() {}, bindSessionTarget: async () => ({ status: 200 }) } };

  const saved = [];
  const target = { kind: 'Proposal', scope: 'global', name: 'bound-draft' };
  const draftBar = {};
  const root = { querySelector: () => draftBar };
  Object.assign(CHAT, {
    sessionId: 'core-session', target, readOnly: false, landing: false, artifact: null, state: null,
    destinationTurn: { afterSeq: 0, text: '整理这份需求' },
    ctx: { api: { saveDraft: async (draft) => { saved.push(draft); return { ok: true }; } } },
  });
  const events = [
    { type: 'turn/start', seq: 1, time: 1000, data: { turn: 1 } },
    { type: 'user/message', seq: 2, time: 1000, data: { source: { kind: 'user' }, content: [{ type: 'text', text: '整理这份需求' }] } },
    { type: 'assistant/message', seq: 3, time: 2000, data: { content: [{ type: 'text', text: '项目说明和验收要求' }] } },
  ];
  CHAT.lastNodes = mapTranscript(events);
  maybeAutoLand(root);
  assert.equal(saved.length, 0, 'a partial response must never stage a draft');
  CHAT.lastNodes = mapTranscript([...events, { type: 'turn/end', seq: 4, time: 2200, data: { turn: 1, reason: 'completed' } }]);
  maybeAutoLand(root);
  assert.equal(saved.length, 0, 'completion only stages a preview');
  assert.match(draftBar.innerHTML, /data-cc-target-confirm="4"/);
  await finalizeTarget(root, 3);
  assert.equal(saved.length, 0, 'stale confirmation');
  await Promise.all([finalizeTarget(root, 4), finalizeTarget(root, 4)]);
  assert.equal(saved.length, 1);
  assert.equal(saved[0].name, 'bound-draft');
  assert.match(saved[0].content, /项目说明和验收要求/);
  assert.equal(CHAT.artifact?.name, 'bound-draft');
  maybeAutoLand(root);
  assert.equal(saved.length, 1, 'repeat transcript polls must not stage twice');
  const notice = await shownToast(app);
  assert.equal(notice?.getAttribute('role'), 'status');
});

test('core transcript cursor appends only the suffix and handles reset and older services', () => {
  const initial = mergeTranscriptRead('chat', null, { transcriptSince: 0, sessionSeq: 1, events: [{ seq: 1 }] });
  const delta = mergeTranscriptRead('chat', initial.cache, { transcriptSince: 1, sessionSeq: 2, events: [{ seq: 2 }] });
  assert.deepEqual(delta.incoming, [{ seq: 2 }]);
  assert.deepEqual(delta.events, [{ seq: 1 }, { seq: 2 }]);
  const reset = mergeTranscriptRead('chat', delta.cache, { transcriptSince: 0, sessionSeq: 1, events: [{ seq: 1 }] });
  assert.deepEqual(reset.events, [{ seq: 1 }]);
  assert.equal(mergeTranscriptRead('chat', null, { events: [{ seq: 1 }] }).cache, null);
});

test('reopening a chat lists its own saved drafts and reads a single scoped body on demand', async t => {
  const { paintTarget } = await import('../src/screens/chat-target.js');
  const { openSavedChatDrafts, savedChatDrafts } = await import('../src/screens/chat-saved.js');
  const { modalShown } = await import('./helpers/console-dom.mjs');
  const { app } = consoleDom(t);
  const previous = { ...CHAT };
  t.after(() => Object.assign(CHAT, previous));
  const one = {kind:'Task', scope:'global', name:'one', fieldManager:'console:chat', reasonRef:'chat:abc'};
  const rows = [one, {...one, name:'two'}, {...one, name:'foreign', reasonRef:'chat:abc-2'},
    {...one, name:'formal', fieldManager:'console:doc-chat'}, {...one, name:'stale', stale:true}];
  const reads = [];
  const api = { draft: async (kind, name, scope) => {
    reads.push([kind, name, scope]);
    return {ok:true, data:{...one, name, reasonRef:name==='two'?'chat:other':'chat:abc', content:'<em>' + name + '</em>'}};
  } };
  Object.assign(CHAT, {ctx:{store:{ drafts:()=>rows },api},sessionId:'abc',lastNodes:[],artifact:null,target:null,destinationTurn:null});
  app.innerHTML = '<div data-cc-target-bar></div>';
  paintTarget(app);
  assert.match(app.querySelector('[data-cc-session-drafts]').textContent, /2/);
  assert.deepEqual(savedChatDrafts().map(d=>d.name), ['one','two']);
  assert.equal(reads.length,0);
  openSavedChatDrafts();
  await modalShown(app.querySelector('.modal'));
  const pre = app.querySelector('pre');
  assert.equal(pre.textContent,'<em>one</em>');
  assert.equal(pre.querySelector('em'), null);
  const select = app.querySelector('select');
  select.selectedIndex = 1;
  select.dispatchEvent(new Event('change'));
  await new Promise(resolve=>setImmediate(resolve));
  assert.doesNotMatch(pre.textContent,/two/);
  assert.deepEqual(reads,[['Task','one','global'],['Task','two','global']]);
  app.querySelector('[data-cc-modal-x]').click();
  CHAT.sessionId='unrelated';
  paintTarget(app);
  assert.equal(app.querySelector('[data-cc-session-drafts]'),null);
});
