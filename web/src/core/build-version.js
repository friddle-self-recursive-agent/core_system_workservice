/* build-version.js —— #158 编译期版本注入读面（esbuild define 唯一源；浏览器/ node 同构）。
 *
 * 真值链：web/esbuild.mjs 构建时以 `--define` 注入 __FIO_VERSION__ / __FIO_COMMIT__ /
 * __FIO_BUILD__ / __FIO_DESCRIBE__（package.json 版本 + git 短 sha + 构建时刻），
 * 同步写 dist/version.json 供部署侧静态读。未构建（node 直测/旧产物）时四个符号缺席，
 * versionInfo() 诚实返回空值——显示词形「dev 未注入」，绝不编造版本号或 SHA。
 * 运行期 GET /v1/version 是 cored 二进制的同口径读面：injected=true 时以运行期值回读
 * （部署后真实 bin 版本优先），否则保留构建注入值。 */

const RAW = {
  version: typeof __FIO_VERSION__ !== 'undefined' ? String(__FIO_VERSION__) : '',
  commit: typeof __FIO_COMMIT__ !== 'undefined' ? String(__FIO_COMMIT__) : '',
  describe: typeof __FIO_DESCRIBE__ !== 'undefined' ? String(__FIO_DESCRIBE__) : '',
  buildTime: typeof __FIO_BUILD__ !== 'undefined' ? String(__FIO_BUILD__) : '',
};

/* #258：console.js 头部 `var __BUILD__ = {commit,time,...}`（esbuild banner）——产物
 * 自身带版本，浏览器控制台/静态检查可直接读；Node 直测或旧产物缺席时回退 define 值。 */
const GLOBAL_BUILD = (typeof __BUILD__ !== 'undefined' && __BUILD__ && typeof __BUILD__ === 'object')
  ? __BUILD__ : null;

const clean = (v) => {
  const s = String(v == null ? '' : v).trim();
  return s && s !== 'unknown' ? s : '';
};

/** 构建注入版本快照（纯函数；缺席=空串，零编造）。 */
export function versionInfo() {
  const version = clean(RAW.version) || clean(GLOBAL_BUILD && GLOBAL_BUILD.version);
  const commit = clean(RAW.commit) || clean(GLOBAL_BUILD && GLOBAL_BUILD.commit);
  const buildTime = clean(RAW.buildTime) || clean(GLOBAL_BUILD && GLOBAL_BUILD.time);
  return {
    version,
    shortCommit: commit.slice(0, 7),
    describe: clean(RAW.describe) || clean(GLOBAL_BUILD && GLOBAL_BUILD.describe),
    buildTime,
    builtAt: buildTime,
    pin: clean(GLOBAL_BUILD && GLOBAL_BUILD.pin) || commit,
    injected: !!(version || commit),
    source: 'build',
  };
}

/** 运行期 /v1/version 载荷归一（与 internal/apiserver/routes_version.go 同词形）。 */
export function normalizeVersionPayload(data) {
  const d = data && typeof data === 'object' ? data : {};
  const version = clean(d.version);
  const commit = clean(d.shortCommit) || clean(d.commit);
  const buildTime = clean(d.buildTime) || clean(d.built);
  return {
    version,
    shortCommit: commit.slice(0, 7),
    describe: clean(d.describe),
    buildTime,
    builtAt: buildTime,
    pin: clean(d.pin) || commit,
    injected: d.injected === true || !!(version || commit),
    source: 'runtime',
    note: clean(d.note),
    // opt-39：Verify 硬 gate 状态随版本面下发（on=false 时顶栏出提示，不静默）。
    verifyGate: (d.verifyGate && typeof d.verifyGate === 'object')
      ? { on: d.verifyGate.on === true, target: clean(d.verifyGate.target) }
      : null,
  };
}

/** 构建值 + 运行期值合并：运行期真注入优先（部署后 bin 版本=权威），缺项回退构建注入。 */
export function mergeVersion(build, runtime) {
  const b = build && typeof build === 'object' ? build : versionInfo();
  const r = runtime && typeof runtime === 'object' ? runtime : null;
  if (r && r.injected) {
    return {
      version: r.version || b.version || '',
      shortCommit: r.shortCommit || b.shortCommit || '',
      describe: r.describe || b.describe || '',
      buildTime: r.buildTime || b.buildTime || '',
      builtAt: r.buildTime || b.buildTime || '',
      pin: r.pin || b.pin || '',
      injected: true,
      source: 'runtime',
      note: r.note || '',
    };
  }
  return b;
}

/** #258：前端构建 commit 与运行期 commit 不同=部署未对齐（页面顶部黄条的数据源）。
 * 任一未注入/缺 commit=null（不制造噪声）；相同=null。 */
export function versionDrift(build, runtime) {
  const b = build && typeof build === 'object' ? build : versionInfo();
  const r = runtime && typeof runtime === 'object' ? runtime : null;
  if (!r || !b.injected) return null;
  const bc = clean(b.shortCommit) || clean(b.commit);
  const rc = clean(r.shortCommit) || clean(r.commit);
  if (!bc || !rc) return null;
  if (bc === rc || bc.startsWith(rc) || rc.startsWith(bc)) return null;
  return {
    buildCommit: bc,
    runtimeCommit: rc.slice(0, 7),
    pin: clean(b.pin) || bc,
  };
}

/** 版本唯一展示词形（#385 用户裁决 2026-12-08：全站只此一处版本展示）：
 * 有 semver=「Fio v0.1.0 (短sha)」；semver 缺席但 commit 已注入=「Fio commit abc1234」
 * （commit 已注入时不再冒出「未注入」误导词——旧形把 buildVersion(semver) 缺席说成版本未注入）；
 * 双缺席=「Fio dev 未注入」（#144 诚实口径：真没注入才说未注入）。 */
export function versionLabel(info) {
  const i = info && typeof info === 'object' ? info : versionInfo();
  const v = clean(i.version);
  const c = clean(i.shortCommit);
  if (!v && !c) return 'Fio dev 未注入';
  if (!v) return c ? 'Fio commit ' + c : 'Fio';
  const word = 'Fio ' + (v.startsWith('v') ? v : 'v' + v);
  return c ? word + ' (' + c + ')' : word;
}

/** 点击复制的完整版本串（版本/commit/describe/构建时刻全量，空项省略）。 */
export function fullVersionString(info) {
  const i = info && typeof info === 'object' ? info : versionInfo();
  const v = clean(i.version);
  const c = clean(i.shortCommit);
  const parts = [versionLabel(i)];
  const detail = [];
  if (i.describe) detail.push('describe=' + clean(i.describe));
  if (c && i.commit && clean(i.commit) !== c) detail.push('commit=' + clean(i.commit));
  if (i.pin && clean(i.pin) !== c) detail.push('pin=' + clean(i.pin));
  if (i.buildTime) detail.push('built=' + clean(i.buildTime));
  if (detail.length) parts.push(detail.join(' '));
  return parts.join(' · ');
}
