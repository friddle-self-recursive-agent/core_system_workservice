/* issue121-approvals-dual.test.mjs —— #121 审批中心双栏验收机械回归：
 * ①左栏紧凑清单（人话标题 + 次级徽章 + 挂起时长）②右栏单判读面板（不点开即见判据）
 * ③普通待审项不显示系统策略提示④同屏 .btn-primary ≤1（style.md S-03）。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  AP_HUMAN_NAMES, apHumanTitleOf, apKindLabelOf, apAgeOf, apRowHtml,
  render as approvalsRender,
} from '../src/screens/approvals.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');

const NOW = Date.parse('2026-11-29T12:00:00Z');

function draft(name, extra = {}) {
  return {
    kind: 'Workflow', scope: 'global', name,
    fieldManager: 'agent:editor', summary: '调整开关',
    content: 'enabled: true\n', ts: new Date(NOW - 90 * 60 * 1000).toISOString(),
    ...extra,
  };
}

function storeOf(drafts, runs = []) {
  return {
    drafts: () => drafts, runs: () => runs,
    proposals: () => [], events: () => [], inbox: () => null,
  };
}

function ctxOf(store, focus = '') {
  return {
    store, params: focus ? { focus } : {}, go() {},
    api: {
      draft: async () => ({ ok: true, data: { content: 'enabled: true\n' } }),
      object: async () => ({ ok: false, status: 404 }),
      approvals: async () => ({ ok: true, data: { approvals: [] } }),
    },
  };
}

function fakeDom() {
  const prev = { document: globalThis.document, CSS: globalThis.CSS, location: globalThis.location };
  const boxes = new Map();
  globalThis.document = {
    querySelector(sel) {
      if (!boxes.has(sel)) boxes.set(sel, {
        innerHTML: '', isConnected: true, remove() { this.isConnected = false; },
      });
      return boxes.get(sel);
    },
    querySelectorAll() { return []; },
  };
  globalThis.CSS = { escape: (s) => String(s) };
  globalThis.location = { hash: '#/approvals' };
  // relAge 用真实时钟；固定 Date.now 保证断言稳定
  const realNow = Date.now;
  Date.now = () => NOW;
  return {
    boxes,
    restore() {
      Date.now = realNow;
      if (prev.document === undefined) delete globalThis.document; else globalThis.document = prev.document;
      if (prev.CSS === undefined) delete globalThis.CSS; else globalThis.CSS = prev.CSS;
      if (prev.location === undefined) delete globalThis.location; else globalThis.location = prev.location;
    },
  };
}

function fakeEl() {
  return {
    innerHTML: '', isConnected: true,
    querySelector: () => null, querySelectorAll: () => [],
    addEventListener() {}, getAttribute: () => null,
  };
}

const count = (s, re) => (String(s).match(re) || []).length;
const flush = () => new Promise((resolve) => setTimeout(resolve, 0));

test('#121 ①：人话标题词典命中，未登记词原样回退（零编造）', () => {
  assert.equal(AP_HUMAN_NAMES['gh-issue-trigger'], 'Issue 触发器');
  assert.equal(apHumanTitleOf({ kind: 'draft', draft: { name: 'gh-issue-trigger', summary: '调整开关' } }), 'Issue 触发器');
  assert.equal(apHumanTitleOf({ kind: 'draft', draft: { name: 'unknown-thing', summary: '调整开关' } }), '调整开关');
  assert.equal(apHumanTitleOf({ kind: 'proposal', proposal: { title: '权限默认值', name: 'p' } }), '权限默认值');
  assert.equal(apHumanTitleOf({ kind: 'run', run: { workflow: 'dev-delivery' } }), '开发交付');
  assert.equal(apHumanTitleOf(null), '');
});

test('#121 ②：kind 降次级徽章、内部 ID 只作脚注、挂起时长可读', () => {
  const dom = fakeDom();
  try {
    const it = { kind: 'draft', key: 'draft|global|x', draft: draft('gh-issue-trigger', { ts: new Date(NOW - 2 * 3600 * 1000).toISOString() }) };
    assert.equal(apKindLabelOf(it), '工作流');
    assert.equal(apAgeOf(it), '2h 前');
    assert.equal(apAgeOf({ kind: 'draft', draft: {} }), '', '时间字段缺席=空串不编造');
    const row = apRowHtml(it, true);
    assert.match(row, /Issue 触发器/, '左栏行人话标题');
    assert.match(row, /class="chip mute tiny">工作流/, '类型=次级徽章');
    assert.match(row, /2h 前/, '挂起时长上左栏');
    assert.doesNotMatch(row, /<button[^>]*btn-primary/, '左栏行不带主按钮');
    assert.doesNotMatch(row, /data-apdiff|data-apverdict/, '左栏行不承载判据容器');
    assert.doesNotMatch(row, /Workflow\/global\/gh-issue-trigger/, '内部 ID 不上左栏标题');
  } finally { dom.restore(); }
});

test('#121 ③④：双栏布局 + 不点开即见判据 + 无冗余策略提示 + 主操作唯一', async () => {
  const dom = fakeDom();
  try {
    const el = fakeEl();
    const store = storeOf([
      draft('gh-issue-trigger'),
      draft('north-star', { kind: 'DocReview' }),
    ]);
    approvalsRender(el, ctxOf(store));
    const html = el.innerHTML;

    assert.match(html, /class="ap-grid"/, '双栏栅格');
    assert.match(html, /data-ap-list/, '左栏清单');
    assert.match(html, /data-ap-read/, '右栏判读面板');
    assert.equal(count(html, /data-ap-sel=/g), 2, '一行一待审');
    assert.equal(count(html, /data-ap-read/g), 1, '判读面板只有一个');
    assert.match(html, /Issue 触发器/, '人话标题展示');

    // 判据不点开即见：默认选中首项，diff 容器与骨架在右栏
    assert.equal(count(html, /data-apdiff=/g), 1, '右栏只注水当前判读对象的差异');
    assert.equal(count(html, /data-apverdict=/g), 0, '草稿项不混挂判决容器');

    // 生产过滤继续执行，不占用每张审批卡的判读区域。
    assert.equal(count(html, /非生产来源的草稿与判决已隔离/g), 0);
    assert.equal(count(html, /已决记录按时刻倒序/g), 1);

    // style.md S-03：同屏主按钮至多一个
    assert.ok(count(html, /btn btn-primary sm/g) <= 1, '主操作唯一');
    assert.equal(count(html, /btn btn-primary sm/g), 1, '当前判读对象持主按钮');

    await flush();
  } finally { dom.restore(); }
});

test('#121 ④：定位到 run 时判据切换为判决文档，主按钮仍唯一（2026-12-17 域拆分：焦点 run 落工作流决策 tab——本域只出 run，草稿归权限审批 tab）', async () => {
  const dom = fakeDom();
  try {
    const el = fakeEl();
    const store = storeOf(
      [draft('gh-issue-trigger')],
      [{ workflow: 'dev-delivery', run: 7, status: 'suspended', phase: 'AwaitingApproval', involved: 'Workflow/global/dev-delivery' }],
    );
    approvalsRender(el, ctxOf(store, 'dev-delivery'));
    const html = el.innerHTML;
    // 域拆分后：焦点 run=工作流决策 tab，本域清单只出 run 一行（草稿在权限审批 tab，不再混排）。
    assert.equal(count(html, /data-ap-sel=/g), 1, '工作流决策域只出 run 一行（草稿已拆到权限审批 tab）');
    assert.doesNotMatch(html, /Issue 触发器/, '草稿行不出现在工作流决策 tab');
    assert.equal(count(html, /data-apverdict=/g), 1, '右栏切到判决文档判据');
    assert.equal(count(html, /data-apdiff=/g), 0, 'run 不混挂草稿差异');
    assert.equal(count(html, /btn btn-primary sm/g), 1, '主按钮随判读对象转移，仍唯一');
    assert.match(html, /开发交付/, 'run 人话标题展示');
    assert.match(html, /工作流决策/, '决策域语义横幅展示');
    await flush();
  } finally { dom.restore(); }
});
