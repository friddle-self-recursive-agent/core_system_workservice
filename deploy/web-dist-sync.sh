#!/usr/bin/env bash
# web-dist-sync.sh —— 前端 dist 同步闸执行体（issue #110，2026-11-29 用户实证）。
#
# 痛点：#80 等前端 issue 源码已实现、test 全绿，但 dsh 挂载的 dist 仍是旧产物
# （11-28 20:50，零 data-rn-logs）——源码上线≠部署面更新。本脚本把
#   「W/web 构建产物 → dsh 挂载 dist」
# 做成硬机制：web/** 变更后调用本脚本，完成 build → md5 比对 → 备份 → 同步 →
# 重载 dsh → 留痕；幂等（md5 相同不动）、dry-run 可验证、失败 fail-loud。
#
# 用法：
#   bash web-dist-sync.sh --dry-run            # 只比对 md5 并打印计划（不写盘/不重载）
#   bash web-dist-sync.sh                      # 实做：build+比对+备份+同步+重载+留痕
#   WEB_DIR=/path/to/web DEPLOY_DIST_DIR=/path/to/dsh/dist bash web-dist-sync.sh
#
# 环境变量（均可覆盖，便于 CI/Apply 节点注入）：
#   WEB_DIR          前端工程目录（默认 <repo>/web）
#   DEPLOY_DIST_DIR  dsh 挂载 dist（默认 <workspace>/core_system_dsh_plugin/core_system/web/dist）
#   BACKUP_ROOT      备份根目录（默认 <DEPLOY_DIST_DIR>/../dist-backups）
#   AUDIT_LOG        审计行落盘（默认 <repo>/deploy/web-dist-sync.log；dry-run 不写）
#   DSH_SERVICE      dsh 服务名（默认 dsh-core-system）
#   RELOAD_CMD       重载命令（默认 systemctl restart <DSH_SERVICE>）
#   ARTIFACTS        产物清单（默认 "console.js console.css"）
#   FEATURE_WORDS    部署面特征词（默认 "data-rn-sess data-rn-logs data-rn-drawer"，#80 三层抽屉锚）
#   SOURCE_COMMIT    源仓 commit 锚（默认自动取 web 所在仓 HEAD 短号）
#   SKIP_BUILD=1     跳过 npm run build（仅本地验证脚本编排用；实做禁止）
#
# 判定/留痕口径与 internal/webdistsync 同款（md5 集合指纹 + JSON 单行审计）；
# Go 侧单测钉死幂等/备份命名/审计字段，本脚本负责 I/O 与重启。
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

WEB_DIR="${WEB_DIR:-$ROOT/web}"
AUDIT_LOG="${AUDIT_LOG:-$SCRIPT_DIR/web-dist-sync.log}"
DSH_SERVICE="${DSH_SERVICE:-dsh-core-system}"
RELOAD_CMD="${RELOAD_CMD:-systemctl restart $DSH_SERVICE}"
ARTIFACTS="${ARTIFACTS:-console.js console.css}"
FEATURE_WORDS="${FEATURE_WORDS:-data-rn-sess data-rn-logs data-rn-drawer}"
SKIP_BUILD="${SKIP_BUILD:-0}"
DRY_RUN=0

# 工作区根（兼容 git worktree：main worktree 的父目录才是三仓并列层）。
MAIN_ROOT="$(git -C "$ROOT" worktree list --porcelain 2>/dev/null | awk '/^worktree /{print $2; exit}' || true)"
WORKSPACE="$(dirname "${MAIN_ROOT:-$ROOT}")"
DEPLOY_DIST_DIR="${DEPLOY_DIST_DIR:-$WORKSPACE/core_system_dsh_plugin/core_system/web/dist}"
BACKUP_ROOT="${BACKUP_ROOT:-$(dirname "$DEPLOY_DIST_DIR")/dist-backups}"
SOURCE_COMMIT="${SOURCE_COMMIT:-$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)}"

usage() {
  printf '%s\n' \
    'web-dist-sync.sh —— 前端 dist 同步闸（issue #110）' \
    '  -n|--dry-run   只比对 md5 并打印计划（不写盘/不重载/不落审计）' \
    '  -h|--help      显示本帮助' \
    '环境变量：WEB_DIR DEPLOY_DIST_DIR BACKUP_ROOT AUDIT_LOG DSH_SERVICE' \
    '          RELOAD_CMD ARTIFACTS FEATURE_WORDS SOURCE_COMMIT SKIP_BUILD'
}

while [ $# -gt 0 ]; do
  case "$1" in
    -n|--dry-run) DRY_RUN=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "[web-dist-sync] 未知参数: $1（--dry-run / --help）" >&2; exit 2 ;;
  esac
done

