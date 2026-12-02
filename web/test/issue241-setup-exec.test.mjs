/* issue241-setup-exec.test.mjs —— #241 安装页「模拟执行还是真执行」必须一眼可辨。
 * 验收锚：① 页面头固定执行模式行（mock/docker 两态截图可辨）；② 提交按钮旁人话：
 * mock=这次不会真的装；docker 未就绪=提交前报出 socket 不可用；③ mock 提交后明确
 * 写「未实际安装」；④ 点击处理有前置闸（不只靠按钮 disabled）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import {
  setupModelOf, execModeModelOf, execModeHtml, applyHintOf,
  submitHintHtml, installMockNoteHtml, installResultHtml,
} from '../src/screens/setup.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');

const SRC = readFileSync(new URL('../src/screens/setup.js', import.meta.url), 'utf8');

test('#241 执行模式模型：缺省 mock，docker 未就绪=blocked，字段不串', () => {
  const mock = setupModelOf({});
  assert.equal(mock.execMode, 'mock');
  assert.equal(mock.execReady, false, '缺省 mock 不是真执行就绪');
  assert.equal(execModeModelOf(mock).blocked, false);

  const docker = setupModelOf({ execMode: 'docker', execReady: false, execWhy: 'socket 不可写' });
  assert.equal(docker.execMode, 'docker');
  assert.equal(docker.execReady, false);
  const x = execModeModelOf(docker);
  assert.equal(x.mode, 'docker');
  assert.equal(x.ready, false);
  assert.equal(x.blocked, true);
});

test('#241 页面头固定执行模式行：mock 与 docker 两种词形 + 稳定锚点', () => {
  const mock = execModeHtml({ execMode: 'mock' });
  assert.match(mock, /data-cc-setup-exec="mock"/);
  assert.match(mock, /执行模式/);
  assert.match(mock, /模拟/);
  assert.match(mock, /install-exec=docker/);

  const docker = execModeHtml({ execMode: 'docker', execReady: true });
  assert.match(docker, /data-cc-setup-exec="docker"/);
  assert.match(docker, /真执行/);
  assert.match(docker, /Docker Engine API/);
  assert.doesNotMatch(docker, /data-cc-setup-exec-blocked/);

  const blocked = execModeHtml({ execMode: 'docker', execReady: false, execWhy: 'Docker socket 不可写（权限不足）——加入 docker 组' });
  assert.match(blocked, /data-cc-setup-exec-blocked="1"/);
  assert.match(blocked, /socket/);
  assert.match(blocked, /docker 组/);
});

test('#241 提交旁人话：mock 明说不会真装；docker 未就绪提交前报错', () => {
  const mock = applyHintOf({ execMode: 'mock' });
  assert.equal(mock.blocked, false);
  assert.match(mock.text, /不会真的装/);
  assert.match(submitHintHtml({ execMode: 'mock' }), /data-cc-setup-mock-hint="1"/);

  const blocked = applyHintOf({ execMode: 'docker', execReady: false, execWhy: 'socket 不可写' });
  assert.equal(blocked.blocked, true);
  assert.match(blocked.text, /真执行不可用/);
  assert.match(blocked.text, /socket/);
  assert.match(submitHintHtml({ execMode: 'docker', execReady: false }), /data-cc-setup-apply-blocked="1"/);

  const ready = applyHintOf({ execMode: 'docker', execReady: true });
  assert.equal(ready.blocked, false);
  assert.match(ready.text, /拉镜像/);
});

test('#241 mock 提交后明确写「未实际安装」；真执行完成才写「安装完成」', () => {
  const doneMock = installResultHtml({ phase: 'Done', execMode: 'mock' });
  assert.match(doneMock, /未实际安装/);
  assert.match(doneMock, /data-cc-setup-not-installed="1"/);
  assert.doesNotMatch(doneMock, />安装完成</);

  const doneDocker = installResultHtml({ phase: 'Done', execMode: 'docker', execReady: true });
  assert.match(doneDocker, /安装完成/);
  assert.doesNotMatch(doneDocker, /未实际安装/);

  assert.equal(installResultHtml({ phase: 'Executing', execMode: 'mock' }), '');
  assert.match(installMockNoteHtml({ execMode: 'mock' }), /data-cc-setup-mock-note="1"/);
  assert.match(installMockNoteHtml({ execMode: 'mock' }), /不会实际安装/);
  assert.equal(installMockNoteHtml({ execMode: 'mock', phase: 'Done' }), '', '结束后由结论行说明，不叠两条提示');
  assert.equal(installMockNoteHtml({ execMode: 'docker', execReady: true }), '');
});

test('#241 入口接线：头行/提交提示/点前闸都真的进了渲染与点击路径', () => {
  assert.match(SRC, /execModeHtml\(m\)/, '页面头渲染执行模式行');
  assert.match(SRC, /submitHintHtml\(m\)/, '提交安装附近渲染人话提示');
  assert.match(SRC, /installMockNoteHtml\(m\)/, '安装步骤渲染模拟提示');
  assert.match(SRC, /installResultHtml\(m\)/, '安装结束按模式给结论');
  assert.match(SRC, /applyHintOf\(ctx\.model\)/, '点击提交前有前置就绪闸（不只靠 disabled）');
  assert.match(SRC, /applyHintOf\(m\)\.blocked \? ' disabled' : ''/, '未就绪时提交按钮 disabled');
});
