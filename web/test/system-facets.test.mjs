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
  assert.match(pageMenu(data,'sales'),/target="_blank" rel="noopener noreferrer"/);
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
    const item = {...data.systems.base,pages:[{...page,fio_embed:flag}]};
    renderFacet(el,{params:{scope:'sales',system:'base',page:'code'}, systemFacets:{...data,systems:{base:item}}});
    assert.equal(el.innerHTML.includes('<iframe'),flag===true);
    if(flag===true)assert.match(el.innerHTML,/sandbox="allow-forms allow-scripts"/);
    assert.match(el.innerHTML,/target="_blank"/);
  }
});
