/* issue474-dev-header-once.test.mjs —— #474 dev 工作台双页头修复验收：
 * 页头「dev 工作台/正在跑什么…」只渲染一次——screenHead 只在 devShellHtml（壳层），
 * renderDevHtml（注水体）零 screenHead；壳+注水拼接后 h1 词形全集恰好一次。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { setLocale } from '../src/core/i18n.js';
import { devShellHtml, renderDevHtml } from '../src/screens/dev-overview.js';
import { buildDevViewModel } from '../src/screens/dev-status.js';

setLocale('zh');

test('#474 dev 工作台单页头：壳层 screenHead 一次 + 注水体零 screenHead', () => {
  const shell = devShellHtml();
  const vm = buildDevViewModel({
    listRes: { ok: true, data: { metrics: [], total: 0 } },
    queryResults: {}, versionRes: null,
    runs: [], sessions: [], deliveries: null,
  });
  const body = renderDevHtml(vm);
  const count = (s, re) => (s.match(re) || []).length;
  assert.equal(count(shell, /dev 工作台/g), 1, '壳层页头恰好一次');
  assert.equal(count(body, /dev 工作台/g), 0, '注水体零页头（不与壳层叠加）');
  const joined = shell.replace(/<div data-dev-body>[\s\S]*?<\/div>/, '<div data-dev-body>' + body + '</div>');
  assert.equal(count(joined, /dev 工作台/g), 1, '拼接后整页页头恰好一次');
});
