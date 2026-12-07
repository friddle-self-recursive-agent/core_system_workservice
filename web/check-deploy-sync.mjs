/* check-deploy-sync.mjs —— #107 前端变更 → submodule pin → 用户可见 GUI 的同步闸。
 *
 * 背景：console web 权威源在 core_system_workservice/web/，部署面是
 * core_system_dsh_plugin 的 core_system submodule（或 CORE_CONSOLE_WEB_DIST 指路）。
 * 历史批次里 W/web 已修的 issue 曾长期停在源码层，用户打开的 GUI 仍是旧 dist。
 * 本闸机械比对「已实现 issue 的可判定标记」在本地产物与部署产物中是否一致，
 * 缺失/过期即非零退出——把「已实现但 GUI 未更新」变成可复现的失败证据。
 *
 * 用法：先 cd web && npm run build && npm run check:deploy-sync
 *      CORE_CONSOLE_WEB_DIST=/path/to/dist npm run check:deploy-sync
 * #258 追加：插件子仓 pin 跟随（落后 ≤1）与 dist/version.json 自证版本也在本闸内。
 * 零写、零网络；只读两处 dist 文件 + 本地 git 元数据。
 */
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { execFileSync } from 'node:child_process';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { judgeBuildVersion, judgePin, normalizeBuildVersion, parseLsTreePin, shortSha } from './console-sync-lib.mjs';

const webDir = path.dirname(fileURLToPath(import.meta.url));

/** 从 web/ 向上找 go.mod = 本仓根（worktree 与主检出深度不同，零硬编码层数）。 */
function repoRootOf(start) {
  let dir = start;
  for (;;) {
    if (existsSync(path.join(dir, 'go.mod'))) return dir;
    const up = path.dirname(dir);
    if (up === dir) return start;
    dir = up;
  }
}
const repoRoot = repoRootOf(webDir);
const localDistDir = path.join(webDir, 'dist');
/** #260：应用代码拆在指纹入口 + 各屏 chunk（console.js 只是 boot 启动器）。
 * 对账读 dist 下全部 .js（入口/chunk/兼容别名），任一实现标记命中即算在产物内。
 * 无 manifest（旧产物）也照常工作——旧的单包 console.js 同样被收录。 */
function appBundleOf(dir) {
  if (!existsSync(dir)) return { dir, text: null };
  const files = readdirSync(dir).filter((f) => f.endsWith('.js')).sort();
  const text = files.map((f) => {
    try { return readFileSync(path.join(dir, f), 'utf8'); } catch { return ''; }
  }).join('\n');
  return { dir, text };
}
const localBundle = appBundleOf(localDistDir);
/** 部署载体仓与本仓同级；worktree 深度不定，向上找首个含 core_system_dsh_plugin 的目录。 */
function pluginParentOf(start) {
  let dir = start;
  for (let i = 0; i < 5; i++) {
    if (existsSync(path.join(dir, 'core_system_dsh_plugin', 'core_system', 'web'))) return dir;
    const up = path.dirname(dir);
    if (up === dir) break;
    dir = up;
  }
  return path.dirname(repoRoot);
}
/** 插件仓根：同级部署（<workspace>/core_system_dsh_plugin）或本仓就是插件子仓
 * （<plugin>/core_system——workservice 作为插件子仓的形态）。 */
function pluginRootOf() {
  if (process.env.CONSOLE_PLUGIN_DIR) return path.resolve(process.env.CONSOLE_PLUGIN_DIR);
  if (path.basename(repoRoot) === 'core_system' && existsSync(path.join(path.dirname(repoRoot), 'plugin', 'src'))) {
    return path.dirname(repoRoot);
  }
  return path.resolve(pluginParentOf(repoRoot), 'core_system_dsh_plugin');
}
const pluginRoot = pluginRootOf();
const deployedDir = process.env.CORE_CONSOLE_WEB_DIST
  ? path.resolve(process.env.CORE_CONSOLE_WEB_DIST)
  : path.join(pluginRoot, 'core_system', 'web', 'dist');
const deployedBundle = appBundleOf(deployedDir);

/** 对账清单：标记取源码里真实存在的词形（minify 只压语法/空白，字符串字面量原样保留）。
 * expect=present：该 issue 的实现产物必须出现；expect=absent：退役的词形必须消失。
 * 每条都可由对应 web/test/*.test.mjs 复核，不发明清单外的 issue 状态。 */
