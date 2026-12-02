/* issue240-setup-spec.test.mjs —— #240 推荐组件必须是可执行规格。
 * 验收锚：① 镜像可拉取性可见（缺失红、未校验灰）；② containerPort 与宿主 ports 分列；
 * ③ 端口/卷/环境变量/健康路径随组件显示；④ 第 4 步可就地改 JSON 并先校验再提交。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import {
  componentSpecOf, componentsJsonOf, componentImageBadgeHtml, componentSpecLineHtml,
  componentWarningsHtml, componentSpecEditorHtml, submitComponentsOf,
} from '../src/screens/setup.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');

const SRC = readFileSync(new URL('../src/screens/setup.js', import.meta.url), 'utf8');

test('#240 组件规格模型：镜像状态/容器端口/宿主端口/卷/环境/健康路径分列', () => {
  const x = componentSpecOf({
    name: 'web', image: 'nginx:alpine', imageState: 'missing',
    ports: [18099], containerPort: 80, healthPath: '/',
    volumes: ['web-data:/usr/share/nginx/html'], env: ['TZ=Asia/Shanghai'],
    warnings: ['宿主端口 80 已被占用'],
  });
  assert.equal(x.missing, true);
  assert.equal(x.imageState, 'missing');
  assert.equal(x.containerPort, 80);
  assert.deepEqual(x.ports, [18099]);
  assert.equal(x.healthPath, '/');
  assert.equal(x.volumes.length, 1);
  assert.equal(x.env.length, 1);
  assert.equal(x.warnings.length, 1);

  assert.equal(componentSpecOf({ imageState: 'ok' }).imageState, 'ok');
  assert.equal(componentSpecOf({}).imageState, 'unknown', '缺席=未校验，不冒充 ok');
});

test('#240 镜像徽标：missing 标红可改，ok 标绿，unknown 灰', () => {
  assert.match(componentImageBadgeHtml({ imageState: 'missing' }), /data-cc-setup-image="missing"/);
  assert.match(componentImageBadgeHtml({ imageState: 'missing' }), /镜像不存在/);
  assert.match(componentImageBadgeHtml({ imageState: 'ok' }), /data-cc-setup-image="ok"/);
  assert.match(componentImageBadgeHtml({}), /data-cc-setup-image="unknown"/);
  assert.match(componentImageBadgeHtml({}), /未校验/);
});

test('#240 规格行摊开容器端口/宿主端口/健康路径/卷/环境', () => {
  const html = componentSpecLineHtml({
    containerPort: 80, ports: [18099], healthPath: '/healthz',
    volumes: ['a:/a'], env: ['K=V'],
  });
  assert.match(html, /容器端口 80/);
  assert.match(html, /宿主端口 18099/);
  assert.match(html, /健康路径 \/healthz/);
  assert.match(html, /卷 1/);
  assert.match(html, /环境变量 1/);
});

test('#240 自动修正必须标黄可改（端口被占/镜像未校验）', () => {
  const html = componentWarningsHtml({ warnings: ['宿主端口 80 已被占用，已从推荐中移除'] });
  assert.match(html, /setup-warn/);
  assert.match(html, /80 已被占用/);
  assert.equal(componentWarningsHtml({}), '');
});

test('#240 第 4 步就地编辑 JSON，草稿优先且提交前可解析', () => {
  const comps = [{ name: 'web', image: 'nginx:alpine', ports: [18099], containerPort: 80 }];
  const json = componentsJsonOf(comps);
  assert.match(json, /"containerPort": 80/);
  const editor = componentSpecEditorHtml(comps);
  assert.match(editor, /data-cc-setup-spec="1"/);
  assert.match(editor, /data-json="components"/);
  assert.match(editor, /data-act="validate"/);
  assert.match(editor, /containerPort/);

  const draft = '[{"name":"web","image":"nginx:alpine","ports":[18098]}]';
  assert.match(componentSpecEditorHtml(comps, draft), /18098/, '草稿必须留在编辑区，不被重绘清空');

  const submitted = submitComponentsOf(comps, draft);
  assert.equal(submitted[0].ports[0], 18098);
  assert.deepEqual(submitComponentsOf(comps, ''), comps);
  assert.equal(submitComponentsOf(comps, '{not json'), null, '非法 JSON 必须显式失败而不是静默用旧值');
});

test('#240 入口接线：渲染规格编辑器 + 校验端点 + 编辑后先校验再提交', () => {
  assert.match(SRC, /componentSpecEditorHtml\(r\.components \|\| \[\], WIZ\.componentsDraft\)/, '推荐页渲染编辑区');
  assert.match(SRC, /componentImageBadgeHtml\(c\)/, '组件行渲染镜像状态');
  assert.match(SRC, /componentSpecLineHtml\(c\)/, '组件行渲染端口/卷/健康路径');
  assert.match(SRC, /componentWarningsHtml\(c\)/, '组件行渲染标黄警告');
  assert.match(SRC, /\/v1\/setup\/components\/validate/, '页面调用服务端复验端点');
  assert.match(SRC, /data-json="components"/, '有稳定草稿锚点');
  assert.match(SRC, /act === 'validate'/, '校验按钮有处理');
});
