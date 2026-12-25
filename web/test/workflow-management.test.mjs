import assert from 'node:assert/strict';
import { test } from 'node:test';
import { Window } from 'happy-dom';
import { consoleDom, modalShown, shownToast } from './helpers/console-dom.mjs';
import { render, workflowManagementRows } from '../src/screens/workflow-management.js';

const workflow = {
  name: 'test-monitor', title: '监控', specSource: 'object', primaryScope: 'global',
  spec: { enabled: true },
  objects: [
    { scope: 'global', title: '监控', resourceVersion: 7, enabled: true, phases: ['observe'] },
    { scope: 'systems/test', title: '局部监控', resourceVersion: 9, enabled: false },
  ],
};
const data = { workflows: [workflow, { name: 'past', specSource: '', objects: [] },
  { name: 'registered', title: '内置', specSource: 'builtin', undeletable: true }] };

test('management lists separate declarations by scope, including read-only built-ins', () => {
  assert.deepEqual(workflowManagementRows(data).map(({ name, scope, enabled, stored }) => [name, scope, enabled, stored]), [
    ['test-monitor', 'global', true, true],
    ['test-monitor', 'systems/test', false, true],
    ['registered', 'global', true, false],
  ]);
});

test('management loads the design introduction and links declarations to the shared editor', async () => {
  const window = new Window();
  const el = window.document.createElement('main');
  window.document.body.append(el);
  const facet = { object: { designDoc: { content: '# 监控规则\n\n总结归档事件。', repo: 'docs', path: 'test.md' } } };
  const ctx = { api: {
    workflows: async () => ({ ok: true, data }),
    object: async () => ({ ok: true, data: { content: 'kind: Workflow\nspec:\n  enabled: false\n', resourceVersion: 9 } }),
    schemeDesignFacet: async () => ({ ok: true, data: facet }),
  } };
  try {
    await render(el, ctx);
    const rows = el.querySelectorAll('[data-wfm-row]');
    assert.equal(rows.length, 3);
    assert.ok(rows[0].querySelector('.kit-actions > .btn[data-obj-chat-edit]'));
    assert.ok(rows[0].querySelector('.dropdown-menu[hidden] .kit-danger[data-wfm-action="delete"]'));
    assert.ok(rows[0].querySelector('.dropdown-menu[hidden] [data-wfm-action="display"]'));
    assert.equal(rows[0].querySelector('[data-wfm-summary]').textContent, '总结归档事件。');
    assert.match(rows[1].querySelector('.workspace-row-title').getAttribute('href'), /systems%2Ftest/);
    assert.ok(rows[2].querySelector('[data-wfm-action="display"]'));
    assert.equal(rows[2].querySelector('[data-wfm-action="toggle"],[data-wfm-action="delete"]'), null);
    await render(el, { ...ctx, params: { scope: 'systems/test', name: 'test-monitor' } });
    const [doc, scheme] = el.querySelectorAll('[data-wfm-body] > section');
    assert.ok(doc.hasAttribute('data-wfm-document'));
    assert.ok(scheme.hasAttribute('data-wfm-scheme'));
    const schemeEditBtn = scheme.querySelector('[data-obj-chat-edit]');
  assert.ok(schemeEditBtn, '编辑=chat 对话编辑钮（R-UX-18：/edit 独立页已删）');
  assert.match(schemeEditBtn.getAttribute('data-obj-chat-edit'), /test-monitor/, 'staged 目标带对象名');
    assert.equal(scheme.querySelector('[data-wfm-action="toggle"]').textContent, '启用');
    assert.ok(scheme.querySelector('.md-layered textarea[readonly]'));
    assert.ok(scheme.querySelector('details.md-layers'));
    assert.equal(scheme.querySelector('details.md-layers').open, false);
    assert.ok(scheme.querySelector('.md-layer-row'));
  } finally {
    await window.happyDOM.close();
  }
});

