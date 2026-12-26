import { test } from 'node:test';
import assert from 'node:assert/strict';
import { Window } from 'happy-dom';
import yaml from 'js-yaml';
import { designCatalogueHtml } from '../src/screens/misc.js';
import { designFilters, designOrigin } from '../src/screens/design-navigation.js';
import { bindCatalogueTree, bindFamily, familyDisclosure } from '../src/screens/design-hierarchy.js';
import { forkInput, referenceTemplate } from '../src/screens/text-fork.js';

test('group filter, hierarchy and reference labels survive direct and filtered navigation',t=>{
  const w=new Window();
  t.after(()=>w.close());
  const host=w.document.body;
  const filters=designFilters({system_group:'east',system:'shop',docType:'ReferenceDoc'});
  const parent={repo:'team',path:'shop.md',title:'Shop <design>'};
  host.innerHTML=designCatalogueHtml({items:[{repo:'team',path:'tip.md',parent,depth:1,referenceOnly:true,
    system_group:'east',docType:'ReferenceDoc'}],groupCounts:{east:3,west:2},docTypeCounts:{ReferenceDoc:1}},filters);
  assert.equal(host.querySelector('[data-dd-axis=system_group] strong').textContent,'east');
  const other=host.querySelector('[data-value=west]').getAttribute('href');
  assert.match(other,/system_group=west/);
  assert.doesNotMatch(other,/system=shop/);
  const child=host.querySelector('[data-dd-level="1"]');
  assert.match(child.textContent,/参考资料/);
  assert.equal(child.querySelector('.small a').textContent,'Shop <design>');
  assert.match(child.querySelector('.small a').getAttribute('href'),/shop.md.*system_group=east/);
  assert.equal(designOrigin({...filters,from:'catalog'}).system_group,'east');
});

test('hierarchy loads once on expand, with direct links to both levels',async t=>{
  const w=new Window();
  t.after(()=>w.close());
  const host=w.document.body;
  host.innerHTML=familyDisclosure();
  const calls=[];
  const api={request:async path=>{
    calls.push(path);
    return {ok:true,data:{parent:{title:'Feature',repo:'team',path:'main.md'},
      children:[{title:'Guide',repo:'team',path:'doc/guide.md',docType:'ReferenceDoc'}]}};
  }};
  bindFamily(host,{api},'team','doc/tips.md',{system_group:'east'});
  const details=host.querySelector('details');
  assert.equal(calls.length,0);
  details.open=true;
  details.dispatchEvent(new w.Event('toggle'));
  await new Promise(resolve=>setImmediate(resolve));
  assert.equal(calls.length,1);
  assert.match(calls[0],/familyOf=DesignDoc%2Fteam%2Fdoc%2Ftips.md/);
  assert.deepEqual([...host.querySelectorAll('a')].map(el=> el.textContent),['Feature','Guide']);
  assert.match(host.querySelectorAll('a')[1].getAttribute('href'),/doc%2Fguide.md.*system_group=east/);
});

test('new references have editable ownership and parent, keeping regular Fork independent',()=>{
  const source={kind:'DesignDoc',ref:'DesignDoc/team/feature.md',system_group:'products',reference:true};
  const template=referenceTemplate(source);
  const declaration=yaml.load(template.split('---')[1]);
  assert.equal(declaration.docType,'ReferenceDoc');
  assert.equal(declaration.parentRef,source.ref);
  assert.equal(declaration.system_group,'products');
  const separate=referenceTemplate({system:'shop'});
  assert.doesNotMatch(separate,/parentRef|system_group/);
  assert.equal(yaml.load(separate.split('---')[1]).system,'shop');
  assert.equal(forkInput({...source,reference:false},'team/other.md','# Independent').content,'# Independent');
});

test('catalogue opens each branch, restores expansion and keeps filtered matches accessible', t => {
  const w = new Window();
  t.after(() => w.close());
  const root = {repo:'sample',path:'root.md',title:'Goal'};
  const mid = {repo:'sample',path:'review.md',title:'Review',parent:root,depth:1};
  const leaf = {repo:'sample',path:'checks.md',title:'Checks',parent:mid,depth:2};
  const host = w.document.body;
  const draw = (filters,items = [root,mid,leaf]) => {
    host.innerHTML = designCatalogueHtml({items},filters);
    bindCatalogueTree(host,filters);
  };
  draw({system:'app'});
  const branches = () => [...host.querySelectorAll('[data-dd-branch]')];
  assert.deepEqual(branches().map(d=>d.open),[false,false]);
  assert.match(branches()[0].querySelector('summary a').href,/root.md/);
  host.querySelector('[data-dd-toggle-all]').click();
  assert.deepEqual(branches().map(d=>d.open),[true,true]);
  draw({system:'app'});
  assert.deepEqual(branches().map(d=>d.open),[true,true]);
  host.querySelector('[data-dd-toggle-all]').click();
  assert.deepEqual(branches().map(d=>d.open),[false,false]);
  draw({q:'review'});
  assert.deepEqual(branches().map(d=>d.open),[true,true]);
  draw({q:'checks'},[leaf]);
  assert.equal(branches().length,0);
  assert.equal(host.querySelector('.workspace-row-title').textContent,'Checks');
});

test('new reference/aux document types use their own docType header', () => {
  const skill = referenceTemplate({system:'shop', docType:'SkillDoc'});
  assert.equal(yaml.load(skill.split('---')[1]).docType, 'SkillDoc');
  assert.equal(yaml.load(referenceTemplate({docType:'EnvironmentDoc'}).split('---')[1]).docType, 'EnvironmentDoc');
  assert.equal(yaml.load(referenceTemplate({docType:'NotesDoc'}).split('---')[1]).docType, 'NotesDoc');
  assert.equal(yaml.load(referenceTemplate({docType:'DevDetailsDoc'}).split('---')[1]).docType, 'DevDetailsDoc');
});
