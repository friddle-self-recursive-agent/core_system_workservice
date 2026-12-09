/* issue424-no-selfdesc.test.mjs —— #424 页面不放「功能描述/自我说明」文案（页面内容自己说话）：
 * 旧 welcome 页头描述句、Service 视角大屏注、业务大屏占位说明等已退役；
 * grep 清零防回潮（只查界面字符串源头文件，注释不受此约束）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');

test('#424 自我说明词形 grep 清零：welcome/home/misc 与 en 词典', () => {
  const banned = [
    '系统视角大屏', 'Service 视角大屏', '一眼可读',
    '业务大屏与操作入口', '业务视角占位',
  ];
  for (const f of [
    '../src/screens/welcome.js', '../src/screens/home.js', '../src/screens/misc.js',
    '../src/core/locales/en.json',
  ]) {
    const body = read(f);
    for (const w of banned) assert.ok(!body.includes(w), f + ' 仍残留「' + w + '」');
  }
});
