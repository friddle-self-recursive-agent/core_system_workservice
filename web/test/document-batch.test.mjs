import test from 'node:test';
import assert from 'node:assert/strict';
import { approvalGroupsOf, draftKey } from '../src/screens/approvals-model.js';
import { batchBarHtml, ledgerJudgementOf, ledgerDetailFields, ledgerWordOf } from '../src/screens/approvals.js';
import { batchConfirmation, reviewedDraftFiles } from '../src/screens/document-batch.js';

function item(name, changes={}) {
  const draft={kind:'DesignDoc',scope:'example',name,fieldManager:'console:editor',
    reasonRef:'changeset/uuid',updatedAt:'revision',...changes};
  return {kind:'draft',key:draftKey(draft),draft};
}
test('group only explicit non-stale drafts from the same repository and origin',()=>{
  const a=item('a.md'), b=item('b.md');
  const groups=approvalGroupsOf([a,b,item('c.md',{stale:true}),item('d.md',{scope:'other'}),
    item('e.md',{fieldManager:'other'}),item('f.md',{reasonRef:'changeset/another'}),item('g.md',{reasonRef:''})]);
  assert.deepEqual(groups.map(g=>g.items),[[a,b]]);
  const html=batchBarHtml(groups);
  assert.equal((html.match(/data-ap-doc-group/g)||[]).length,1);
  assert.match(html,/2 份文档/);
  assert.doesNotMatch(html,/c\.md|d\.md/);
});
test('review exact drafts including newly created files, refusing draft and HEAD drift',async()=>{
  const drafts=[item('a.md'),item('b.md')].map(it=>it.draft);
  const api={
    designDraft:async(repo,path)=>({ok:true,data:{...drafts.find(d=>d.name===path),repo,path,baseSha:path==='a.md'?'a1':'',content:'<script>new</script>'}}),
    designDoc:async(repo,path)=>path==='b.md'?{status:404}:{ok:true,data:{repo,path,sha:'a1',content:'old'}},
  };
  const changes=await reviewedDraftFiles({api},drafts);
  const modal=batchConfirmation('example',changes);
  assert.equal(modal.confirmText,'允许本批全部文件');
  assert.match(modal.body,/下一批需要重新确认/);
  assert.match(modal.body,/a\.md/);
  assert.match(modal.body,/b\.md/);
  assert.doesNotMatch(modal.body,/<script>/);
  await assert.rejects(reviewedDraftFiles({api},[{...drafts[0],updatedAt:'old'}]),/版本/);
  api.designDoc=async(repo,path)=>({ok:true,data:{repo,path,sha:'a2',content:'other'}});
  await assert.rejects(reviewedDraftFiles({api},drafts),/版本/);
});
test('one approval receipt exposes all files and no permanent grant',()=>{
  const row={obj:'DesignDocBatch/example/123',decision:'granted',reasonRef:JSON.stringify({files:['a.md','b.md']})};
  assert.equal(ledgerWordOf(row),'文档审批');
  assert.equal(ledgerJudgementOf(row).result,'允许本批全部文件');
  assert.deepEqual(ledgerDetailFields(row).filter(([k])=>k==='文件').map(r=>r[1]),['a.md','b.md']);
});
