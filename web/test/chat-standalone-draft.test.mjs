import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mapTranscript } from '../src/screens/chat-nodes.js';
import { CHAT } from '../src/screens/chat-state.js';
import { mergeTranscriptRead } from '../src/screens/chat-stream.js';
import { maybeAutoLand } from '../src/screens/chat-target.js';

test('a completed standalone turn stages one bound draft', async (t) => {
  const previousChat = { ...CHAT };
  const previousWindow = globalThis.window;
  const previousDocument = globalThis.document;
  const timeout = globalThis.setTimeout;
  t.after(() => {
    Object.assign(CHAT, previousChat);
    globalThis.window = previousWindow;
    globalThis.document = previousDocument;
    globalThis.setTimeout = timeout;
  });

  globalThis.window = {
    __CC: { chatFaces: { sessions() {}, bindSessionTarget: async () => ({ status: 200 }) } },
  };
  globalThis.document = {
    querySelector: () => ({ appendChild() {} }),
    createElement: () => ({ classList: { add() {} }, remove() {} }),
  };
  globalThis.setTimeout = (...args) => timeout(...args).unref();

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
  await new Promise((resolve) => setImmediate(resolve));
  assert.equal(saved.length, 1);
  assert.equal(saved[0].name, 'bound-draft');
  assert.match(saved[0].content, /项目说明和验收要求/);
  assert.equal(CHAT.artifact?.name, 'bound-draft');
  maybeAutoLand(root);
  assert.equal(saved.length, 1, 'repeat transcript polls must not stage twice');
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
