// design-lifecycle.test.mjs —— 设计文档生命周期界面验收：动作入口（停用/恢复/删除落在「更多」）、
// 删除二次确认（未过不发请求；两步都过才带 confirm）、停用后提示条与恢复入口、目录的已停用视图。
import assert from 'node:assert/strict';
import test from 'node:test';
import { Window } from 'happy-dom';
import { bindDesignLifecycle, deleteConfirmWord, designDisabledNoteHtml, lifecycleFieldManager } from '../src/screens/design-lifecycle.js';
import { designCatalogueHtml, designDocActionsHtml } from '../src/screens/misc.js';
import { designCatalogueQuery, designFilters, designListRoute, designOrigin } from '../src/screens/design-navigation.js';

function host(t, html) {
  const win = new Window();
  t.after(() => win.close());
  const root = win.document.body;
  root.innerHTML = html;
  return { win, root };
}

// 录下请求并按预设回执；ok=false 回 409（陈旧基线）用于失败分支。
function fakeApi(reply = () => ({ ok: true, data: {} })) {
  const calls = [];
  const api = {
    designDocLifecycle: async (action, repo, path, body) => { calls.push({ method: 'POST', action, repo, path, body }); return reply(calls.at(-1)); },
    designDocDelete: async (repo, path, body) => { calls.push({ method: 'DELETE', repo, path, body }); return reply(calls.at(-1)); },
  };
  return { api, calls };
}

test('动作入口：停用/恢复与删除在「更多」里；内置文档与只读文档不出生命周期入口', () => {
  const html = designDocActionsHtml({ repo: 'sample', path: 'systems/shop/docs/goal.md' });
  assert.match(html, /data-dd-toggle-disabled[^>]*>停用文档</);
  assert.match(html, /data-dd-delete[^>]*>删除文档</);
  assert.match(html, /kit-danger/, '删除是 danger 项');
  assert.doesNotMatch(designDocActionsHtml({ repo: 'cored-builtin', path: 'README.md' }), /data-dd-toggle-disabled|data-dd-delete/);
  assert.doesNotMatch(designDocActionsHtml({ repo: 'sample', path: 'a.md', readOnly: true }), /data-dd-toggle-disabled|data-dd-delete/);
  assert.match(designDocActionsHtml({ repo: 'sample', path: 'a.md', disabled: true }), /data-dd-toggle-disabled[^>]*>恢复文档</);
  assert.equal(deleteConfirmWord('systems/shop/docs/goal.md'), 'goal');
  assert.equal(deleteConfirmWord('目录/文档 [1].md'), '文档 [1]');
});

test('停用：确认放行后带基线 sha 发 lifecycle；成功后重读', async t => {
  const { root } = host(t, designDocActionsHtml({ repo: 'sample', path: 'docs/guide.md' }) + designDisabledNoteHtml());
  const { api, calls } = fakeApi();
  let reloads = 0;
  const asked = [];
  bindDesignLifecycle(root, { api, signal: new AbortController().signal },
    { repo: 'sample', path: 'docs/guide.md', sha: 'sha-1' },
    { dialogs: { disable: async () => { asked.push(1); return true; }, delete: async () => false }, reload: () => { reloads++; } });
  root.querySelector('[data-dd-toggle-disabled]').click();
  await new Promise(resolve => setImmediate(resolve));
  assert.deepEqual(calls, [{ method: 'POST', action: 'disable', repo: 'sample', path: 'docs/guide.md',
    body: { baseSha: 'sha-1', fieldManager: lifecycleFieldManager, reasonRef: 'console:designdoc:sample/docs/guide.md' } }]);
  assert.equal(asked.length, 1, '停用先过一次确认');
  assert.equal(reloads, 1);
  assert.equal(root.querySelector('[data-dd-export-status]').textContent, '');
});

test('停用的确认被取消=零请求；服务端拒绝（409 陈旧基线）=原因可见且不重读', async t => {
  const settle = () => new Promise(resolve => setImmediate(resolve));
  const click = async (reply, allow) => {
    const { root } = host(t, designDocActionsHtml({ repo: 'sample', path: 'docs/guide.md' }));
    const { api, calls } = fakeApi(reply);
    let reloads = 0;
    bindDesignLifecycle(root, { api }, { repo: 'sample', path: 'docs/guide.md', sha: 'old' },
      { dialogs: { disable: async () => allow, delete: async () => false }, reload: () => { reloads++; } });
    root.querySelector('[data-dd-toggle-disabled]').click();
    await settle();
    return { calls, reloads, status: root.querySelector('[data-dd-export-status]').textContent };
  };
  let got = await click(() => ({ ok: true, data: {} }), false);
  assert.equal(got.calls.length, 0, '取消确认不得发请求');
  assert.equal(got.reloads, 0);
  got = await click(() => ({ ok: false, status: 409, error: '基线 sha 与仓内 HEAD 不一致' }), true);
  assert.equal(got.calls.length, 1);
  assert.match(got.status, /未执行：.*HEAD 不一致/);
  assert.equal(got.reloads, 0, '失败不重读');
});

