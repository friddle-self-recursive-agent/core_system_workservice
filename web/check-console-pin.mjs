#!/usr/bin/env node
/* check-console-pin.mjs —— #258 跨仓指针/产物自证校验（只读、零网络）。
 *
 * 判两件事（任一不满足即非零退出，把「改完合了但线上还是旧 UI」变成可复现的失败证据）：
 *   ① 插件仓子仓 pin 与 workservice 主线：一致，或落后 ≤ --max-behind（默认 1）；
 *   ② 部署/本地产物 `dist/version.json` 的 commit 与 pin 同一提交（dist 不是手搓旧产物）。
 *
 * 用法：
 *   node web/check-console-pin.mjs
 *   node web/check-console-pin.mjs --plugin ../core_system_dsh_plugin --base origin/main
 *   node web/check-console-pin.mjs --dist /path/to/web/dist --require-dist
 *   node web/check-console-pin.mjs --api http://127.0.0.1:PORT   # 部署自检：pin/dist 对 cored /v1/version
 *   CORE_CONSOLE_WEB_DIST=/path/to/dist node web/check-console-pin.mjs --json
 *
 * 退出码：0=对齐/允许的落后；1=落后超限/分叉/缺 pin/产物版本不匹配；2=用法错误。
 * CI 建议：workservice main push 后跑一次，红=插件子仓 pin 未跟上，不要只看源码测试绿。 */

import { execFileSync } from 'node:child_process';
import { existsSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  DEFAULT_MAX_BEHIND, judgeBuildVersion, judgePin, normalizeBuildVersion, parseLsTreePin, sameCommit, shortSha,
} from './console-sync-lib.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));

function usage() {
  console.log([
    'check-console-pin.mjs —— #258 插件子仓 pin + 产物自证版本校验',
    '  --repo <dir>        workservice 仓（默认从本脚本向上找 go.mod）',
    '  --plugin <dir>      插件仓根（含 core_system 子仓；默认找同级 core_system_dsh_plugin）',
    '  --base <ref>        主线 ref（默认 origin/main，回退 main/HEAD）',
    '  --max-behind <n>    pin 允许落后的提交数（默认 1）',
    '  --dist <dir>        产物 dist（默认 <plugin>/core_system/web/dist 或 CORE_CONSOLE_WEB_DIST）',
    '  --require-dist      dist 缺席也算失败（部署面自检用；CI 浅克隆可不加）',
    '  --api <url>         再读 cored GET /v1/version，commit 与 pin/dist 比对（部署自检）',
    '  --json              机读输出',
    '  -h|--help           本帮助',
  ].join('\n'));
}

function parseArgs(argv) {
  const out = { base: process.env.CONSOLE_PIN_BASE || 'origin/main', maxBehind: DEFAULT_MAX_BEHIND };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    const next = () => {
      const v = argv[++i];
      if (v == null || v.startsWith('--')) throw new Error(a + ' 需要一个值');
      return v;
    };
    if (a === '-h' || a === '--help') out.help = true;
    else if (a === '--repo') out.repo = next();
    else if (a === '--plugin') out.plugin = next();
    else if (a === '--base') out.base = next();
    else if (a === '--max-behind') out.maxBehind = Number(next());
    else if (a === '--dist') out.dist = next();
    else if (a === '--require-dist') out.requireDist = true;
    else if (a === '--api') out.api = next();
    else if (a === '--json') out.json = true;
    else throw new Error('未知参数：' + a);
  }
  if (!Number.isFinite(out.maxBehind) || out.maxBehind < 0) throw new Error('--max-behind 需为非负整数');
  return out;
}

function repoRootOf(start) {
  let dir = path.resolve(start);
  for (;;) {
    if (existsSync(path.join(dir, 'go.mod'))) return dir;
    const up = path.dirname(dir);
    if (up === dir) return '';
    dir = up;
  }
}

