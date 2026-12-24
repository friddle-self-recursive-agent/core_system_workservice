import assert from 'node:assert/strict';
import test from 'node:test';
import { consoleDom } from './helpers/console-dom.mjs';
import { documentRefs, referenceGroupHtml, designRelations, relationGroupsHtml } from '../src/screens/design-relations.js';
import { bindReferencePreviews, referenceTarget } from '../src/screens/reference-preview.js';

const mode = `kind: ChatMode
spec:
  designRef: DesignDoc/cored-builtin/chat-modes/debug.md
  refRules: [DesignDoc/cored-builtin/concepts/rule.md]
  refDocs:
    - DesignDoc/other/concepts/memory.md
    - DesignDoc/cored-builtin/concepts/rule.md
  prompt: "See Provider/global/ignore"
`;

test('selected version supplies typed references, deduplicates addresses and ignores prompt text', t => {
  const { app } = consoleDom(t);
  const model = documentRefs(mode, {}, { object: true });
  assert.equal(model.refs.length, 3);
  app.innerHTML = referenceGroupHtml(model, 'cored-builtin', null, true);
  const links = app.querySelectorAll('a');
  assert.equal(links[1].querySelector('small').textContent, 'refRules · refDocs');
  assert.equal(links[2].getAttribute('href'), '#/designdoc/other/concepts%2Fmemory.md');
  assert.ok(app.querySelector('details').open);
  const old = documentRefs(mode.replace('memory.md','earlier.md'), {}, { object:true });
  assert.match(referenceGroupHtml(old), /earlier\.md/);
  assert.doesNotMatch(referenceGroupHtml(old), /memory\.md/);
});

test('only permitted targets in declared fields produce links, independent of Markdown examples', t => {
  const { app } = consoleDom(t);
  const data = { repo:'demo', documentRefFields:{ refRules:['Rule'], reviewDocs:['DesignDoc'] } };
  const doc = ['---','metadata:', '  reviewDocs: [concepts/readme.md, DesignDoc/demo/concepts/readme.md]',
    'spec:', '  flow:', '    nodes:', '      - refRules: [Rule/global/terms, Provider/global/secret]',
    '---', '# Example', '```yaml', 'refRules: [Rule/global/example]', '```'].join('\n');
  const model = designRelations(doc,data);
  assert.equal(model.refs.length,3);
  app.innerHTML = relationGroupsHtml(model, data, { system:'shop', cursor:'p2' });
  assert.equal(app.querySelectorAll('[data-preview-ref]').length,2);
  assert.match(app.querySelector('a').getAttribute('href'),/designdoc\/demo\/concepts%2Freadme\.md\?system=shop&cursor=p2&from=catalog/);
  assert.match(app.textContent,/引用不符合 Scheme/);
  assert.equal(app.querySelector('[href*="secret"]'),null);
  for (const ref of ['DesignDoc/demo/../readme.md','DesignDoc/demo/%2e%2e/doc.md','https://example.com/x.md','DesignDoc/demo/a.exe','Rule//name']) {
    assert.equal(referenceTarget(ref,'demo'),null);
  }
});

test('load file titles by full address within the current view and retain fallback for unavailable files', async t => {
  const {app} = consoleDom(t);
  const seen = [];
  const model = documentRefs(mode, {}, {object:true});
  app.innerHTML = referenceGroupHtml(model) + referenceGroupHtml(model);
  const ctx = {api:{designDoc: async (repo,path) => {
    seen.push([repo,path]);
    if(repo === 'other') return {ok:false,status:403};
    return {ok:true,data:{content:'# <img src=x> Rule',title: path.startsWith('chat-')?'Debug':''}};
  }}};
  await bindReferencePreviews(app, ctx);
  assert.deepEqual(seen, [['cored-builtin','chat-modes/debug.md'],['cored-builtin','concepts/rule.md'],['other','concepts/memory.md']]);
  assert.equal(app.querySelector('img'),null);
  assert.deepEqual([...app.querySelectorAll('a span')].slice(0,3).map(el=>el.textContent),['Debug','<img src=x> Rule','memory.md']);
  assert.equal(app.querySelector('a').getAttribute('aria-haspopup'),'dialog');
});

test('a pending read for a different version cannot overwrite the selected version', async t => {
  const {app} = consoleDom(t);
  app.innerHTML = referenceGroupHtml({refs:['Doc/global/before']});
  let finish;
  const reading = bindReferencePreviews(app,{api:{object:()=>new Promise(resolve=>{finish=resolve;})}});
  app.innerHTML = referenceGroupHtml({refs:['Doc/global/after']});
  finish({ok:true,data:{title:'Before',content:'Body'}});
  await reading;
  assert.equal(app.querySelector('a span').textContent,'after');
});
