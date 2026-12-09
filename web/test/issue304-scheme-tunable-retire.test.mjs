/* issue304-scheme-tunable-retire.test.mjs —— #304 scheme 可调字段页退役机械验收：
 * ① 元信息表纯函数：当前值/生效（热/装配期）/说明 三列 + 来源/写面词形；
 * ② 元信息诚实态：GET 失败=错误词形、载荷缺席=现读词形（不冒充空表）；
 * ③ 对象编辑器接线：Scheme 对象侧栏挂 tunable 元信息卡 + #277 覆盖盘点卡；
 *    Apply 带 designAck（draft-apply 直写/fromDraft 两路）+ 热刷新回执；
 * ④ 独立页退役：main.js 路由重定向 + 导航零入口（与 issue290 ⑤ 翻转断言互证）。
 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import { schemeTunableMetaHtml } from '../src/screens/scheme-tunable.js';
import { applyWithDraftSupersede } from '../src/core/draft-apply.js';

const SRC = (rel) => readFileSync(new URL(rel, import.meta.url), 'utf8');
const OBJECTS_SRC = SRC('../src/screens/objects.js');
const MAIN_SRC = SRC('../src/main.js');

const DATA = {
  writable: true,
  source: '/home/friddle/core-ops/scheme-runtime.yaml',
  fields: [
    { path: 'taskScheduler.maxConcurrent', type: 'int', min: 1, hotReload: true, desc: '全局并发上限' },
    { path: 'runGovernance.ingest.semanticDedup', type: 'bool', hotReload: false, desc: '装配期读一次' },
  ],
  values: { taskScheduler: { maxConcurrent: 14 }, runGovernance: {} },
};

test('#304 ①元信息表：当前值/生效/说明 三列齐 + 来源与写面词形', () => {
  const h = schemeTunableMetaHtml(DATA);
  assert.match(h, /data-stm-table/, '表词形');
  assert.match(h, /taskScheduler\.maxConcurrent/, '字段路径');
  assert.match(h, /<span class="mono">14<\/span>/, '当前值原值呈现');
  assert.match(h, /data-stm-hot/, '热生效徽标');
  assert.match(h, /data-stm-cold/, '装配期徽标');
  assert.match(h, /全局并发上限/, '说明列');
  assert.match(h, /（未声明=缺省）/, '缺席值=诚实缺省词形');
  assert.match(h, /data-stm-writable/, '写面开启词形');
  assert.match(h, /scheme-runtime\.yaml/, '来源词形');
});

test('#304 ①只读部署：writable=false 明示只读原因', () => {
  const h = schemeTunableMetaHtml({ ...DATA, writable: false, readOnlyReason: 'cored 缺 --allow-apply' });
  assert.match(h, /data-stm-readonly/, '只读徽标');
  assert.match(h, /cored 缺 --allow-apply/, '只读原因原样');
});

test('#304 ②诚实态：GET 失败=错误词形；载荷缺席=现读词形（不冒充空表）', () => {
  const err = schemeTunableMetaHtml(null, { error: '500 · boom' });
  assert.match(err, /data-stm-error/, '错误词形');
  assert.match(err, /boom/, '错误词面原样');
  assert.ok(!err.includes('data-stm-table'), '失败不出假表');
  const loading = schemeTunableMetaHtml(null);
  assert.match(loading, /data-stm-loading/, '现读词形');
  assert.ok(!loading.includes('data-stm-table'), '载荷缺席不出空表');
});

test('#304 ③对象编辑器接线：Scheme 侧栏挂 tunable 元信息卡 + #277 覆盖盘点卡 + designAck/热刷新回执', () => {
  assert.match(OBJECTS_SRC, /ref\.kind === 'Scheme'\s*\n\s*\? '<section class="card"[^]*data-scheme-tunable-meta/, 'Scheme 侧栏 tunable 元信息卡');
  assert.match(OBJECTS_SRC, /data-scheme-coverage-card/, '#277 覆盖盘点卡在场');
  assert.match(OBJECTS_SRC, /bindSchemeCoverage\(ctx, el\)/, '覆盖盘点回填接线');
  assert.match(OBJECTS_SRC, /hydrateTunableMeta\(el, ctx\)/, '元信息注水接线');
  assert.match(OBJECTS_SRC, /v1\/scheme\/tunable/, '元信息数据源=GET /v1/scheme/tunable');
  assert.match(OBJECTS_SRC, /data-apply-designack/, 'design 先行确认词勾选框');
  assert.match(OBJECTS_SRC, /designAck, \/\/ #304/, 'designAck 随 apply 上行');
  assert.match(OBJECTS_SRC, /scheme 已热刷新（Replace 内存态）/, '热刷新回执词形');
  assert.match(OBJECTS_SRC, /reason === 'design-first'/, '409 design-first 出口词形');
  /* 独立页专用的保存按钮/diff 表单不再由对象编辑器复用（编辑=正文 YAML + Apply）。 */
  assert.ok(!OBJECTS_SRC.includes('data-st-save'), '对象编辑器零 tunable 保存按钮残留');
});

test('#304 ③draft-apply：designAck 直写与 fromDraft 两路均随 apply 上行', async () => {
  const seen = [];
  const api = {
    apply: async (p) => { seen.push(p); return { ok: true, data: { rv: 1 } }; },
    saveDraft: async () => ({ ok: true, data: { id: 'd1' } }),
    supersedeDrafts: async () => ({ ok: true, data: {} }),
    object: async () => ({ ok: true, data: { resourceVersion: 3 } }),
  };
  const ref = { kind: 'Scheme', scope: 'builtin', name: 'default' };
  const r1 = await applyWithDraftSupersede({ api }, ref, 'spec: {}', { rv: 3, designAck: true });
  assert.ok(r1.ok, '直写成功');
  const r2 = await applyWithDraftSupersede({ api }, ref, 'spec: {}', { rv: 3, designAck: true });
  assert.ok(r2.ok, 'fromDraft 成功');
  assert.ok(seen.every((p) => p.designAck === true), 'designAck 两路均在载荷');
  const r3 = await applyWithDraftSupersede({ api }, ref, 'spec: {}', { rv: 3 });
  assert.equal(seen[2].designAck, false, '缺席 designAck=显式 false（闸词形不变）');
});

test('#304 ④独立页退役：路由重定向 + 导航零入口', () => {
  assert.match(MAIN_SRC, /\.route\('scheme-tunable', \(\) => router\.go\('obj\/Scheme\/builtin\/default'\)\)/, '#/scheme-tunable 重定向');
  assert.ok(!MAIN_SRC.includes("['scheme-tunable',"), '导航零入口');
  assert.ok(!MAIN_SRC.includes('lazyScreen(\'schemeTunable\')'), '懒加载屏退役');
  /* tunable 后端 API 保留不删（闸与审计照旧）——后端词位零改动由 Go 测试守护。 */
  const go = SRC('../../internal/apiserver/scheme_tunable.go');
  assert.match(go, /schemeTunableGet/, 'GET /v1/scheme/tunable 保留');
  assert.match(go, /schemeTunablePost/, 'POST /v1/scheme/tunable 保留');
});
