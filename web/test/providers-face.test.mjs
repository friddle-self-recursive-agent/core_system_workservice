/* providers-face.test.mjs —— Provider 面（能力→Provider→Skill 缓存）。
 *
 * 设计依据：core_system/concepts/provider.md 规则 8（能力→Provider→Skill 缓存；契约变更 →
 * 缓存默认作废）+ 规则 1（Provider 变更走人审）。机械验收：
 *   ① 清单归一化（{objects}/{items}/数组；坏行不冒充）；
 *   ② 能力面把 auth/config/models/档位/任务映射 解析成可读行，密钥只出引用名；
 *   ③ 技能缓存只认带 provider 出处的条目，失效条目排在后面且写明因由；
 *   ④ 本面**只读**：不改声明、不建 Provider（不出现 apply/写入控件）。
 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import {
  PROVIDERS_ROUTE, providerRowsOf, capabilityOf, capabilityRows, tierRows,
  skillCacheRowsOf, cacheSummaryOf, providerListHtml, providerDetailHtml,
} from '../src/screens/providers-model.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');
const SRC = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');

const PROVIDER_YAML = `apiVersion: core/v1
kind: Provider
metadata:
  name: openai-default
  scope: global
  resourceVersion: 9
spec:
  kind: openai
  trustLevel: trusted
  auth:
    scheme: bearer
    secret:
      source: secret:llm/magpie-key
      rotation: manual
  config:
    baseUrl: https://magpie.example/v1
    models:
      - auto/deepseek-v4.1-flash
    modelTiers:
      low: auto/deepseek-v4.1-flash
      high: auto/deepseek-v4.1-flash
    taskModelMapping:
      ops_core_inner_agent: auto/deepseek-v4.1-flash
`;

test('清单归一化：三种入参形态 + 坏行不冒充', () => {
  assert.equal(PROVIDERS_ROUTE, 'providers');
  const a = providerRowsOf({ objects: [{ name: 'gh', resourceVersion: 4 }, { name: '' }, null] });
  assert.deepEqual(a.map((r) => r.name), ['gh']);
  assert.equal(a[0].rv, 4);
  assert.deepEqual(providerRowsOf({ items: [{ name: 'mail' }] }).map((r) => r.name), ['mail']);
  assert.deepEqual(providerRowsOf([{ name: 'b' }, { name: 'a' }]).map((r) => r.name), ['a', 'b']);
  assert.deepEqual(providerRowsOf(null), []);
});

test('能力面：auth/config/models/档位/任务映射 全部可读；密钥只出引用名', () => {
  const cap = capabilityOf(PROVIDER_YAML);
  assert.equal(cap.name, 'openai-default');
  assert.equal(cap.kind, 'openai');
  assert.equal(cap.authScheme, 'bearer');
  assert.equal(cap.secretRef, 'secret:llm/magpie-key');
  assert.equal(cap.baseUrl, 'https://magpie.example/v1');
  assert.deepEqual(cap.models, ['auto/deepseek-v4.1-flash']);
  assert.equal(cap.tiers.low, 'auto/deepseek-v4.1-flash');
  assert.equal(cap.tiers.standard, '');
  const labels = capabilityRows(cap).map((r) => r.label).join('|');
  assert.ok(labels.includes('Base 地址'), 'Base 地址必须在能力面');
  assert.ok(labels.includes('可用模型'), '模型清单必须在能力面');
  assert.ok(labels.includes('密钥引用'), '密钥引用必须在能力面');
  // 明文永不出现（规则 2）：能力面只出 secret:<name> 引用名。
  const html = providerDetailHtml({ name: 'openai-default', scope: 'global', rv: 9 }, cap, []);
  assert.ok(html.includes('secret:llm/magpie-key'));
  assert.ok(!/sk-[A-Za-z0-9]/.test(html));
  assert.deepEqual(tierRows(cap).map((r) => r.tier), ['low', 'high']);
  assert.equal(cap.mapping[0].task, 'ops_core_inner_agent');
});

test('能力面：YAML 不可解析=空能力，不编造字段', () => {
  const cap = capabilityOf('这不是 YAML: [');
  assert.equal(cap.baseUrl, '');
  assert.deepEqual(cap.models, []);
  assert.deepEqual(capabilityRows(cap), []);
});

test('技能缓存：只认带 provider 出处的条目；失效条目标明因由并排后', () => {
  const rows = skillCacheRowsOf({
    items: [
      { name: 'gh-repo-push', provider: 'gh', sourceOps: 'connectops-gh/repo-push', origin: 'provider-cache', providerRv: 4, stale: false, when: '合并提交' },
      { name: 'gh-issue-comment', provider: 'gh', sourceOps: 'connectops-gh/issue-comment', origin: 'provider-cache', providerRv: 3, stale: true, staleReason: 'provider-rv-changed' },
      { name: 'hand-written', description: '人写的' }, // 无 provider 出处 → 不进 Provider 面
    ],
  });
  assert.deepEqual(rows.map((r) => r.name), ['gh-repo-push', 'gh-issue-comment']);
  assert.equal(rows[1].stale, true);
  assert.equal(rows[1].staleReason, 'provider-rv-changed');
  assert.deepEqual(cacheSummaryOf(rows), { total: 2, fresh: 1, stale: 1 });

  const html = providerDetailHtml({ name: 'gh', scope: 'global', rv: 4 }, capabilityOf(''), rows);
  assert.ok(html.includes('已失效'), '失效条目要有明确词形');
  assert.ok(html.includes('provider-rv-changed'), '失效因由必须可见（证据留痕）');
  assert.ok(html.includes('在册 2'), '汇总行要报在册数');
});

test('本面只读：不出现 Provider 写入控件（改声明走人审）', () => {
  const src = SRC('../src/screens/providers.js');
  assert.ok(!/api\.apply\s*\(/.test(src), 'Provider 面不得有 apply 写通路');
  assert.ok(!/data-provider-create|新建 Provider/.test(src), 'Provider 面不得提供建 Provider 表单');
  assert.ok(src.includes('只读展示'), '页面必须明示只读口径');
  const html = providerDetailHtml({ name: 'gh', scope: 'global', rv: 1 }, capabilityOf(PROVIDER_YAML), []);
  assert.ok(html.includes('Provider 变更走人审'), '能力面要写明变更走人审');
  assert.ok(!/<button/.test(html), '详情区不得出现写按钮');
});

test('空态：没有 Provider / 没有缓存都说人话，不冒充', () => {
  assert.ok(providerListHtml([], '').includes('还没有 Provider'));
  assert.ok(providerDetailHtml(null, null, []).includes('选左边一个 Provider'));
  const emptyCache = providerDetailHtml({ name: 'gh', scope: 'global', rv: 1 }, capabilityOf(PROVIDER_YAML), []);
  assert.ok(emptyCache.includes('首次调用成功后自动沉淀'));
});
