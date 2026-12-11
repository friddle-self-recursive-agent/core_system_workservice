#!/usr/bin/env bash
# bump-console-pin.sh —— #258 插件仓子仓指针跟随 workservice main（publish 相位可调的一跳）。
#
# 背景：workservice main 合并后，插件仓 `core_system` 子仓 pin 不会自己动。默认只 bump
# 本地插件仓并提交（不 push）；`--push` 才推 origin/main。典型接线：
#   workservice merge → bash web/bump-console-pin.sh --push → bash web/rebuild-console.sh
#
# 用法：
#   bash web/bump-console-pin.sh --dry-run     # 只打印 from→to
#   bash web/bump-console-pin.sh               # 本地 bump + commit（不 push）
#   bash web/bump-console-pin.sh --push        # bump + commit + push 插件仓 main
#   bash web/bump-console-pin.sh --to <ref>    # 指定目标（默认 origin/main）
#
# 环境变量：PLUGIN_DIR（默认 <workspace>/core_system_dsh_plugin）
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(git -C "$SCRIPT_DIR" rev-parse --show-toplevel 2>/dev/null || (cd "$SCRIPT_DIR/.." && pwd))"
MAIN_ROOT="$(git -C "$ROOT" worktree list --porcelain 2>/dev/null | awk '/^worktree /{print $2; exit}' || true)"
WORKSPACE="$(dirname "${MAIN_ROOT:-$ROOT}")"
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
TO="origin/main"
PUSH=0
DRY_RUN=0

note() { echo "[bump-console-pin] $*"; }
alert() { echo "[bump-console-pin][ALERT] $*" >&2; }
fail() { alert "$*"; exit 1; }

usage() {
  printf '%s\n' \
    'bump-console-pin.sh —— #258 插件子仓 pin 跟随 workservice main' \
    '  --to <ref>    目标 commit（默认 origin/main）' \
    '  --push        commit 后 push 插件仓 origin HEAD:main' \
    '  -n|--dry-run  只打印 from→to，不写盘' \
    '  -h|--help     本帮助'
}

while [ $# -gt 0 ]; do
  case "$1" in
    --to) TO="${2:-}"; [ -n "$TO" ] || { usage; exit 2; }; shift 2 ;;
    --push) PUSH=1; shift ;;
    -n|--dry-run) DRY_RUN=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "[bump-console-pin] 未知参数: $1" >&2; usage; exit 2 ;;
  esac
done

[ -d "$PLUGIN_DIR" ] || fail "插件仓缺席：$PLUGIN_DIR（用 PLUGIN_DIR 指路）"
[ -d "$SUB_DIR" ] || fail "子仓目录缺席：$SUB_DIR（先 submodule update --init $SUBMODULE）"

TARGET="$(git -C "$ROOT" rev-parse --verify "$TO^{commit}" 2>/dev/null || true)"
[ -n "$TARGET" ] || fail "目标 ref 解析失败：$TO"
SHORT="${TARGET:0:7}"
PIN="$(git -C "$PLUGIN_DIR" ls-tree HEAD "$SUBMODULE" | awk '/^160000 commit /{print $3; exit}')"
[ -n "$PIN" ] || fail "插件仓 HEAD 没有 $SUBMODULE gitlink（#1：若 ls-tree 出 120000 symlink，修复路径：git rm --cached $SUBMODULE && rm $SUBMODULE && git submodule add --force <workservice-url> $SUBMODULE && git -C $SUBMODULE checkout origin/main，再跑本脚本）"

# 目标必须是 workservice 主线祖先/本身（防把未合并分支 pin 进去）。
if [ "$TO" = "origin/main" ]; then
  MAIN_SHA="$(git -C "$ROOT" rev-parse --verify 'origin/main^{commit}' 2>/dev/null || true)"
  if [ -n "$MAIN_SHA" ] && ! git -C "$ROOT" merge-base --is-ancestor "$TARGET" "$MAIN_SHA"; then
    fail "目标 $SHORT 不是 origin/main 的祖先；拒绝 bump 未合并分支"
  fi
fi

if [ "$PIN" = "$TARGET" ]; then
  note "pin 已对齐：$SHORT（noop）"
  exit 0
fi

note "pin：${PIN:0:7} → $SHORT（$TO）"
if [ "$DRY_RUN" = "1" ]; then
  note "dry-run：将 git -C '$SUB_DIR' checkout --detach $SHORT && git -C '$PLUGIN_DIR' add $SUBMODULE && commit$([ "$PUSH" = "1" ] && echo ' + push origin HEAD:main')"
  exit 0
fi

# 目标 commit 必须已在子仓对象库；缺则 fetch（不 fetch 整仓历史，按 sha 拉）。
if ! git -C "$SUB_DIR" cat-file -e "$TARGET^{commit}" 2>/dev/null; then
  note "子仓缺目标 commit，尝试 fetch"
  git -C "$SUB_DIR" fetch origin "$TARGET" 2>/dev/null || git -C "$SUB_DIR" fetch origin main || fail "fetch 目标 commit 失败：$SHORT"
  git -C "$SUB_DIR" cat-file -e "$TARGET^{commit}" 2>/dev/null || fail "子仓仍缺目标 commit：$SHORT"
fi

git -C "$SUB_DIR" checkout --detach "$TARGET" >/dev/null 2>&1 || fail "子仓 checkout 失败：$SHORT（先清理未提交改动）"
git -C "$PLUGIN_DIR" add "$SUBMODULE" || fail "暂存子仓指针失败"
git -C "$PLUGIN_DIR" commit -m "chore(pin): workservice@$SHORT——控制台前端跟随 main (#258)" -- "$SUBMODULE" >/dev/null || fail "插件仓 commit 失败"
note "已 bump 并提交插件仓：$(git -C "$PLUGIN_DIR" rev-parse --short HEAD)"

if [ "$PUSH" = "1" ]; then
  git -C "$PLUGIN_DIR" push origin HEAD:main || fail "push 插件仓失败（本地 commit 仍在，可重试）"
  note "已 push 插件仓 origin/main"
else
  note "未 push（--push 才推）；部署前请确认插件仓已推送并 rebuild dist"
fi
