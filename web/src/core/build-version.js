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

const clean = (v) => {
  const s = String(v == null ? '' : v).trim();
  return s && s !== 'unknown' ? s : '';
};

/** 构建注入版本快照（纯函数；缺席=空串，零编造）。 */
export function versionInfo() {
  const version = clean(RAW.version);
  const commit = clean(RAW.commit);
  return {
    version,
    shortCommit: commit.slice(0, 7),
    describe: clean(RAW.describe),
    buildTime: clean(RAW.buildTime),
    injected: !!(version || commit),
    source: 'build',
  };
}

/** 运行期 /v1/version 载荷归一（与 internal/apiserver/routes_version.go 同词形）。 */
export function normalizeVersionPayload(data) {
  const d = data && typeof data === 'object' ? data : {};
  const version = clean(d.version);
  const commit = clean(d.shortCommit) || clean(d.commit);
  return {
    version,
    shortCommit: commit.slice(0, 7),
    describe: clean(d.describe),
    buildTime: clean(d.buildTime) || clean(d.built),
    injected: d.injected === true || !!(version || commit),
    source: 'runtime',
    note: clean(d.note),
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
      injected: true,
      source: 'runtime',
      note: r.note || '',
    };
  }
  return b;
}

/** 侧栏底角展示词形：`Fio v0.1.0 (abc1234)`；两项全缺=「dev 未注入」（#144 诚实口径）。 */
export function versionLabel(info) {
  const i = info && typeof info === 'object' ? info : versionInfo();
  const v = clean(i.version);
  const c = clean(i.shortCommit);
  if (!v && !c) return 'Fio dev 未注入';
  const word = v ? 'Fio ' + (v.startsWith('v') ? v : 'v' + v) : 'Fio';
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
  if (i.buildTime) detail.push('built=' + clean(i.buildTime));
  if (detail.length) parts.push(detail.join(' '));
  return parts.join(' · ');
}
