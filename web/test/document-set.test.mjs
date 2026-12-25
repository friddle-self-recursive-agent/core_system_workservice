import test from 'node:test';
import assert from 'node:assert/strict';
import { patchDocuments, applyDocumentSet } from '../src/screens/document-set.js';

const baseline = [{path:'design.md',content:'首版\n重复\n重复\n'}, {path:'goal.md',content:''}];
const block = edits => '建议\n```doc-edits\n' + JSON.stringify({edits}) + '\n```';
const first = {path:'design.md', find:'首版', replace:'新版 $&'};
test('collection edits preserve formatting, reject ambiguous targets and never mutate the baseline', () => {
  const next = patchDocuments(baseline, block([first,{path:'goal.md',find:'',replace:'新目标'}]));
  assert.equal(next.get('design.md'), '新版 $&\n重复\n重复\n');
  assert.equal(next.get('goal.md'), '新目标');
  for (const edit of [{find:'重复'}, {find:'未知'}, {find:''}, {path:'other.md'}]) {
    assert.throws(() => patchDocuments(baseline,block([first,{...first,...edit}])));
  }
  assert.equal(baseline[0].content, '首版\n重复\n重复\n');
  assert.equal(patchDocuments(baseline,'普通回复'), null);
});
test('one immutable review and allow per batch, no retry after partial commit', async () => {
  for (const fail of ['review','partial','']) {
    const files = ['a.md','b.md','c.md'].map(path => ({path,baseSha:'base-'+path,next:'new'}));
    const calls=[], saved=[];
    const api = {request:async (url,{body}) => {
      assert.equal(url, 'v1/design-docs/apply-batch');
      assert.equal(body.dryRun,calls.length===0);
      assert.equal(body.files.length,3);
      assert.equal(body.files[0].content,'new');
      calls.push(body);
      if (body.dryRun) {
        files[0].next = 'later edit';
        assert.equal(body.decision,undefined);
        return fail==='review'?{ok:false,error:'conflict'}:{ok:true,data:{review:'v1'}};
      }
      assert.equal(body.review,'v1');
      assert.equal(body.decision,'allow');
      const results = body.files.map(f=>({path:f.path,sha:'saved'}));
      return fail ? {ok:false,error:'conflict',data:{results:results.slice(0,1)}} : {ok:true,data:{results,review:'v1'}};
    }};
    const run = applyDocumentSet({api},'docs',files,'session', path => saved.push(path));
    if (fail) await assert.rejects(run,/conflict/); else await run;
    assert.deepEqual(saved,fail==='review'?[]:fail?['a.md']:['a.md','b.md','c.md']);
    assert.equal(calls.length,fail==='review'?1:2);
  }
});

import { relatedDocuments, mergeRelatedCandidates } from '../src/screens/document-scope.js';
import { savedDocumentDiff, documentProposalHtml } from '../src/screens/document-set.js';

test('linked names tolerate missing letters, deduplicate, and exclude self, unsafe paths and different repositories', () => {
  const link = (path,repo='demo',label='Inventory') => ({
    textContent:label, getAttribute:()=> '#/designdoc/'+repo+'/'+encodeURIComponent(path),
  });
  const links = [link('one.md'),link('two.md','demo','Inventory↗'),link('two.md','demo','Inventory↗'),link('three.md','other'),link('../secret.md')];
  assert.deepEqual(relatedDocuments(links,'demo','one.md','update inventry boundaries'),[{path:'two.md', label:'Inventory'}]);
  assert.deepEqual(relatedDocuments(links,'demo','one.md','update intro'),[]);
});

test('chat shows separate escaped per-file patches, without raw transport syntax', () => {
  const html=documentProposalHtml(block([first,{path:'goal.md',find:'',replace:'<script>bad</script>'}]));
  assert.equal((html.match(/<details>/g)||[]).length,2);
  assert.match(html,/&lt;script&gt;/);
  assert.doesNotMatch(html,/doc-edits|<script>/);
  assert.equal(documentProposalHtml('plain text'),'');
});

test('saved comparison links are read only, repository scoped and require exact matching blob IDs', async () => {
  const a='a'.repeat(40), b='b'.repeat(40);
  const calls=[];
  const ctx={api:{request:async (url,opts)=>{
    assert.equal(opts.method,undefined);
    calls.push(url);
    return {ok:true,data:{sha:url.split('=')[1],content:url.endsWith(a)?'before':'after'}};
  }}};
  const raw=JSON.stringify([['one.md',a,b],['docs/two.md',a,b]]);
  const rows=await savedDocumentDiff(ctx,'demo','one.md',raw);
  assert.equal(calls.length,4);
  assert.ok(calls.every(url=>url.startsWith('v1/design-docs/history/demo/')));
  assert.equal(rows[1].next,'after');
  for(const input of [raw.replace('one.md','other.md'),raw.replace('docs/','../'),raw.replace(a,'abc')])
    await assert.rejects(savedDocumentDiff(ctx,'demo','one.md',input));
  assert.equal(calls.length,4);
  ctx.api.request=async()=>({ok:true,data:{sha:b,content:'wrong blob'}});
  await assert.rejects(savedDocumentDiff(ctx,'demo','one.md',raw));
});

test('dependency closure candidates add referring documents from the impact view', () => {
  const link = (path, repo = 'demo', label = 'Inventory') => ({
    textContent: label, getAttribute: () => '#/designdoc/' + repo + '/' + encodeURIComponent(path),
  });
  const links = [link('two.md')];
  const impact = { documents: [{ path: 'two.md', kind: 'link' }, { path: 'child.md', kind: 'ref' }, { path: '../bad.md' }, { path: '' }, { path: 'one.md' }], objects: [] };
  const got = mergeRelatedCandidates(links, impact, 'demo', 'one.md', 'update inventry');
  assert.deepEqual(got, [{ path: 'two.md', label: 'Inventory' }, { path: 'child.md', label: 'child.md' }]);
  assert.deepEqual(mergeRelatedCandidates(links, null, 'demo', 'one.md', 'update inventry'), [{ path: 'two.md', label: 'Inventory' }]);
});
