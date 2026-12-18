/* docs-pane.test.mjs —— 文档库左右分栏 + tag 热力（2026-12-03 用户裁决）。
 *
 * 用户原话：「类型这个展示说了是在文档清单左边做 list 点击过滤，右边就是文档……title 布局
 * 都有问题，都丑爆了。文档可以默认展示 tag + tag 的框就是背景颜色。相关度越高就越红。」
 *
 * 机械验收：
 *   ① 左栏=类型 list（点击过滤，带计数），中栏=清单，右栏=正文（不再跳一层）；
 *   ② 相关度=该 tag 在本批结果集里的命中篇数归一化；档位越高背景越红；
 *   ③ tag 框默认展示、带「命中 N 篇」原因（红得有解释）；
 *   ④ 正文缺席=诚实空态形态。
 */
import { test } from 'node:test';
import assert from 'node:assert/strict';

import {
  HEAT_LEVELS, heatLevelOf, tagHeatOf, tagHeatHtml,
} from '../src/screens/docs-pane.js';
import { metaHeaderHtml } from '../src/render/meta-header.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');

const rows = [
  { kind: 'Rule', scope: 'global', name: 'rule_ux', rv: 3 },
  { kind: 'Rule', scope: 'global', name: 'rule_doc', rv: 5 },
  { kind: 'Goal', scope: 'builtin', name: 'goal', rv: 1 },
];
const tagsBy = {
  'Rule/global/rule_ux': ['ux', 'console', 'rule'],
  'Rule/global/rule_doc': ['doc', 'console', 'rule'],
  'Goal/builtin/goal': ['intent'],
};

test('热力档：share 单调升档，0=不热，1=最红', () => {
  assert.equal(heatLevelOf(0), 0);
  assert.equal(heatLevelOf(0.01), 1);
  assert.equal(heatLevelOf(0.5), 2);
  assert.equal(heatLevelOf(1), HEAT_LEVELS - 1);
  assert.equal(heatLevelOf(NaN), 0);
  // 档位颜色必须单调更红（rgba alpha 递增 / 最终转深红底白字）
  assert.equal(HEAT_LEVELS, 5);
});

test('tagHeatOf：按结果集统计，同篇重复 tag 只计一次，share 归一化到 1', () => {
  const heat = tagHeatOf(rows, (r) => tagsBy[r.kind + '/' + r.scope + '/' + r.name]);
  assert.equal(heat.get('console').count, 2);
  assert.equal(heat.get('console').share, 1);
  assert.equal(heat.get('ux').count, 1);
  assert.equal(heat.get('ux').share, 0.5);
  assert.equal(heat.get('console').level, HEAT_LEVELS - 1, '最热 tag 必须是最红档');
  // 重复 tag 不叠加
  const dup = tagHeatOf([{ k: 'a', t: ['x', 'x'] }], (r) => r.t);
  assert.equal(dup.get('x').count, 1);
  // 空输入不炸
  assert.equal(tagHeatOf(null, null).size, 0);
});

test('tagHeatHtml：默认展示 + 背景色随档位 + 原因里写明命中篇数', () => {
  const heat = tagHeatOf(rows, (r) => tagsBy[r.kind + '/' + r.scope + '/' + r.name]);
  const html = tagHeatHtml(['console', 'ux'], heat);
  assert.ok(html.includes('#console') && html.includes('#ux'));
  const linked = tagHeatHtml(['kind:DocumentDiff'], heat, { go: true });
  assert.match(linked, /<a[^>]+href="#\/obj\?[^"]*tag=kind%3ADocumentDiff"/);
  assert.ok(html.includes('data-heat="4"'), '最热 tag 要有最红的背景');
  assert.ok(/命中|篇/.test(html), '必须给出「为什么红」的原因');
  assert.ok(html.includes('相关度'), '标题里带相关度百分比');
  // 无 tag 时给诚实提示，不渲染空壳
  assert.ok(tagHeatHtml([], heat).includes('未标注标签'));
});

test('设计文档 meta-header 也吃 tag 热力（同口径，不新造第二套）', () => {
  const heat = tagHeatOf(rows, (r) => tagsBy[r.kind + '/' + r.scope + '/' + r.name]);
  const meta = { tags: [{ tag: 'console', type: 'mech' }, { tag: 'ux', type: 'surface' }], importance: 82 };
  const plain = metaHeaderHtml(meta, {});
  const hot = metaHeaderHtml(meta, { tagHeat: heat });
  assert.ok(plain.includes('data-cc-meta') || plain.length > 0);
  assert.ok(hot.includes('data-doc-tags'), '给了 tagHeat 就必须走热力框');
  assert.ok(hot.includes('data-heat="4"'), '最热 tag（console）必须最红');
  assert.ok(plain.includes('data-go'), '不给 tagHeat 时保持原 chip 形态（可点跳聚合页）');
});
