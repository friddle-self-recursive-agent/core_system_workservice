import test from 'node:test';
import assert from 'node:assert/strict';
import { consoleDom } from './helpers/console-dom.mjs';
import { renderSessionLogScreen } from '../src/screens/session-log-view.js';

test('collapsing related data preserves transcript and remembers the choice within this tab', async t => {
  const { app } = consoleDom(t);
  const show = () => renderSessionLogScreen(app, { store: { cachedDoc: () => ({ content: 'spec: {format: raw}' }) } }, { name: 'sample' });
  await show();
  const toggle = () => app.querySelector('[data-sesslog-toggle-refs]');
  const body = app.querySelector('[data-sesslog-body]');
  const related = () => app.querySelector('#' + toggle().getAttribute('aria-controls'));
  assert.equal(related().hidden, false);
  toggle().click();
  assert.equal(related().hidden, true);
  assert.equal(toggle().getAttribute('aria-expanded'), 'false');
  assert.equal(app.querySelector('[data-sesslog-body]'), body);
  await show();
  assert.equal(related().hidden, true);
  assert.equal(toggle().textContent, '显示相关资料');
  toggle().click();
  assert.equal(toggle().getAttribute('aria-expanded'), 'true');
  assert.equal(related().hidden, false);
});