const CHECKS = Object.freeze([
  { issue: 77, title: '首页孤立图片按钮退役', token: 'data-home-img', expect: 'absent', test: 'w7home_no_image.test.mjs' },
  { issue: 105, title: '首页最近会话区块退场', token: 'home-recent', expect: 'absent', test: 'w5home_no_recent.test.mjs' },
  { issue: 107, title: 'console 自有业务首页入口', token: 'home-entries', expect: 'present', test: 'home.test.mjs' },
  { issue: 107, title: '构建版本/commit 读面', token: 'v1/version', expect: 'present', test: 'routes_version_test.go' },
  { issue: 107, title: 'deploy-system 导航入口', token: 'deploy-status', expect: 'present', test: 'deploy-status.test.mjs' },
  { issue: 158, title: '构建版本注入 + 侧栏底角版本词形（Fio vX.Y.Z (短sha)）', token: 'data-build-ver', expect: 'present', test: 'issue158-version.test.mjs' },
  { issue: 162, title: 'tag 点开对象清单 + service/docType 两组 tab + 人话摘要', token: 'data-service-tab=', expect: 'present', test: 'issue162-tags-tabs.test.mjs' },
  { issue: 163, title: '设计文档「修改文档」主通路入口', token: 'data-dd-chatfix', expect: 'present', test: 'issue163-designdoc-chat.test.mjs' },
  { issue: 147, title: 'run 详情单画布工作台——2026-12-05 用户令已删画布，闸反转为 absent 防回潮', token: 'data-rc-stage', expect: 'absent', test: 'run-canvas.test.mjs' },
  { issue: 156, title: '对象清单重排：scope 胶囊+服务 tab+左右布局', token: 'objlist-cols', expect: 'present', test: 'issue156-objlist-layout.test.mjs' },
  { issue: 136, title: '会话屏一批：已停止→已结束/清图片框/字号/引用右栏/列表可收起', token: 'data-cc-refs', expect: 'present', test: 'issue136-chat-batch.test.mjs' },
  { issue: 234, title: '会话发送态（disabled/loading/失败可见）+ 成功才清草稿 + 列表行复制深链', token: 'chat-li-copy', expect: 'present', test: 'issue234-chat-send.test.mjs' },
  { issue: 239, title: '内置会话详情页隐藏 dsh 专有 chrome（Agent 流程/步数/预算）', token: 'data-cc-builtin', expect: 'present', test: 'issue239-builtin-chrome.test.mjs' },
  { issue: 235, title: '对话上下文引用上屏：ContextPack 摘要卡 + 空态原因', token: 'data-cc-ctx-summary', expect: 'present', test: 'issue235-ctx-summary.test.mjs' },
  { issue: 152, title: 'run 节点类型化交互报告（纵向同一组件按 unit 出报告）', token: 'data-rn-report', expect: 'present', test: 'issue152-run-node-report.test.mjs' },
  { issue: 244, title: 'Publishing 派发失败证据可展开（connector/op/params/HTTP 错误）', token: 'data-wf-fail-evidence', expect: 'present', test: 'issue244-publish-evidence.test.mjs' },
  { issue: 242, title: '安装失败回滚 + 从失败步重试（已回滚计数/重试按钮）', token: 'data-act="retry"', expect: 'present', test: 'issue242-setup-rollback.test.mjs' },
  { issue: 233, title: '对话三段式 step 骨架（命令折叠/产出区/状态条停止继续）', token: 'chat-step-out', expect: 'present', test: 'issue233-chat-steps.test.mjs' },
  { issue: 232, title: '会话目标对象绑定 + 定稿草稿（去审批/docApply）', token: 'data-cc-target-bind', expect: 'present', test: 'issue232-chat-target.test.mjs' },
  { issue: 137, title: '三段式 scheme 全景可配（composer/canEditDoc/LLM/结构/特殊要求）', token: 'data-stage-scheme-composer', expect: 'present', test: 'issue137-session-scheme.test.mjs' },
  { issue: 137, title: 'S1 结构化上下文文档（基础命令/Index/TagCtxShard）', token: 'data-ctxdoc', expect: 'present', test: 'issue137-session-scheme.test.mjs' },
  { issue: 137, title: '禁插对话段 composer 显隐（S1/S3 off、S2 on）', token: 'data-cc-composer-off', expect: 'present', test: 'issue137-session-scheme.test.mjs' },
  { issue: 137, title: '旧「预算执行」词形退役', token: '预算执行', expect: 'absent', test: 'issue137-session-scheme.test.mjs' },
  { issue: 137, title: '旧「属性回整」词形退役', token: '属性回整', expect: 'absent', test: 'issue137-session-scheme.test.mjs' },
  { issue: 243, title: '内置自装模板置顶 + 已装机器升级（停机窗口确认）', token: 'data-cc-setup-self', expect: 'present', test: 'issue243-setup-self-install.test.mjs' },
  { issue: 240, title: '推荐组件可执行规格（镜像可校验/容器端口分列/卷环境健康路径/就地编辑）', token: 'data-cc-setup-spec', expect: 'present', test: 'issue240-setup-spec.test.mjs' },
  { issue: 241, title: '初始化向导执行模式条（模拟/真执行一眼可辨 + 不可用原因提前摊开）', token: 'data-cc-setup-exec', expect: 'present', test: 'issue241-setup-exec.test.mjs' },
  { issue: 250, title: '全局镜像源/网络代理配置页 + Provider kind=network 抽屉', token: 'data-cc-network', expect: 'present', test: 'issue250-network-config.test.mjs' },
  { issue: 249, title: '自安装模板网络配置（extraHosts/代理 env/额外网络，安装前可改 + 装后自检）', token: 'data-cc-setup-network', expect: 'present', test: 'issue249-setup-network.test.mjs' },
  { issue: 248, title: '自安装容器带宿主 docker 组 + 装完自检新实例可自管（execReady）', token: 'data-cc-setup-selfmanage', expect: 'present', test: 'issue248-setup-docker-group.test.mjs' },
  { issue: 255, title: 'LLM 指标页（llm-metric-system 声明 + 建实例 + 一键安装 + metric-query）', token: 'data-cc-magpie-metric', expect: 'present', test: 'issue255-magpie-metric.test.mjs' },
  { issue: 262, title: 'magpie-metric 归 devops 工作台（SRE tab 直达 + 老深链高亮 devops）', token: 'data-devops-tabs', expect: 'present', test: 'issue262-devops-metric-nav.test.mjs' },
  { issue: 254, title: 'SSO 登录页（authentik 账号密码跳转）+ 顶栏登录态', token: 'data-sso-login', expect: 'present', test: 'issue254-sso-login.test.mjs' },
  { issue: 261, title: 'Skill 面（对话式创建 + global skill 清单/启停）', token: 'data-cc-skills', expect: 'present', test: 'issue261-skills.test.mjs' },
]);