for (const [index, typed] of [[0, 'global/test-monitor'], [1, ' test-monitor ']]) {
  test(`确认删除时使用当前输入「${typed}」，只删除所选作用域的 Workflow`, async (t) => {
    const { window, app } = consoleDom(t);
    const { scope, resourceVersion } = workflow.objects[index];
    const deleted = [];
    await render(app, { api: {
      workflows: async () => ({ ok: true, data }),
      schemeDesignFacet: async () => null,
      object: async () => ({ ok: true, data: { resourceVersion } }),
      deleteObject: async (...args) => { deleted.push(args); return { ok: true }; },
    } });
    app.querySelectorAll('[data-wfm-action="delete"]')[index].click();
    const dialog = app.querySelector('[data-cc-modal]');
    await modalShown(dialog);
    const input = dialog.querySelector('[data-wfm-delete-name]');
    const ok = dialog.querySelector('[data-cc-modal-ok]');
    assert.equal(ok.disabled, true);
    input.value = 'wrong/test-monitor';
    input.dispatchEvent(new window.Event('input'));
    assert.equal(ok.disabled, true);
    input.value = typed;
    input.dispatchEvent(new window.Event('input'));
    assert.equal(ok.disabled, false);
    assert.equal(deleted.length, 0);
    ok.click();
    await shownToast(app);
    assert.deepEqual(deleted, [['Workflow', scope, workflow.name, resourceVersion, {
      fieldManager: 'console:workflow-management', reasonRef: 'workflow-management:delete',
    }]]);
    assert.equal(app.querySelectorAll('[data-wfm-row]').length, 2);
  });
}

test('取消删除后焦点回到原按钮，异步摘要不露出入口配置', async (t) => {
  const { app } = consoleDom(t);
  const doc = { content: '# 规则\n\n入口声明：entryPoints:; entryEvents: [SystemChannel]}\n\n监测归档事件。' };
  let reads = 0;
  await render(app, { api: {
    workflows: async () => ({ ok: true, data }),
    schemeDesignFacet: async () => ({ ok: true, data: { object: { designDoc: doc } } }),
    object: async () => { reads++; },
  } });
  const del = app.querySelector('[data-wfm-action="delete"]');
  assert.equal(app.querySelector('[data-wfm-summary]').textContent, '监测归档事件。');
  del.focus();
  del.click();
  const dialog = app.querySelector('[data-cc-modal]');
  await modalShown(dialog);
  const closed = new Promise(resolve => dialog.addEventListener('hidden.bs.modal', resolve, { once: true }));
  dialog.querySelector('[data-cc-modal-cancel]').click();
  await closed;
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(del.disabled, false);
  assert.ok(app.ownerDocument.activeElement === del);
  assert.equal(reads, 0);
});

test('设计目录按组和全局呈现职责，展开时只读取该组的真实版本', async t => {
  const { app, window } = consoleDom(t);
  const reads = [];
  const grouped = {
    designSections: [
      { system_group: 'team', key: 'dev', title: '开发', description: '申请同步' },
      { system_group: 'team', key: 'logs', title: '运维' },
      { key: 'repair', title: '保姆' },
    ],
    workflows: [{ ...workflow, objects: [
      { ...workflow.objects[0], designKey: 'global/repair' },
      { ...workflow.objects[1], designKey: 'team/dev' },
      { scope: 'other', title: '未核对', resourceVersion: 3 },
    ] }],
  };
  await render(app, { api: {
    workflows: async () => ({ ok: true, data: grouped }),
    schemeDesignFacet: async (...args) => { reads.push(args); return null; },
  } });
  assert.equal(app.querySelectorAll('[data-wfm-row]').length, 0);
  assert.match(app.querySelector('.wfm-empty').textContent, /运维未配置/);
  assert.equal(reads.length, 0);
  const open = key => {
    const d = app.querySelector('[data-wfm-key="' + key + '"]');
    d.open = true;
    d.dispatchEvent(new window.Event('toggle'));
    return d;
  };
  const dev = open('team/dev');
  assert.match(dev.textContent, /已停用/);
  assert.equal(dev.querySelector('[data-wfm-action]').dataset.wfmIndex, '1');
  assert.deepEqual(reads, [['Workflow', 'test-monitor', 'systems/test']]);
  assert.match(open('global/repair').querySelector('a').getAttribute('href'), /global\/test-monitor/);
  assert.match(open('other').textContent, /未核对/);
  assert.equal(app.querySelectorAll('[data-wfm-row]').length, 3);
});
