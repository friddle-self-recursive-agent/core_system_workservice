#!/usr/bin/env bash
# w5alive-watchdog-probe.sh —— issue #81：watchdog 活性探针（判据替代共享 SESS 目录 mtime）。
#
# 只读 <root>/profiles/<profile>/loop-heartbeat.json：不给心跳文件 touch 新 mtime 的机会，
# 不扫 ~/.dsh/sessions/--home-friddle--（挂死 service 会话的假活性正是从这里混进来的）。
# 活 = 心跳内容 profile 匹配 ∧ seq 严格大于上次观测基线 ∧ at 未超阈值（缺省 2400s）；
# 死 = 任一不满足（含文件缺席、损坏、seq 停更、时间倒退、未来时间伪造）。
# 停滞段发 SessionStalled + ApprovalNeeded（dedup 语义键只含 profile，不含拍点），
# 同段只发一轮、seq 推进后复位；每拍结果追加 profile 私有 audit JSONL 留痕。
#
# 用法：w5alive-watchdog-probe.sh [--root DIR] [--profile NAME] [--threshold SEC]
#                                  [--ctl PATH] [--now-epoch SEC] [--no-emit]
# 输出：alive=1|0 reason=<词> seq=<n> last_seq=<n> age=<秒> published=<条数>
# watchdog 侧只需用本探针的 alive 取代旧 recent_session=[alive]（本文件不改 watchdog.sh）；
# 探针 alive=0 且无 headless 进程且无 .loop-hold 时才应 corectl loop 点火。
set -u

ROOT="${W5ALIVE_ROOT:-/home/friddle/.local/state/core-loop-alive}"
PROFILE="${W5ALIVE_PROFILE:-core-headless}"
THRESHOLD="${W5ALIVE_THRESHOLD:-2400}"
CTL="${W5ALIVE_CTL:-/home/friddle/bin/corectl}"
NOW_EPOCH="${W5ALIVE_NOW_EPOCH:-}"
EMIT=1
SUBJECT="${W5ALIVE_SUBJECT:-loop-alive-watchdog}"

usage() {
  echo "用法: $0 [--root DIR] [--profile NAME] [--threshold SEC] [--ctl PATH] [--now-epoch SEC] [--no-emit]" >&2
  exit 2
}
while [ "$#" -gt 0 ]; do
  case "$1" in
    --root)       [ "$#" -ge 2 ] || usage; ROOT="$2"; shift 2 ;;
    --profile)    [ "$#" -ge 2 ] || usage; PROFILE="$2"; shift 2 ;;
    --threshold)  [ "$#" -ge 2 ] || usage; THRESHOLD="$2"; shift 2 ;;
    --ctl)        [ "$#" -ge 2 ] || usage; CTL="$2"; shift 2 ;;
    --now-epoch)  [ "$#" -ge 2 ] || usage; NOW_EPOCH="$2"; shift 2 ;;
    --no-emit)    EMIT=0; shift ;;
    -h|--help)    usage ;;
    *) echo "未知参数: $1" >&2; usage ;;
  esac
done

if ! [[ "$PROFILE" =~ ^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$ ]] || [[ "$PROFILE" == *..* ]]; then
  echo "非法 profile: $PROFILE" >&2; exit 2
