#!/usr/bin/env bash
# rebuild-console.sh —— #258 控制台一键重建：pin 校验 → submodule → 构建 → 产物自证 → 同步 → 重启 dsh。
#
# 背景（#258）：workservice main 合并后，插件仓子仓 pin、`web/dist` 构建产物、dsh 宿主
# 三段没有硬机制串起来。源码/测试全绿不等于用户可见——本脚本把「重建一次」收成一条命令，
# 每步失败即停（fail-loud），不带着旧产物/旧 pin 继续。
#
# 用法：
#   bash web/rebuild-console.sh --dry-run     # 只校验 pin + 打印构建/同步/重设计划
#   bash web/rebuild-console.sh               # 实做：submodule → npm ci → build → 校验 → 同步 → 重启
#   bash web/rebuild-console.sh --from-worktree  # 用当前 checkout 的 web/ 构建（开发验证）
#   bash web/rebuild-console.sh --no-restart  # 只重建产物，不重启 dsh
#
# 关键环境变量：
#   PLUGIN_DIR           插件仓根（默认 <workspace>/core_system_dsh_plugin）
#   CORE_CONSOLE_WEB_DIST 部署面 dist（默认 <plugin>/core_system/web/dist；不同才复制）
#   RELOAD_CMD           dsh 重载命令（默认 systemctl restart dsh-core-system）
#   PIN_BASE             pin 对比主线（默认 origin/main）
#   MAX_BEHIND           pin 允许落后提交数（默认 1）
#   SKIP_PIN_CHECK=1     跳过 pin 校验（仅限离线排障；不改变「产物 commit 必须自证」）
#   SKIP_NPM_CI=1        跳过 npm ci（node_modules 已就绪时提速；不推荐首次）
#
# @decision:done 标记由执行会话输出，本脚本只负责可重复的部署动作。
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(git -C "$SCRIPT_DIR" rev-parse --show-toplevel 2>/dev/null || (cd "$SCRIPT_DIR/.." && pwd))"
MAIN_ROOT="$(git -C "$ROOT" worktree list --porcelain 2>/dev/null | awk '/^worktree /{print $2; exit}' || true)"
WORKSPACE="$(dirname "${MAIN_ROOT:-$ROOT}")"

# 形态 A：workservice 与插件仓同级；形态 B：workservice 本身就是插件仓的 core_system 子仓。
PLUGIN_DIR="${PLUGIN_DIR:-}"
if [ -z "$PLUGIN_DIR" ]; then
  if [ "$(basename "$ROOT")" = "core_system" ] && [ -d "$(dirname "$ROOT")/plugin" ]; then
    PLUGIN_DIR="$(dirname "$ROOT")"
  else
    PLUGIN_DIR="$WORKSPACE/core_system_dsh_plugin"
  fi
fi
SUBMODULE="${SUBMODULE:-core_system}"
SUB_DIR="$PLUGIN_DIR/$SUBMODULE"
PIN_BASE="${PIN_BASE:-origin/main}"
MAX_BEHIND="${MAX_BEHIND:-1}"
RELOAD_CMD="${RELOAD_CMD:-systemctl restart dsh-core-system}"
DRY_RUN=0
NO_RESTART=0
FROM_WORKTREE=0
CLEAN_NPM=0

usage() {
  printf '%s\n' \
    'rebuild-console.sh —— #258 控制台一键重建（pin 校验/构建/自证/同步/重启）' \
    '  -n|--dry-run       只校验 pin + 打印计划（不写盘/不构建/不重启）' \
    '  --from-worktree    用当前 checkout 的 web/ 构建（默认用插件子仓 pin 的 web/）' \
    '  --no-restart       只重建/同步产物，不重启 dsh' \
    '  --clean-npm        强制 npm ci（默认 node_modules 缺席才跑）' \
    '  -h|--help          本帮助' \
    '环境变量：PLUGIN_DIR CORE_CONSOLE_WEB_DIST RELOAD_CMD PIN_BASE MAX_BEHIND SKIP_PIN_CHECK SKIP_NPM_CI'
}

while [ $# -gt 0 ]; do
  case "$1" in
    -n|--dry-run) DRY_RUN=1; shift ;;
    --from-worktree) FROM_WORKTREE=1; shift ;;
    --no-restart) NO_RESTART=1; shift ;;
    --clean-npm) CLEAN_NPM=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "[rebuild-console] 未知参数: $1（--dry-run / --from-worktree / --no-restart / --clean-npm / --help）" >&2; exit 2 ;;
  esac
