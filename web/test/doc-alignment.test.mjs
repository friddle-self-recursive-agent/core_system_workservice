import test from 'node:test';
import assert from 'node:assert/strict';
import { resultHTML } from '../src/screens/doc-alignment.js';
import { builtinRef, changesOf, pickFact, reviewAlignment, reviewIntent, applyAlignment } from '../src/screens/doc-alignment-actions.js';

function preview() {
  return {
    writable:true, system:'shop', repo:'design', digest:'abc', findings:[],
    policy:{ref:builtinRef,revision:5,spec:{docValidate:{
      rules:['boundary','consistency','complete'],
      types:[{type:'Goal',title:'目标',file:'goal.md',checks:['检查目标']},{type:'Desc',title:'功能',file:'design.md'}],
    }}},
    documents:[
      {path:'systems/shop/docs/goal.md',type:'Goal',content:'old text',next:'---\ndocType: Goal\n---\nnew text\n',baseSha:'version'},
      {path:'systems/shop/docs/design.md',type:'Desc',content:'',next:'# 功能\n',baseSha:''},
    ],
  };
}
function context(fn) { return {api:{request:fn}}; }
const ok = data => ({ok:true,data});

test('preview keeps unsafe content escaped and disables writes for read-only, draft and stopped policies', () => {
  const p = preview();
  p.findings.push({path:'goal.md',message:'<img onerror=x>'});
  assert.match(resultHTML(p),/新增 1.*更新 1/);
  assert.match(resultHTML(p),/&lt;img/);
  assert.match(resultHTML(p),/data-align="apply"/);
  p.writable=false;
  assert.doesNotMatch(resultHTML(p),/data-align="apply"/);
  p.writable=true;
  p.documents[1].draft=true;
  assert.doesNotMatch(resultHTML(p),/data-align="(ai|apply)"/);
  p.policy.spec.enabled=false;
  assert.match(resultHTML(p),/已停用/);
});

test('all checks precede writes and a changed policy after preflight prevents every write', async () => {
  const p = preview();
  for (const stale of [true,false]) {
    const calls=[],saved=[];
    const ctx = context(async (path,opts) => {
      if (path.includes('alignment?')) {
        assert.match(path,/system=shop&repo=design&digest=abc/);
        calls.push('verify');
        return ok({digest:stale?'changed':'abc'});
      }
      assert.equal(path,'v1/design-docs/apply-batch');
      const req = opts.body;
      assert.equal(req.reasonRef,builtinRef+'@5');
      assert.equal(req.repo,'design');
      assert.deepEqual(req.files.map(x=>x.path),p.documents.map(d=>d.path));
      assert.equal(req.decision,req.dryRun?undefined:'allow');
      calls.push(req.dryRun?'check':'write');
      return ok({review:'verified',results:req.dryRun?[]:req.files.map(f=>({path:f.path,sha:'saved'}))});
    });
    const run = applyAlignment(ctx,p,path=>saved.push(path));
    if (stale) await assert.rejects(run,/重新检查/); else await run;
    assert.deepEqual(calls,stale?['check','verify']:['check','verify','write']);
    assert.equal(saved.length,stale?0:2);
  }
});

test('semantic review uses the effective rules, isolates blocked paths and only previews exact patches', async () => {
  const p = preview();
  p.documents.push({path:'other.md',blocked:true,next:'unrelated'});
  assert.doesNotMatch(reviewIntent(p),/移除历史记录/);
  assert.match(reviewIntent(p),/检查目标/);
  p.policy.spec.docValidate.instructions='按退款编号核对流水。\n核查重试。';
  assert.match(reviewIntent(p),/按退款编号核对流水。\n核查重试。/);
  const edit = {path:p.documents[0].path, find:'new text', replace:'business goal'};
  const ctx = context(async (path,options) => {
    if (path.includes('alignment?')) return ok({digest:p.digest});
    if (path==='v1/chat/sessions') return ok({sessionId:'sid'});
    if (path.endsWith('document-revisions')) {
      assert.equal(options.body.related.length,1);
      assert.equal(options.body.content,p.documents[0].next);
      assert.doesNotMatch(JSON.stringify(options.body),/unrelated/);
      return ok({seq:4});
    }
    assert.equal(path,'v1/chat/sessions/sid');
    const text='补充目标\n```doc-edits\n'+JSON.stringify({edits:[edit]})+'\n```';
    return ok({events:[{type:'assistant/message',data:{content:[{type:'text',text}]}}]});
  });
  const reviewed=await reviewAlignment(ctx,p);
  assert.equal(changesOf(reviewed).length,2);
  assert.match(reviewed.documents[0].next,/business goal/);
  assert.match(p.documents[0].next,/new text/);
  assert.equal(reviewed.review,'补充目标');
  edit.find='docType: Goal';
  await assert.rejects(reviewAlignment(ctx,p),/文档头/);
  edit.path='other.md';
  await assert.rejects(reviewAlignment(ctx,p),/未选中/);
});


test('typing a value previews all conflicting sources, rejects ambiguous lines and preserves whitespace', () => {
  const p = preview();
  p.documents.push({path:'ui.md',content:'extra',next:'extra\n'});
  const choices = p.documents.map((d,i) => {
    const value = i===1 ? '<30秒>' : '60秒';
    const line = '请求超时：'+value;
    d.next += '  '+line+'  \r\n';
    return {value, path:d.path, line};
  });
  p.findings.push({path:'goal.md',message:'conflict',choices});
  const html=resultHTML(p);
  assert.doesNotMatch(html,/data-pick=|<30秒>/);
  assert.equal(html.match(/data-fact=/g).length,1);
  const result = pickFact(p,0,'45秒');
  assert.equal(result.findings.length,0);
  for (const d of result.documents) assert.match(d.next,/  请求超时：45秒  \r\n$/);
  assert.match(p.documents[0].next,/60秒/);
  p.documents[0].next+='```\n请求超时：60秒\n```\n';
  assert.throws(()=>pickFact(p,0,'45秒'),/唯一定位/);
  p.writable=false;
  assert.doesNotMatch(resultHTML(p),/data-fact/);
});
