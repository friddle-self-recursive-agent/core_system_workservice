/* issue473-enabled-chip.test.mjs —— #473 workflow「生效 启用/停用」chip 同源劈叉收口：
 *   ① 清单屏 chip 与详情页/引擎判定面同读 wfEnabledOf（effective → objects global 行 → spec → 缺省启用）；
 *   ② 清单屏不再各自 ad-hoc 解析（旧三段回退读不到聚合行 objects[].enabled——enabled=false 显示成「启用」）。
 * 机械锚测口径（同 issue376 系——源码词形断言 + 纯函数直测）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const read = (p) => readFileSync(fileURLToPath(new URL('../src/' + p, import.meta.url)), 'utf8');
const listSrc = read('screens/workflow-list-screen.js');

test('#473 ① 清单屏 chip 同源读 wfEnabledOf（与详情页/引擎判定面同一生效值）', () => {
  assert.match(listSrc, /import \{ wfEnabledOf \} from '\.\/workflow-manage\.js';/, '清单屏引入 manage 单点生效值读面');
  assert.match(listSrc, /const disabled = wfEnabledOf\(w\) === false;/, 'chip 判定=wfEnabledOf 生效值同源');
  assert.match(listSrc, /chip\(tr\('已停用'\), 'warn'\)/, '停用词形 chip 在位');
});

test('#473 ② 清单屏 ad-hoc enabled 解析退役（旧回退链读不到 objects[].enabled=劈叉根因）', () => {
  assert.doesNotMatch(listSrc, /w\.enabled != null/, '旧顶层 enabled 键回退退役');
  assert.doesNotMatch(listSrc, /rawYaml.*enabled:\\s\*\(true\|false\)/s, 'rawYaml 正则回退退役');
});

test('#473 ③ wfEnabledOf objects[] global 行回退（聚合面 effective 仅系统 override 非空）', async (t) => {
  const { wfEnabledOf } = await import('../src/screens/workflow-manage.js');
  assert.equal(wfEnabledOf({ effective: null, objects: [{ scope: 'global', enabled: false }] }), false,
    'global-only 文档 enabled=false=停用（#473 实测劈叉词形）');
  assert.equal(wfEnabledOf({ effective: null, objects: [{ scope: 'global', enabled: true }] }), true, '显式 true=启用');
  assert.equal(wfEnabledOf({ effective: null, objects: [{ scope: 'global' }] }), true, '未声明=缺省启用');
  assert.equal(wfEnabledOf({
    effective: null,
    objects: [{ scope: 'global', enabled: true }, { scope: 'systems/a', enabled: false }],
  }), false, '系统层显式 override（字典序首个）优先于 global 本体——enabled.go EnabledOf 同 precedence');
});
