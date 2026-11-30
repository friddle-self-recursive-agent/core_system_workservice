#!/usr/bin/env bash
# w5alive-heartbeat.sh —— issue #81：自循环 headless 会话每轮写独立心跳（写入端）。
#
# 契约（与 internal/patrol/w5alive.go 同源，禁止漂移）：
#   * 路径 = <root>/profiles/<profile>/loop-heartbeat.json —— profile 隔离，绝不写共享
#     ~/.dsh/sessions/--home-friddle--；目录 mtime / 文件 mtime 都不是活性证据；
#   * 内容 = 单行 JSON：profile / seq（严格递增）/ at（UTC RFC3339）/ pid / note；
#   * 先写同目录 .tmp，再 mv 原子 rename——读侧永不看到半截 JSON；
#   * profile 白名单 [A-Za-z0-9][A-Za-z0-9_.-]{0,63} 且禁 ".."，防路径穿越冒充别的 profile。
#
# 用法：w5alive-heartbeat.sh [--root DIR] [--profile NAME] [--note TEXT]
# 缺省：root=/home/friddle/.local/state/core-loop-alive profile=core-headless
# 输出：path=<路径> seq=<序号> at=<UTC 时刻>（可由调用方追加到 loop.log 留痕）。
# 环境变量 W5ALIVE_ROOT / W5ALIVE_PROFILE / W5ALIVE_NOTE 等价（命令行优先）。
set -u

ROOT="${W5ALIVE_ROOT:-/home/friddle/.local/state/core-loop-alive}"
PROFILE="${W5ALIVE_PROFILE:-core-headless}"
NOTE="${W5ALIVE_NOTE:-}"

usage() {
  echo "用法: $0 [--root DIR] [--profile NAME] [--note TEXT]" >&2
  exit 2
}
while [ "$#" -gt 0 ]; do
  case "$1" in
    --root)    [ "$#" -ge 2 ] || usage; ROOT="$2"; shift 2 ;;
    --profile) [ "$#" -ge 2 ] || usage; PROFILE="$2"; shift 2 ;;
    --note)    [ "$#" -ge 2 ] || usage; NOTE="$2"; shift 2 ;;
    -h|--help) usage ;;
    *) echo "未知参数: $1" >&2; usage ;;
  esac
done

if ! [[ "$PROFILE" =~ ^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$ ]] || [[ "$PROFILE" == *..* ]]; then
  echo "非法 profile（白名单 [A-Za-z0-9_.-] 禁 ..）: $PROFILE" >&2
  exit 2
fi
case "$ROOT" in
  ""|/*) ;;
  *) echo "root 须为绝对路径（防相对路径漂移）: $ROOT" >&2; exit 2 ;;
esac

case "$NOTE" in
  *$'\n'*|*$'\r'*) echo "note 不得含换行（JSON 单行契约）" >&2; exit 2 ;;
esac
dir="$ROOT/profiles/$PROFILE"
mkdir -p "$dir" || { echo "建心跳目录失败: $dir" >&2; exit 1; }
hb="$dir/loop-heartbeat.json"

# 上一拍 seq 从内容读取（不从 mtime 推断）；损坏/缺席按 0 起算，新写入即 1。
prev=0
if [ -f "$hb" ]; then
  parsed=$(sed -n 's/.*"seq"[[:space:]]*:[[:space:]]*\([0-9][0-9]*\).*/\1/p' "$hb" | head -1)
  case "$parsed" in
    ''|*[!0-9]*) : ;; # 损坏状态按 0 起算（evaluator 侧会按 seq 停更/回退判死）
    *) prev="$parsed" ;;
  esac
fi
seq=$((prev + 1))

at=$(date -u +%Y-%m-%dT%H:%M:%SZ) || exit 1
# note 可能含引号/反斜杠：转义后再进 JSON（profile 已是白名单，无需转义）。
note_json=$(printf '%s' "$NOTE" | sed 's/\\/\\\\/g; s/"/\\"/g')
tmp="$dir/.loop-heartbeat.$$.tmp"
trap 'rm -f "$tmp"' EXIT
printf '{"profile":"%s","seq":%d,"at":"%s","pid":%d,"note":"%s"}\n' \
  "$PROFILE" "$seq" "$at" "$$" "$note_json" > "$tmp" || exit 1
mv -f "$tmp" "$hb" || { echo "心跳原子 rename 失败: $hb" >&2; exit 1; }

printf 'path=%s seq=%d at=%s\n' "$hb" "$seq" "$at"
