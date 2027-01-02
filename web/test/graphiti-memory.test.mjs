import test from 'node:test';
import assert from 'node:assert/strict';
import { consoleDom } from './helpers/console-dom.mjs';
import { mountMemorySettings } from '../src/screens/session-policy.js';

const memory = {enabled:true,writeback:true,historyTurns:6,maxChars:5000,maxLessons:5,ttlMinutes:10080,
  sources:['history','CtxCache','session_writeback']};
const graph = {...memory,mode:'full',maxDocs:12,minRelevance:35,injectRules:true,injectConcepts:true,
  sources:[...memory.sources,'Graphiti']};

test('Graphiti uses its own template and preserves the existing defaults',async t=>{
  const {app,window}=consoleDom(t);
  const calls=[];
  const api={
    request:async()=>({ok:true,data:{defaults:{MemoryScheme:memory,MemorySchemeGraphiti:graph}}}),
    object:async (...key)=>{calls.push(key.slice(0,3));return {ok:false,status:404};},
  };
  await mountMemorySettings(app,{api},true);
  assert.equal(app.querySelector('[name=Graphiti]'),null);
  const select=app.querySelector('[name=schemeName]');
  select.value='graphiti';
  select.dispatchEvent(new window.Event('change'));
  await new Promise(resolve=>setImmediate(resolve));
  assert.deepEqual(calls.at(-1),['MemoryScheme','global','graphiti']);
  assert.match(app.textContent,/MemoryScheme\/global\/graphiti/);
  const form=app.querySelector('form');
  assert.ok(form.elements.Graphiti.checked);
  assert.ok(form.elements.fullMode.checked);
  assert.equal(form.elements.maxDocs.value,'12');
  assert.equal(form.elements.minRelevance.value,'35');
  assert.equal(form.elements.lessonsInChat.checked,false);
  form.elements.CtxCache.checked=false;
  form.elements.CtxCache.dispatchEvent(new window.Event('input',{bubbles:true}));
  assert.equal(form.elements.Graphiti.validity.customError,true);
});
