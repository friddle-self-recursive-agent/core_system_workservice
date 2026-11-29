/* web_deploy_status.js —— deploy-system 部署结论的读面纯函数（零 DOM、零 mock）。
 * 权威：D systems/builtin/deploy-system/deploy-design.md §rollout（healthGate/versionGate）、
 * I impl/deploy-system.md §7（healthprobe / version op 结果形状）。
 *
 * 两个 op 都由 W connectors/deployhealth 执行；本文件只把调用结果归一成可上屏视图，
 * 不造请求、不补值、不把"没证据"当通过（对齐 independence.md：unverified 是独立结论）。
 * 路由只作声明：main.js 本波由其他 agent 占用，本文件不修改任何既有路由/屏幕文件。 */

export const DEPLOY_OPS = Object.freeze(['healthprobe', 'version']);

/** 页面声明（仅声明，不代表已挂载到 main.js）。 */
export const DEPLOY_PAGE = Object.freeze({
  id: 'deploy-status',
  kind: 'native',
  section: 'platform',
  title: '部署状态与版本',
  sourceOps: DEPLOY_OPS,
});

export const DEPLOY_VERDICT = Object.freeze(['done', 'blocked', 'unverified']);

/** 读结果归一：只有 ok=true 且 data 是对象才算有数据；读失败/404=unverified，不伪装成健康。
 * res 形状约定={ok, status?, data?}（与 console 既有读面一致）。 */
function payloadOf(res) {
  if (!res || res.ok !== true || !res.data || typeof res.data !== 'object') return null;
  return res.data;
}

/** healthprobe 结果归一：逐条保留 check 的观测值；任一条 ok!==true 即 failed。
 * 空 checks / 数据缺席 = unverified（不是"全绿"）。 */
export function normalizeHealthResult(res) {
  const data = payloadOf(res);
  if (!data || !Array.isArray(data.checks) || data.checks.length === 0) {
    return { state: 'unverified', ok: false, channel: '', checks: [], failed: [], error: '' };
  }
  const checks = data.checks
    .filter((c) => c && typeof c === 'object')
    .map((c) => ({
      name: typeof c.name === 'string' ? c.name : '',
      ok: c.ok === true,
      observed: typeof c.observed === 'string' ? c.observed : '',
      error: typeof c.error === 'string' ? c.error : '',
    }));
  if (checks.length === 0) {
    return { state: 'unverified', ok: false, channel: '', checks: [], failed: [], error: '' };
  }
  const failed = checks.filter((c) => !c.ok);
  return {
    state: failed.length === 0 && data.ok === true ? 'ok' : 'blocked',
    ok: failed.length === 0 && data.ok === true,
    channel: typeof data.channel === 'string' ? data.channel : '',
    checks,
    failed: failed.map((c) => c.name || '(未命名判据)'),
    error: '',
  };
}

/** version 结果归一：只有非空字符串才算可见；缺席=empty（显式缺口，不补版本号）。 */
export function normalizeVersionResult(res) {
  const data = payloadOf(res);
  if (!data) {
    return { state: 'unverified', version: '', channel: '', error: '' };
  }
  const v = typeof data.version === 'string' ? data.version.trim() : '';
  if (!v || data.ok !== true) {
    return { state: 'empty', version: '', channel: '', error: '版本回读缺席或失败' };
  }
  return {
    state: 'ok',
    version: v,
    channel: typeof data.channel === 'string' ? data.channel : '',
    error: '',
  };
}

/** 一页视图：健康与版本各自成态；verdict=done 仅当健康全绿且版本可见。
 * 任一读失败/无证据 → unverified；有明确失败判据 → blocked（独立于 unverified）。 */
export function buildDeployViewModel(healthRes, versionRes) {
  const health = normalizeHealthResult(healthRes);
  const version = normalizeVersionResult(versionRes);
  let verdict = 'unverified';
  if (health.state === 'blocked') {
    verdict = 'blocked';
  } else if (health.state === 'ok' && version.state === 'ok') {
    verdict = 'done';
  }
  return { verdict, health, version, channel: health.channel || version.channel };
}
