/* provider-refs.test.mjs —— Provider 对象页的引用（ref）面板。
 *
 * 2026-12-03 用户令：「core-console/#/obj/Provider/global/feishu 界面要展示 ref」。
 * 机械验收：
 *   ① 出边：密钥引用只出 `secret:<name>` 名（明文永不出现）、connector、refs 都要列；
 *   ② 入边：显式键 `Provider/<scope>/<name>` 与 provider/providers/defaultProvider 语境键都要命中；
 *   ③ 自己不算入边；未加载正文的对象记为 skipped，不冒充「没引用」；
 *   ④ 空态说人话。
 */
import { test } from 'node:test';
import assert from 'node:assert/strict';

import { outRefsOf, inRefsOf, providerRefsHtml } from '../src/screens/provider-refs.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');

const FEISHU_YAML = `apiVersion: core/v1
kind: Provider
metadata:
  name: feishu
  scope: global
spec:
  kind: im
  auth:
    scheme: oauth2
    secret:
      source: secret:im/feishu-app
      rotation: 90d
  connector: connectops-feishu
  refs: [ops/http-api]
`;

test('出边：密钥只出引用名 + connector + 声明的 refs', () => {
  const out = outRefsOf('Provider', FEISHU_YAML);
  const byType = Object.fromEntries(out.map((r) => [r.type, r.value]));
  assert.equal(byType.secret, 'secret:im/feishu-app', '密钥引用只出 secret:<name> 词形');
  assert.equal(byType.rotation, '90d');
  assert.equal(byType.connector, 'connectops-feishu');
  assert.equal(byType.ref, 'ops/http-api');
  // 明文红线：不出现任何以 sk-/token 开头的值
  assert.ok(!/sk-[A-Za-z0-9]/.test(JSON.stringify(out)));
  // 非 Provider kind 不出出边（别把 secret 当成谁都有的字段）
  assert.deepEqual(outRefsOf('Agent', FEISHU_YAML), []);
});

test('入边：显式键与 provider 语境键都命中，自己不算', () => {
  const objs = [
    { kind: 'Provider', scope: 'global', name: 'feishu' },
    { kind: 'ServiceDesc', scope: 'stand-user-system', name: 'stand-user-system' },
    { kind: 'Agent', scope: 'global', name: 'core-headless' },
    { kind: 'ConnectorOps', scope: 'global', name: 'unrelated' },
    { kind: 'Workflow', scope: 'global', name: 'no-content' },
  ];
  const bodies = {
    'ServiceDesc/stand-user-system/stand-user-system': 'spec:\n  providers: [feishu, mail]\n',
    'Agent/global/core-headless': 'spec:\n  defaultProvider: feishu\n',
    'ConnectorOps/global/unrelated': 'spec:\n  connector: connectops-gh\n',
  };
  const contentOf = (o) => bodies[o.kind + '/' + o.scope + '/' + o.name] || '';
  const r = inRefsOf({ kind: 'Provider', scope: 'global', name: 'feishu' }, objs, contentOf);
  const names = r.rows.map((x) => x.kind + '/' + x.name);
  assert.deepEqual(names, ['Agent/core-headless', 'ServiceDesc/stand-user-system'], '按 kind 排序且不含自己');
  assert.equal(r.rows[0].how, 'provider 字段');
  assert.equal(r.rows[1].how, 'providers 列表');
  assert.equal(r.skipped, 1, '未加载正文的对象要计入 skipped');
  assert.equal(r.scanned, 3);
});

test('入边：显式键 Provider/<scope>/<name> 命中', () => {
  const objs = [{ kind: 'Workflow', scope: 'global', name: 'wf' }];
  const r = inRefsOf({ kind: 'Provider', scope: 'global', name: 'gh' }, objs,
    () => 'spec:\n  involved: [Provider/global/gh]\n');
  assert.equal(r.rows.length, 1);
  assert.equal(r.rows[0].how, '显式键');
});

test('面板：出边/入边计数 + 跳过份数如实写；空态说人话', () => {
  const out = outRefsOf('Provider', FEISHU_YAML);
  const inbound = { rows: [{ kind: 'Agent', scope: 'global', name: 'core-headless', how: 'provider 字段' }], scanned: 2, skipped: 3 };
  const html = providerRefsHtml({ kind: 'Provider', scope: 'global', name: 'feishu' }, out, inbound);
  assert.ok(html.includes('data-provider-refs'));
  assert.ok(html.includes('出边 4') || html.includes('出边 5'), '出边计数要在标题上');
  assert.ok(html.includes('入边 1'));
  assert.ok(html.includes('未加载未参与'), '未加载正文必须如实标注');
  assert.ok(html.includes('secret:im/feishu-app'));
  // 两边都空
  const empty = providerRefsHtml({ name: 'x' }, [], { rows: [], scanned: 0, skipped: 0 });
  assert.ok(empty.includes('没有声明出边') && empty.includes('没有对象引用它'));
});

test('行尾注释不影响出边抽取（真实部署里 source 常带 # 说明）', () => {
  const yaml = `spec:
  auth:
    secret:
      source: "secret:feishu/app-secret"   # 真实密钥只存部署侧 secretstore
      rotation: 90d
  connector: connectops-feishu   # 走本仓飞书 ConnectorOps
`;
  const out = outRefsOf('Provider', yaml);
  const byType = Object.fromEntries(out.map((r) => [r.type, r.value]));
  assert.equal(byType.secret, 'secret:feishu/app-secret', '带行尾注释的 source 必须抽得到');
  assert.equal(byType.connector, 'connectops-feishu', '带行尾注释的 connector 必须抽得到');
});
