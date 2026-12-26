/* issue9-p0-session-ux.test.mjs —— #9 P0 两项验收（P1/P2 留 issue 跟踪，本批只做 P0）：
 * ① 绑定面单源：composer 下方只保留一处落点入口，选择器保存后更新；
 * ② 首帧加载态护栏：读面 loadRace 超时（8s）→ 显式错误词 + 重试出口，不再永久卡
 *    「正在加载…」（会话清单与转录两落点）。纯函数+源码锚直测，零浏览器依赖。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import { loadRace, loadRetryHtml, isLoadTimeout, LOAD_TIMEOUT_MS } from '../src/core/load-guard.js';

const targetSrc = readFileSync(new URL('../src/screens/chat-target.js', import.meta.url), 'utf8');
const chatSrc = readFileSync(new URL('../src/screens/chat.js', import.meta.url), 'utf8');
const streamSrc = readFileSync(new URL('../src/screens/chat-stream.js', import.meta.url), 'utf8');
const retrySrc = readFileSync(new URL('../src/screens/chat-transcript-retry.js', import.meta.url), 'utf8');

test('#9 P0-2 loadRace：先到透传；超时 reject（8s 缺省）；isLoadTimeout 收敛判别', async () => {
  assert.equal(LOAD_TIMEOUT_MS, 8000);
  assert.equal(await loadRace(Promise.resolve('ok'), 100), 'ok');
  await assert.rejects(() => loadRace(new Promise(() => {}), 20), /timeout/);
  assert.equal(isLoadTimeout({ message: 'timeout' }), true);
  assert.equal(isLoadTimeout(new Error('网络')), false);
  assert.equal(await loadRace(Promise.resolve('x'), 0), 'x', 'ms<=0=不设限');
});

test('#9 P0-2 重试出口形态：显式原因 + data-cc-retry 重试按钮', () => {
  const html = loadRetryHtml('会话现读超时或失败——读面 8 秒无回执', 'list');
  assert.match(html, /data-cc-retry="list"/);
  assert.match(html, /重试/);
  assert.match(html, /超时或失败/);
});

test('#9 P0-2 两落点接线：会话清单与转录读面都走 loadRace + 失败出重试出口', () => {
  assert.match(chatSrc, /loadRace\(f\.sessions\(\)\)/, '会话清单读面=loadRace');
  assert.match(chatSrc, /data-cc-retry="list"/, '清单重试出口');
  assert.match(chatSrc, /void paintSessionList\(el, f, opts\)/, '清单重试重新注水');
  assert.match(streamSrc, /loadRace\(f\.transcript\(CHAT\.sessionId, 80\)\)/, '转录读面=loadRace');
  assert.match(streamSrc + retrySrc, /data-cc-retry="transcript"/, '转录重试出口');
  assert.match(streamSrc, /void refreshTranscript\(el, f\)/, '转录重试重读');
});

test('#475 交互模式：composer 上方仅一处入口，确认后才更新绑定', () => {
  assert.match(chatSrc, /data-cc-target-bar[^]*?composerHtmlInner\(can && !readOnly/);
  assert.equal((chatSrc.match(/data-cc-target-bar/g) || []).length, 1);
  assert.doesNotMatch(chatSrc, /data-cc-target-head|data-cc-target-finalize/);
  assert.match(targetSrc, /htmlModal\(\{ title: tr\('交互模式'\), node: form \}\)/);
  assert.match(targetSrc, /form.addEventListener\('submit'[^]*?bindTarget\(el, faces\(\), target\)/);
});
