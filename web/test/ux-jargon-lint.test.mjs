/* ux-jargon-lint.test.mjs —— #45 R-UX-3 二批词族机械闸（六判据之「可自动化运行」落地）。
 * 扫描 web/src 全部 JS 的「代码态字符串」（注释剔除——概念仍归概念，黑话只禁用户界面），
 * 禁词族清单=落库/词形/上屏/旁路 + 裸「稿」（「草稿」是合规改法，正则豁免）。
 * 新增词族只改 UX_BAN 一行即全局生效；把黑话写进 t()/tr()/模板串即 npm test 红。
 * 清单扩展位（防复发机械化）：后续批次在 UX_BAN 追加 {word,use} 即可，无需改扫描器。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { join } from 'node:path';
import { enEntries } from '../src/core/i18n-en.js';

const SRC = fileURLToPath(new URL('../src/', import.meta.url));

/** R-UX-3 禁词族清单（替换表：落库→保存/生效，词形→格式/表述，上屏→显示，旁路→直接，稿→草稿）。 */
export const UX_BAN = [
  { word: '落库', use: '保存 / 生效', re: /落库/ },
  { word: '词形', use: '格式 / 表述', re: /词形/ },
  { word: '上屏', use: '显示', re: /上屏/ },
  { word: '旁路', use: '直接 / 绕过', re: /旁路/ },
  { word: '稿', use: '草稿', re: /(?<!草)稿/ }, // 裸「稿」禁；「草稿」合规豁免
];

/** 逐行剔除注释（块注释跨行 + 行注释尾段）——保留代码态字符串供词族扫描。
 * 行级词法足够：中文禁词只出现在字符串或注释，URL 中的 // 截断不影响判定。 */
function codeLines(src) {
  const out = [];
  let inBlock = false;
  for (const raw of src.split('\n')) {
    let line = raw;
    if (inBlock) {
      const end = line.indexOf('*/');
      if (end < 0) { out.push(''); continue; }
      line = line.slice(end + 2);
      inBlock = false;
    }
    let kept = '';
    for (let i = 0; i < line.length; i++) {
      const two = line.slice(i, i + 2);
      if (two === '/*') { inBlock = true; const end = line.indexOf('*/', i + 2); if (end < 0) break; i = end + 1; continue; }
      if (two === '//') break;
      kept += line[i];
    }
    out.push(kept);
  }
  return out;
}

function jsFiles(dir) {
  const out = [];
  for (const e of readdirSync(dir, { withFileTypes: true })) {
    const p = join(dir, e.name);
    if (e.isDirectory()) out.push(...jsFiles(p));
    else if (p.endsWith('.js')) out.push(p);
  }
  return out;
}

test('#45 R-UX-3 grep 清零：用户可见串（代码态）零禁词族', () => {
  const hits = [];
  for (const f of jsFiles(SRC)) {
    codeLines(readFileSync(f, 'utf8')).forEach((line, i) => {
      for (const b of UX_BAN) {
        if (b.re.test(line)) hits.push(`${f}:${i + 1} ${b.word}（改用「${b.use}」）: ${line.trim().slice(0, 120)}`);
      }
    });
  }
  assert.deepEqual(hits, [], 'R-UX-3 禁词族残留在用户可见串：\n' + hits.join('\n'));
});

test('#45 i18n EN 同步：二批改写后的中文键在词典有对应英文条目', () => {
  const d = new Map(enEntries);
  for (const k of [
    '（对象尚未保存——批准即创建）', ' · 草稿 ', 'B vs 已保存值 ', '——保存前请先刷新）',
    '）——草稿已保留，未保存。', '）——未作任何更改，草稿已保留。', '保存中…',
    '批量批准暂未开放——请逐条批准', '名称兼容', 'Apply 保存并生效', '无草稿',
  ]) {
    assert.ok(d.has(k), 'EN 词典缺改写后键：' + k);
  }
});
