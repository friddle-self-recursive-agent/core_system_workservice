import test from 'node:test';
import assert from 'node:assert/strict';
import { modeDocOf, modeEditRoute } from '../src/screens/chat-mode-actions.js';
import { receiptHtml } from '../src/screens/chat-results.js';
import { shellHtml } from '../src/screens/designdoc-edit.js';

test('mode target document parsing and edit route', () => {
  const doc = modeDocOf('DesignDoc/friddle/systems/drama-framework/docs/viewer-assets.md');
  assert.deepEqual(doc, {
    repo: 'friddle',
    path: 'systems/drama-framework/docs/viewer-assets.md',
    ref: 'DesignDoc/friddle/systems/drama-framework/docs/viewer-assets.md',
  });
  assert.equal(modeDocOf('DesignDoc/friddle/../secret.md'), null);
  assert.equal(modeDocOf('DesignDoc/friddle/settings.yaml'), null);
  assert.equal(modeDocOf('other/friddle/a.md'), null);
  assert.equal(modeEditRoute(doc, 'sc-1'),
    'designdoc/friddle/systems%2Fdrama-framework%2Fdocs%2Fviewer-assets.md/edit?from=session&session=sc-1');
});

test('mode proposal card carries target document for chat-edit', () => {
  const html = receiptHtml({
    seq: 5,
    modeProposal: {
      mode: 'chat-edit',
      reason: '整理章节',
      doc: { repo: 'friddle', path: 'systems/drama-framework/docs/viewer-assets.md', ref: 'DesignDoc/friddle/systems/drama-framework/docs/viewer-assets.md' },
    },
  });
  assert.match(html, /data-cc-mode-switch="chat-edit"/);
  assert.match(html, /data-cc-mode-doc="DesignDoc\/friddle\/systems\/drama-framework\/docs\/viewer-assets\.md"/);
  assert.match(html, /systems\/drama-framework\/docs\/viewer-assets\.md/);
});

test('document edit page can return to the originating chat session', () => {
  const html = shellHtml('friddle', 'systems/drama-framework/docs/viewer-assets.md', '', null, 'sc-1');
  assert.match(html, /data-go="session\/sc-1"[^>]*>返回会话/);
  assert.match(html, /ddedit-mid/);
});
