/* h7-human-score.test.mjs —— H7 humanScore 前端写入口纯函数机械锚：
 * 读分（未评分≠显式0）/幂等补丁（只写评分不写回合成分）/越界拒绝/trace 路径与徽章。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  humanScoreOf, humanScorePatchOf, traceApiPathOf, traceRowsOf, traceDocRoute, tracePanelHtml,
} from '../src/screens/objects.js';

const MD = '---\napiVersion: core/v1\nkind: Rule\nmetadata:\n  name: demo\n  importance: 80\n---\n# 正文\n';

test('h7 humanScore 读分：未评分=null、显式0分=0、越界不冒充', () => {
  assert.equal(humanScoreOf(MD), null, '未评分不得读成 0');
  assert.equal(humanScoreOf('---\nhumanScore: 0\n---\nbody'), 0, '显式 0 分必须读成 0');
  assert.equal(humanScoreOf('---\nhuman_score: 88\n---\nbody'), 88, '侧车词形兼容');
  assert.equal(humanScoreOf('---\nhumanScore: 120\n---\nbody'), null, '越界值不冒充有效分');
});

test('h7 humanScore 补丁幂等，且不写回合成分（合成=读侧派生）', () => {
  const p1 = humanScorePatchOf(MD, 100, '点赞');
  assert.ok(p1.includes('humanScore: 100'), '评分落正文');
  assert.ok(p1.includes('importance: 80'), '声明分原样保留');
  assert.ok(!p1.includes('importance: 92'), '合成分不写回（否则二次读漂移）');
  assert.ok(p1.includes('# 人工评分：点赞'), '人话注释落正文');
  assert.equal(humanScorePatchOf(p1, 100, '点赞'), p1, '同值重复补丁幂等');
  assert.equal(humanScoreOf(p1), 100, '补丁后可回读');
  assert.ok(p1.includes('# 正文'), '正文不丢');

  const p2 = humanScorePatchOf(MD, 0, '点踩');
  assert.equal(humanScoreOf(p2), 0, '点踩=显式0');
  assert.equal(humanScoreOf(p2), 0);
});

test('h7 humanScore 越界/非整数拒绝（0–100 标度红线）', () => {
  assert.equal(humanScorePatchOf(MD, -1, ''), null);
  assert.equal(humanScorePatchOf(MD, 101, ''), null);
  assert.equal(humanScorePatchOf(MD, 12.5, ''), null);
  assert.equal(humanScorePatchOf(MD, 'x', ''), null);
});

test('M22 trace 路径与徽章：scope 多段逐段编码；stale/未登记如实标注', () => {
  assert.equal(traceApiPathOf({ kind: 'Rule', scope: 'systems/foo', name: 'r1' }),
    'v1/trace/Rule/systems/foo/r1');
  assert.equal(traceApiPathOf({ kind: 'Rule', scope: 'global', name: 'a b' }),
    'v1/trace/Rule/global/a%20b');

  const rows = traceRowsOf({
    implements: [{ doc: 'Goal/global/g1', sections: ['§4'], designRev: '7', stale: true, resolved: true }],
    implemented_by: [{ doc: 'systems/x/desc.md', stale: false, resolved: false }],
    verified_by: [],
  });
  assert.equal(rows.length, 2, '三族展平，缺席族零行');
  assert.equal(rows[0].stale, true);
  assert.equal(rows[0].rev, '7');
  assert.equal(rows[1].resolved, false);
  assert.equal(traceDocRoute('Goal/global/g1'), 'obj/Goal/global/g1', '三段键可点');
  assert.equal(traceDocRoute('systems/x/desc.md'), '', '路径词形不猜路由');

  const html = tracePanelHtml({
    implements: [{ doc: 'Goal/global/g1', sections: ['§4'], stale: true, resolved: true }],
  });
  assert.ok(html.includes('原设计已更新，需复核'), 'stale 徽章上屏');
  assert.ok(html.includes('相关章节：§4'));
  assert.ok(tracePanelHtml({}).includes('没有登记设计对应关系'), '空声明诚实降级');
  assert.ok(tracePanelHtml({}, { text: '追踪关系暂不可读（HTTP 503）' }).includes('HTTP 503'), '读失败不冒充无声明');
});
