/* w4_ —— #73 #/tree ServiceDesc 落点修复守护：
 * ① treeLandingRoute 读显式映射，deploy-system/developer-system/self-recursive-core 落到
 *    core_system_instance/impl/<name>.md（不是 core_design/goal.md）；
 * ② 缺映射=空串（调用方渲染「未关联设计文档」，不跳错仓）；
 * ③ repoOfScope 词形猜仓已删除；④ 同源降级派生 impl 优先、歧义不猜。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { treeLandingRoute, docMapFromDesignDocs } from '../src/screens/misc.js';

const src = readFileSync(new URL('../src/screens/misc.js', import.meta.url), 'utf8');
const enc = encodeURIComponent;
const ref = (scope, name) => ({
  ['ServiceDesc|' + scope + '|' + name]: {
    kind: 'ServiceDesc', scope, name,
    repo: 'core_system_instance', path: 'impl/' + name + '.md',
  },
});
const realMap = {
  ...ref('deploy-system', 'deploy-system'),
  ...ref('developer-system', 'developer-system'),
  ...ref('self-recursive-core', 'self-recursive-core'),
};

test('deploy-system 落 core_system_instance/impl/deploy-system.md（不是 core_design/goal.md）', () => {
  const route = treeLandingRoute(
    { kind: 'ServiceDesc', scope: 'deploy-system', name: 'deploy-system' }, realMap);
  assert.equal(route, 'designdoc/' + enc('core_system_instance') + '/' + enc('impl/deploy-system.md'));
  assert.doesNotMatch(route, /goal\.md/, '绝不回退 goal.md');
  assert.doesNotMatch(route, /core_design/, '绝不猜 core_design 仓');
});

test('另两个 ServiceDesc 同样落到各自 impl/*.md', () => {
  for (const name of ['developer-system', 'self-recursive-core']) {
    const route = treeLandingRoute({ kind: 'ServiceDesc', scope: name, name }, realMap);
    assert.equal(route, 'designdoc/' + enc('core_system_instance') + '/' + enc('impl/' + name + '.md'));
  }
});

test('缺映射=空串诚实未登记（不跳 goal.md、不猜仓）', () => {
  for (const map of [undefined, {}, { 'ServiceDesc|other|other': { repo: 'x', path: 'y.md' } }]) {
    const route = treeLandingRoute(
      { kind: 'ServiceDesc', scope: 'unknown-system', name: 'unknown-system' }, map);
    assert.equal(route, '', '无映射必须空串空态');
  }
});

test('非 ServiceDesc 保持 objRoute 不变（零回归）', () => {
  assert.equal(
    treeLandingRoute({ kind: 'Goal', scope: 'deploy-system', name: 'goal' }, realMap),
    'obj/Goal/deploy-system/goal');
});

test('repoOfScope 词形猜仓与 goal.md 硬编码已从落点逻辑删除', () => {
  assert.doesNotMatch(src, /\brepoOfScope\s*\(|\bfunction\s+repoOfScope\b/, '猜仓函数定义/调用必须移除');
  const landing = src.slice(src.indexOf('export function treeLandingRoute'), src.indexOf('/* ---------- 系统树（#/tree）'));
  assert.doesNotMatch(landing, /encodeURIComponent\(\s*['"]goal\.md|['"]goal\.md['"]\s*\)/, '树落点函数不得把 goal.md 作为落点字面量');
  assert.match(src, /未关联设计文档/, '诚实空态标注在场');
  assert.doesNotMatch(src, /' data-go="' \+ esc\(treeLandingRoute\(o\)\)/, '缺映射行不得无条件 data-go');
});

const docs = [
  { repo: 'core_design', path: 'goal.md', sha: 'a' },
  { repo: 'core_design', path: 'concepts/user-system.md', sha: 'b' },
  { repo: 'core_system_instance', path: 'impl/deploy-system.md', sha: 'c' },
  { repo: 'core_system_instance', path: 'impl/developer-system.md', sha: 'd' },
  { repo: 'core_system_instance', path: 'impl/self-recursive-core.md', sha: 'e' },
  { repo: 'core_system_instance', path: 'impl/user-system.md', sha: 'f' },
  { repo: 'core_system_instance', path: 'impl/deploy-system.md.metadatainfo', sha: 'g' },
];

test('降级派生：basename 匹配 + impl/ 优先 + 文档类型名排除', () => {
  const map = docMapFromDesignDocs(docs, [
    { kind: 'ServiceDesc', scope: 'deploy-system', name: 'deploy-system' },
    { kind: 'ServiceDesc', scope: 'user-system', name: 'user-system' }, // 双仓→impl 优先
    { kind: 'ServiceDesc', scope: 'x', name: 'goal' },                  // docType 同名→未登记
  ]);
  assert.deepEqual(map['ServiceDesc|deploy-system|deploy-system'],
    { repo: 'core_system_instance', path: 'impl/deploy-system.md' });
  assert.deepEqual(map['ServiceDesc|user-system|user-system'],
    { repo: 'core_system_instance', path: 'impl/user-system.md' });
  assert.equal(map['ServiceDesc|x|goal'], undefined, 'goal.md 不得成为对象落点');
  assert.equal(treeLandingRoute(
    { kind: 'ServiceDesc', scope: 'deploy-system', name: 'deploy-system' }, map),
    'designdoc/core_system_instance/impl%2Fdeploy-system.md');
});

test('降级派生：同排名歧义不猜（诚实空态）', () => {
  const map = docMapFromDesignDocs([
    { repo: 'repo_a', path: 'docs/svc.md' },
    { repo: 'repo_b', path: 'docs/svc.md' },
  ], [{ kind: 'ServiceDesc', scope: 'svc', name: 'svc' }]);
  assert.equal(Object.keys(map).length, 0, '歧义落点必须不登记');
});
