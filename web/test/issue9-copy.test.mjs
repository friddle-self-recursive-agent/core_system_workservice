/* issue9-copy.test.mjs —— #9 R-UX-3 §1/§2：「面」字族工程黑话与裸端点词形不入界面文案；
 * zh 源词形改人话，en 词典同步（不得再写 face/unmounted）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { setLocale, t as tr , ensureLocale } from '../src/core/i18n.js';
import { deliveriesPanelHtml } from '../src/screens/misc.js';

/* #260：EN 词典改为按需装载——测试先显式预载，再跑原有断言。 */
await ensureLocale('en');

const src = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');

test('送达记录空态=人话，端点路径不进界面', () => {
  const html = deliveriesPanelHtml(null);
  assert.match(html, /未就绪/);
  assert.doesNotMatch(html, /投影面|送达投影面/);
  assert.doesNotMatch(html, /\/v1\//);
  const empty = deliveriesPanelHtml({ deliveries: [] });
  assert.doesNotMatch(empty, /投影/);
});

test('负责文件的界面文案零「面」字族工程词：转录/对话/业务操作/送达记录', () => {
  const banned = [
    '送达投影面', '提案面（', '业务大屏与操作面',
    '转录面', '转录与发送面', '自有对话面', '面现值暂不可读',
  ];
  for (const f of ['screens/misc.js', 'screens/chat.js', 'screens/approvals.js', 'render/chips.js']) {
    const body = src('../src/' + f);
    for (const w of banned) assert.ok(!body.includes(w), f + ' 仍残留「' + w + '」');
  }
});

test('en 词典同步：新 zh 词形有对应人话英译，旧 face/unmounted 词形已清', () => {
  setLocale('en');
  try {
    assert.equal(tr('转录暂不可读（'), 'Transcript unreadable (');
    assert.equal(tr('转录尚未就绪——宿主接入对话功能后可用；会话原文不进公共库（录入会话暂作占位）。'),
      'Transcript not available yet — appears once the host enables chat; raw session text stays out of the public library (intake session is a placeholder for now).');
    assert.equal(tr('对话功能尚未就绪——暂时无法显示转录或发送消息。'),
      'Chat is not available yet — transcripts and sending are temporarily unavailable.');
    assert.equal(tr('（当前值暂不可读：'), '(current value unreadable: ');
    assert.equal(tr('转录面暂不可读（'), '转录面暂不可读（', '旧词形不再在册');
    const dict = src('../src/core/i18n-en.js');
    for (const w of ['Transcript face', 'Transcript face unreadable', 'Own chat face',
      '(face current value', '(face value', 'Transcript & delivery faces', 'Transcript face not mounted']) {
      assert.ok(!dict.includes(w), 'en 词典仍残留「' + w + '」');
    }
  } finally {
    setLocale('zh');
  }
});
