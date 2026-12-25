/* issue221-copy-icon.test.mjs —— #221 用户令机械验收（审批卡四形态 + 详情页头卡）：
 * ① 卡片零「复制详情链接」文字（黑话退役）；
 * ② 复制入口=右上角（card-h 的 h-right）纯图标 ⧉，title/aria 承载「复制链接」语义；
 * ③ 标题可点进详情（有 key=链接，无 key=纯文本，不造假链接）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';

import { copyLinkBtn } from '../src/core/trace.js';
import { itemHtml } from '../src/screens/approvals.js';
import { render } from '../src/screens/approval-detail.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');

const store = {
  drafts: () => [], runs: () => [], events: () => [], proposals: () => [],
  objects: () => [], sessions: () => [], tasks: () => [], inbox: () => null,
};
const ctx = {
  store, route: 'approval',
  api: { draft: async () => ({ ok: false, status: 404 }), approvals: async () => ({ ok: true, data: { approvals: [] } }) },
};

const cases = [
  {
    name: 'run',
    it: { kind: 'run', key: 'run|Workflow|global|wf-a',
      run: { workflow: 'wf-a', owner: 'global', run: 1, phase: 'AwaitingApproval', startedAt: '2026-12-01T00:00:00Z' } },
  },
  {
    name: 'proposal',
    it: { kind: 'proposal', key: 'proposal|global|p1',
      proposal: { name: 'p1', scope: 'global', status: 'submitted', summary: '待批提案' } },
  },
  {
    name: 'event',
    it: { kind: 'event', key: 'ev|e1',
      ev: { id: 'e1', type: 'ApprovalNeeded', involved: 'Workflow/global/wf-a', level: 'warn', summary: '待批事件' } },
  },
  {
    name: 'draft',
    it: { kind: 'draft', key: 'draft|Workflow|global|wf-a',
      draft: { kind: 'Workflow', scope: 'global', name: 'wf-a', fieldManager: 'agent:editor', summary: '草稿待批' } },
  },
];

test('#221 ①（#307 修订）：复制入口语义走 title/aria，形态为文字「复制链接」（⧉ tofu 退役）', () => {
  for (const btn of [copyLinkBtn('approval/x', ''), copyLinkBtn('approval/x')]) {
    assert.doesNotMatch(btn, /\u29C9/, '⧉（部署机缺字 tofu）退役');
    assert.match(btn, /title="复制链接"/, 'title 承载语义');
    assert.match(btn, /aria-label="复制链接"/, 'aria 承载语义');
    assert.equal(btn.replace(/<[^>]*>/g, '').trim(), '复制链接', '可见文本=紧凑文字形态');
    assert.doesNotMatch(btn, /复制详情链接/, '黑话退役');
  }
});

test('#221 ②③：四类审批卡=详情标题留在本页 + 复制图标在右上角 h-right、零文字按钮', () => {
  for (const c of cases) {
    const html = itemHtml(ctx, c.it, 0, false, true);
    assert.doesNotMatch(html, /复制详情链接/, c.name + ' 卡零「复制详情链接」文字');
    assert.doesNotMatch(html, /<a class="h-title/, c.name + ' 标题不跳出审批面板');
    assert.ok(html.includes('data-copy-link="approval/' + encodeURIComponent(c.it.key) + '"'), '复制链接仍可直达此项');
    assert.match(html, /<span class="h-right">[\s\S]*?data-copy-link="approval\//,
      c.name + ' 复制图标在右上角 h-right');
  }
});

test('#221 ②：详情页头卡复制=右上角纯图标（自身即详情，不再写文字按钮）', async () => {
  const prev = { document: globalThis.document, CSS: globalThis.CSS, location: globalThis.location };
  globalThis.document = { querySelector: () => null, querySelectorAll: () => [] };
  globalThis.CSS = { escape: (s) => String(s) };
  globalThis.location = { hash: '#/approval/x' };
  try {
    const el = { innerHTML: '', isConnected: true, querySelector: () => null, querySelectorAll: () => [], addEventListener() {} };
    const draft = { kind: 'Workflow', scope: 'global', name: 'wf-a', fieldManager: 'agent:editor', summary: '草稿待批' };
    const it = { kind: 'draft', key: 'draft|Workflow|global|wf-a', draft };
    const detailCtx = {
      ...ctx,
      store: { ...store, drafts: () => [draft] },
      params: { id: it.key },
      api: { ...ctx.api, draft: async () => ({ ok: true, data: { ...draft, content: 'kind: Workflow' } }),
        object: async () => ({ ok: false, status: 404 }) },
    };
    render(el, detailCtx);
    await new Promise((r) => setTimeout(r, 0));
    assert.doesNotMatch(el.innerHTML, /复制详情链接/, '详情页头卡黑话退役');
    assert.match(el.innerHTML, /<span class="h-right">[\s\S]*?data-copy-link="approval\/draft%7CWorkflow%7Cglobal%7Cwf-a"/,
      '复制图标在头卡右上角');
  } finally {
    if (prev.document === undefined) delete globalThis.document; else globalThis.document = prev.document;
    if (prev.CSS === undefined) delete globalThis.CSS; else globalThis.CSS = prev.CSS;
    if (prev.location === undefined) delete globalThis.location; else globalThis.location = prev.location;
  }
});
