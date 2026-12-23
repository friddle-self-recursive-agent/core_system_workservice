import { test } from 'node:test';
import assert from 'node:assert/strict';
import { consoleDom } from './helpers/console-dom.mjs';
import { render } from '../src/screens/misc.js';

const flush = () => new Promise(resolve => setImmediate(resolve));
function reader(t, replies) {
  const { app } = consoleDom(t);
  const controller = new AbortController();
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const calls = [];
  const api = { async designDoc(repo, path, signal) {
    calls.push({repo, path, signal});
    const status = replies.shift() ?? 503;
    return status === 200 ? {ok:true, data:{repo, path, sha:'abc', content:'# Example\n\nRecovered text'}} : {ok:false, status};
  }};
  const ctx = { api, route:'designdoc', params:{repo:'sample', path:'docs/ui.md'}, signal:controller.signal };
  render(app, ctx);
  return { app, controller, calls };
}

test('retry temporary gateway and transport failures until the original document is visible', async t => {
  const { app, calls, controller } = reader(t, [503, 0, 502, 200]);
  for (const ms of [1000, 2500, 5000]) {
    await flush();
    assert.match(app.textContent, /正在自动重试/);
    t.mock.timers.tick(ms);
  }
  await flush();
  assert.equal(calls.length, 4);
  assert.ok(calls.every(x => x.repo === 'sample' && x.path === 'docs/ui.md' && x.signal === controller.signal));
  assert.match(app.querySelector('[data-dd-body]').textContent, /Recovered text/);
  assert.ok(!app.querySelector('[data-dd-retry-body]'));
});

test('a manual retry replaces the scheduled read, and leaving cancels the next one', async t => {
  const { app, controller, calls } = reader(t, [504, 503, 503]);
  await flush();
  app.querySelector('[data-dd-retry-body]').click();
  await flush();
  t.mock.timers.tick(1000);
  await flush();
  assert.equal(calls.length, 3);
  controller.abort();
  t.mock.timers.tick(30000);
  assert.equal(calls.length, 3);
});

test('stop retrying a prolonged outage and keep a manual retry', async t => {
  const { app, calls } = reader(t, []);
  for (let i=0; i<12; ++i) {
    await flush();
    t.mock.timers.tick(30000);
  }
  assert.equal(calls.length, 9);
  assert.match(app.textContent, /正文暂不可读/);
  assert.ok(app.querySelector('[data-dd-retry-body]'));
});

for (const status of [401, 403, 404]) {
  test('no automatic retry for HTTP ' + status, async t => {
    const { app, calls } = reader(t, [status]);
    await flush();
    t.mock.timers.tick(30000);
    assert.equal(calls.length, 1);
    assert.match(app.textContent, /正文暂不可读/);
  });
}
