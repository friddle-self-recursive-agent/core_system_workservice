import test from 'node:test';
import assert from 'node:assert/strict';
import { Window } from 'happy-dom';
import { designLink, bindDesignLinks } from '../src/render/design-links.js';
import { render as inspectDoc } from '../src/screens/design-inspection.js';
import { inboxNoticeHtml } from '../src/screens/approvals.js';
import { inboxDetailRoute } from '../src/core/pending-counts.js';
import { bindHeroComposer, heroComposerHtml } from '../src/screens/home.js';
import { tagListHtml } from '../src/screens/tags.js';

function page(t) {
  const win = new Window();
  t.after(() => win.close());
  return win.document.body;
}

test('文档链接按当前仓库解析，支持子目录、中文、锚点与上级目录', (t) => {
  const el = page(t);
  el.innerHTML = '<a href="../README.md">read</a><a href="操作.md#功能-1">next</a><a href="https://example.org/a.md">external</a>';
  bindDesignLinks(el, 'core_design', 'guide/intro.md');
  assert.deepEqual([...el.querySelectorAll('a')].map(a => a.getAttribute('href')), [
    '#/designdoc/core_design/README.md',
    '#/designdoc/core_design/' + encodeURIComponent('guide/操作.md') + '?section=' + encodeURIComponent('功能-1'),
    'https://example.org/a.md',
  ]);
});

test('仓库链接不会越过仓库根目录或误改已有路由', () => {
  for (const target of ['../README.md', '%2E%2E/README.md', 'x%2Fy.md', '%ZZ.md', '#/tasks', '/x.md', '//example.org/x.md']) {
    assert.equal(designLink(target, 'core_design', 'architecture.md'), '');
  }
});

test('巡检读取路由参数，失败后可重试原路径，成功后可以回文档', async (t) => {
  const el = page(t);
  const calls = [];
  const params = { repo: 'core_design', path: 'nested/doc.md' };
  const api = { request: async path => {
    calls.push(path);
    return calls.length === 1 ? { ok: false, status: 503 } : { ok: true, data: { ...params, summary: { counts: { 异常: 2 } } } };
  }};
  await inspectDoc(el, { route: 'designdoc-inspection', params, api });
  assert.equal(el.querySelector('[data-insp-land]'), null);
  el.querySelector('[data-insp-retry]').click();
  await Promise.resolve();
  assert.deepEqual(calls, Array(2).fill('v1/design-docs/inspection/core_design/nested%2Fdoc.md'));
  assert.match(el.textContent, /异常 2/);
  assert.equal(el.querySelector('a').getAttribute('href'), '#/designdoc/core_design/nested%2Fdoc.md');
});

test('离开巡检页后，异步返回的结果不覆盖新页面', async (t) => {
  const el = page(t);
  const controller = new AbortController();
  const result = inspectDoc(el, { params: { repo: 'r', path: 'test.md' }, signal: controller.signal,
    api: { request: async () => ({ ok: true, data: {} }) } });
  controller.abort();
  await result;
  assert.equal(el.querySelector('[data-insp-land]'), null);
});

test('历史审批通知不会循环跳回列表，也不会产生审批操作', (t) => {
  const el = page(t);
  const item = { class: 'ApprovalNeeded', eventId: 'run/1', link: '#/approvals', digest: '<img src=x>' };
  const inbox = { approvals: { pending: 1 }, items: [item, { class: 'Watchdog', name: 'ignore' }] };
  el.innerHTML = inboxNoticeHtml(inbox, 0);
  assert.equal(el.querySelector('a').getAttribute('href'), '#/approval/run%2F1');
  assert.equal(el.querySelectorAll('li').length, 1);
  assert.equal(el.querySelector('button,img'), null);
  assert.equal(inboxNoticeHtml(inbox, 1), '');
  assert.equal(inboxDetailRoute({ link: '#/prop/test?scope=global' }), 'prop/test?scope=global');
});

