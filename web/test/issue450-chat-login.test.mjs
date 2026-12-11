/* issue450-chat-login.test.mjs —— #450 G1 登录引导卡（纯函数直测）：
 * ① 引导态投影缺席/非引导态=零卡（零噪声不占高不冒充）；
 * ② 引导态在册=登录卡带两条完成路（点 loginUrl 自行 OAuth + 粘 API key 代录）；
 * ③ 代录面缺席（secretRef 空）=只给路径①，路 ② 不出现（诚实词形不冒充可代录）；
 * ④ 动态文本全 esc（loginUrl/hint 入 HTML 前转义——安全红线）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { setLocale } from '../src/core/i18n.js';
import { normalizeLoginGuide, loginGuideHtml } from '../src/screens/chat-login450.js';

setLocale('zh');

test('#450 G1 ① 非引导态/缺席投影=零卡', () => {
  assert.equal(loginGuideHtml(normalizeLoginGuide(null)), '');
  assert.equal(loginGuideHtml(normalizeLoginGuide({ active: false, run: '7' })), '');
  assert.equal(loginGuideHtml(normalizeLoginGuide({})), '');
});

test('#450 G1 ② 引导态在册=两路并列卡', () => {
  const m = normalizeLoginGuide({
    active: true, run: 33001, kind: 'agentcli-login',
    hint: 'OAuth 需浏览器回调，完成后自动续行',
    loginUrl: 'https://auth.openai.com/device', secretRef: 'secret:cored-openai-apikey',
  });
  const html = loginGuideHtml(m);
  assert.match(html, /openai CLI 登录/, '卡标题=登录态具名（非内容审批词形）');
  assert.match(html, /data-chat-login-guide="33001"/, 'run 锚随卡（代录提交面定位）');
  assert.match(html, /打开登录页完成授权/, '路径①=点 loginUrl 自行 OAuth');
  assert.match(html, /href="https:\/\/auth\.openai\.com\/device"/, 'loginUrl 随卡可点');
  assert.match(html, /粘贴 API key 代录/, '路径②=chat 内粘贴代录');
  assert.match(html, /data-chat-login-record="33001"/, '代录按钮带 run 锚');
});

test('#450 G1 ③ 代录面缺席（secretRef 空）=只给路径①', () => {
  const m = normalizeLoginGuide({ active: true, run: 7, loginUrl: 'https://auth.example.com/x', secretRef: '' });
  const html = loginGuideHtml(m);
  assert.match(html, /打开登录页完成授权/);
  assert.doesNotMatch(html, /粘贴 API key 代录/, '不可代录=路 ② 不出现（不占位不冒充）');
});

test('#450 G1 ④ 动态文本全 esc（loginUrl/hint）', () => {
  const m = normalizeLoginGuide({
    active: true, run: 8, loginUrl: 'https://auth.example.com/x?a=1&b=<script>',
    hint: '提示<script>alert(1)</script>', secretRef: 'secret:k',
  });
  const html = loginGuideHtml(m);
  assert.ok(!html.includes('<script>'), '脚本原文不得入 HTML');
  assert.match(html, /&lt;script&gt;/, '动态文本经 esc 转义');
});

test('#450 G1 ⑤ loginUrl 缺席=宿主词形提示（不编造链接）', () => {
  const m = normalizeLoginGuide({ active: true, run: 9, loginUrl: '', secretRef: '' });
  const html = loginGuideHtml(m);
  assert.match(html, /终端完成 codex login/);
  assert.ok(!html.includes('href="https'), '无 URL 不编造 href');
});
