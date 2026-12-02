/* issue243-setup-self-install.test.mjs —— #243 向导必须能装「本系统自身」，且已装机器走升级。
 * 验收锚：① 内置自装模板在第 4 步置顶可辨（name/镜像/digest/端口/卷/参数都来自后端）；
 * ② 已装完成的页面给出「升级本系统」，先确认停机窗口再提交；③ 入口真的接 /v1/setup/upgrade。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import {
  componentSpecOf, componentSelfBadgeHtml, upgradePanelHtml, setupModelOf, installResultHtml,
} from '../src/screens/setup.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');

const SRC = readFileSync(new URL('../src/screens/setup.js', import.meta.url), 'utf8');

const SELF = {
  name: 'cored', image: 'ghcr.io/friddle-self-recursive-agent/cored@sha256:abc',
  selfInstall: true, builtin: true, imageDigest: 'sha256:abc', networkMode: 'host',
  ports: [36711], containerPort: 36711, healthPath: '/v1/version',
  volumes: ['cored-docs:/data/docs', 'cored-ops:/data/ops', 'cored-scheme:/data/scheme'],
  env: ['CORE_SYSTEM_ADDR=0.0.0.0:36711'],
};

test('#243 自装模板视图：内置/自身/digest/网络模式都能上屏', () => {
  const x = componentSpecOf(SELF);
  assert.equal(x.selfInstall, true);
  assert.equal(x.imageDigest, 'sha256:abc');
  assert.equal(x.networkMode, 'host');
  assert.equal(x.containerPort, 36711);
  assert.equal(x.healthPath, '/v1/version');
  assert.equal(componentSpecOf({ builtin: true }).selfInstall, true, 'builtin 也是内置模板');
});

test('#243 第 4 步自装条目有稳定徽标（不是模型编的周边件）', () => {
  const html = componentSelfBadgeHtml(SELF);
  assert.match(html, /data-cc-setup-self="item"/);
  assert.match(html, /装本系统自身/);
  assert.equal(componentSelfBadgeHtml({ name: 'nginx' }), '', '非自装组件不挂该徽标');
});

test('#243 升级面板：只在已装完成时出现，先确认停机窗口', () => {
  assert.equal(upgradePanelHtml({ initialized: false, phase: 'Done', execMode: 'docker' }, false), '');
  assert.equal(upgradePanelHtml({ initialized: true, phase: 'Executing', execMode: 'docker' }, false), '');
  assert.equal(upgradePanelHtml({ initialized: true, phase: 'Done', running: true, execMode: 'docker' }, false), '');
  assert.equal(upgradePanelHtml({ initialized: true, phase: 'Done', execMode: 'mock' }, false), '', '模拟完成不能冒充已安装');

  const idle = upgradePanelHtml({ initialized: true, phase: 'Done', execMode: 'docker' }, false);
  assert.match(idle, /data-cc-setup-upgrade="1"/);
  assert.match(idle, /data-act="upgrade"/);
  assert.match(idle, /升级本系统/);
  assert.match(idle, /数据卷不动/);

  const confirm = upgradePanelHtml({ initialized: true, phase: 'Done', execMode: 'docker' }, true);
  assert.match(confirm, /data-cc-setup-upgrade-confirm="1"/);
  assert.match(confirm, /确认停机窗口/);
  assert.match(confirm, /30 秒/);
  assert.match(confirm, /data-act="upgrade-confirm"/);
  assert.match(confirm, /data-act="upgrade-cancel"/);
});

test('#243 升级完成/模拟未升级的结论词形可辨', () => {
  const done = installResultHtml({ phase: 'Done', execMode: 'docker', upgrade: true });
  assert.match(done, /升级完成/);
  assert.doesNotMatch(done, /安装完成/);
  const mock = installResultHtml({ phase: 'Done', execMode: 'mock', upgrade: true });
  assert.match(mock, /未实际升级/);
  assert.match(mock, /data-cc-setup-not-installed="1"/);
});

test('#243 state 模型保留 upgrade 标记', () => {
  assert.equal(setupModelOf({ initialized: true, upgrade: true }).upgrade, true);
  assert.equal(setupModelOf({}).upgrade, false);
});

test('#243 入口接线：组件行自装徽标 + 升级面板 + 确认后真调升级端点', () => {
  assert.match(SRC, /componentSelfBadgeHtml\(c\)/, '第 4 步组件行渲染自装徽标');
  assert.match(SRC, /upgradePanelHtml\(m, WIZ\.confirmUpgrade\)/, '安装页渲染升级面板');
  assert.match(SRC, /\/v1\/setup\/upgrade/, '确认升级调用后端升级端点');
  assert.match(SRC, /act === 'upgrade-confirm'/, '确认停机窗口有独立动作');
  assert.match(SRC, /act === 'upgrade-cancel'/, '可取消升级');
});
