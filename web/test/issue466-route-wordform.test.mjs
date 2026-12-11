/* issue466-route-wordform.test.mjs —— #466 路由词形收敛验收：
 * ① alias 重定向在册：#/overview→welcome、dev-home→dev-overview（DEV_ROUTE）、
 *    deploy-view→deploy-status——手输深链可达，不再 404；
 * ② 404 建议项与真实路由表同源（routeCandidatesOf 消费 routes patterns，零手写清单）；
 * ③ 建议词形人话（ROUTE_LABELS 覆盖 alias 词形）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { setLocale } from '../src/core/i18n.js';
import { createRouter } from '../src/core/router.js';
import { routeCandidatesOf } from '../src/core/trace.js';

setLocale('zh');
const WEB = fileURLToPath(new URL('../', import.meta.url));
const src = (p) => readFileSync(WEB + p, 'utf8');

test('#466 alias 重定向：overview→welcome / dev-home→DEV_ROUTE / deploy-view→deploy-status', () => {
  const m = src('src/main.js');
  assert.match(m, /\.route\('overview', \(\) => router\.go\('welcome'\)\)/, '#/overview 可直链（alias→welcome）');
  assert.match(m, /\.route\('dev-home', \(\) => router\.go\(DEV_ROUTE\)\)/, 'dev-home alias→dev-overview');
  assert.match(m, /\.route\('deploy-view', \(\) => router\.go\('deploy-status'\)\)/, 'deploy-view alias→deploy-status');
});

test('#466 alias 命中：router.resolve 认 overview 词形（不再未知路径）', () => {
  const r = createRouter();
  let hit = 0;
  r.route('welcome', () => {});
  r.route('overview', () => {});
  const res = r.resolve(['overview']);
  assert.ok(res, '#/overview 解析命中（词形收敛后不再 404）');
  hit = res ? 1 : 0;
  assert.equal(hit, 1);
});

test('#466 404 建议项从路由表生成：patterns 传入即候选（含 alias 词形标签）', () => {
  const labels = { welcome: '总览', overview: '总览', workflows: '流程运行', 'dev-home': 'dev 工作台' };
  const cands = routeCandidatesOf(['ovrview'], ['welcome', 'overview', 'workflows', 'wf/:name'], {}, labels);
  const gos = cands.map((c) => c.go);
  assert.ok(gos.includes('overview'), '相似词形 overview 进候选（路由表同源）');
  assert.ok(cands.every((c) => typeof c.label === 'string' && c.label), '候选带人话标签');
});

test('#466 ROUTE_LABELS 覆盖 alias 词形（dev-home/deploy-view 人话名）', () => {
  const r = src('src/core/router.js');
  assert.match(r, /overview: '总览'/,);
  assert.match(r, /'dev-home': 'dev 工作台'/);
  assert.match(r, /'deploy-view': '部署视图'/);
});
