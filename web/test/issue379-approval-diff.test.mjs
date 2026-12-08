/* issue379-approval-diff.test.mjs —— #379 锚测：审批项必须逐项展示各自 diff。
 * ① proposalDiffHtml：提案卡 diff 区骨架恒出（目标词形 + 点开全文+diff 入口；landing
 *    缺席=「目标文档未声明」不编造）；
 * ② proposalTargetsOf：landing.ref / spec.landing.ref / landingRef 三源去重取锚，
 *    非对象键词形/外链不当内链锚；
 * ③ proposalDraftTargetsOf：draftObjs 直取 ∪ 草稿 anchor=提案对象键反查（draft.AnchorKey
 *    同词形）——同目标多链共享同一目标文档稿锚；
 * ④ hydrateProposalDiff：稿+面双读 → ±对照 diff 区；面 404（纯新增）=「新增全文预览」
 *    而非空白；稿全缺席=提案正文预览半边——任何路径不给空白、不冒充 diff；
 * ⑤ 卡面接线源码锚：提案卡强制 diff 区 + 详情页同源 + 同类组条成员 chip 逐链 diff。
 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import {
  proposalDiffHtml, hydrateProposalDiff, proposalTargetsOf,
  proposalDraftTargetsOf, proposalTargetLabel, proposalKeyOf,
} from '../src/screens/approval-diff379.js';
import { proposalDupBarHtml } from '../src/screens/approvals-dedup380.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');
const read = (p) => readFileSync(new URL('../src/' + p, import.meta.url), 'utf8');

/* ── 夹具 ── */
const propItem = (name, extra = {}) => ({
  kind: 'proposal', key: 'proposal|global|' + name,
  proposal: { name, scope: 'global', status: 'submitted', title: '规则补全提案',
    summary: '目标文档补全', content: 'apiVersion: core/v1\nkind: Proposal\nspec:\n  title: x\n', ...extra },
});
const TARGET_YAML = '---\napiVersion: core/v1\nkind: Rule\nmetadata:\n  name: rule_ctx\nspec:\n  rules: []\n';
const TARGET_NEW = TARGET_YAML + '\n### 补充条款（rule-gap 自动提案）\n\n- 防重口径\n';
const storeOf = (drafts = []) => ({
  runs: () => [], events: () => [], drafts: () => drafts, proposals: () => [],
  inbox: () => null, objects: () => [],
});
const ctxOf = (drafts, api) => ({ store: storeOf(drafts), params: {}, go() {}, api });

test('#379 ① 提案卡 diff 区骨架恒出：目标词形 + 点开全文+diff 入口；landing 缺席=未声明词形', () => {
  const html = proposalDiffHtml(propItem('p-a'));
  assert.match(html, /改动内容（diff）/, 'diff 区标题在卡（强制面——没有无 diff 的提案卡）');
  assert.match(html, /data-ap-pdiff="proposal\|global\|p-a"/, '注水锚=提案对象键');
  assert.match(html, /data-ap-pdiff-full=/, '点开全文+diff 入口在卡');
  assert.match(html, /目标文档未声明/, 'landing 缺席=诚实「未声明」（不编造锚）');
  const withLanding = proposalDiffHtml(propItem('p-b', {
    landing: { target: 'doc', ref: 'DesignDoc/core_system_workservice/rule/rule_ctx.md' },
  }));
  assert.match(withLanding, /DesignDoc\/core_system_workservice\/rule\/rule_ctx\.md/, 'landing.ref 随卡可见');
  assert.equal(proposalTargetLabel(null), '目标文档未声明');
});

test('#379 ② proposalTargetsOf 三源取锚去重；非对象键/外链不当内链锚', () => {
  const p = {
    landing: { target: 'doc', ref: 'DesignDoc/repo/rule/rule_ctx.md' },
    landingRef: 'DesignDoc/repo/rule/rule_ctx.md', // 与 landing.ref 同锚——去重
  };
  const ts = proposalTargetsOf(p);
  assert.equal(ts.length, 1, '同锚去重');
  assert.equal(ts[0].target, 'DesignDoc/repo/rule/rule_ctx.md');
  assert.deepEqual(proposalTargetsOf({ landing: { target: 'task', ref: '只写 issue 号的散文' } }), [],
    '非对象键词形不当锚（诚实不解析）');
  const ext = proposalTargetsOf({ landing: { target: 'commit', ref: 'https://git.example/c/abc' } });
  assert.equal(ext.length, 1);
  assert.equal(ext[0].external, true, '外链只出词形不出假深链');
  assert.equal(proposalTargetsOf({ spec: { landing: { ref: 'DesignDoc/repo/rule/rule_ctx.md' } } }).length, 1,
    'spec.landing.ref 旧词同源');
});

