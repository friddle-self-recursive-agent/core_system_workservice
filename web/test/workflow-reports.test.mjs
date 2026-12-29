import test from 'node:test';
import assert from 'node:assert/strict';
import { consoleDom } from './helpers/console-dom.mjs';
import { mountWorkflowReports, reportDay } from '../src/screens/workflow-reports.js';

const flush = () => new Promise(resolve => setImmediate(resolve));
const row = { scope:'global', name:'sample', system:'demo', workflow:'review', run:71,
  summary:'<img src=x onerror=alert(1)>', category:'bug', createdAt:'2025-09-01T06:43:00Z' };
const response = (...items) => ({ ok:true, data:{ view:'workflow', total:items.length,
  items, bugs:items.filter(r => r.category === 'bug').length, groups:{ review:2, inspect:1 } } });
function panel(t) {
  const {app} = consoleDom(t);
  const abort = new AbortController();
  t.after(() => abort.abort());
  return {app, signal:abort.signal};
}

test('run shows defect summaries before secondary reports and safely links documents', async t => {
  const {app,signal} = panel(t);
  let url;
  const request = async path => {
    url = path;
    return response({...row, name:'info', summary:'other', category:'run'}, row);
  };
  await mountWorkflowReports(app, {api:{request},signal}, 71);
  assert.equal(new URLSearchParams(url.split('?')[1]).get('run'), '71');
  assert.equal(app.querySelector('img'), null);
  assert.equal(app.querySelector('a').textContent, row.summary);
  assert.equal(app.querySelector('a').hash, '#/obj/Report/global/sample');
  assert.equal(app.querySelector('details a').textContent, 'other');
  assert.equal(app.querySelector('details').open, false);
});

test('daily filters use local midnights and preserve workflow filter across cursor navigation', async t => {
  const {app,signal} = panel(t);
  const urls = [];
  const request = async path => {
    const q = new URLSearchParams(path.split('?')[1]);
    urls.push(q);
    const result = response({...row, status:'failed'});
    if (!q.has('cursor')) Object.assign(result.data,{hasMore:true,nextCursor:'abc'});
    return result;
  };
  await mountWorkflowReports(app, {api:{request},signal});
  const day = reportDay(app.querySelector('input').value);
  assert.equal(day.from,urls[0].get('from'));
  assert.equal(new Date(day.from).getHours(),0);
  assert.equal(new Date(day.until).getHours(),0);
  assert.equal(app.querySelector('[data-published] a').hash,'#/wf/review/r/71');
  app.querySelector('[data-groups] button:last-child').click();
  await flush();
  app.querySelector('[data-pages] button').click();
  await flush();
  assert.equal(urls.at(-1).get('workflow'),'review');
  assert.equal(urls.at(-1).get('cursor'),'abc');
  app.querySelector('[data-yesterday]').click();
  await flush();
  assert.equal(urls.at(-1).get('until'),day.from);
  assert.equal(urls.at(-1).has('workflow'),false);
  assert.equal(urls.at(-1).has('cursor'),false);
});

test('late, denied, incomplete and legacy responses cannot imply zero results or render unrelated reports', async t => {
  const {app,signal} = panel(t);
  let finish;
  const pending = new Promise(resolve=>{finish=resolve;});
  let req = pending;
  const ctx = {api:{request:()=>req},signal};
  const loading = mountWorkflowReports(app,ctx);
  req = {ok:false,status:403};
  app.querySelector('[data-yesterday]').click();
  await flush();
  finish(response(row));
  await loading;
  assert.match(app.textContent,/无权/);
  for (const r of [response({...row,run:70}), {ok:true,data:{items:[row]}}]) {
    await mountWorkflowReports(app,{api:{request:async()=>r},signal},71);
    assert.match(app.textContent,/暂不可读/);
    assert.doesNotMatch(app.textContent,/暂无可见/);
    assert.equal(app.querySelector('a'),null);
  }
  const partial = response();
  partial.data.partial = true;
  await mountWorkflowReports(app,{api:{request:async()=>partial},signal},71);
  assert.ok(app.querySelector('[role=alert]'));
  assert.doesNotMatch(app.textContent,/暂无可见/);
});

test('a daily snapshot remains visible above bugs without inventing a run link', async t => {
  const {app,signal} = panel(t);
  const daily = {...row, category:'daily', run:0, title:'Report <script>', summary:'## Section\n\nScope',
    stage:'snapshot', outcome:'partial', name:'digest'};
  await mountWorkflowReports(app, {signal,api:{request:async()=>response(row,daily)}});
  const first = app.querySelector('li');
  assert.equal(first.querySelectorAll('a').length,1);
  assert.equal(first.querySelector('a').hash,'#/obj/Report/global/digest');
  assert.equal(first.querySelector('script'),null);
  assert.match(first.textContent,/进度快照/);
  assert.match(first.textContent,/数据未齐/);
  assert.match(first.textContent,/Scope/);
  assert.doesNotMatch(first.textContent,/#0|已完成/);
});
