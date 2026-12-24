import assert from 'node:assert/strict';
import test from 'node:test';
import { consoleDom } from './helpers/console-dom.mjs';
import { documentMetadataHtml } from '../src/render/document-metadata.js';
import { frontMetaOf, metaHeaderHtml } from '../src/render/meta-header.js';

test('document metadata merges typed tags, retains explicit zero and uses only shades for relevance', t => {
  const { app } = consoleDom(t);
  const meta = frontMetaOf(`---
metadata:
  importance: 0
  tags: [domain:orders, topic:orders, doc:system]
  tagRelevance: {domain:orders: 0}
---
# Reader`, 'DesignDoc');
  app.innerHTML = documentMetadataHtml(meta, { design: true, sidecar: {
    importance: 75,
    tags: [{ tag: 'orders', tag_type: 'domain', relevance: 100 },
      { tag: 'orders', tagType: 'topic', relevance: 50 }, { tag: '<img>', relevance: 75 }],
  } });
  assert.equal(app.querySelector('details').open, false);
  assert.equal(app.querySelector('.metadata-importance').textContent, '重要度 0');
  const tags = [...app.querySelectorAll('.metadata-tag')];
  assert.deepEqual(tags.map(a => a.dataset.heat), ['0','2','4','3']);
  assert.equal(tags[0].getAttribute('href'), '#/designdoc?tag=domain%3Aorders');
  assert.equal(tags[1].getAttribute('href'), '#/designdoc?tag=topic%3Aorders');
  assert.equal(app.querySelector('img'), null);
  for (const a of tags) assert.doesNotMatch(a.title + a.textContent, /\d/);
});

test('plain YAML objects share the component and respect a Scheme default of 25 or zero', t => {
  const { app } = consoleDom(t);
  const meta = frontMetaOf(`kind: Task
metadata:
  tags: {topic: [audit, tests]}
  tagRelevance: {audit: 75}`, 'Task');
  for (const [tagRelevanceDefault, level] of [[25, '1'], [0, '0'], [undefined, '4']]) {
    app.innerHTML = metaHeaderHtml(meta, { tagRelevanceDefault });
    assert.deepEqual([...app.querySelectorAll('.metadata-tag')].map(a => a.dataset.heat), ['3', level]);
    assert.match(app.querySelector('.metadata-importance').textContent, /未标注/);
  }
  assert.equal(frontMetaOf('# Title\nmetadata: {tags: [example]}', 'DesignDoc').tags.length, 0);
  assert.match(documentMetadataHtml({}, { always: true }), /未标注标签/);
});
