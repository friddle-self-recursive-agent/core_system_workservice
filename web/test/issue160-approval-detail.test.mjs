/* issue160-approval-detail.test.mjs —— #160 审批详情页机械验收：
 * ① 深链路由 #/approval/<item.key> 整段编码、定位零猜项；
 * ② welcome 待批条目直达详情页，run 类条目仍去运行详情；
 * ③ 整页复用审批中心卡片语义（判据容器/批闸动作/复制深链）；
 * ④ 失效项给诚实空态；tips 零命中、spacing token 化接线在场。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { approvalDetailRouteOf } from '../src/screens/approvals.js';
import { findApprovalItem, render, runFallbackHtml } from '../src/screens/approval-detail.js';
import { pendingApprovalsHtml } from '../src/screens/welcome.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');
const WEB = fileURLToPath(new URL('../', import.meta.url));
const src = (p) => readFileSync(WEB + p, 'utf8');

function ctxOf(extra = {}) {
  const store = {
    drafts: () => extra.drafts || [],
    runs: () => extra.runs || [],
    proposals: () => extra.proposals || [],
    events: () => extra.events || [],
    objects: () => [], sessions: () => [], tasks: () => [], inbox: () => null,
  };
  const gone = [];
  return {
    store, params: extra.params || {}, route: extra.route || 'approval',
    go: (p) => gone.push(p), gone,
    api: {
      draft: async () => ({ ok: true, data: { content: 'a: 1\n' } }),
      object: async () => ({ ok: false, status: 404 }),
      approvals: async () => ({ ok: true, data: { approvals: [] } }),
    },
  };
}

function fakeDom() {
  const prev = { document: globalThis.document, CSS: globalThis.CSS, location: globalThis.location };
  const boxes = new Map();
  const fake = () => ({ innerHTML: '', isConnected: true, textContent: '', remove() { this.isConnected = false; } });
  globalThis.document = {
    querySelector(sel) { if (!boxes.has(sel)) boxes.set(sel, fake()); return boxes.get(sel); },
    querySelectorAll() { return []; },
  };
  globalThis.CSS = { escape: (s) => String(s) };
  globalThis.location = { hash: '#/approval/x' };
  return { boxes, restore() {
    if (prev.document === undefined) delete globalThis.document; else globalThis.document = prev.document;
    if (prev.CSS === undefined) delete globalThis.CSS; else globalThis.CSS = prev.CSS;
    if (prev.location === undefined) delete globalThis.location; else globalThis.location = prev.location;
  } };
}

const draft = {
  kind: 'Workflow', scope: 'global', name: 'gh-issue-trigger',
  fieldManager: 'agent:editor', summary: '调整开关', ts: '2026-11-30T08:00:00Z',
};
const run = {
  workflow: 'gh-issue-trigger', run: 12, status: 'suspended', phase: 'AwaitingApproval',
  involved: 'Workflow/global/gh-issue-trigger', startedAt: '2026-11-30T07:00:00Z',
};

test('#160 ①：深链=item.key 整段编码，无 key 不出假链', () => {
  const it = { kind: 'draft', key: 'draft|Workflow|global|gh-issue-trigger', draft };
  assert.equal(approvalDetailRouteOf(it), 'approval/draft%7CWorkflow%7Cglobal%7Cgh-issue-trigger');
  assert.equal(approvalDetailRouteOf({}), '');
  assert.equal(approvalDetailRouteOf(null), '');
});

test('#160 ①：深链定位按 key 精确命中，未知 id=诚实空（不猜近似项）', () => {
  const ctx = ctxOf({ drafts: [draft], runs: [run] });
  const key = approvalDetailRouteOf({ key: 'draft|Workflow|global|gh-issue-trigger' });
  assert.equal(findApprovalItem(ctx, 'draft|Workflow|global|gh-issue-trigger').kind, 'draft');
  assert.equal(findApprovalItem(ctx, key), null, '编码串不二次解码——router 已解码，这里按原 key 比');
  assert.equal(findApprovalItem(ctx, 'no-such-key'), null);
});

test('#160 ②：welcome 待批草稿/事件/提案直达详情页，run 类仍去运行详情', async () => {
  const dom = fakeDom();
  try {
    const ctx = ctxOf({
      drafts: [draft], runs: [run],
      events: [{ id: 'ev-1', type: 'ApprovalNeeded', involved: 'Workflow/global/wf', ts: '2026-11-30T08:00:00Z' }],
      proposals: [{ name: 'p1', scope: 'global', status: 'submitted' }],
    });
    const html = pendingApprovalsHtml(ctx, '');
    assert.match(html, /data-go="approval\/draft%7CWorkflow%7Cglobal%7Cgh-issue-trigger"/, '草稿直达详情页');
    assert.match(html, /data-go="approval\/ev%7Cev-1"/, '事件直达详情页');
    assert.match(html, /data-go="approval\/proposal%7Cglobal%7Cp1"/, '提案直达详情页');
    assert.match(html, /data-go="wf\/gh-issue-trigger\/r\/12"/, 'run 类条目仍去运行详情');
    assert.equal((html.match(/data-go="approval\//g) || []).length, 3, '三条非 run 待批项各一条详情链');
  } finally { dom.restore(); }
});

test('#160 ③：详情整页=审批中心卡片语义（复制深链+判据容器+批闸动作）', async () => {
  const dom = fakeDom();
  try {
    const el = { innerHTML: '', isConnected: true, querySelector: () => null, querySelectorAll: () => [], addEventListener() {} };
    const ctx = ctxOf({ drafts: [draft], params: { id: 'draft|Workflow|global|gh-issue-trigger' } });
    render(el, ctx);
    assert.match(el.innerHTML, /data-copy-link="approval\/draft%7CWorkflow%7Cglobal%7Cgh-issue-trigger"/, '深链可复制');
    assert.match(el.innerHTML, /data-apdiff=/, '草稿 diff 判据容器在场');
    assert.match(el.innerHTML, /data-ap-approve=/, '批准动作在场');
    assert.match(el.innerHTML, /审批详情/, '详情屏标题在场');
    await new Promise((r) => setTimeout(r, 0));
  } finally { dom.restore(); }
});

test('#160 ④：失效 id 诚实空态，不冒充在册', () => {
  const dom = fakeDom();
  try {
    const el = { innerHTML: '', isConnected: true, querySelector: () => null, querySelectorAll: () => [], addEventListener() {} };
    render(el, ctxOf({ params: { id: 'already-handled' } }));
    assert.match(el.innerHTML, /不在册/, '失效项诚实空态');
    assert.match(el.innerHTML, /data-go="approvals"/, '给出回审批中心出口');
  } finally { dom.restore(); }
});

test('#160 接线：路由注册 + tips 零命中 + spacing token 化', () => {
  assert.match(src('src/main.js'), /\.route\('approval\/:id'/, '审批详情路由已注册');
  assert.match(src('src/core/router.js'), /approval: '审批详情'/, '未知路径候选已登记');
  for (const p of ['src/core/ux11.js', 'src/core/locales/en.json', 'src/screens/welcome.js']) {
    assert.ok(!src(p).includes('先看需要你做的事'), p + ' tips 零命中');
  }
  const css = src('styles/base.css');
  assert.match(css, /--sp-4:\s*16px/, 'spacing token 已声明');
  const comp = src('styles/components.css');
  assert.match(comp, /\.dash-action-zone \.zone-h \{[^}]*var\(--sp-2\)/, '标题间距取 token');
  assert.match(comp, /\.dash-zone \.zone-h \{[^}]*var\(--sp-4\)/, '标题下间距与卡片内边距同 token');
  assert.match(comp, /\.dash-row \{[\s\S]*?padding: var\(--sp-3\) var\(--sp-4\)/, '待批框内边距取 token');
});

test('#160+2026-12-04 已收口 run 兜底：不在待批清单时给 run 现势与运行详情深链', () => {
  const html = runFallbackHtml({ run: 10998, workflow: 'builtin-devops-core', phase: 'Verifying', status: 'failed', involved: 'Workflow/global/core-system-developer-loop', startedAt: new Date().toISOString() }, '10998');
  assert.match(html, /审批 run #10998/, '标题写 run 号');
  assert.ok(html.includes('data-go="wf/builtin-devops-core/r/10998"'), '可点去运行详情');
  assert.match(html, /该审批已不在待批清单/, '说明为什么不是待批态');
  assert.match(html, /failed|失败/, 'run 终态可见');
  assert.match(html, /Verifying/, '相位可见');
  const src = readFileSync(new URL('../src/screens/approval-detail.js', import.meta.url), 'utf8');
  assert.match(src, /runById\(ctx, id\)/, '收件箱缺席后回读 run 持久投影');
  assert.match(src, /source=store&since=/, '只拉 id 附近的持久投影，不整表拉');
});
