import assert from 'node:assert/strict';
import test from 'node:test';
import { parseSurfaceLocation, surfaceHref } from '../src/core/surface-route.js';
import { surfaceKindLabel, surfaceSummaryHtml } from '../src/core/surface-view.js';

test('surface deep link accepts only srf ids', () => {
  const route = parseSurfaceLocation('?surface=srf_0123456789abcdef');
  assert.equal(route.id, 'srf_0123456789abcdef');
  assert.equal(route.path, 'v1/surfaces/srf_0123456789abcdef');
  assert.equal(surfaceHref('srf_0123456789abcdef'), '?surface=srf_0123456789abcdef');
  assert.equal(parseSurfaceLocation(''), null);
  assert.equal(parseSurfaceLocation('?surface=../evil'), null);
  assert.equal(parseSurfaceLocation('?surface=srf_x'), null);
  assert.equal(surfaceHref('not-a-surface'), '');
});

test('surface summary shows kind/state/trust and destination only', () => {
  const html = surfaceSummaryHtml({
    kind: 'link', state: 'ready', source: { trustLevel: 'external' },
    meta: { destination: 'auth.example.test', url: 'https://auth.example.test/login?token=secret' },
  });
  assert.match(html, /外部链接/);
  assert.match(html, /ready/);
  assert.match(html, /外部来源/);
  assert.match(html, /auth\.example\.test/);
  assert.doesNotMatch(html, /token=secret/);
  assert.equal(typeof surfaceKindLabel('terminal'), 'string');
});
