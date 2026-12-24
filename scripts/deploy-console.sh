#!/bin/bash
# deploy-console.sh —— 控制台原子发布（opt-33，2026-12-04）
#
# 背景（实测踩坑三次）：
#   1) 往错误目录构建 —— 服务端读的是 dsh 插件的 dist，不是本仓 dist；
#   2) 直接 rsync 覆盖 —— 复制期间用户可能拿到新旧混合的文件（chunk 404 / 白屏）；
#   3) index 与 dist 不同步 —— 服务端 index 指向的 boot 哈希在 dist 里不存在 → 整站白屏。
#
# 做法：
#   build → 备份当前 dist 到 dist.bak-<ts> → rsync --delay-updates（先落临时名再原子改名）
#   → 按时间窗 GC 超期旧 chunk → 发布后校验「服务端 index 引用的 boot」确实存在于目标 dist，
#   不一致自动回滚。
#   #381：同步与回滚都不再 --delete——产物文件名带内容哈希，新旧天然不冲突；旧 index 引用的
#   chunk 始终留在 DST，已开会话 SPA 内跳转不再 404（前端 chunk 404 强刷为兜底，非必须动作）。
#
# 用法：scripts/deploy-console.sh [目标dist目录] [校验URL]
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DST="${1:-/home/friddle/Project/self-recursive-agent/core_system_dsh_plugin/core_system/web/dist}"
VERIFY_URL="${2:-https://<core-agent-host>/core-console/}"
SRC="$REPO_ROOT/web/dist"

make -C "$REPO_ROOT" deploy-check
echo "[deploy] 构建：$REPO_ROOT/web"
cd "$REPO_ROOT/web" && npm run build 2>&1 | tail -1

BOOT_LOCAL=$(grep -o 'boot\.[a-z0-9]*\.js' "$SRC/version.json" 2>/dev/null | head -1 || true)
[ -n "$BOOT_LOCAL" ] || BOOT_LOCAL=$(ls "$SRC" | grep -o 'boot\.[a-z0-9]*\.js' | head -1)
echo "[deploy] 本地 boot=$BOOT_LOCAL"

TS=$(date +%Y%m%d-%H%M%S)
if [ -d "$DST" ]; then
  BAK="${DST%/}.bak-$TS"
  cp -a "$DST" "$BAK"
  echo "[deploy] 已备份 → $BAK"
  # 只保留最近 3 份备份
  ls -dt "${DST%/}.bak-"* 2>/dev/null | tail -n +4 | xargs -r rm -rf
fi

mkdir -p "$DST"
# --delay-updates：先把所有文件写成临时名，最后统一改名——复制期间不会出现半截文件。
# #381 不再 --delete：文件名带内容哈希（boot.<hash>.js / chunk-*.<hash>.js / console.<hash>.css），
# 新旧天然不冲突；旧 index 引用的 chunk 留在 DST → 已开会话 SPA 内跳转不再 404。
rsync -a --delay-updates "$SRC/" "$DST/"
echo "[deploy] 已同步 → $DST（保留旧 chunk，不 --delete）"

# #381 产物保留窗：后台 GC 只删超出时间窗的旧构建产物（默认 24h；RETENTION_HOURS 可覆盖）。
# 只匹配带 8 位内容哈希的 *.js / *.css（含 .map）——console.js/console.css/version.json 等
# 别名与清单无哈希，且每次 rsync -a 刷新其 mtime，不参与 GC；刚同步的 boot/chunk mtime=构建时刻，
# 不会误删当前产物。
RETENTION_HOURS="${RETENTION_HOURS:-24}"
GC_AGE_MIN=$((RETENTION_HOURS * 60))
GC_RE='.*\.[0-9A-Za-z]{8}\.(js|css)(\.map)?'
gc_old=$(find "$DST" -maxdepth 1 -type f -mmin "+$GC_AGE_MIN" -regextype posix-extended -regex "$GC_RE" 2>/dev/null || true)
if [ -n "$gc_old" ]; then
  printf '%s\n' "$gc_old" | while IFS= read -r f; do rm -f -- "$f"; done
  echo "[deploy] GC 清理 $(printf '%s\n' "$gc_old" | wc -l) 个超过 ${RETENTION_HOURS}h 的旧 chunk"
fi

# 发布后校验：服务端 index 引用的 boot 必须在目标 dist 里存在
SERVED=$(curl -s -m 10 "$VERIFY_URL" | grep -o 'boot\.[a-z0-9]*\.js' | head -1 || true)
echo "[deploy] 服务端 index boot=${SERVED:-<取不到>}"
if [ -n "$SERVED" ] && [ ! -f "$DST/$SERVED" ]; then
  echo "[deploy] ✗ 校验失败：index 指向 $SERVED 但 dist 里没有——回滚" >&2
  if [ -n "${BAK:-}" ] && [ -d "${BAK:-}" ]; then
    rsync -a --delay-updates "$BAK/" "$DST/"  # #381 回滚同样不 --delete，保住旧 chunk
    echo "[deploy] 已回滚到 $BAK" >&2
  fi
  exit 1
fi
echo "[deploy] ✓ 校验通过（index 与 dist 一致）"
