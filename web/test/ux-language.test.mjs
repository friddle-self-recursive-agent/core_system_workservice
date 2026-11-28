/* ux-language.test.mjs —— #66 / R-UX-3 防复发机械锚（2026-11-29 用户令）：
 * 屏头副标题（screenHead 第二参）、页内区块头（.sec-title）、dh-sub 只写
 * 「这是啥 + 能做啥」。实现机制（投影/快照聚合/patch 增量/GET /v1/∪/→/
 * ≤…默认展开/零缓存/单一写者/归档行）与 #45 黑话词出现在这些用户可见位即告警。
 * 词族表唯一维护面 = ../src/core/ux-words.js（与 #45 合并维护）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import path from 'node:path';
import { UX_BANNED } from '../src/core/ux-words.js';

const SRC = fileURLToPath(new URL('../src/', import.meta.url));
const files = [
  path.join(SRC, 'main.js'),
  path.join(SRC, 'render/chips.js'),
  ...readdirSync(path.join(SRC, 'screens'))
    .filter((f) => f.endsWith('.js'))
    .map((f) => path.join(SRC, 'screens', f)),
];

/* 用户可见位所在行的字符串字面量（tr('…') / 模板 HTML / 路由 chip 标题）。 */
const STR = /'((?:\\.|[^'\\])*)'|"((?:\\.|[^"\\])*)"/g;
const USER_FACING_LINE = /screenHead\(|dh-sub|sec-title/;

function literalsOf(line) {
  const out = [];
  let m;
  STR.lastIndex = 0;
  while ((m = STR.exec(line))) out.push(m[1] != null ? m[1] : m[2]);
  return out;
}

function bannedHits() {
  const hits = [];
  for (const file of files) {
    readFileSync(file, 'utf8').split(/\r?\n/).forEach((line, i) => {
      if (!USER_FACING_LINE.test(line)) return;
      for (const lit of literalsOf(line)) {
        for (const word of UX_BANNED) {
          if (lit.toLowerCase().includes(word.toLowerCase())) {
            hits.push(path.basename(file) + ':' + (i + 1) + ' [' + word + '] ' + lit);
          }
        }
      }
    });
  }
  return hits;
}

test('词族表单源已合并维护（#45 + #66），非空', () => {
  assert.ok(UX_BANNED.length > 0);
  for (const w of ['投影', '快照聚合', 'patch 增量', 'GET /v1/', '∪', '→',
    '零缓存', '单一写者', '归档行', '词形']) {
    assert.ok(UX_BANNED.includes(w), '词族缺项：' + w);
  }
});

test('R-UX-3：屏头副标题 / 区块头 / dh-sub 用户可见串零实现腔词族', () => {
  const hits = bannedHits();
  assert.deepEqual(hits, [], '用户可见串命中实现腔词族：\n' + hits.join('\n'));
});