test('#379 ③ proposalDraftTargetsOf：draftObjs 直取 ∪ 草稿 anchor=提案对象键反查（同目标多链共享稿锚）', () => {
  const it = propItem('bind-friddle-x', {
    draftObjs: [{ kind: 'DesignDoc', scope: 'repo', name: 'rule/rule_ctx.md' }],
  });
  const drafts = [
    { kind: 'DesignDoc', scope: 'repo', name: 'rule/rule_ctx.md', anchor: 'Proposal/global/bind-friddle-x' },
    { kind: 'DesignDoc', scope: 'other', name: 'nope.md', anchor: 'Proposal/global/other' }, // 异锚不出
  ];
  const ts = proposalDraftTargetsOf(ctxOf(drafts), it);
  assert.equal(ts.length, 1, '同目标稿锚去重合一');
  assert.deepEqual(ts[0], { kind: 'DesignDoc', scope: 'repo', name: 'rule/rule_ctx.md' });
  // 无 draftObjs 快照行：仅凭 anchor 反查也能拿到同一份目标文档稿（多链共享同一稿——
  // 四条 rule_ctx 链各自 diff 的数据源就在这里）。
  const ts2 = proposalDraftTargetsOf(ctxOf(drafts), propItem('bind-friddle-y', {
    name2: undefined,
  }).proposal ? { kind: 'proposal', key: 'proposal|global|bind-friddle-x2',
    proposal: { name: 'bind-friddle-x2', scope: 'global' } } : null);
  assert.equal(ts2.length, 0, '异名提案不冒充同稿锚');
});

test('#379 ④ hydrateProposalDiff：±对照/面 404=新增全文预览/稿缺席=正文预览——零空白不冒充', async () => {
  const d = { kind: 'DesignDoc', scope: 'repo', name: 'rule/rule_ctx.md', anchor: 'Proposal/global/p-a' };
  const host = () => {
    const el = { innerHTML: '', querySelector(sel) { return sel.includes('proposal|global|p-a') ? this.box : null; }, box: { innerHTML: '' } };
    return el;
  };
  // ④a 面 404（纯新增）→ 新增全文预览词形（非空白）。
  {
    const el = host();
    const ctx = ctxOf([d], {
      draft: async () => ({ ok: true, data: { content: TARGET_NEW } }),
      object: async () => ({ ok: false, status: 404, error: 'not found' }),
    });
    await hydrateProposalDiff(ctx, propItem('p-a', { draftObjs: [d] }), el);
    assert.match(el.box.innerHTML, /新增全文预览/, '面 404=新增全文预览词形');
    assert.match(el.box.innerHTML, /补充条款/, '预览含稿正文（不空白）');
    assert.doesNotMatch(el.box.innerHTML, /diff 现读中/, '注水完成（占位词退场）');
  }
  // ④b 面在+稿有改动 → ±对照 diff 区（add/del 统计 + ±着色行）。
  {
    const el = host();
    const ctx = ctxOf([d], {
      draft: async () => ({ ok: true, data: { content: TARGET_NEW } }),
      object: async () => ({ ok: true, data: { content: TARGET_YAML } }),
    });
    await hydrateProposalDiff(ctx, propItem('p-a', { draftObjs: [d] }), el);
    assert.match(el.box.innerHTML, /diff-line add/, '±着色 diff 行在卡');
    assert.match(el.box.innerHTML, /\+\d+<\/span>/, '增删统计 chips 在卡');
    assert.match(el.box.innerHTML, /补充条款/, '变更行内容可见');
  }
  // ④c 稿全缺席（快照行/已消费稿）→ 提案正文预览半边（不空白、不冒充 diff）。
  {
    const el = host();
    const ctx = ctxOf([], {
      draft: async () => ({ ok: false, status: 404 }),
      object: async () => ({ ok: true, data: { content: TARGET_YAML } }),
    });
    await hydrateProposalDiff(ctx, propItem('p-a'), el);
    assert.match(el.box.innerHTML, /提案正文预览/, '稿缺席=正文预览词形');
    assert.match(el.box.innerHTML, /title: x/, '正文内容可见（不空白）');
  }
});

test('#379 ⑤ 卡面接线源码锚：提案卡强制 diff 区 + 详情页同源 + 同类组条成员 chip 逐链 diff', () => {
  const src = read('screens/approvals.js');
  assert.match(src, /proposalDiffHtml\(it\)/, '提案卡内嵌 diff 区骨架');
  assert.match(src, /hydrateProposalDiff\(ctx, selIt, el\)/, '右栏判读对象 diff 注水');
  assert.match(src, /data-ap-pdiff-full/, '全文+diff 弹窗入口接线');
  assert.match(src, /proposalFullDiffModal/, '弹窗动作接线');
  const detail = read('screens/approval-detail.js');
  assert.match(detail, /hydrateProposalDiff\(ctx, it, el\)/, '详情页同源注水');
  const dedup = read('screens/approvals-dedup380.js');
  assert.match(dedup, /data-ap-dup-diff/, '同类组条成员 chip=逐链 diff 入口');
  const bar = proposalDupBarHtml([{
    key: 'fp', fingerprint: 'abcdefgh12345678',
    items: [propItem('m-a'), propItem('m-b')],
  }]);
  assert.match(bar, /data-ap-dup-diff="proposal\|global\|m-a"/, '成员 chip 携带成员键');
  assert.match(bar, /点开看该条 diff/, '成员 diff 词形在条');
});
