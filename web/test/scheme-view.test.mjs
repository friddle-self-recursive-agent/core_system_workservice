import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  schemeViewHtml, schemeEditTargetOf, mountSchemeView, schemeDetailsHtml,
} from '../src/screens/settings-scheme-view.js';

const OPTS = {
  ref: 'Scheme/builtin/default',
  description: '示例',
  fields: [
    { path: 'spec.runtime.timeout', label: '超时', value: '30s', help: '时长' },
    { path: 'spec.runtime.enabled', label: '开关', value: true, hotReload: true },
    { path: 'spec.provider', label: '服务', value: 'Provider/global/llm-main' },
    { path: 'spec.disabled', label: '停用', value: false },
  ],
  document: { spec: { runtime: { timeout: '30s' } } },
  route: 'doc/Scheme/builtin/default',
};

test('#方案组件：结构化分组默认全折叠（无 open 属性），逐个点击才展开', () => {
  const html = schemeViewHtml(OPTS);
  assert.match(html, /<details class="settings-scheme-group"><summary>/, '分组 details 在场');
  assert.doesNotMatch(html, /<details class="settings-scheme-group"[^>]*\bopen\b/, '分组默认零 open（全折叠）');
  assert.doesNotMatch(html, /<details class="settings-scheme-text"[^>]*\bopen\b/, '旧「文字版置顶展开」词形退役');
});

test('#方案组件：右侧=自适应高度只读 textarea 落 YAML 全文', () => {
  const html = schemeViewHtml(OPTS);
  assert.match(html, /<textarea class="scheme-yaml-text" readonly spellcheck="false" data-scheme-yaml>/, 'textarea 词形在场');
  assert.match(html, /spec:\n/, 'YAML 全文入 textarea');
  assert.doesNotMatch(html, /<pre class="md-pre"><code>/, '旧 pre 词形退役');
});

test('#方案组件：值映射——bool→开关词形；ref 词形→data-go 链接 chip（doc/:kind/:scope/:name）', () => {
  const html = schemeViewHtml(OPTS);
  assert.match(html, />开启</, 'true→开启');
  assert.match(html, />关闭</, 'false→关闭');
  assert.match(html, /data-go="doc\/Provider\/global\/llm-main"/, 'ref→对象文档深链');
  assert.match(html, /href="#\/doc\/Provider\/global\/llm-main"/, '链接 href 与 data-go 同路由');
  assert.match(html, /timeout/, '路径 code 在场');
});

test('#方案组件：「在会话中编辑」钮=ref 结构化目标 JSON（data-scheme-edit），compare 模式不画', () => {
  const html = schemeViewHtml(OPTS);
  const m = html.match(/data-scheme-edit='([^']+)'/);
  assert.ok(m, '编辑钮在场');
  const target = JSON.parse(m[1].replace(/&quot;/g, '"').replace(/&#39;/g, "'"));
  assert.deepEqual(target, { kind: 'Scheme', scope: 'builtin', name: 'default', path: 'default', label: 'Scheme/builtin/default' });
  const cmp = schemeViewHtml({ ...OPTS, compare: true, fields: [{ path: 'spec.a', label: 'A', value: 1, next: 2 }] });
  assert.doesNotMatch(cmp, /data-scheme-edit/, 'compare（预览变更）不画编辑钮');
  assert.match(cmp, /修改值/, 'compare 画修改值列');
});

test('#方案组件：schemeEditTargetOf——ref 词形才给目标，杂值=null（零编造）', () => {
  assert.deepEqual(schemeEditTargetOf('Scheme/builtin/default')?.kind, 'Scheme');
  assert.equal(schemeEditTargetOf('not-a-ref'), null);
  assert.equal(schemeEditTargetOf(''), null);
  assert.equal(schemeEditTargetOf(null), null);
});

test('#方案组件：mountSchemeView 内嵌 mount——textarea 自适应高度已执行（inline height 样式）', () => {
  const ta = { style: {}, scrollHeight: 260, value: 'spec: {}\n', addEventListener() {} };
  const host = {
    innerHTML: '',
    firstChild: null,
    querySelector(sel) {
      if (sel === '[data-scheme-yaml]') return ta;
      return null;
    },
    querySelectorAll() { return []; },
    closest() { return null; },
  };
  host.innerHTML = schemeViewHtml(OPTS);
  host.firstChild = { querySelectorAll() { return []; }, querySelector: host.querySelector, closest: host.closest };
  const out = mountSchemeView(host, OPTS);
  assert.ok(out, 'mount 返回节点');
  assert.match(String(ta.style.height), /260px/, '自适应高度按 scrollHeight 撑开');
});

test('#方案组件：back-compat——schemeDetailsHtml 仍输出同版型（旧调用面不断）', () => {
  const html = schemeDetailsHtml(OPTS);
  assert.match(html, /scheme-view-cols/, '双栏版型在场');
  assert.match(html, /settings-scheme-group/, '结构化分组在场');
});

test('R-UX-17 ref 详情：声明对象→data-scheme-view-mount 载荷（平铺字段卡退役）', async () => {
  const { refDetailHtml } = await import('../src/screens/ref-detail.js');
  const html = refDetailHtml('apiVersion: core/v1\nkind: Template\nmetadata:\n  name: wf-x\nspec:\n  a: 1', { kind: 'Template', scope: 'global', name: 'wf-x' });
  assert.match(html, /data-scheme-view-mount/, '声明对象=组件挂载锚');
  assert.match(html, /data-scheme-payload=/, '载荷在册');
  assert.doesNotMatch(html, /data-md-cards/, '平铺字段卡退役');
  const prose = refDetailHtml('# 散文文档\n\n正文段落。', { kind: 'Doc', scope: 'global', name: 'd' });
  assert.doesNotMatch(prose, /data-scheme-view-mount/, '散文不走 scheme 组件');
});
