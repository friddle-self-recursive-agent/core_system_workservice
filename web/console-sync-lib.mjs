/* console-sync-lib.mjs —— #258 跨仓同步判定的纯逻辑（零 I/O；CLI 负责 git/fs）。
 *
 * 背景：workservice main 合并 → 插件仓子仓 pin → `web/dist` 构建产物，三段任一段
 * 无人推进，用户看到的就会是旧前端。本文件只做「状态判定」，把三类漂移变成可测的词：
 *   ① pin 与主线：一致 / 落后 ≤ maxBehind / 分叉 / 缺席；
 *   ② 产物自证版本：version.json 必须 injected，且 commit 与 pin 对得上；
 *   ③ 运行时漂移：前端构建 commit 与 cored `/v1/version` commit 不同 → 页面黄条。
 *
 * 约定：commit 比较同时接受完整 sha 与短 sha（前缀相等即同一提交）；未知/空一律
 * 归一成缺席，不把缺口当已对齐。 */

export const DEFAULT_MAX_BEHIND = 1;

const clean = (v) => {
  const s = String(v == null ? '' : v).trim();
  return s && s !== 'unknown' ? s : '';
};

/** 短 sha（缺省 7 位；短于 7 位原样）。 */
export function shortSha(raw, n = 7) {
  const s = clean(raw);
  return s.length > n ? s.slice(0, n) : s;
}

/** 两个 commit 是否同一提交：完整/短 sha 前缀相等即可（空=不相等）。 */
export function sameCommit(a, b) {
  const x = clean(a).toLowerCase();
  const y = clean(b).toLowerCase();
  if (!x || !y) return false;
  return x === y || x.startsWith(y) || y.startsWith(x);
}

/** 解析 `git ls-tree HEAD core_system` 的 gitlink 行：160000 commit <sha>\tcore_system。 */
export function parseLsTreePin(stdout) {
  const text = String(stdout || '');
  const line = text.split(/\r?\n/).find((l) => /\bcore_system\b/.test(l)) || text;
  const m = /^\s*160000\s+commit\s+([0-9a-fA-F]{7,64})\b/.exec(line);
  return m ? m[1].toLowerCase() : '';
}

/** 归一构建产物 version.json（兼容 buildTime/builtAt/built 三种时刻词形）。 */
export function normalizeBuildVersion(payload) {
  const d = payload && typeof payload === 'object' ? payload : {};
  const commit = clean(d.commit) || clean(d.shortCommit);
  const buildTime = clean(d.buildTime) || clean(d.builtAt) || clean(d.built);
  const version = clean(d.version);
  return {
    version,
    commit,
    shortCommit: commit ? shortSha(commit) : '',
    describe: clean(d.describe),
    buildTime,
    builtAt: buildTime,
    pin: clean(d.pin) || commit,
    repo: clean(d.repo),
    branch: clean(d.branch),
    dirty: d.dirty === true,
    injected: d.injected === true || !!(version || commit),
    note: clean(d.note),
  };
}

/**
 * pin 与主线判定。
 * @param {{pin?: string, main?: string, behind?: number, ancestor?: boolean, maxBehind?: number}} input
 * @returns {{ok: boolean, status: string, behind: number, pin: string, main: string, message: string}}
 */
export function judgePin(input = {}) {
  const pin = clean(input.pin);
  const main = clean(input.main);
  const maxBehind = Number.isFinite(Number(input.maxBehind)) ? Math.max(0, Number(input.maxBehind)) : DEFAULT_MAX_BEHIND;
  const behind = Math.max(0, Number(input.behind) || 0);
  const ancestor = input.ancestor !== false;
  const base = { ok: false, status: 'missing', behind: 0, pin: shortSha(pin), main: shortSha(main) };
  if (!pin || !main) {
    return { ...base, status: 'missing', message: '缺子仓 pin 或主线 commit，无法判定（先 fetch / 检查 submodule）' };
  }
  if (sameCommit(pin, main)) {
    return { ...base, ok: true, status: 'aligned', pin: shortSha(pin), main: shortSha(main), message: 'pin 与 workservice 主线一致（' + shortSha(pin) + '）' };
  }
  if (!ancestor) {
    return { ...base, status: 'diverged', pin: shortSha(pin), main: shortSha(main), message: 'pin 与主线分叉：' + shortSha(pin) + ' 不是 ' + shortSha(main) + ' 的祖先' };
  }
  if (behind <= maxBehind) {
    return { ...base, ok: true, status: 'behind-allowed', behind, pin: shortSha(pin), main: shortSha(main), message: 'pin 落后主线 ' + behind + ' 个提交（允许 ≤ ' + maxBehind + '）：' + shortSha(pin) + ' → ' + shortSha(main) };
  }
  return { ...base, status: 'behind', behind, pin: shortSha(pin), main: shortSha(main), message: 'pin 落后主线 ' + behind + ' 个提交（允许 ≤ ' + maxBehind + '）：' + shortSha(pin) + ' → ' + shortSha(main) + '；请 bump 插件子仓指针' };
}

/**
 * 产物自证版本判定：version.json 必须 injected，commit 必须与预期 pin 同一提交。
 * @param {{version?: object, expectedPin?: string}} input
 */
export function judgeBuildVersion(input = {}) {
  const v = normalizeBuildVersion(input.version);
  const expected = clean(input.expectedPin);
  if (!v.injected) {
    return { ok: false, status: 'missing', commit: v.shortCommit, expected: shortSha(expected), message: '构建产物未注入版本（injected=false）：dist/version.json 缺席 commit/version' };
  }
  if (!v.commit) {
    return { ok: false, status: 'no-commit', commit: '', expected: shortSha(expected), message: '构建产物缺 commit，无法与 pin 对齐（版本自证缺口）' };
  }
  if (!expected) {
    return { ok: true, status: 'unpinned', commit: v.shortCommit, expected: '', message: '产物 commit ' + v.shortCommit + '（无 pin 可比，跳过对齐）' };
  }
  if (!sameCommit(v.commit, expected)) {
    return { ok: false, status: 'mismatch', commit: v.shortCommit, expected: shortSha(expected), message: '产物 commit ' + v.shortCommit + ' ≠ pin ' + shortSha(expected) + '（dist 陈旧或 pin 未跟上）' };
  }
  return { ok: true, status: 'aligned', commit: v.shortCommit, expected: shortSha(expected), message: '产物 commit 与 pin 一致（' + v.shortCommit + '）' };
}

/**
 * 运行时漂移：前端构建 commit 与 cored `/v1/version` commit 不同 → 黄条。
 * 任一未注入/缺 commit = null（不制造噪声）。
 * @param {object} build 前端 versionInfo()/version.json
 * @param {object} runtime GET /v1/version 载荷
 */
export function judgeRuntimeDrift(build, runtime) {
  const b = normalizeBuildVersion(build);
  const r = runtime && typeof runtime === 'object' ? runtime : null;
  if (!r || !b.injected || !b.commit) return null;
  const rc = clean(r.shortCommit) || clean(r.commit);
  if (!rc) return null;
  if (sameCommit(b.commit, rc)) return null;
  return {
    buildCommit: b.shortCommit,
    runtimeCommit: shortSha(rc),
    pin: shortSha(b.pin || b.commit),
    message: '前端构建 ' + b.shortCommit + ' 与后端运行 ' + shortSha(rc) + ' 版本不一致',
  };
}
