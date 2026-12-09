/* issue432-save-restart.test.mjs —— #432 保存+自动重启按钮断言（web 侧）。
 *
 * 锁定口径：
 *   ① 系统页=调度并发三值表单（maxConcurrent/perService/perRepo）+注释行；
 *   ② 「保存并重启」按钮在位；二次确认正文展示将中断的 running run 数；
 *   ③ admin-only：非 admin 主体面板不可见（需 admin 角色）；
 *   ④ 保存只 POST 差异叶子；409 no-supervisor 诚实词形「需手动拉起」；
 *   ⑤ commit 轮询判据：commit 变化=就绪；超时=诚实失败词形；
 *   ⑥ 源码锚：api.js 两端点 + main.js 路由/导航在位。
 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import {
  isAdminRoles, isAdminSubjectJson, concurrencyPanelHtml,
  collectConcurrencyForm, diffConcurrency, restartConfirmBody, pollVersionCommit,
} from '../src/screens/system.js';

const SYS_SRC = readFileSync(new URL('../src/screens/system.js', import.meta.url), 'utf8');
const API_SRC = readFileSync(new URL('../src/core/api.js', import.meta.url), 'utf8');
const MAIN_SRC = readFileSync(new URL('../src/main.js', import.meta.url), 'utf8');

const TUNABLE_OK = {
  writable: true,
  source: '/home/x/scheme-runtime.yaml',
  values: { taskScheduler: { enabled: true, maxConcurrent: 14, perService: 10, perRepo: 10, maxAttempts: 2 } },
};

test('#432 admin 角色判定：global/admin 字面量与 role/ 前缀同认；解析失败 fail-closed', () => {
  assert.equal(isAdminRoles(['global/admin']), true);
  assert.equal(isAdminRoles(['role/global/admin']), true);
  assert.equal(isAdminRoles(['role/devtools-viewer']), false);
  assert.equal(isAdminRoles([]), false);
  assert.equal(isAdminSubjectJson('{"user":"a","roles":["global/admin"]}'), true);
  assert.equal(isAdminSubjectJson('{"user":"a","roles":["role/ops"]}'), false);
  assert.equal(isAdminSubjectJson('not-json'), false, '坏 JSON=非 admin（不猜）');
});

test('#432 非 admin：面板不可见（需 admin 角色词形，零表单零按钮）', () => {
  const html = concurrencyPanelHtml(TUNABLE_OK, { admin: false });
  assert.match(html, /data-sys-nonadmin/);
  assert.match(html, /admin 角色/);
  assert.ok(!html.includes('data-sys-restart'), '非 admin 不渲染重启按钮');
  assert.ok(!html.includes('data-sys-leaf'), '非 admin 不渲染表单');
});

test('#432 调度并发面板：三值表单+注释行+保存/保存并重启按钮', () => {
  const html = concurrencyPanelHtml(TUNABLE_OK, { admin: true });
  for (const leaf of ['maxConcurrent', 'perService', 'perRepo']) {
    assert.match(html, new RegExp('data-sys-leaf="' + leaf + '"'), leaf + ' 输入在位');
    assert.match(html, new RegExp('value="' + (leaf === 'maxConcurrent' ? 14 : leaf === 'perService' ? 10 : 10) + '"'));
  }
  assert.match(html, /全局并发上限/, '注释行（字段说明）在位');
  assert.match(html, /同仓并发上限/, 'perRepo 注释行在位');
  assert.match(html, /data-sys-save/, '保存按钮在位');
  assert.match(html, /保存并重启/, '#432 一体按钮在位');
  assert.match(html, /data-sys-restart/, '');
});

test('#432 collectConcurrencyForm/diffConcurrency：只收差异叶子；空串不参与', () => {
  const el = {
    querySelectorAll: () => [
      { getAttribute: () => 'maxConcurrent', value: '3' },
      { getAttribute: () => 'perService', value: '10' }, // 与 base 相同=不收
      { getAttribute: () => 'perRepo', value: '' },      // 未填=不收
    ],
  };
  const now = collectConcurrencyForm(el);
  const changes = diffConcurrency({ maxConcurrent: 14, perService: 10, perRepo: 10 }, now);
  assert.deepEqual(changes, { maxConcurrent: 3 });
});

test('#432 二次确认正文：展示将中断的 running run 数 + supervisor 词形 + 变更清单', () => {
  const body = restartConfirmBody(2, true, { maxConcurrent: 3 });
  assert.match(body, /2 个 running run/, '将中断的 running run 数在正文');
  assert.match(body, /config-restart/, '留痕词形告知');
  assert.match(body, /自动拉起/, '有 supervisor=自动拉起词形');
  assert.match(body, /maxConcurrent=3/, '将保存的变更在正文');
  const nosup = restartConfirmBody(0, false, {});
  assert.match(nosup, /需手动拉起/, '无 supervisor=诚实警告');
});

test('#432 pollVersionCommit：commit 变化=就绪；超时=诚实失败', async () => {
  const ok = await pollVersionCommit(async () => ({ ok: true, data: { commit: 'newsha' } }), 'oldsha', { intervalMs: 1, timeoutMs: 300 });
  assert.deepEqual(ok, { ok: true, commit: 'newsha' });
  const to = await pollVersionCommit(async () => ({ ok: true, data: { commit: 'same' } }), 'same', { intervalMs: 1, timeoutMs: 30 });
  assert.deepEqual(to, { ok: false, reason: 'timeout' });
  const degraded = await pollVersionCommit(async () => ({ ok: true, data: { commit: '' } }), '', { intervalMs: 1, timeoutMs: 300 });
  assert.equal(degraded.ok, true, 'prev 缺席=面恢复降级判据（连续 200 即就绪）');
});

test('#432 源码锚：api 两端点 + 路由/导航在位；原生 confirm 零出现', () => {
  assert.match(API_SRC, /systemRestartPreview/, 'GET /v1/system/restart 预读端点在位');
  assert.match(API_SRC, /systemRestart/, 'POST /v1/system/restart 端点在位');
  assert.match(MAIN_SRC, /'system', lazyScreen\('system'\)/, '#/system 路由在位');
  assert.match(MAIN_SRC, /\['system', '系统', '☷'\]/, '系统组导航入口在位');
  assert.ok(!/window\.confirm|[^.]confirm\(/.test(SYS_SRC), '确认交互走 confirmModal（原生框禁用纪律）');
  assert.match(SYS_SRC, /no-supervisor|需手动拉起/, '无 supervisor 诚实词形在前端前置拦截');
});