function readOrEmpty(p) {
  return existsSync(p) ? readFileSync(p, 'utf8') : null;
}

/** 只读 git 输出；失败=空串（调用方按缺口处理，不把异常吞成 aligned）。 */
function gitText(cwd, args) {
  try {
    return execFileSync('git', args, { cwd, encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim();
  } catch { return ''; }
}

function readJson(p) {
  if (!existsSync(p)) return null;
  try { return JSON.parse(readFileSync(p, 'utf8')); } catch { return null; }
}

/** #258：跨仓链硬校验——pin 跟随 + 产物自证版本。
 *  - 插件仓子仓 pin 与 workservice 主线一致，或落后 ≤ CONSOLE_MAX_BEHIND（默认 1）；
 *  - 本地产物/部署产物都有 version.json，deployed commit 与 pin 同一提交；
 *  - 本地与部署产物 commit 一致（防止部署面还是旧 dist）。
 * CONSOLE_SKIP_PIN=1 只跳过这一组（离线/无插件仓的开发环境），不跳过上面的 token 对账。 */
function crossRepoChecks(results) {
  if (process.env.CONSOLE_SKIP_PIN === '1') {
    results.push({ label: 'pin', ok: true, reason: 'CONSOLE_SKIP_PIN=1：跳过 pin/产物版本校验' });
    return;
  }
  const plugin = pluginRoot;
  if (!existsSync(path.join(plugin, 'core_system'))) {
    results.push({ label: 'pin', issue: 258, title: '插件子仓 pin 跟随 workservice 主线', ok: false, reason: '插件仓缺席（' + plugin + '）；用 CONSOLE_PLUGIN_DIR 指路或 CONSOLE_SKIP_PIN=1' });
    return;
  }

  const pin = parseLsTreePin(gitText(plugin, ['ls-tree', 'HEAD', 'core_system']));
  const baseRef = process.env.CONSOLE_PIN_BASE || 'origin/main';
  const base = gitText(repoRoot, ['rev-parse', '--verify', baseRef + '^{commit}']) || gitText(repoRoot, ['rev-parse', 'HEAD']);
  const maxBehind = Number(process.env.CONSOLE_MAX_BEHIND || 1);
  if (!pin) {
    results.push({ label: 'pin', issue: 258, title: '插件子仓 pin 跟随 workservice 主线', ok: false, reason: '插件仓 HEAD 没有 core_system gitlink（先 submodule update --init）' });
  } else if (!base) {
    results.push({ label: 'pin', issue: 258, title: '插件子仓 pin 跟随 workservice 主线', ok: false, reason: 'workservice 主线 ref 解析失败（' + baseRef + '）；先 git fetch' });
  } else {
    let ancestor = true;
    try { execFileSync('git', ['merge-base', '--is-ancestor', pin, base], { cwd: repoRoot, stdio: 'ignore' }); } catch (e) {
      if (e.status === 1) ancestor = false; else ancestor = false;
    }
    const behind = ancestor && pin !== base ? Number(gitText(repoRoot, ['rev-list', '--count', pin + '..' + base]) || 0) : 0;
    const judged = judgePin({ pin, main: base, behind, ancestor, maxBehind });
    results.push({ label: 'pin', issue: 258, title: '插件子仓 pin 跟随 workservice 主线', ok: judged.ok, reason: judged.message });
  }

  const localVersion = readJson(path.join(webDir, 'dist', 'version.json'));
  const deployedVersion = readJson(path.join(deployedDir, 'version.json'));
  if (!localVersion) {
    results.push({ label: 'build-version', issue: 258, title: '本地产物自证版本', ok: false, reason: '本地产物缺 version.json（先 npm run build）' });
  } else {
    const judged = judgeBuildVersion({ version: localVersion, expectedPin: '' });
    results.push({ label: 'build-version', issue: 258, title: '本地产物自证版本', ok: judged.ok, reason: judged.message });
  }
  if (!deployedVersion) {
    results.push({ label: 'deployed-version', issue: 258, title: '部署产物自证版本', ok: false, reason: '部署产物缺 version.json（手工/旧构建，无法判断线上是哪版）：' + path.join(deployedDir, 'version.json') });
  } else {
    const judged = judgeBuildVersion({ version: deployedVersion, expectedPin: pin || base });
    results.push({ label: 'deployed-version', issue: 258, title: '部署产物 commit 与子仓 pin 对齐', ok: judged.ok, reason: judged.message });
    const lc = normalizeBuildVersion(localVersion).commit;
    const dc = normalizeBuildVersion(deployedVersion).commit;
    if (lc && dc && !(lc === dc || lc.startsWith(dc) || dc.startsWith(lc))) {
      results.push({ label: 'deployed-version', issue: 258, title: '本地/部署产物同一构建', ok: false, reason: '本地 ' + shortSha(lc) + ' ≠ 部署 ' + shortSha(dc) + '（部署面仍是旧 dist）' });
    }
  }
}

function checkSide(label, src, results) {
  if (src == null) {
    results.push({ label, ok: false, reason: '产物缺席（先 npm run build / 检查部署 dist 路径）' });
    return;
  }
  for (const c of CHECKS) {
    const hit = src.includes(c.token);
    const ok = c.expect === 'present' ? hit : !hit;
    results.push({ label, issue: c.issue, title: c.title, expect: c.expect, token: c.token, ok, test: c.test });
  }
}

const results = [];
checkSide('本地产物 ' + path.relative(process.cwd(), localBundle.dir) + '/*.js', localBundle.text, results);
checkSide('部署产物 ' + deployedBundle.dir + '/*.js', deployedBundle.text, results);
crossRepoChecks(results);

let failed = 0;
for (const r of results) {
  const tag = r.ok ? 'OK  ' : 'FAIL';
  const who = r.issue ? '#' + r.issue + ' ' + r.title : '';
  const tail = r.reason
    ? r.reason
    : (r.issue
      ? (r.expect === 'present' ? '需含 ' : '需无 ') + JSON.stringify(r.token) + '（复核 ' + r.test + '）'
      : '');
  console.log(tag + ' [' + r.label + '] ' + who + ' — ' + tail);
  if (!r.ok) failed++;
}

if (failed) {
  console.error('\n同步闸未过：' + failed + ' 项不一致。已实现 ≠ 用户可见——重建 web dist 并刷新 submodule pin 后重跑。');
  process.exit(1);
}
console.log('\n同步闸通过：本地与部署产物的已实现标记一致。');