fi
case "$ROOT" in
  ""|/*) ;;
  *) echo "root 须为绝对路径: $ROOT" >&2; exit 2 ;;
esac
case "$THRESHOLD" in
  ''|*[!0-9]*) echo "threshold 须为非负整数秒: $THRESHOLD" >&2; exit 2 ;;
esac
case "$NOW_EPOCH" in
  '') NOW_EPOCH=$(date -u +%s) ;;
  *[!0-9]*) echo "now-epoch 须为整数秒: $NOW_EPOCH" >&2; exit 2 ;;
esac

dir="$ROOT/profiles/$PROFILE"
mkdir -p "$dir" || { echo "建探针目录失败: $dir" >&2; exit 1; }
hb="$dir/loop-heartbeat.json"
state="$dir/loop-alive-probe.state"
audit="$dir/loop-alive-probe-audit.jsonl"
state_tmp="$dir/.loop-alive-probe.$$.state.tmp"
trap 'rm -f "$state_tmp"' EXIT

# 状态基线（跨拍/跨进程存活：重启不把旧 seq 当新推进）。
last_seq=0
last_at=0
stalled=0
stall_seq=-1
last_reason=""
if [ -f "$state" ]; then
  v=$(sed -n 's/^last_seq=\([0-9][0-9]*\)$/\1/p' "$state" | head -1)
  [ -n "$v" ] && last_seq="$v"
  v=$(sed -n 's/^last_at=\([0-9][0-9]*\)$/\1/p' "$state" | head -1)
  [ -n "$v" ] && last_at="$v"
  v=$(sed -n 's/^stalled=\([01]\)$/\1/p' "$state" | head -1)
  [ -n "$v" ] && stalled="$v"
  v=$(sed -n 's/^stall_seq=\(-*[0-9][0-9]*\)$/\1/p' "$state" | head -1)
  [ -n "$v" ] && stall_seq="$v"
  last_reason=$(sed -n 's/^last_reason=\(.*\)$/\1/p' "$state" | head -1)
fi

seq=0
at_epoch=0
hb_profile=""
reason=""
if [ ! -f "$hb" ]; then
  reason="no-heartbeat"
else
  hb_profile=$(sed -n 's/.*"profile"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$hb" | head -1)
  raw_seq=$(sed -n 's/.*"seq"[[:space:]]*:[[:space:]]*\([0-9][0-9]*\).*/\1/p' "$hb" | head -1)
  raw_at=$(sed -n 's/.*"at"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$hb" | head -1)
  case "$raw_seq" in
    ''|*[!0-9]*) reason="invalid-seq" ;;
    *) seq="$raw_seq" ;;
  esac
  if [ -z "$reason" ]; then
    # RFC3339Nano 兼容：GNU date 不吃小数秒，去掉小数但保留 Z/时区偏移（写入端为整秒）。
    parse_at="$raw_at"
    if [[ "$parse_at" =~ ^([0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2})\.[0-9]+(Z|[+-][0-9]{2}:[0-9]{2})$ ]]; then
      parse_at="${BASH_REMATCH[1]}${BASH_REMATCH[2]}"
    fi
    if [ -z "$raw_at" ] || ! at_epoch=$(date -u -d "$parse_at" +%s 2>/dev/null); then
      reason="invalid-at"
    fi
  fi
  if [ -z "$reason" ] && [ "$hb_profile" != "$PROFILE" ]; then
    reason="profile-mismatch" # 跨 profile 冒充闸（文件内容也要核对，不只看路径）
  fi
  if [ -z "$reason" ]; then
    age=$((NOW_EPOCH - at_epoch))
    if [ "$at_epoch" -gt "$((NOW_EPOCH + 60))" ]; then
      reason="future-heartbeat"
    elif [ "$seq" -le 0 ]; then
      reason="invalid-seq"
    elif [ "$age" -gt "$THRESHOLD" ]; then
      reason="stale-heartbeat" # 内容 at 旧 = 死；mtime 再新也不算
    elif [ "$last_seq" -gt 0 ] && [ "$seq" -le "$last_seq" ]; then
      reason="seq-stalled" # 内容 seq 未推进 = 死
    elif [ "$last_at" -gt 0 ] && [ "$at_epoch" -le "$last_at" ]; then
      reason="time-stalled"
    fi
  fi
fi

alive=0
published=""
if [ -z "$reason" ]; then
  alive=1
  reason="heartbeat-advanced"
  last_seq="$seq"
  last_at="$at_epoch"
  stalled=0
  stall_seq=-1
  last_reason=""
else
  if [ "$stalled" = "1" ] && [ "$stall_seq" = "$seq" ] && [ "$last_reason" = "$reason" ]; then
    published="none" # 同段 dedup：不刷事件风暴
  else
    if [ "$EMIT" = "1" ] && [ -x "$CTL" ]; then
      involved="ServiceInstance/systems/agent/loop-alive-$PROFILE"
      "$CTL" --subject "$SUBJECT" event publish --type SessionStalled \
        --involved "$involved" --level error --dedup "session:loop-alive:$PROFILE" \
        >>"$audit" 2>&1
      r1=$?
      "$CTL" --subject "$SUBJECT" event publish --type ApprovalNeeded \
        --involved "$involved" --level warn --dedup "loop-alive:stall:$PROFILE" \
        >>"$audit" 2>&1
      r2=$?
      published="SessionStalled:$r1,ApprovalNeeded:$r2"
    else
      published="none" # 未注册/未开闸/ctl 缺席=零事件，缺口由 audit 与 reason 留痕
    fi
    stalled=1
    stall_seq="$seq"
    last_reason="$reason"
  fi
fi

printf 'last_seq=%s\nlast_at=%s\nstalled=%s\nstall_seq=%s\nlast_reason=%s\n' \
  "$last_seq" "$last_at" "$stalled" "$stall_seq" "$last_reason" > "$state_tmp" || exit 1
mv -f "$state_tmp" "$state" || { echo "状态落盘失败: $state" >&2; exit 1; }

printf '{"at":%s,"profile":"%s","alive":%s,"reason":"%s","seq":%s,"lastSeq":%s,"published":"%s"}\n' \
  "$NOW_EPOCH" "$PROFILE" "$alive" "$reason" "$seq" "$last_seq" "$published" >> "$audit"

printf 'alive=%s reason=%s seq=%s last_seq=%s age=%s published=%s\n' \
  "$alive" "$reason" "$seq" "$last_seq" "${age:-0}" "$published"