done

note() { echo "[rebuild-console] $*"; }
alert() { echo "[rebuild-console][ALERT] $*" >&2; }
fail() { alert "$*"; exit 1; }

[ -d "$PLUGIN_DIR" ] || fail "插件仓缺席：$PLUGIN_DIR（用 PLUGIN_DIR 指路，或先 clone core_system_dsh_plugin）"
[ -d "$SUB_DIR" ] || fail "子仓目录缺席：$SUB_DIR（先 git -C '$PLUGIN_DIR' submodule update --init $SUBMODULE）"

# ① pin 校验：落后超限/分叉/缺 pin 直接停——不拿旧 pin 构建新产物。
if [ "${SKIP_PIN_CHECK:-0}" = "1" ]; then
  note "SKIP_PIN_CHECK=1：跳过 pin 跟随校验（产物 commit 自证仍会校验）"
else
  note "pin 校验：base=$PIN_BASE max-behind=$MAX_BEHIND"
  node "$SCRIPT_DIR/check-console-pin.mjs" --repo "$ROOT" --plugin "$PLUGIN_DIR" --base "$PIN_BASE" --max-behind "$MAX_BEHIND" \
    || fail "pin 未跟随 workservice 主线；先 bump 插件仓 core_system 指针再重建"
fi

# ② submodule 对齐 pin（dry-run 不写盘）。
PIN="$(git -C "$PLUGIN_DIR" ls-tree HEAD "$SUBMODULE" | awk '/^160000 commit /{print $3; exit}')"
[ -n "$PIN" ] || fail "插件仓 HEAD 没有 $SUBMODULE gitlink（先 git submodule update --init）"
note "子仓 pin=$PIN"

if [ "$DRY_RUN" = "1" ]; then
  note "dry-run：计划如下（未执行）"
  note "  1) git -C '$PLUGIN_DIR' submodule update --init '$SUBMODULE'"
  note "  2) cd '$SUB_DIR/web' && npm ci（按需）&& npm run build"
  note "  3) 校验 dist/version.json 的 commit == ${PIN:0:7}"
  note "  4) 同步产物到 ${CORE_CONSOLE_WEB_DIST:-$SUB_DIR/web/dist}"
  note "  5) 重载：$([ "$NO_RESTART" = "1" ] && echo '（--no-restart 跳过）' || echo "$RELOAD_CMD")"
  exit 0
fi

note "对齐子仓：git -C '$PLUGIN_DIR' submodule update --init '$SUBMODULE'"
git -C "$PLUGIN_DIR" submodule update --init -- "$SUBMODULE" || fail "submodule update 失败：$SUBMODULE"
ACTUAL_PIN="$(git -C "$SUB_DIR" rev-parse HEAD 2>/dev/null || true)"
[ "$ACTUAL_PIN" = "$PIN" ] || fail "子仓 HEAD $ACTUAL_PIN ≠ 插件 pin $PIN（先 git submodule update --init）"

# ③ 构建：默认构建 pin 对应的子仓 web/；开发验证可 --from-worktree。
if [ "$FROM_WORKTREE" = "1" ]; then
  BUILD_WEB="$ROOT/web"
  note "构建源：当前 checkout（$BUILD_WEB）"
else
  BUILD_WEB="$SUB_DIR/web"
  note "构建源：插件子仓 pin（$BUILD_WEB）"
fi
[ -f "$BUILD_WEB/esbuild.mjs" ] || fail "构建目录缺 esbuild.mjs：$BUILD_WEB"

if [ "$CLEAN_NPM" = "1" ] || [ ! -d "$BUILD_WEB/node_modules" ]; then
  if [ "${SKIP_NPM_CI:-0}" = "1" ]; then
    note "SKIP_NPM_CI=1：跳过 npm ci"
  else
    note "安装依赖：cd '$BUILD_WEB' && npm ci"
    (cd "$BUILD_WEB" && npm ci) || fail "npm ci 失败：$BUILD_WEB"
  fi
else
  note "node_modules 已就绪，跳过 npm ci（--clean-npm 可强制）"
fi

note "构建前端：cd '$BUILD_WEB' && npm run build"
(cd "$BUILD_WEB" && npm run build) || fail "npm run build 失败"
SRC_DIST="$BUILD_WEB/dist"
[ -f "$SRC_DIST/version.json" ] || fail "构建产物缺 version.json：$SRC_DIST（esbuild 未注入版本）"

