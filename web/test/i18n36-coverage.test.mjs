/* i18n36-coverage.test.mjs —— #36 缺译诚实账（L10 覆盖率 lint 的前置诊断）：
 * 扫描 web/src 屏内字面 t()/tr() 中文键，用 i18n.js 的 missingKeys() 对照 en.json，
 * 打印真实缺译数（缺译运行态回退中文键本身，不冒充翻译）。零断言「全覆盖」——
 * 账实相符即可；#36 只做 JSON 单源+缺译回退+后端第一段，全量补译属后续波。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { join } from 'node:path';
import { dictOf, missingKeys, t, setLocale , ensureLocale } from '../src/core/i18n.js';

/* #260：EN 词典改为按需装载——测试先显式预载，再跑原有断言。 */
await ensureLocale('en');

const WEB = fileURLToPath(new URL('../', import.meta.url));
const SRC = join(WEB, 'src');

function jsFiles(dir) {
  const out = [];
  for (const e of readdirSync(dir, { withFileTypes: true })) {
    const p = join(dir, e.name);
    if (e.isDirectory()) out.push(...jsFiles(p));
    else if (e.name.endsWith('.js')) out.push(p);
  }
  return out;
}

function literalZhKeys() {
  const keys = new Set();
  const re = /\b(?:tr|t)\(\s*(['"`])((?:\\.|(?!\1)[^\\])*)\1/g;
  for (const f of jsFiles(SRC)) {
    const src = readFileSync(f, 'utf8');
    let m;
    while ((m = re.exec(src))) {
      const k = m[2];
      if (/[\u4e00-\u9fff]/.test(k) && !k.includes('${')) keys.add(k);
    }
  }
  return [...keys];
}

test('#36 缺译诚实账：missingKeys 与 en.json 单源对照，缺多少报多少', (tctx) => {
  const keys = literalZhKeys();
  const dict = dictOf('en');
  const missing = missingKeys('en', keys);
  const manual = keys.filter((k) => !dict.has(k));
  assert.deepEqual(missing, manual, '账=词典实况（零掩盖）');
  assert.equal(missingKeys('zh', keys).length, 0, 'zh 恒等语言无缺译账');
  assert.ok(missing.length <= keys.length, '缺译数不超过键总数');
  tctx.diagnostic(`#36 诚实账：屏内字面中文键 ${keys.length} 条，已翻 ${keys.length - missing.length} 条，缺译 ${missing.length} 条（回退中文键本身）`);
});

test('#36 缺译回退语义：命中即译，缺译/未注册词形回退键本身', () => {
  setLocale('en');
  try {
    assert.equal(t('文档修改'), 'Document edits');
    assert.equal(t('___i36_untranslated___'), '___i36_untranslated___');
    assert.deepEqual(missingKeys('en', ['文档修改', '___i36_untranslated___']), ['___i36_untranslated___']);
    assert.deepEqual(missingKeys('fr', ['x']), ['x'], '未注册 locale=全缺');
  } finally {
    setLocale('zh');
  }
});

test('#36 后端 digest 短语词条在 en.json 在场（前后端同单源）', () => {
  const dict = dictOf('en');
  for (const k of ['（', '）', '稿待审', '提案待批', '派单待批', '（involved 缺席）']) {
    assert.ok(dict.has(k), k + ' 词条在场');
    assert.ok(dict.get(k), k + ' 非空译');
  }
  assert.equal(dict.get('）'), ')');
});

test('#36 JSON 词典本体非空且与装载器同源', () => {
  const p = fileURLToPath(new URL('../src/core/locales/en.json', import.meta.url));
  const raw = JSON.parse(readFileSync(p, 'utf8'));
  assert.ok(Object.keys(raw).length >= 300, '本体条目数=' + Object.keys(raw).length);
  assert.equal(Object.keys(raw).length, dictOf('en').size, '装载器条目数=本体（零漂移）');
});
