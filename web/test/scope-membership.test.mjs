import test from 'node:test';
import assert from 'node:assert/strict';
import { treeModel } from '../src/screens/misc.js';
import { filterObjectRefs, objlistScopeFacets } from '../src/screens/objects.js';
import { filterOptionsOf } from '../src/screens/tags.js';
import { matchesScope } from '../src/core/scope-state.js';

const names = ['devops', 'dev', 'user', 'core', 'bussinses'];
const data = {
  scopes: names.map(name => ({name})),
  systems: { finance: { scopes: ['dev', 'devops', 'bussinses'] }, staff: { scopes: ['user', 'bussinses'] } },
};
const rows = [
  { kind: 'ServiceDesc', name: 'finance', scope: 'finance' },
  { kind: 'ServiceInstance', name: 'main', scope: 'systems/finance/instances/main' },
  { kind: 'ServiceDesc', name: 'staff', scope: 'staff' },
  { kind: 'User', name: 'user', scope: 'global' },
  { kind: 'Role', name: 'role', scope: 'global' },
  { kind: 'Scheme', name: 'default', scope: 'builtin' },
  { kind: 'Ref', name: 'source', scope: 'global', raw: {service:'finance'} },
];

test('tree, tag filters and object picker use the same shared facets and keep physical keys', () => {
  const ctx = {systemFacets: data};
  assert.deepEqual(objlistScopeFacets(rows, ctx).scopes, names);
  assert.deepEqual(filterOptionsOf(rows, ctx).scopes, names);
  for (const [scope, count] of Object.entries({dev:3, devops:3, user:3, bussinses:4, core:1, '':7, finance:1})) {
    const tree = treeModel(rows, {scope}, {}, null, data);
    assert.deepEqual(tree.scopes, names);
    assert.equal(tree.total, count, scope);
    assert.deepEqual(filterObjectRefs(rows, {scope}, undefined, data), tree.rows.map(x => x.o), scope);
  }
  assert.equal(rows[1].scope, 'systems/finance/instances/main');
  assert.ok(matchesScope({scope:'global',raw:{scopes:['bussinses']}}, 'bussinses', data));
  assert.ok(!matchesScope({scope:'global'}, 'dev', data));
});