# ④ 产物自证：commit 必须与 pin 同一提交（--from-worktree 时与当前 HEAD 比）。
EXPECT_COMMIT="$PIN"
if [ "$FROM_WORKTREE" = "1" ]; then
  EXPECT_COMMIT="$(git -C "$ROOT" rev-parse HEAD)"
fi
if ! node - "$SRC_DIST/version.json" "$EXPECT_COMMIT" <<'NODE'
const { readFileSync } = require('node:fs');
const [file, expected] = process.argv.slice(2);
const v = JSON.parse(readFileSync(file, 'utf8'));
const got = String(v.commit || v.shortCommit || '');
const want = String(expected || '');
const same = got && want && (got === want || got.startsWith(want) || want.startsWith(got));
if (!v.injected || !got) { console.error('[rebuild-console] version.json 未注入 commit（injected=' + v.injected + ' got=' + got + '）'); process.exit(1); }
if (!same) { console.error('[rebuild-console] 产物 commit ' + got + ' ≠ 预期 ' + want.slice(0, 7) + '（构建源与 pin 不一致）'); process.exit(1); }
console.log('[rebuild-console] 产物自证：commit=' + got + ' builtAt=' + (v.builtAt || v.buildTime || '') + ' pin=' + (v.pin || ''));
NODE
then
  fail "产物 commit 与 pin 不一致；检查构建源/子仓 pin"
fi

# ⑤ 同步到部署面（同一目录=原地构建，无需复制）。
DIST_DIR="${CORE_CONSOLE_WEB_DIST:-$SUB_DIR/web/dist}"
mkdir -p "$DIST_DIR"
if [ "$(cd "$SRC_DIST" && pwd -P)" != "$(cd "$DIST_DIR" && pwd -P)" ]; then
  note "同步产物：$SRC_DIST → $DIST_DIR"
  # #260 分块产物：入口 console.<hash>.js 会 import chunk-*.js / boot.*.js；只拷
  # console.* 会让部署面 404 白屏。整目录同步（含 .map/version.json），再自证。
  for f in console.js console.css version.json; do
    [ -f "$SRC_DIST/$f" ] || fail "构建产物缺 $f"
  done
  cp -a "$SRC_DIST"/. "$DIST_DIR"/ || fail "复制产物失败：$SRC_DIST → $DIST_DIR"
  # 同步后逐项核对 manifest 引用的资产都在（防复制截断/漏拷 chunk）。
  node - "$DIST_DIR/version.json" "$DIST_DIR" <<'NODE'
const { existsSync, readFileSync } = require('node:fs');
const path = require('node:path');
const [manifest, dir] = process.argv.slice(2);
const v = JSON.parse(readFileSync(manifest, 'utf8'));
const assets = v.assets || {};
const want = [assets.js, assets.entry, assets.css, ...Object.values(assets.chunks || {})].filter(Boolean);
const missing = want.filter((f) => !existsSync(path.join(dir, f)));
if (missing.length) { console.error('[rebuild-console] 部署面缺产物：' + missing.join(', ')); process.exit(1); }
console.log('[rebuild-console] 部署面资产齐备：' + want.length + ' 个（含 chunk）');
NODE
else
  note "部署面 dist 与构建目录同一路径，免复制"
fi

# ⑥ 同步后再自证一次（防复制截断/指错目录）。
if [ "${SKIP_PIN_CHECK:-0}" != "1" ]; then
  node "$SCRIPT_DIR/check-console-pin.mjs" --repo "$ROOT" --plugin "$PLUGIN_DIR" --base "$PIN_BASE" --max-behind "$MAX_BEHIND" --dist "$DIST_DIR" --require-dist \
    || fail "同步后校验失败（pin/产物不一致）"
fi

# ⑦ 重启 dsh 宿主（cored 重启不改变前端；控制台是插件侧静态产物）。
if [ "$NO_RESTART" = "1" ]; then
  note "已跳过重载（--no-restart）；部署面生效需自行重启 dsh"
else
  note "重载 dsh：$RELOAD_CMD"
  eval "$RELOAD_CMD" || fail "重载失败：$RELOAD_CMD（产物已更新，服务未重载）"
fi

note "完成：pin=${PIN:0:7} dist=$DIST_DIR"
