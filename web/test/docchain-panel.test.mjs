/* docchain-panel.test.mjs —— R-TYPE-4 上游链「上游链」区块验收（scheme v2.1 P1「链路先行」）：
 * ① role 标签五份上游文档齐投影；② 在场链「打开」按钮可点（复用 ref-detail 通路——#10 反例：
 * 点击必须能真正打开）；③ 断裂项显式红字「链断裂：<指针名> 查无对象」，不静默；
 * ④ 指针缺席=「未声明」灰字（缺席≠断裂）；⑤ 面缺席（404）=零区块；⑥ 详情页挂 data-obj-chain
 * 槽与 hydrate 接线。全部纯函数直测——零浏览器依赖。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import { chainRowsOf, chainPanelHtml } from '../src/screens/objects.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');
const src = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');

const report = {
  kind: 'Workflow', bundle: 'Scheme/builtin/default', declared: true, brokenCount: 1,
  links: [
    { role: 'concept', field: 'conceptRef', pointer: 'core://concepts/workflow.md', declared: true, present: true, target: '/core/concepts/workflow.md', content: '# workflow 概念\n' },
    { role: 'define', field: 'defineRef', pointer: 'core://scheme/defines/Workflow', declared: true, present: true, target: '/core/scheme/defines/Workflow', content: 'define' },
    { role: 'scheme_doc', field: 'docRef', pointer: 'self://scheme/Workflow/scheme.doc.md', declared: true, present: true, target: '/docs/scheme/Workflow/scheme.doc.md', content: '# doc' },
    { role: 'validate', field: 'validateRef', pointer: 'self://scheme/Workflow/validate.yaml', declared: true, present: false, broken: true, target: '' },
    { role: 'template', field: 'templateRef', pointer: '', declared: false, present: false },
  ],
};

test('五份上游文档按 role 标签齐投影', () => {
  const rows = chainRowsOf(report);
  assert.equal(rows.length, 5);
  const labels = rows.map((r) => r.label);
  for (const want of ['概念', '定义', '设计文档', '校验', '模板']) {
    assert.ok(labels.includes(want), '缺 role 标签 ' + want + '：' + labels.join(','));
  }
  const html = chainPanelHtml(report);
  assert.match(html, /data-obj-chain-panel/);
  assert.match(html, /上游链/);
  for (const want of ['概念', '定义', '设计文档', '校验', '模板']) {
    assert.ok(html.includes(want), '卡缺 ' + want);
  }
});

test('断裂项显式红字「链断裂：<指针名> 查无对象」不静默', () => {
  const html = chainPanelHtml(report);
  assert.match(html, /链断裂：validateRef 查无对象/);
  assert.match(html, /chain-broken/);
  // 断裂行无「打开」假入口（#10 反例：能点的必须真开）。
  const brokenRow = html.split('data-chain-row="validate"')[1] || '';
  assert.ok(!brokenRow.includes('data-chain-open'), '断裂行不得出现打开按钮');
});

test('指针缺席=「未声明」灰字（缺席≠断裂）', () => {
  const html = chainPanelHtml(report);
  const absentRow = html.split('data-chain-row="template"')[1] || '';
  assert.ok(absentRow.includes('未声明'), '缺席指针应有未声明灰字投影');
  assert.ok(!absentRow.includes('链断裂'), '缺席指针不得判断裂');
});

test('在场链带「打开」按钮且行上挂指针原文', () => {
  const html = chainPanelHtml(report);
  assert.match(html, /data-chain-open="0"/);
  assert.match(html, /data-chain-open="2"/);
  assert.match(html, /core:\/\/concepts\/workflow\.md/);
});

test('无 bundle 时仍逐项显示五个未声明指针', () => {
  const html = chainPanelHtml({});
  assert.match(html, /无 bundle 声明上游链/);
  for (const name of ['conceptRef', 'defineRef', 'docRef', 'validateRef', 'templateRef']) {
    assert.ok(html.includes('未声明：' + name));
  }
});

test('详情页挂 data-obj-chain 槽 + hydrate 接线 + 点开走 ref-detail 通路', () => {
  const obj = src('../src/screens/objects.js');
  assert.match(obj, /data-obj-chain/, '详情页应有上游链挂载槽');
  assert.match(obj, /hydrateDocChain\(el, ctx, ref\)/, '对象详情应注水上游链');
  assert.match(obj, /v1\/docchain\/'/, '现读走 GET /v1/docchain/{kind}');
  assert.match(obj, /openRefDetail\(ctx, \{ type: 'file', path/, '点开复用 ref-detail 弹窗通路');
  assert.match(obj, /row\.content/, '点开用 API 预载正文（点击必真开）');
});