test('恢复：提示条上的恢复按钮不弹确认，直接发 enable', async t => {
  const { root } = host(t, designDisabledNoteHtml());
  const { api, calls } = fakeApi();
  let reloads = 0;
  bindDesignLifecycle(root, { api }, { repo: 'sample', path: 'docs/guide.md', sha: 'sha-1', disabled: true },
    { dialogs: { disable: async () => { throw new Error('恢复不应弹确认'); }, delete: async () => false }, reload: () => { reloads++; } });
  assert.match(root.querySelector('[data-dd-disabled-note]').textContent, /已停用.*仅可通过直链访问/);
  root.querySelector('[data-dd-enable]').click();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(calls[0].action, 'enable');
  assert.equal(reloads, 1);
});

test('删除：逐字文档名确认未放行=零请求；放行才发 DELETE 并离开，确认口令=文档名', async t => {
  const html = designDocActionsHtml({ repo: 'sample', path: 'systems/shop/docs/goal.md' });
  for (const allow of [false, true]) {
    const { root } = host(t, html);
    const { api, calls } = fakeApi();
    let left = 0;
    const shown = [];
    bindDesignLifecycle(root, { api }, { repo: 'sample', path: 'systems/shop/docs/goal.md', sha: 'sha-9' }, {
      dialogs: { disable: async () => false, delete: async (word, target) => { shown.push([word, target]); return allow; } },
      deleted: () => { left++; },
    });
    root.querySelector('[data-dd-delete]').click();
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(calls.length, allow ? 1 : 0, '只有确认放行才发请求');
    assert.equal(left, allow ? 1 : 0);
    assert.deepEqual(shown, [['goal', 'sample/systems/shop/docs/goal.md']], '确认口令=文档名，对话里点名仓/路径');
    if (allow) {
      assert.equal(calls[0].method, 'DELETE');
      assert.equal(calls[0].body.baseSha, 'sha-9');
      assert.equal(calls[0].body.fieldManager, lifecycleFieldManager);
      assert.equal('confirm' in calls[0].body, false, 'confirm 走查询串，不混进基线体');
    }
  }
});

test('目录：已停用视图入口随筛选走，行上带「已停用」标记，空态文案区分', () => {
  const data = { items: [{ repo: 'docs', path: 'a.md', title: 'A', disabled: true }], count: 1 };
  const active = designCatalogueHtml({ items: [{ repo: 'docs', path: 'b.md', title: 'B' }], count: 1 }, {});
  assert.match(active, /data-dd-disabled="0"[^>]*href="#\/designdoc\?disabled=1"[^>]*>查看已停用文档</);
  assert.doesNotMatch(active, /已停用<\/span>/, '在用行不带停用标记');
  const off = designCatalogueHtml(data, { disabled: '1', q: 'guide' });
  assert.match(off, /<h2>已停用文档<\/h2>/);
  assert.match(off, /data-dd-disabled="1" href="#\/designdoc\?q=guide" aria-current="page">返回在用文档</);
  assert.match(off, /已停用<\/span>/);
  assert.match(off, /href="#\/designdoc\/docs\/a\.md\?disabled=1&amp;q=guide&amp;from=catalog"/, '行链接保留停用视图来源');
  assert.match(designCatalogueHtml({ items: [], count: 0 }, { disabled: '1' }), /没有已停用的文档/);
  // disabled 是正式筛选键：进路由、进查询、算「来自目录」。
  assert.equal(designListRoute({ disabled: '1' }), 'designdoc?disabled=1');
  assert.match(designCatalogueQuery(designFilters({ disabled: '1' })), /disabled=1&view=catalog/);
  assert.equal(designOrigin({ disabled: '1' }).disabled, '1');
});

test('删除：仍有引用时需再确认 force 才重发；取消则原因可见', async t => {
  const html = designDocActionsHtml({ repo: 'sample', path: 'systems/shop/docs/goal.md' });
  for (const allow of [false, true]) {
    const { root } = host(t, html);
    const calls = [];
    const api = {
      designDocLifecycle: async () => ({ ok: true, data: {} }),
      designDocDelete: async (repo, path, body) => {
        calls.push(body);
        if (!body.force) return { ok: false, status: 409, error: '仍有 1 篇文档引用', data: { needsForce: true, references: [{ path: 'systems/shop/docs/other.md', kind: 'link' }], objectReferences: [] } };
        return { ok: true, data: { action: 'delete' } };
      },
    };
    let left = 0, ask = null;
    bindDesignLifecycle(root, { api }, { repo: 'sample', path: 'systems/shop/docs/goal.md', sha: 'sha-9' }, {
      dialogs: { delete: async () => true, forceDelete: async (refs) => { ask = refs; return allow; } },
      deleted: () => { left++; },
    });
    root.querySelector('[data-dd-delete]').click();
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(calls.length, allow ? 2 : 1);
    assert.equal('force' in calls[0], false);
    assert.match(ask, /other\.md/);
    assert.equal(left, allow ? 1 : 0);
    if (!allow) assert.match(root.querySelector('[data-dd-export-status]').textContent, /未执行/);
  }
});