function git(args, cwd, allowFail = false) {
  try {
    return execFileSync('git', args, { cwd, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] }).trim();
  } catch (e) {
    if (allowFail) return '';
    const detail = String((e && (e.stderr || e.message)) || e).trim();
    throw new Error('git ' + args.join(' ') + ' 失败（' + cwd + '）：' + detail);
  }
}

/** 插件仓根：既支持「workservice 与插件仓同级」，也支持「workservice 就是插件仓的 core_system 子仓」。 */
function findPluginDir(repo) {
  const candidates = [];
  const parent = path.dirname(repo);
  // 形态 A：<workspace>/core_system_dsh_plugin/core_system（repo 是子仓）
  if (existsSync(path.join(parent, 'plugin', 'src')) && path.basename(repo) === 'core_system') candidates.push(parent);
  // 形态 B：<workspace>/core_system_dsh_plugin（repo 与插件仓同级）
  candidates.push(path.join(parent, 'core_system_dsh_plugin'));
  let dir = repo;
  for (let i = 0; i < 5; i++) {
    dir = path.dirname(dir);
    candidates.push(path.join(dir, 'core_system_dsh_plugin'));
  }
  return candidates.find((p) => existsSync(path.join(p, 'core_system'))) || '';
}

function revParse(cwd, ref) {
  return git(['rev-parse', '--verify', ref + '^{commit}'], cwd, true);
}

function resolveBase(repo, wanted) {
  const order = [wanted, 'origin/main', 'main', 'HEAD'].filter(Boolean);
  for (const ref of order) {
    const sha = revParse(repo, ref);
    if (sha) return { ref, sha };
  }
  return { ref: wanted, sha: '' };
}

