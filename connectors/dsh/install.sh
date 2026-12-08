#!/usr/bin/env bash
# install.sh —— 部署面安装器（issue #317 单一权威源装置，2026-12-08）。
# 把仓内宿主会话执行件安装到部署目录 ~/bin（生产 PATH 实际执行位）：
#   ./install.sh              # 安装到 ~/bin（缺省）
#   DEST=/path ./install.sh   # 显式目标目录
# 语义：
#   ① 已装文件与仓内一致 → skip（幂等，不无谓换装）；
#   ② 已装文件与仓内不一致 → 先留 .bak-<前16hash> 再覆盖（部署侧手工热改可回溯——
#      .bak-312 同词形；不留痕的覆盖=热改丢失）；
#   ③ 装完打印逐文件 sha256 对账行（人工可核；机器对账走 cored 启动指纹巡检）。
# 配套：cored 启动时按 fingerprints317 对账部署面（漂移=告警日志，缺口可见）。
set -euo pipefail
SRC="$(cd "$(dirname "$0")" && pwd)"
DEST="${DEST:-$HOME/bin}"
mkdir -p "$DEST"
# #317 指纹对账面同一份清单（单一事实源——部署安装与启动巡检逐文件同口径）
ARTIFACTS="service-session.mjs service-session.sh task-spawn.sh ignite-loop.sh"
for f in $ARTIFACTS; do
  if [ ! -f "$SRC/$f" ]; then echo "install: 仓内缺 $f（清单与实体漂移——先补仓）" >&2; exit 1; fi
  want=$(sha256sum "$SRC/$f" | cut -d' ' -f1)
  if [ -f "$DEST/$f" ] && [ "$(sha256sum "$DEST/$f" | cut -d' ' -f1)" = "$want" ]; then
    echo "install: $f（部署面与仓内一致，skip）"
    continue
  fi
  if [ -f "$DEST/$f" ]; then
    had=$(sha256sum "$DEST/$f" | cut -d' ' -f1)
    cp -p "$DEST/$f" "$DEST/$f.bak-${had:0:16}"
    echo "install: $f 部署面与仓内漂移——原版留 $f.bak-${had:0:16}（热改可回溯）"
  fi
  install -m 755 "$SRC/$f" "$DEST/$f"
  echo "install: $f 已安装 sha256=${want:0:16} → $DEST/$f"
done
echo "install: 完成（部署面已对齐仓内 pin；指纹对账=cored 启动巡检日志 fingerprints317 词形）"
