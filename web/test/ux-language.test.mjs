/* ux-language.test.mjs —— #66 / #45 / #196 R-UX-3 防复发机械锚（2026-11-29 用户令，
 * 2026-11-30 #196 全屏扩展）：
 * ① 屏头副标题（screenHead 第二参）、页内区块头（.sec-title）、dh-sub；
 * ② 全屏 user-visible 串（tr() 字面量）。
 * 两处只写「这是啥 + 能做啥」。实现机制（投影/快照聚合/patch 增量/GET /v1/∪/→/
 * ≤…默认展开/零缓存/单一写者/归档行）与 #45 黑话词、#196 诚实纪律词
 * （不冒充/显式缺席/写穿）出现在用户可见位即告警。
 * 词族表唯一维护面 = ../src/core/ux-words.js（与 #45/#66/#196 合并维护）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import path from 'node:path';
import { UX_BANNED, FULLSCAN_196 } from '../src/core/ux-words.js';

const SRC = fileURLToPath(new URL('../src/', import.meta.url));

/** src 下全部 JS（#196 全屏扫描——不漏 render/ 与 core/）。 */
function jsFiles(dir) {
  const out = [];
  for (const e of readdirSync(dir, { withFileTypes: true })) {
    const p = path.join(dir, e.name);
    if (e.isDirectory()) out.push(...jsFiles(p));
    else if (p.endsWith('.js')) out.push(p);
  }
  return out;
}
const files = jsFiles(SRC);

/* 用户可见位所在行的字符串字面量（tr('…') / 模板 HTML / 路由 chip 标题）。 */
const STR = /'((?:\\.|[^'\\])*)'|"((?:\\.|[^"\\])*)"/g;
const USER_FACING_LINE = /screenHead\(|dh-sub|sec-title/;
/** tr('…') / tr("…") 字面量（#196：全屏用户可见串精确抽取）。 */
const TR_LIT = /\btr\(\s*(['"])((?:\\.|(?!\1)[^\\])*)\1/g;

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

/** #196 全屏 tr() 串扫描：注释行豁免（诚实纪律是对内约束，仅禁上屏）。 */
function trBannedHits() {
  const hits = [];
  for (const file of files) {
    readFileSync(file, 'utf8').split(/\r?\n/).forEach((line, i) => {
      if (/^\s*(\/\*|\*|\/\/)/.test(line)) return;
      TR_LIT.lastIndex = 0;
      let m;
      while ((m = TR_LIT.exec(line))) {
        for (const word of FULLSCAN_196) {
          if (m[2].toLowerCase().includes(word.toLowerCase())) {
            hits.push(path.basename(file) + ':' + (i + 1) + ' [' + word + '] ' + m[2]);
          }
        }
      }
    });
  }
  return hits;
}

test('词族表单源已合并维护（#45 + #66 + #196），非空', () => {
  assert.ok(UX_BANNED.length > 0);
  for (const w of ['投影', '快照聚合', 'patch 增量', 'GET /v1/', '∪', '→',
    '零缓存', '单一写者', '归档行', '词形', '不冒充', '显式缺席', '写穿']) {
    assert.ok(UX_BANNED.includes(w), '词族缺项：' + w);
  }
});

test('R-UX-3：屏头副标题 / 区块头 / dh-sub 用户可见串零实现腔词族', () => {
  const hits = bannedHits();
  assert.deepEqual(hits, [], '用户可见串命中实现腔词族：\n' + hits.join('\n'));
});

test('#196 R-UX-3：全屏 tr() 用户可见串零禁词族（GET /v1/ ∪ 不冒充 显式缺席 写穿 等）', () => {
  const hits = trBannedHits();
  assert.deepEqual(hits, [], '全屏 tr() 串命中禁词族：\n' + hits.join('\n'));
});