alert() {
  echo "[web-dist-sync][ALERT] $*" >&2
  if command -v logger >/dev/null 2>&1; then
    logger -p user.err "web-dist-sync: $*" 2>/dev/null || true
  fi
}
note() { echo "[web-dist-sync] $*"; }

# 集合指纹：与 internal/webdistsync.AggregateMD5 同口径——按名字排序拼 name:md5; 再取 md5。
# $1=关联数组名（nameref），$2=产物清单；缺失产物以空 md5 参与拼接（≠有产物）。
aggregate_md5() {
  local -n ref="$1"
  local names="$2" joined="" name
  for name in $(printf '%s\n' $names | sort); do
    joined+="${name}:${ref[$name]:-};"
  done
  printf '%s' "$joined" | md5sum | awk '{print $1}'
}

# JSON 单行审计（字段固定；detail 去引号/反斜杠防破坏 JSON）。
json_escape() { printf '%s' "$1" | tr -d '"\\' | tr '\n' ' '; }
trace_line() {
  local action="$1" src="$2" before="$3" after="$4" detail="$5"
  local dry_json
  dry_json="$([ "$DRY_RUN" -eq 1 ] && echo true || echo false)"
  printf '{"event":"web-dist-sync","at":"%s","action":"%s","source_md5":"%s","target_md5_before":"%s","target_md5_after":"%s","source_commit":"%s","dry_run":%s,"detail":"%s"}' \
    "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$action" "$src" "$before" "$after" \
    "$SOURCE_COMMIT" "$dry_json" "$(json_escape "$detail")"
}
record_trace() {
  local line="$1"
  echo "$line"
  if [ "$DRY_RUN" -eq 0 ]; then
    printf '%s\n' "$line" >> "$AUDIT_LOG" || alert "审计行落盘失败: $AUDIT_LOG"
    if command -v logger >/dev/null 2>&1; then
      logger -p user.info "$line" 2>/dev/null || true
    fi
  fi
}

note "模式=$([ "$DRY_RUN" -eq 1 ] && echo dry-run || echo apply) 源=$WEB_DIR/dist 目标=$DEPLOY_DIST_DIR commit=$SOURCE_COMMIT"

# ① build：dry-run 也 build（否则比对的是陈旧产物，dry-run 失去意义）。
if [ "$SKIP_BUILD" = "1" ]; then
  note "SKIP_BUILD=1：跳过 npm run build（仅验证编排用）"
elif [ ! -d "$WEB_DIR" ]; then
  alert "前端工程目录不存在: $WEB_DIR"; exit 1
else
  note "构建前端产物：npm run build"
  if ! (cd "$WEB_DIR" && npm run build); then
    alert "npm run build 失败——不同步、不重载，保持旧 dist 不变"
    record_trace "$(trace_line failed "" "" "" "npm run build failed")"
    exit 1
  fi
fi

SRC_DIR="$WEB_DIR/dist"
if [ ! -d "$SRC_DIR" ]; then
  alert "构建产物目录不存在: $SRC_DIR"; exit 1
fi

# ② md5 采集：源/目标分别入关联数组，目标缺失产物=空指纹（参与判定）。
declare -A SRCSUM DSTSUM
for f in $ARTIFACTS; do
  if [ -f "$SRC_DIR/$f" ]; then
    SRCSUM[$f]="$(md5sum "$SRC_DIR/$f" | awk '{print $1}')"
  else
    SRCSUM[$f]=""
  fi
  if [ -f "$DEPLOY_DIST_DIR/$f" ]; then
    DSTSUM[$f]="$(md5sum "$DEPLOY_DIST_DIR/$f" | awk '{print $1}')"
  else
    DSTSUM[$f]=""
  fi
done
SRC_MD5="$(aggregate_md5 SRCSUM "$ARTIFACTS")"
DST_MD5="$(aggregate_md5 DSTSUM "$ARTIFACTS")"

# ③ 变更清单（逐产物比对，源非空且目标缺失/不同）。
CHANGED=""
for f in $ARTIFACTS; do
  if [ -n "${SRCSUM[$f]}" ] && [ "${SRCSUM[$f]}" != "${DSTSUM[$f]}" ]; then
    CHANGED+="$f "
  fi
done
CHANGED="${CHANGED% }"
BACKUP_DIR="$BACKUP_ROOT/$(date -u +%Y%m%dT%H%M%SZ)-${SRC_MD5:0:8}"

note "源集合 md5=$SRC_MD5  部署面 md5=$DST_MD5  变更=${CHANGED:-（无，幂等 noop）}"

