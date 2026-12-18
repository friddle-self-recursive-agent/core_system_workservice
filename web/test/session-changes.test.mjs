import { test } from 'node:test';
import assert from 'node:assert/strict';
import { watchTranscript } from '../src/core/session-changes.js';

test('revision hints trigger cursor reads only for missing events and recover from gaps', () => {
  let seq = 10, reads = 0, source, closed = 0;
  class Source {
    constructor(path) { source = this; this.path = path; }
    close() { closed++; }
  }
  const w = watchTranscript('a/b', () => seq, () => reads++, Source);
  assert.equal(source.path, '/v1/chat/sessions/a%2Fb/changes');
  assert.ok(w.needsPoll());
  source.onmessage({data: '10'});
  assert.equal(w.needsPoll(), false);
  source.onmessage({data: 'bogus'});
  assert.equal(reads, 0);
  source.onmessage({data: '14'});
  assert.equal(reads, 1);
  assert.ok(w.needsPoll());
  seq = 14;
  assert.equal(w.needsPoll(), false);
  source.onerror();
  assert.ok(w.needsPoll());
  source.onmessage({data: '12'});
  assert.equal(reads, 2);
  w.close(); w.close();
  source.onmessage({data: '18'});
  assert.equal(reads, 2);
  assert.equal(closed, 1);
});
test('missing or blocked EventSource leaves the poller in control', () => {
  assert.equal(watchTranscript('a', null, null, null), null);
  assert.equal(watchTranscript('a', null, null, class {constructor(){throw Error();}}), null);
});