test('示例只填入输入框，输入法选词和换行不发送，空白时禁用发送', (t) => {
  const el = page(t);
  const win = el.ownerDocument.defaultView;
  el.innerHTML = heroComposerHtml(['帮我找文档'], { info: false });
  bindHeroComposer(el, {});
  const send = el.querySelector('[data-home-send]');
  const ta = el.querySelector('textarea');
  assert.equal(send.disabled, true);
  el.querySelector('[data-home-sample]').click();
  assert.equal(ta.value, '帮我找文档');
  assert.equal(send.disabled, false);
  for (const mode of [{ isComposing: true }, { shiftKey: true }]) {
    const key = new win.KeyboardEvent('keydown', { key: 'Enter', cancelable: true, ...mode });
    ta.dispatchEvent(key);
    assert.equal(key.defaultPrevented, false);
  }
  ta.value = ' ';
  ta.dispatchEvent(new win.Event('input'));
  assert.equal(send.disabled, true);
});

test('标签页加载中只保留一个状态区', (t) => {
  const el = page(t);
  el.innerHTML = tagListHtml([], {}, {}, '', { status: 'loading', noteHtml: '<span data-w4tags-loading>读取中</span>' });
  assert.equal(el.querySelectorAll('[data-w4tags-loading]').length, 1);
  assert.equal(el.querySelectorAll('[data-w4tags-empty-real]').length, 0);
});

test('部署页区分健康信息缺失与明确失败，重新检查替换旧结论', async (t) => {
  const { render } = await import('../src/screens/deploy_status.js');
  const el = page(t);
  const api = { version: async () => ({ ok: true, data: { version: 'unknown' } }) };
  render(el, { api });
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(el.querySelector('[data-deploy-verdict]').textContent, '未验证');
  assert.match(el.querySelector('[data-deploy-reason]').textContent, /后端未提供构建版本/);
  api.serviceHealth = async () => ({ ok: true, data: { systems: [{ service: 'demo', healthy: false }] } });
  el.querySelector('[data-deploy-refresh]').click();
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(el.querySelector('[data-deploy-verdict]').textContent, '阻塞');
  assert.match(el.querySelector('[data-deploy-reason]').textContent, /1\/1 个系统不健康/);
  assert.match(el.querySelector('[data-deploy-health]').textContent, /demo/);
});

test('仅待审提案展示对话修改，保留名称和作用域，不生成失效的编辑地址', async (t) => {
  const { proposalActionHtml } = await import('../src/screens/misc.js');
  const el = page(t);
  const p = { status: 'submitted', name: 'try-1', scope: 'team' };
  el.innerHTML = proposalActionHtml(p);
  const edit = el.querySelector('[data-obj-chat-edit]');
  assert.equal(edit.textContent, '对话修改');
  const ref = JSON.parse(edit.getAttribute('data-obj-chat-edit'));
  assert.deepEqual([ref.kind, ref.scope, ref.name], ['Proposal', 'team', 'try-1']);
  assert.doesNotMatch(el.innerHTML, /\/edit/);
  el.innerHTML = proposalActionHtml({ ...p, status: 'approved' });
  assert.equal(el.querySelector('[data-obj-chat-edit]'), null);
});

test('工作报告从对象详情返回时保留类型和分页游标', async (t) => {
  const { render } = await import('../src/screens/work-traces.js');
  const el = page(t);
  const old = globalThis.location;
  t.after(() => { if (old === undefined) delete globalThis.location; else globalThis.location = old; });
  globalThis.location = { hash: '#/work-traces?kind=WorkflowPlan&cursor=a%2Fb%2Bc' };
  const items = [{ kind: 'WorkflowPlan', scope: 'global', name: 'example' }];
  await render(el, { api: { request: async () => ({ ok: true, data: { items } }) } });
  const href = el.querySelector('.workspace-list a').getAttribute('href');
  const from = new URLSearchParams(href.split('?')[1]).get('from');
  assert.equal(from, globalThis.location.hash.slice(2));
});

test('工作报告读取失败不显示空清单，重试后能区分真实空态', async (t) => {
  const { render } = await import('../src/screens/work-traces.js');
  const el = page(t);
  let calls = 0;
  await render(el, { api: {
    request: async () => ({ ok: ++calls > 1, data: { items: [] } }),
    drafts: async () => ({ ok: true, data: { drafts: [] } }),
  } });
  assert.doesNotMatch(el.textContent, /暂无工作报告/);
  el.querySelector('[data-trace-retry]').click();
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.match(el.textContent, /暂无工作报告/);
  assert.equal(calls, 2);
});