if [ "$DRY_RUN" -eq 1 ]; then
  note "--- dry-run 计划（不写盘/不重载/不落审计）---"
  for f in $ARTIFACTS; do
    note "  $f: src=$([ -n "${SRCSUM[$f]}" ] && echo "${SRCSUM[$f]}" || echo MISSING) -> dst=$([ -n "${DSTSUM[$f]}" ] && echo "${DSTSUM[$f]}" || echo MISSING)"
  done
  note "  备份目录: $BACKUP_DIR"
  note "  重载命令: $RELOAD_CMD"
  note "  特征词检查: $FEATURE_WORDS"
  if [ -n "$CHANGED" ]; then
    note "  审计行(计划): $(trace_line sync "$SRC_MD5" "$DST_MD5" "$SRC_MD5" "dry-run plan: changed=$CHANGED backup=$BACKUP_DIR reload=$RELOAD_CMD")"
    note "  结论: 需同步（dry-run 未执行）"
  else
    note "  审计行(计划): $(trace_line noop "$SRC_MD5" "$DST_MD5" "$DST_MD5" "dry-run plan: noop")"
    note "  结论: 幂等 noop（dry-run 未执行）"
  fi
  exit 0
fi

# ④ 幂等：md5 全一致 → 不动 dist、不重载。
if [ -z "$CHANGED" ]; then
  record_trace "$(trace_line noop "$SRC_MD5" "$DST_MD5" "$DST_MD5" "noop: dist md5 identical, no backup no reload")"
  note "幂等命中：部署面已是最新，未备份未重载"
  exit 0
fi

# ⑤ 备份 → 同步 → 校验 → 重载 → 留痕（任一失败 fail-loud）。
mkdir -p "$BACKUP_ROOT"
if [ -d "$DEPLOY_DIST_DIR" ]; then
  cp -a "$DEPLOY_DIST_DIR" "$BACKUP_DIR" || { alert "备份失败: $BACKUP_DIR"; record_trace "$(trace_line failed "$SRC_MD5" "$DST_MD5" "" "backup failed: $BACKUP_DIR")"; exit 1; }
  note "已备份旧 dist → $BACKUP_DIR"
else
  note "部署面 dist 不存在，跳过备份（首次同步）"
fi

mkdir -p "$DEPLOY_DIST_DIR"
for f in $CHANGED; do
  cp -f "$SRC_DIR/$f" "$DEPLOY_DIST_DIR/$f" || { alert "同步失败: $f"; record_trace "$(trace_line failed "$SRC_MD5" "$DST_MD5" "" "copy failed: $f")"; exit 1; }
done

# 同步后指纹按同口径重算校验（防 cp 截断/写错）。
declare -A AFTERSUM
for f in $ARTIFACTS; do
  if [ -f "$DEPLOY_DIST_DIR/$f" ]; then
    AFTERSUM[$f]="$(md5sum "$DEPLOY_DIST_DIR/$f" | awk '{print $1}')"
  else
    AFTERSUM[$f]=""
  fi
done
AFTER_MD5="$(aggregate_md5 AFTERSUM "$ARTIFACTS")"
if [ "$AFTER_MD5" != "$SRC_MD5" ]; then
  alert "同步校验失败：部署面指纹 $AFTER_MD5 != 源指纹 $SRC_MD5（请回滚 $BACKUP_DIR）"
  record_trace "$(trace_line failed "$SRC_MD5" "$DST_MD5" "$AFTER_MD5" "post-copy md5 mismatch, rollback=$BACKUP_DIR")"
  exit 1
fi

note "重载 dsh：$RELOAD_CMD"
if ! eval "$RELOAD_CMD"; then
  alert "重载失败：$RELOAD_CMD（dist 已更新但服务未重载，需人工介入；备份在 $BACKUP_DIR）"
  record_trace "$(trace_line failed "$SRC_MD5" "$DST_MD5" "$AFTER_MD5" "reload failed: $RELOAD_CMD backup=$BACKUP_DIR")"
  exit 1
fi

# ⑥ 特征词检查（「部署面 GUI 可复现」判据；缺失告警但不回滚——不同批次词形不同）。
JS_FILE="$DEPLOY_DIST_DIR/console.js"
if [ -f "$JS_FILE" ]; then
  MISSING=""
  for w in $FEATURE_WORDS; do
    grep -q -- "$w" "$JS_FILE" || MISSING+="$w "
  done
  MISSING="${MISSING% }"
  if [ -n "$MISSING" ]; then
    alert "部署面 dist 缺特征词: $MISSING（GUI 可能仍显旧界面，请核对 web/** 是否已合入 main）"
  else
    note "特征词全命中：$FEATURE_WORDS"
  fi
fi

record_trace "$(trace_line sync "$SRC_MD5" "$DST_MD5" "$AFTER_MD5" "synced changed=$CHANGED backup=$BACKUP_DIR reload=$RELOAD_CMD")"
note "同步完成：变更=$CHANGED 备份=$BACKUP_DIR 审计=$AUDIT_LOG"
