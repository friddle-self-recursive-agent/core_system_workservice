import {test} from 'node:test';
import assert from 'node:assert/strict';
import {Window} from 'happy-dom';
import {designDocActionsHtml} from '../src/screens/misc.js';
import {bindPDFExport, pdfName} from '../src/screens/design-pdf.js';
import {createApi} from '../src/core/api.js';

test('export includes the document version and receives PDF bytes, not JSON',async t=>{
 const req=t.mock.method(globalThis,'fetch',async()=>new Response('%PDF-example',{headers:{'Content-Type':'application/pdf'}}));
 const pdf=await createApi('/console').designDocPDF('example','docs/file.md','v1');
 assert.equal(req.mock.calls[0].arguments[0],'/console/v1/design-docs/example/docs%2Ffile.md?format=pdf&sha=v1');
 assert.equal(await pdf.data.text(),'%PDF-example');
 req.mock.mockImplementation(async()=>new Response('{}',{headers:{'Content-Type':'application/json'}}));
 assert.equal((await createApi().designDocPDF('example','docs/file.md','v1')).ok,false);
 assert.equal(pdfName('docs/测试:01.md'),'测试-01.pdf');
});

test('PDF export remains available for read-only documents and handles version conflicts',async()=>{
 const win=new Window();
 try {
  const root=win.document.body;
  root.innerHTML=designDocActionsHtml({repo:'example',path:'a.md',readOnly:true});
  const button=root.querySelector('[data-dd-export-pdf]');
  let calls=0;
  bindPDFExport(root,{api:{designDocPDF:async()=>{calls++;return {ok:false,status:409}}}},'example','a.md','old');
  button.click();
  button.click();
  assert.equal(button.disabled,true);
  await new Promise(resolve=>setImmediate(resolve));
  assert.equal(calls,1);
  assert.equal(button.disabled,false);
  assert.match(root.querySelector('[data-dd-export-status]').textContent,/刷新/);
 } finally {win.close()}
});

test('reader keeps navigation separate and moves contextual links to More without bypassing read-only controls',t=>{
 const win=new Window();
 t.after(()=>win.close());
 const root=win.document.body;
 const file={repo:'sample',path:'systems/shop/docs/goal.md'};
 root.innerHTML=designDocActionsHtml(file);
 const menu=root.querySelector('#doc-actions');
 assert.ok(menu.hidden);
 assert.deepEqual([...root.querySelectorAll('.kit-actions > .btn')].map(b=>b.textContent),['修改文档','查看历史','导出 PDF']);
 assert.deepEqual([...menu.querySelectorAll('.dropdown-item')].map(b=>b.textContent),['新增下级资料','Fork 副本','文档对齐修复','功能巡检','设为参考','停用文档','删除文档']);
 assert.ok([...menu.querySelectorAll('.dropdown-header')].length >= 3, '菜单按功能分组');
 assert.match(menu.querySelector('a[data-dd-new-child], a[href*="docType=ReferenceDoc"]').getAttribute('href'),/docType=ReferenceDoc/);
 assert.match(menu.querySelector('a[href*="document-alignment"]').getAttribute('href'),/system=shop&repo=sample/);
 root.innerHTML=designDocActionsHtml({...file,readOnly:true});
 assert.equal(root.querySelectorAll('.kit-actions > .btn').length,3);
 assert.equal(root.querySelector('[data-dd-chatfix],a[href*="designdoc-inspection"]'),null);
});
