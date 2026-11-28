#!/bin/bash
# gh-watch-run —— gh-watch 常驻包装（systemd ExecStart 入口；issue #28 常驻部署）。
# 三段职责：
#   ① 环境注入：从 ~/.dsh/gh-token.env 取 GH_TOKEN（token 不写进 unit 文件）；
#      从 ~/.dsh/cored.addr 读实时 cored 地址（cored 重启换端口，不可写死在 unit）。
#   ② 状态幂等：seen 固定落 ~/.dsh/gh-watch-seen.json（重启不重产事件，账面干净）。
#   ③ 自监控：轮询失败/进程异常退出 → 发 HeartbeatLost（attention 族，
#      involved=ServiceInstance/systems/agent/gh-watch → parent-agent+notification/*），
#      按小时 dedup 收敛，断流不静默。
# 注：README 的 --loop 即本桥缺省模式（main.go 仅 --once 单跑）；显式传 --loop 会被
#     flag.Parse 拒绝，故这里以「无 --once」方式启动常驻循环。
set -u
HOME_DIR=/home/friddle
BIN="$HOME_DIR/bin/gh-watch"
CTL="$HOME_DIR/bin/corectl"
TOKEN_ENV="$HOME_DIR/.dsh/gh-token.env"
ADDR_FILE="$HOME_DIR/.dsh/cored.addr"
STATE="$HOME_DIR/.dsh/gh-watch-seen.json"
LOG="$HOME_DIR/.local/state/gh-watch-run.log"
REPOS=core_system_workservice
LABEL=needs-triage
INTERVAL=1m
INVOLVED=ServiceInstance/systems/agent/gh-watch

mkdir -p "$(dirname "$LOG")"
log() { echo "[$(date '+%Y-%m-%dT%H:%M:%S%z')] $*" >>"$LOG"; }

# ① 环境注入
if [ -f "$TOKEN_ENV" ]; then
  set -a
  . "$TOKEN_ENV"
  set +a
fi
if [ -z "${GH_TOKEN:-}" ]; then
  log "GH_TOKEN 缺席 → 本拍退出（systemd Restart 会重试；告警见 EXIT trap）"
  exit 3
fi
CORED_ADDR=$(tr -d '[:space:]' <"$ADDR_FILE" 2>/dev/null || true)
if [ -z "$CORED_ADDR" ]; then
  log "cored.addr 缺席 → 本拍退出（等插件就绪写地址；告警见 EXIT trap）"
  exit 4
fi
export CORED_ADDR

# ③ 自监控：HeartbeatLost = 人注意终态族（notifygate 恒放行），owner:agent 行→parent-agent
alert_lost() {
  local why="$1" hour
  hour=$(date +%Y%m%d%H)
  HOME="$HOME_DIR" "$CTL" --subject gh-watch-monitor event publish \
    --type HeartbeatLost --involved "$INVOLVED" --level error \
    --dedup "gh-watch:lost:$hour" >>"$LOG" 2>&1 \
    && log "HeartbeatLost 已发（$why；dedup gh-watch:lost:$hour）" \
    || log "HeartbeatLost 发送失败（cored 未就绪；$why，下拍重试）"
}

# EXIT trap：异常退出（含上面两处早期退出）补一次告警；正常停机(rc=0，SIGTERM)不报。
on_exit() {
  local rc=$?
  [ "$rc" -ne 0 ] && alert_lost "bridge-exit(rc=$rc)"
  return 0
}
trap on_exit EXIT

# 桥把轮询失败写 stderr（"gh-watch: 本拍失败"）；旁路逐行透传 + 命中即告警。
tap_stderr() {
  local line
  while IFS= read -r line; do
    printf '%s\n' "$line" >&2
    case "$line" in
      *"本拍失败"*) alert_lost "poll-failure" ;;
    esac
  done
}

# ② 常驻循环启动（无 --once = --loop 缺省常驻；state 落 .dsh）
log "启动 repos=$REPOS label=$LABEL cored=$CORED_ADDR state=$STATE"
"$BIN" --repos "$REPOS" --label "$LABEL" --cored "$CORED_ADDR" \
  --state-file "$STATE" --interval "$INTERVAL" 2> >(tap_stderr >&2)
rc=$?
log "桥退出 rc=$rc"
exit "$rc"
