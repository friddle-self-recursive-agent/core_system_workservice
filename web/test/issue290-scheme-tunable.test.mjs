/* issue290-scheme-tunable.test.mjs —— #290 scheme 可调字段编辑屏机械验收：
 * ① 屏 HTML：白名单表单（int 输入/bool 勾选、当前值预填、热生效徽标、desc）；
 * ② writable=false 禁用输入并明示只读原因；
 * ③ GET 失败=诚实错误态（不冒充空表单）；
 * ④ diff 快照：只 POST 变更字段（int 空串跳过、同值零变更）；
 * ⑤ 路由/导航接线：main.js 注册 #/scheme-tunable + 侧栏条目。
 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import {
  schemeTunableScreenHtml, tunableDiffValues, tunableCollectForm, SCHEME_TUNABLE_ROUTE,
} from '../src/screens/scheme-tunable.js';

const SRC = (rel) => readFileSync(new URL(rel, import.meta.url), 'utf8');
const MAIN_SRC = SRC('../src/main.js');

const FIXTURE = {
  fields: [
    { path: 'taskScheduler.enabled', type: 'bool', hotReload: true, desc: '任务调度器总开关' },
    { path: 'taskScheduler.maxConcurrent', type: 'int', min: 1, hotReload: true, desc: '全局并发上限' },
    { path: 'taskScheduler.perService', type: 'int', min: 1, hotReload: true, desc: '同服务并发上限' },
    { path: 'taskScheduler.perRepo', type: 'int', min: 1, hotReload: true, desc: '同仓并发上限' },
    { path: 'taskScheduler.maxAttempts', type: 'int', min: 1, hotReload: true, desc: '失败重试上限' },
  ],
  values: { taskScheduler: { enabled: true, maxConcurrent: 10, perService: 6, perRepo: 6, maxAttempts: 2 } },
  hotReload: true,
  writable: true,
  source: '/home/friddle/core-ops/scheme-runtime.yaml',
};

test('#290 ①白名单表单：5 叶、当前值预填、热生效徽标、desc、来源词形', () => {
  const html = schemeTunableScreenHtml(FIXTURE);
  assert.equal((html.match(/data-st-row=/g) || []).length, 5);
  assert.match(html, /data-st-leaf="enabled"[^>]*checked/, 'bool 勾选预填当前值 true');
  assert.match(html, /data-st-leaf="perService"[^>]*value="6"/, 'int 输入预填当前值 6');
  assert.match(html, /data-st-leaf="maxConcurrent"[^>]*value="10"/);
  assert.equal((html.match(/data-st-hot/g) || []).length, 5, '全字段热生效徽标');
  assert.match(html, /min="1"/, 'int 下界 Min=1');
  assert.match(html, /全局并发上限/, 'desc 上屏');
  assert.match(html, /scheme-runtime\.yaml/, '来源词形可见');
  assert.match(html, /data-st-save/, '保存入口');
});

test('#290 ②writable=false：输入禁用 + 只读原因明示', () => {
  const html = schemeTunableScreenHtml({ ...FIXTURE, writable: false, readOnlyReason: '只读部署：写面未开启（cored 缺 --allow-apply）' });
  assert.match(html, /data-st-readonly[^>]*>只读部署：写面未开启/, '只读原因原样呈现');
  assert.equal((html.match(/ disabled/g) || []).length >= 7, true, '输入+按钮全部禁用');
  assert.match(html, /data-st-save disabled/, '保存禁用');
});

test('#290 ③GET 失败=诚实错误态，零表单冒充', () => {
  const html = schemeTunableScreenHtml(null, { error: '405 · 只读部署' });
  assert.match(html, /data-st-error[^>]*>scheme 可调字段读取失败：405 · 只读部署/, '错误词面原样呈现');
  assert.doesNotMatch(html, /data-st-leaf=/, '不冒充空表单');
});

test('#290 ④diff 快照：只 POST 变更字段；空串/同值跳过', () => {
  const base = FIXTURE.values.taskScheduler;
  assert.deepEqual(
    tunableDiffValues(base, { enabled: true, maxConcurrent: '14', perService: '10', perRepo: '', maxAttempts: '2' }),
    { maxConcurrent: 14, perService: 10 },
    '只收变更 int 叶（数值化）；同值/空串不动',
  );
  assert.deepEqual(tunableDiffValues(base, { enabled: false }), { enabled: false }, 'bool 翻转是变更');
  assert.deepEqual(tunableDiffValues(base, { enabled: true }), {}, 'bool 同值零变更');
  assert.deepEqual(tunableDiffValues(null, { perRepo: '10' }), { perRepo: 10 }, '无快照基准仍可改');
});

test('#290 ④表单收集：bool→布尔、int→词形字符串（提交侧统一）', () => {
  const root = {
    querySelectorAll: () => [
      { getAttribute: (k) => (k === 'data-st-leaf' ? 'enabled' : 'bool'), checked: true },
      { getAttribute: (k) => (k === 'data-st-leaf' ? 'perRepo' : 'int'), value: ' 10 ' },
    ],
  };
  assert.deepEqual(tunableCollectForm(root), { enabled: true, perRepo: '10' });
  assert.equal(SCHEME_TUNABLE_ROUTE, 'scheme-tunable');
});

test('#290 ⑤→#304 接线翻转：路由=重定向到 Scheme 对象编辑器；加载器与侧栏条目退役', () => {
  /* #304（2026-12-06 用户令「能编辑就行，不需要单独出来」）：独立页退役——
   * 导航零入口；#/scheme-tunable 深链重定向 #/obj/Scheme/builtin/default；
   * screens/scheme-tunable.js 保留纯函数（元信息表/diff）供对象编辑器复用。 */
  assert.doesNotMatch(MAIN_SRC, /schemeTunable: \(\) => import\('\.\/screens\/scheme-tunable\.js'\)/, '动态加载器退役');
  assert.match(MAIN_SRC, /\.route\('scheme-tunable', \(\) => router\.go\('obj\/Scheme\/builtin\/default'\)\)/, '#/scheme-tunable 重定向路由');
  assert.doesNotMatch(MAIN_SRC, /\['scheme-tunable', 'scheme 可调', '⚙'\]/, '侧栏条目退役');
  assert.match(MAIN_SRC, /#304：scheme 可调字段独立页退役/, '#304 注记在册');
});
