import test from 'node:test';
import assert from 'node:assert/strict';
import { Window } from 'happy-dom';
import { snapshotQueryOf } from '../src/core/page-data.js';
import { render as activity, resourceRows } from '../src/screens/system-resources.js';
import { render as approvals } from '../src/screens/approvals.js';
import { workflowReceipts } from '../src/screens/approval-record.js';

const obj = 'Workflow/demo/publish';
const decision = {eventId:'granted', type:'ApprovalGranted', involved:obj, run:9,
  source:'human', note:'核对变更后放行', ts:'2026-01-04T10:00:00Z'};
const draft = name => ({kind:'DocReview',scope:'demo',name,summary:'修改 '+name,fieldManager:'agent:editor'});
const success = data => ({ok:true,data});
const tick = () => new Promise(resolve => setTimeout(resolve,10));

function setup(t, path, drafts = []) {
  const win = new Window({url:'https://example.test/#/'+path});
  for (const [key,value] of Object.entries({window:win,document:win.document,location:win.location,CSS:win.CSS})) {
    const before = globalThis[key];
    globalThis[key] = value;
    t.after(() => { if (before === undefined) delete globalThis[key]; else globalThis[key] = before; });
  }
  const controller = new AbortController();
  t.after(() => { controller.abort(); win.close(); });
  const requests = [], navigations = [];
  const ctx = {
    route:path.split('/')[0], params:{dimension:'approvals'}, signal:controller.signal, go:p => navigations.push(p),
    store: {drafts:()=>drafts, runs:()=>[], proposals:()=>[], events:()=>[], inbox:()=>null},
    api: {
      draft:async (_,name)=>success({content:'title: '+name}),
      object:async ()=>({ok:false,status:404}),
      approvals:async (_,params) => {
        requests.push(params);
        return success({approvals:[{obj:'Agent/demo/reader',approvalId:'a1',decision:'rejected',judgedBy:'reviewer',
          reasonRef:'console:reject · 批注：调整 <script>scope</script>',ts:'2026-01-03T08:00:00Z'}]});
      },
      events:async (_,params) => success({events:params.type === decision.type ? [decision] : []}),
    },
  };
  const el = win.document.body;
  return {el,ctx,requests,navigations,one:selector=>el.querySelector(selector)};
}

test('审批事件和审批中心加载同一待办数据，其他活动维度维持精简投影', () => {
  const query = snapshotQueryOf('approvals');
  assert.equal(snapshotQueryOf('activity',{dimension:'approvals'}),query);
  assert.notEqual(snapshotQueryOf('activity',{dimension:'events'}),query);
});