async function main(argv) {
  let args;
  try { args = parseArgs(argv); } catch (e) {
    console.error('[console-pin] ' + e.message);
    usage();
    process.exit(2);
  }
  if (args.help) { usage(); process.exit(0); }

  const repo = path.resolve(args.repo || repoRootOf(here));
  if (!repo || !existsSync(path.join(repo, 'go.mod'))) {
    console.error('[console-pin] 找不到 workservice 仓（缺 go.mod）：' + repo);
    process.exit(2);
  }
  const plugin = path.resolve(args.plugin || findPluginDir(repo) || '');
  const failures = [];
  const report = { repo, plugin: plugin || '', baseRef: args.base, base: '', pin: '', checks: [] };
  const add = (check) => { report.checks.push(check); if (!check.ok) failures.push(check); };

  if (!plugin || !existsSync(path.join(plugin, 'core_system'))) {
    add({ name: 'pin', ok: false, status: 'missing-plugin', message: '插件仓缺席（找不到含 core_system 子仓的目录）：' + (plugin || '(空)') + '；用 --plugin 指定或先 clone' });
  } else {
    const ls = git(['ls-tree', 'HEAD', 'core_system'], plugin, true);
    const pin = parseLsTreePin(ls);
    const { ref, sha } = resolveBase(repo, args.base);
    report.baseRef = ref;
    report.base = sha;
    report.pin = pin;

    if (!pin) {
      add({ name: 'pin', ok: false, status: 'missing-pin', message: '插件仓 HEAD 没有 core_system gitlink（先 git submodule update --init）' });
    } else if (!sha) {
      add({ name: 'pin', ok: false, status: 'missing-base', message: 'workservice 主线 ref 解析失败（' + args.base + '）；先 git fetch' });
    } else if (!revParse(repo, pin)) {
      add({ name: 'pin', ok: false, status: 'missing-commit', message: 'pin ' + shortSha(pin) + ' 不在本仓对象库（先 git fetch origin ' + shortSha(pin) + '）' });
    } else {
      let ancestor = true;
      try {
        execFileSync('git', ['merge-base', '--is-ancestor', pin, sha], { cwd: repo, stdio: 'ignore' });
      } catch (e) {
        if (e.status === 1) ancestor = false;
        else throw e;
      }
      const behind = ancestor && pin !== sha ? Number(git(['rev-list', '--count', pin + '..' + sha], repo, true) || 0) : 0;
      const judged = judgePin({ pin, main: sha, behind, ancestor, maxBehind: args.maxBehind });
      add({ name: 'pin', ...judged, baseRef: ref, base: sha });
    }

    // 产物自证：dist/version.json 的 commit 必须与 pin 同一提交。
    const dist = path.resolve(args.dist || process.env.CORE_CONSOLE_WEB_DIST || path.join(plugin, 'core_system', 'web', 'dist'));
    const versionPath = path.join(dist, 'version.json');
    report.dist = dist;
    if (existsSync(versionPath)) {
      let payload = null;
      try { payload = JSON.parse(readFileSync(versionPath, 'utf8')); } catch (e) {
        add({ name: 'dist', ok: false, status: 'invalid-json', message: 'version.json 不可解析：' + versionPath + '（' + e.message + '）' });
      }
      if (payload) {
        const v = normalizeBuildVersion(payload);
        report.distVersion = v;
        const judged = judgeBuildVersion({ version: v, expectedPin: report.pin });
        add({ name: 'dist', ...judged, path: versionPath, builtAt: v.builtAt });
      }
    } else if (existsSync(dist)) {
      add({ name: 'dist', ok: false, status: 'missing-version-json', message: '产物目录存在但缺 version.json（手工/旧构建，无法自证版本）：' + dist });
    } else if (args.requireDist) {
      add({ name: 'dist', ok: false, status: 'missing-dist', message: '产物目录缺席：' + dist + '（先 npm run build / 同步 dist）' });
    } else {
      report.checks.push({ name: 'dist', ok: true, status: 'skipped', message: '产物目录缺席，跳过产物自证（CI 浅克隆可接受；部署自检加 --require-dist）' });
    }
  }

  /* 部署自检：cored /v1/version 的 commit 必须与 pin/dist 同一提交——前端与后端
   * 不一致时黄条只是提示，这里给出机读失败证据。--api 可选，不传=零网络。 */
  if (args.api) {
    const base = String(args.api).replace(/\/+$/, '');
    let runtime = null;
    try {
      const res = await fetch(base + '/v1/version', { headers: { accept: 'application/json' } });
      if (!res.ok) throw new Error('HTTP ' + res.status);
      runtime = await res.json();
    } catch (e) {
      add({ name: 'runtime', ok: false, status: 'unreachable', message: 'GET ' + base + '/v1/version 失败：' + String((e && e.message) || e) });
    }
    if (runtime) {
      const rc = String(runtime.shortCommit || runtime.commit || '').trim();
      const expected = report.pin || (report.distVersion && report.distVersion.commit) || '';
      const ok = !!rc && !!expected && sameCommit(rc, expected);
      add({
        name: 'runtime', ok,
        status: ok ? 'aligned' : (rc ? 'mismatch' : 'missing'),
        message: ok
          ? 'cored 运行 commit 与 pin/dist 一致（' + shortSha(rc) + '）'
          : 'cored 运行 commit ' + (shortSha(rc) || '(缺)') + ' ≠ pin/dist ' + (shortSha(expected) || '(缺)') + '（前后端版本不一致）',
      });
    }
  }

  if (args.json) {
    console.log(JSON.stringify({ ok: failures.length === 0, ...report }, null, 2));
  } else {
    console.log('[console-pin] repo=' + report.repo + ' plugin=' + (report.plugin || '(空)') + ' base=' + report.baseRef + ' pin=' + (shortSha(report.pin) || '(空)'));
    for (const c of report.checks) {
      console.log((c.ok ? 'OK   ' : 'FAIL ') + '[' + c.name + '] ' + c.message);
    }
    if (failures.length) console.error('[console-pin] 未通过：' + failures.length + ' 项；bump pin / 重建 dist 后重跑。');
  }
  process.exit(failures.length ? 1 : 0);
}

main(process.argv.slice(2)).catch((e) => {
  console.error('[console-pin] ' + String((e && e.message) || e));
  process.exit(2);
});
