import assert from 'node:assert/strict';
import { test } from 'node:test';
import { Window } from 'happy-dom';
import { mountQuickSettings } from '../src/screens/quick-settings.js';
import { providerHealthHtml } from '../src/screens/provider-health.js';
import { configuredModels, profileList } from '../src/screens/model-discovery.js';

test('automatic discovery is scoped, ignores stale responses and waits for explicit Save', async () => {
  const win = new Window();
  try {
    const host = win.document.body;
    const requests = [], writes = [];
    const api = {
      listObjects: async () => ({ ok: true, data: { objects: ['one','two'].map(name => ({ name, scope:'global' })) } }),
      object: async (kind, scope, name) => ({ ok:true, data: { content:
        'kind: Provider\nspec:\n  kind: llm\n  config:\n    defaultModel: old-' + name + '\n    models: [a,b]\n',
      resourceVersion: 7 } }),
      providerHealth: (scope,name,body) => new Promise(resolve => requests.push({ scope, name, body, resolve })),
      apply: async body => { writes.push(body);return {ok:true,data:{rv:8}}; },
    };
    const flush = () => new Promise(resolve => setImmediate(resolve));
    await mountQuickSettings(host,{api},'models',true);
    assert.equal(requests.length,1);
    assert.deepEqual(requests[0].body,{action:'models',revision:7});
    const picker=host.querySelector('[data-quick-object]');
    picker.value='1';
    picker.dispatchEvent(new win.Event('change'));
    await flush();
    const respond=(i,name) => requests[i].resolve({ok:true,data:{revision:7,modelOptions:{profile:'codex',discovery:{reason:'catalogue-ready',models:[name]}}}});
    respond(1,'new-model');
    await flush();
    respond(0,'stale');
    await flush();
    const list=host.querySelector('[data-model-pick]');
    assert.equal(list.options[1].value,'new-model');
    assert.equal(host.querySelector('[data-quick-value]').value,'old-two');
    assert.doesNotMatch(host.innerHTML,/stale/);
    list.value='new-model';
    list.dispatchEvent(new win.Event('change'));
    assert.equal(writes.length,0);
    assert.equal(host.querySelector('[data-quick-save]').disabled,false);
    host.querySelector('form').dispatchEvent(new win.Event('submit'));
    await flush();
    assert.equal(writes.length,1);
    assert.equal(writes[0].name,'two');
    assert.match(writes[0].content,/new-model/);
    await mountQuickSettings(host,{api},'models',false);
    assert.equal(requests.length,2);
  } finally { await win.happyDOM.close(); }
});

test('catalogue labels and quota failures remain separate from health', () => {
  assert.deepEqual(configuredModels({ defaultModel:'a',models:{low:'b',standard:'a'},modelTiers:{high:'c'} }),['a','b','c']);
  const html=providerHealthHtml({canManage:true,modelOptions:{profile:'glm',state:'available',configured:['<script>'],discovery:{reason:'quota-exhausted'}}});
  assert.match(html,/额度已耗尽/);
  assert.match(html,/未检测/);
  assert.doesNotMatch(html,/<script>/);
  const profiles = profileList([{id:'dsh',title:'DSH',builtin:true,installed:true},{id:'magpie',title:'Magpie',installed:false}]);
  assert.match(profiles,/model-bootstrap magpie/);
  assert.doesNotMatch(profiles,/model-bootstrap dsh/);
});
