import test from 'node:test';
import assert from 'node:assert/strict';
import { groupedSystems, pageMenu, renderFacet, workbenches } from '../src/screens/system-facets.js';

const page = {name:'code',ref:'https://example.org/src'};
const data = {scopes:[{name:'sales', system:'base'}], systems:{
  base:{scopes:['sales','dev'],system_group:'ops',pages:[page]},
  extra:{scopes:['dev'],system_group:'ops',pages:[{name:'bad',ref:'javascript:alert(0)'}]},
}};
test('defaults keep the menu even with one system, one page or a host', () => {
  assert.equal(workbenches([],data)[0].single,undefined);
  assert.equal(pageMenu(data,'sales'),null);
  assert.match(groupedSystems(data,'sales'),/target="_blank" rel="noopener noreferrer"/);
  const grouped=groupedSystems(data,'dev');
  assert.equal(grouped.match(/<details/g).length,1);
  assert.doesNotMatch(grouped,/javascript:/);
  assert.doesNotMatch(groupedSystems(data,'sales'),/extra/);
});
test('only explicit, unambiguous single-page designation bypasses the menu', () => {
  const one={...data,scopes:[{name:'sales',systemPage:'base/code'}]};
  assert.equal(workbenches([],one)[0].single.url,page.ref);
  const systems = {base:{...data.systems.base,pages:[page,page]}};
  assert.equal(workbenches([],{...one,systems})[0].single,undefined);
});
test('deep links do not override fio_embed and embedded pages have a sandbox and fallback', () => {
  const el={};
  for (const flag of [undefined,'false','true',false,true]) {
    const item = {...data.systems.base,pages:[{...page,scope:"sales",fio_embed:flag}]};
    renderFacet(el,{params:{scope:'sales',system:'base',page:'code'}, systemFacets:{...data,systems:{base:item}}});
    assert.equal(el.innerHTML.includes('<iframe'),flag===true);
    if(flag===true)assert.match(el.innerHTML,/sandbox="allow-forms allow-scripts"/);
    assert.match(el.innerHTML,/target="_blank"/);
  }
});

test('Welcome and business share only pages explicitly embedded in both scopes', () => {
  const pages = [
    {...page, name:'shared', scopes:['core','bussinses'], fio_embed:true},
    {...page, name:'no scope', fio_embed:true},
    {...page, name:'business only', scope:'bussinses', fio_embed:true},
    {...page, name:'external', scope:'core'},
    {...page, name:'not a bool', scope:'core', fio_embed:'true'},
  ];
  const data = {scopes:[{name:'core'}, {name:'bussinses'}],
    systems:{base:{scopes:['core','bussinses'], pages}}};
  const tree = [{level:'sys',items:[['home','Welcome'],['tasks','Tasks']]}];
  const [core, business] = workbenches(tree, data);
  assert.equal(core.items[1].label, '系统页面');
  assert.deepEqual(core.items[1].items.map(p=>p[1]), ['shared']);
  assert.deepEqual(business.items[1].items.map(p=>p[1]), ['shared','business only']);
  assert.equal(tree[0].items.length, 2);
  for (const name of ['no scope','business only','external','not a bool']) {
    const el={};
    renderFacet(el, {systemFacets:data, params:{scope:'core',system:'base',page:name}});
    assert.doesNotMatch(el.innerHTML, /<iframe/);
  }
  pages.length=0;
  assert.equal(workbenches(tree, data)[0].items[1].items.length, 0);
});

test('KOL observation uses only its own matching embedded page and handles empty data', async () => {
  const {Window} = await import('happy-dom');
  const win = new Window();
  try {
    const el=win.document.createElement('main');
    const system='sybran-kol-contract';
    const name='KOL 合同观测';
    const systemFacets={scopes:[{name:'core'},{name:'bussinses'}],systems:{
      [system]:{scopes:['core','bussinses'],pages:[{...page,name,adapter:system,fio_embed:true,scopes:['bussinses']}]},
    }};
    let calls=0;
    const api={async request(path){
      calls++;
      assert.equal(path,'v1/system-pages/sybran-kol-contract/observation');
      return {ok:true,data:{at:'2026-12-18T00:00:00Z',status:{
        completed:{all:2,days30:1,days7:0}, pending_kol_sign:{all:2,days30:0,days7:0},
      }}};
    }};
    await renderFacet(el,{api,systemFacets,params:{scope:'core',system,page:name}});
    assert.equal(calls,0);
    await renderFacet(el,{api,systemFacets,params:{scope:'bussinses',system,page:name}});
    assert.equal(calls,1);
    const metrics=()=>[...el.querySelectorAll('dd')].map(d=>d.textContent);
    assert.deepEqual(metrics(),['4','2','2','50%']);
    el.querySelector('[data-period=days30]').click();
    assert.deepEqual(metrics(),['1','0','1','100%']);
    el.querySelector('[data-period=days7]').click();
    assert.deepEqual(metrics(),['0','0','0','—']);
    assert.match(el.textContent,/没有新建合同/);
    assert.equal(calls,1);
    api.request=async()=>({ok:false,status:403});
    await el.querySelector('[data-refresh]').onclick();
    assert.match(el.textContent,/没有 KOL 合同观测权限/);
    assert.equal(el.querySelector('dd'),null);
  } finally { await win.happyDOM.close(); }
});
