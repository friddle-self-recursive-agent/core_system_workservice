import test from 'node:test';
import assert from 'node:assert/strict';
import { formatDeclaration, runConfigEditorLink } from '../src/screens/run-config-preview.js';

test('Workflow Scheme opens the conversation-capable object editor with its exact scope', () => {
  const html = runConfigEditorLink({ kind: 'Workflow', scope: 'systems/devops', name: 'daily report' }, '编辑 Workflow Scheme', true);
  assert.match(html, /class="btn btn-primary sm"/);
  assert.match(html, /href="#\/obj\/Workflow\/systems%2Fdevops\/daily%20report\/edit"/);
  assert.match(html, /data-run-config-editor/);
});

test('compact object declarations are formatted vertically', () => {
  const compact = '{"apiVersion":"core/v1","kind":"ConnectorOps","spec":{"name":"release","config":{"enabled":true}}}';
  const formatted = formatDeclaration(compact);
  assert.ok(formatted.split('\n').length > 4);
  assert.match(formatted, /"apiVersion": "core\/v1"/);
  assert.match(formatted, /"enabled": true/);
  assert.equal(formatDeclaration('kind: ConnectorOps\nmetadata: {name: release}').includes('\n'), true);
  const mixed = formatDeclaration('{"apiVersion":"core/v1","kind":"ConnectorOps","metadata":{"scope":"global","name":"release", resourceVersion: 2}}');
  assert.ok(mixed.split('\n').length > 3);
  assert.match(mixed, /resourceVersion: 2/);
  assert.equal(formatDeclaration('plain text'), 'plain text');
});
