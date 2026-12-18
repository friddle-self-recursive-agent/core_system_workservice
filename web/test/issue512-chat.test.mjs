import { test } from 'node:test';
import assert from 'node:assert/strict';
import { resolveDraftLink } from '../src/screens/approval-detail.js';
import { coreFaces } from '../src/core/core-faces.js';

test('interactive messages opt into asynchronous acceptance without changing synchronous clients', async t => {
  const paths = [];
  t.mock.method(globalThis, 'fetch', async (path) => {
    paths.push(path);
    return new Response(JSON.stringify({ accepted: true, requestId: 's:5' }), {status:202});
  });
  const f = coreFaces();
  const r = await f.sendInteractive('a/b','hi');
  assert.equal(r.status,202);
  assert.equal(r.data.requestId,'s:5');
  await f.send('a/b','hi');
  assert.deepEqual(paths,['/v1/chat/sessions/a%2Fb/messages?async=1','/v1/chat/sessions/a%2Fb/messages']);
});

test('a missing snapshot needs a matching live scoped draft, not a stale or foreign draft', async () => {
  const key = 'draft|Task|private|task-1';
  let result = { ok:true,data:{ kind:'Task',scope:'private',name:'task-1',content:'ok' } };
  const ctx = {store:{},api:{draft:async (kind,name,scope) => {
    assert.deepEqual([kind,name,scope],['Task','task-1','private']);
    return result;
  }}};
  assert.equal((await resolveDraftLink(ctx,key)).item.key,key);
  result.data.scope='other';
  assert.deepEqual(await resolveDraftLink(ctx,key),{});
  result = {ok:false,status:404};
  assert.deepEqual(await resolveDraftLink(ctx,key),{gone:true});
  result = {ok:false,status:503};
  assert.deepEqual(await resolveDraftLink(ctx,key),{unavailable:true});
});
