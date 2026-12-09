/* deploy_status.test.mjs —— #107 deploy-system 界面落点屏机械验收：
 * 四个声明动作在册、结论不伪造 done、版本缺席/健康读面缺席均显式未验证，
 * 零假按钮（安装/重启只声明，不摆无效可点动作）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  DEPLOY_ROUTE, declaredOps, deployOps, deployVerdicts, render,
} from '../src/screens/deploy_status.js';

function elStub() {
  return {
    innerHTML: '', isConnected: true,
    querySelector() { return null; }, querySelectorAll() { return []; },
  };
}

test('deploy-status 屏：声明四动作 + verdict 词集', () => {
  assert.equal(DEPLOY_ROUTE, 'deploy-status');
  assert.deepEqual(declaredOps().map((o) => o.op), ['install', 'restart', 'healthprobe', 'version']);
  assert.deepEqual(deployOps(), ['healthprobe', 'version']);
  assert.deepEqual(deployVerdicts(), ['done', 'blocked', 'unverified']);
});

test('render：零假动作、缺席恒未验证', () => {
  const el = elStub();
  render(el, {});
  const html = el.innerHTML;
  assert.match(html, /部署视图/);
  assert.match(html, /未验证/, '缺省 verdict=未验证，不冒充完成');
  assert.doesNotMatch(html, /data-go="(install|restart)"/, '安装/重启控制台无执行入口，不摆假按钮');
  assert.match(html, /版本未注入|正在读取版本/);
  assert.match(html, /读面未接入 · 未验证/, '健康探针缺口诚实呈现');
});