for (const path of ['activity/approvals','approvals']) {
  test(path+' 选中待审、展开历史均不导航，不重复读历史', async t => {
    const {el,ctx,one,navigations,requests} = setup(t,path,[draft('first'),draft('second')]);
    await (path.startsWith('activity') ? activity : approvals)(el,ctx);
    assert.equal(one('[role=tab][aria-selected=true]').dataset.apTab,'permission');
    assert.equal(el.querySelectorAll('[data-ap-sel]').length,2);
    const list = one('[data-ap-list]');
    list.scrollTop = 12;
    one('[data-ap-sel$="second"]').click();
    await tick();
    assert.equal(one('[data-ap-list]').scrollTop,12);
    assert.match(one('[data-ap-read]').textContent,/修改 second/);
    assert.equal(one('[data-ap-read] a.h-title'),null);
    assert.equal(requests.length,0);
    one('[data-ap-tab=ledger]').click();
    await tick();
    assert.equal(requests.length,1);
    const rows = el.querySelectorAll('[data-ap-detail]');
    assert.equal(rows.length,2);
    assert.match(rows[0].querySelector('summary').textContent,/已批准.*publish #9/);
    assert.equal(rows[0].querySelector('summary a'),null);
    rows[0].querySelector('summary').click();
    assert.match(rows[0].textContent,/核对变更后放行/);
    assert.equal(rows[0].querySelector('a').getAttribute('href'),'#/wf/publish/r/9');
    assert.equal(rows[0].querySelector('button'),null);
    rows[1].querySelector('summary').click();
    assert.equal(rows[1].querySelector('script'),null);
    assert.equal(rows[1].querySelector('.ap-reason').textContent,'审批说明 调整 <script>scope</script>');
    assert.equal(one('[data-ap-detail]'),rows[0]);
    one('[data-ap-dec=rejected]').click();
    assert.equal(el.querySelectorAll('[data-ap-detail]').length,1);
    assert.equal(requests.length,1);
    assert.deepEqual(navigations,[]);
    assert.equal(location.hash,'#/'+path);
  });
}

test('旧的系统筛选链接进入已决记录，读取时保留系统与搜索词', async t => {
  const {el,ctx,requests,one} = setup(t,'activity/approvals?system=demo&q=reader&decision=rejected',[draft('one')]);
  await activity(el,ctx);
  await tick();
  assert.equal(one('[role=tab][aria-selected=true]').dataset.apTab,'ledger');
  assert.deepEqual(requests,[{system:'demo',q:'reader'}]);
  assert.equal(one('[data-ap-dec=rejected]').getAttribute('aria-pressed'),'true');
  assert.equal(one('[name=q]').value,'reader');
});

test('同运行同对象同结果去重，不推断无运行号、其他对象或待审批事件的结果', () => {
  const events = [decision,decision,{...decision,eventId:'a',type:'ApprovalNeeded'},
    {...decision,eventId:'b',run:0},{...decision,eventId:'c',involved:'Task/demo/publish'},
    {...decision,eventId:'d',type:'ApprovalRejected'}];
  assert.deepEqual(workflowReceipts([],events).map(x=>x.eventId),['granted','d']);
  assert.deepEqual(workflowReceipts([{approvalId:'run:9',obj,decision:'granted'}],events).map(x=>x.eventId),['d']);
  assert.equal(workflowReceipts([{approvalId:'run:9',obj:'Workflow/other/publish',decision:'granted'}],events).length,2);
});

test('系统内的审批记录标题也只展开详情，链接单独展示', t => {
  const {el,one} = setup(t,'activity/approvals');
  el.innerHTML = resourceRows('approvals',[{obj,decision:'granted',reasonRef:'核对配置'}]);
  assert.ok(one('details > summary'));
  assert.equal(one('summary a'),null);
  assert.match(one('.ap-record-body').textContent,/核对配置.*查看原对象/);
});

test('工作流的审批正文用一个文字框展示，风险依据默认折叠，确认时仍可查看', async t => {
  const {el,ctx,one} = setup(t,'activity/approvals');
  const text = '申请人 report #12\n事项 检查周报\nAgent reader · 所属统计系统\n目标 报表系统 · 权限 read';
  ctx.store.runs = () => [{workflow:'report',run:12,status:'suspended',phase:'AwaitingApproval',
    approvalReview:{workflow:'demo/report',run:12,action:'读取周报',target:'周报',text,complete:true,risk:'读取敏感内容'}}];
  await activity(el,ctx);
  await tick();
  assert.equal(el.querySelectorAll('[data-ap-read] [data-approval-review]').length,1);
  assert.equal(one('[data-approval-review]').textContent,text);
  assert.equal(one('.ap-evidence').open,false);
  assert.match(one('.ap-evidence').textContent,/读取敏感内容/);
  assert.ok(one('[data-ap-grant]'));
});

test('权限申请使用服务端已填好的模板，普通文本不能插入 HTML', async t => {
  const {el,ctx,one} = setup(t,'approvals');
  const reviewText = '申请人 writer 要读取文档 <img src=x>';
  ctx.store.objects = () => [{kind:'AgentAuthReq',scope:'team',name:'reader',reviewText,status:'pending'}];
  approvals(el,ctx);
  assert.equal(one('[data-approval-review]').textContent,reviewText);
  assert.equal(one('[data-approval-review] img'),null);
  assert.equal(el.querySelectorAll('[data-approval-review]').length,1);
});

test('已处理的事件按需取同一运行说明，错误运行号不能覆盖原记录', async t => {
  const {el,ctx,one} = setup(t,'approvals');
  let reads = 0;
  ctx.api.approvalText = async run => { reads++; return success({workflow:'publish',run:run+1,text:'另一条运行'}); };
  approvals(el,ctx);
  await tick();
  const record = one('[data-ap-detail]');
  assert.equal(reads,0);
  record.open = true;
  record.dispatchEvent(new window.Event('toggle'));
  await tick();
  assert.equal(reads,1);
  assert.doesNotMatch(record.textContent,/另一条运行/);
  assert.equal(record.querySelector('[data-ap-grant]'),null);
});
