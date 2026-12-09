#!/bin/bash
# start-cored.sh —— cored 标准启动（#198/巡检纪律统一入口：env 源=cored.env，scheme=core_design）
# 桥地址活源（2026-12-01 断链修复）：dsh 侧 spawn 桥绑定的实际端口由插件写回
# ~/.dsh/{service-spawn,task-spawn,wake,selfheal}.addr——启动时以活地址覆盖 cored.env 陈旧值。
# 自定位（#361）：脚本下文会 cd /home/friddle，健康闸 worker/重试需 re-exec 自己；
# 相对路径 $0 在 cd 后会失效——开工先固化绝对路径。
SELF=$(readlink -f "$0" 2>/dev/null) || SELF="$0"
export HOME=/home/friddle
# cwd 规范化（2026-12-01 根因：root 语境启动致 cwd=/root——headless 会话继承后 /root/.git EACCES 秒退）
cd /home/friddle || exit 1
# 降权入口（root 调用时转 friddle 身份重入——hostprog 拉起的宿主程序继承同一非特权语境）
if [ "$(id -u)" = "0" ]; then
  exec sudo -u friddle -H bash "$SELF" "$@"
fi
# shellcheck shell=bash
# #247 根因修复（2026-12-02）：spawn 桥 addr 只认「真的在听」的那一个。
# 旧行为：无条件用 ~/.dsh/*.addr 覆盖 env —— 文件一旦漂移（桥 rebind 不回写），
# cored 就被指向死端口，service spawn 全部静默失败（run 1110-1112 空转 71 分钟）。
# 新行为：候选=继承 env → 宿主 hostprog env → cored.env → addr 文件；逐个探活，取第一个可达；
# 命中后把值回写到 cored.env 与 addr 文件（三源收敛，下次不再靠运气）。
. /home/friddle/.dsh/cored.env || true

probe_addr() { # $1=host:port  0=可连
  local a="${1:-}"
  [ -n "$a" ] || return 1
  timeout 1 bash -c "exec 3<>/dev/tcp/${a%%:*}/${a##*:}" 2>/dev/null
}

hostprog_addr() { # $1=var 名：从在跑的 dsh 宿主 /proc 里捞同源真值
  local var="$1" p v
  for p in $(pgrep -f "dsh --profile core-system" 2>/dev/null); do
    v=$(tr "\\0" "\n" < "/proc/$p/environ" 2>/dev/null | sed -n "s/^${var}=//p" | head -1)
    [ -n "$v" ] && { printf "%s" "$v"; return 0; }
  done
  return 1
}

writeback() { # $1=var 名  $2=值  $3=addr 文件
  local var="$1" val="$2" file="$3"
  printf %s "$val" > "$file" 2>/dev/null && chown friddle:friddle "$file" 2>/dev/null
  if grep -q "^export ${var}=" /home/friddle/.dsh/cored.env 2>/dev/null; then
    sed -i "s|^export ${var}=.*|export ${var}=${val}|" /home/friddle/.dsh/cored.env
  else
    echo "export ${var}=${val}" >> /home/friddle/.dsh/cored.env
  fi
  chown friddle:friddle /home/friddle/.dsh/cored.env 2>/dev/null
}

for pair in SERVICE_SPAWN:service-spawn.addr TASK_SPAWN:task-spawn.addr; do
  key=${pair%%:*}; file=${pair##*:}
  case $key in
    SERVICE_SPAWN) var=CORE_SYSTEM_SERVICE_SPAWN_ADDR ;;
    TASK_SPAWN)    var=CORE_SYSTEM_TASK_SPAWN_ADDR ;;
  esac
  f=/home/friddle/.dsh/$file
  inherited="${!var:-}"
  from_host=$(hostprog_addr "$var" || true)
  from_file=""
  [ -r "$f" ] && from_file=$(tr -d "[:space:]" < "$f")
  chosen=""
  # 2026-12-04 修复：**文件即真相**（与 cored 侧 addrCandidates 同序）——先文件、再宿主、
  # 最后才是进程 env。此前 env 优先导致 dsh 重启换端口后，陈旧 env 一直压过正确的新文件地址，
  # cored 永远连旧端口（service 节点全 spawn-error）。
  for cand in "$from_file" "$from_host" "$inherited"; do
    if probe_addr "$cand"; then chosen="$cand"; break; fi
  done
  if [ -n "$chosen" ]; then
    export "$var=$chosen"
    [ "$chosen" = "$from_file" ] || writeback "$var" "$chosen" "$f"
    echo "[start-cored] $var=$chosen（探测命中；候选 env=${inherited:-<空>} host=${from_host:-<空>} file=${from_file:-<空>}）" >&2
  else
    # 无候选可达：不导出陈旧 env（否则 cored 会一直指向死端口）——留空让 cored fail-closed，
    # 并把三源现值喊出来，便于一步定位「谁在撒谎」。
    echo "[start-cored] $var 无候选可达（file=${from_file:-<空>} host=${from_host:-<空>} env=${inherited:-<空>}）——桥未起，cored 将以「桥不可达」显式失败（不是静默指向死端口）" >&2
    unset "$var"
  fi
done

export CORE_CONSOLE_WEB_DIST=/home/friddle/Project/self-recursive-agent/core_system_workservice/web/dist
export CORED_WEB_DIST=/home/friddle/Project/self-recursive-agent/core_system_workservice/web/dist  # 最高优先级：压掉继承自插件子模块的旧快照（2026-12-06 #303 复验发现）

# issue #432：本脚本=cored 的外部 supervisor（前台陪跑 + 失败重试）——导出在场声明，
# POST /v1/system/restart（配置保存+自动重启）据此判定可安全 self-exit（由本脚本拉起新进程）；
# 无本脚本直启（systemd/裸跑）=env 缺席，重启端点诚实 409「需手动拉起」不盲退。
export CORE_SYSTEM_RESTART_SUPERVISED=1

# ===== #361（2026-12-08）：死 pid 锁自动清闸 + 启动健康闸（READY 告警 + 一次含清锁重试） =====
# 事故复盘：过载僵死的 cored 被 pkill（SIGKILL）后 ~/.dsh/cored.lock 残留死 pid，
# 后续 start-cored.sh 启动静默挂死：进程在、单线程、零 socket、:36711 永不监听、
# 无 CORED_READY、无任何错误词形——api 断联 25 分钟靠外部巡检才发现。
# 修法三层（本脚本 1+2，cored 侧 3 兜底优雅退出场景）：
#   1. stale-lock 闸：启动前检测锁——pid 死/无效=自动清理+告警词形 stale-lock-reaped；
#      pid 活且是真 cored=报错退出（不双跑）；pid 活但非 cored（pid 被复用）=视为残留清理。
#   2. 启动健康闸：start 后 60s 未出现 CORED_READY/监听 → 告警词形 start-cored-not-ready
#      + 自动重试一次（重试前再过 stale-lock 闸）；重试走 exec 前台，失败可见不再静默。
#   3. cored 侧 SIGTERM/SIGINT 优雅退出时清空锁内容（SIGKILL 场景靠 1 兜底）。
# 参数化只为验收/排障（默认值即部署面真值，不设 env 时行为与原脚本一致）：
#   START_CORED_LOCK / START_CORED_LOG / START_CORED_BIN / START_CORED_GATE_ADDR
#   START_CORED_GATE_SECONDS —— 用临时锁/桩 cored 跑验收，不碰在跑实例（#361）
LOCK="${START_CORED_LOCK:-/home/friddle/.dsh/cored.lock}"
LOG="${START_CORED_LOG:-/home/friddle/.local/state/start-cored.log}"
GATE_SECONDS="${START_CORED_GATE_SECONDS:-60}"
mkdir -p "$(dirname "$LOG")" 2>/dev/null
log() { echo "[$(date '+%Y-%m-%dT%H:%M:%S%z')] $*" >> "$LOG"; }

reap_stale_lock() { # 0=可继续启动；1=有活实例持有，报错退出
  [ -f "$LOCK" ] || return 0
  local hpid comm
  hpid=$(tr -d "[:space:]" < "$LOCK" 2>/dev/null)
  case "$hpid" in
    ''|*[!0-9]*)  # 空锁/脏内容：flock 本体早已随进程死亡被内核释放，直接清
      rm -f "$LOCK"
      echo "[start-cored] stale-lock-reaped：锁内容无效（pid='$hpid'）已清理" >&2
      log "stale-lock-reaped：锁内容无效（pid='$hpid'）已清理"
      return 0 ;;
  esac
  if [ "$hpid" = "$$" ]; then  # 本脚本自身 pid 残留（健康闸重试路径）
    rm -f "$LOCK"; log "stale-lock-reaped：锁 pid=$hpid 是本脚本残留，已清理"; return 0
  fi
  if ! kill -0 "$hpid" 2>/dev/null; then  # pid 死=残留锁（#361 主场景）
    rm -f "$LOCK"
    echo "[start-cored] stale-lock-reaped：死 pid=$hpid 残留锁已清理" >&2
    log "stale-lock-reaped：死 pid=$hpid 残留锁已清理"
    return 0
  fi
  comm=$(ps -o comm= -p "$hpid" 2>/dev/null || echo "?")
  if [ "$comm" = "cored" ]; then  # 真 cored 在跑：不双跑
    echo "[start-cored] 锁被活实例持有：pid=$hpid cored——不双跑，退出" >&2
    log "lock-held：pid=$hpid cored 仍在跑，拒绝启动"
    return 1
  fi
  # pid 活但非 cored（含 start-cored.sh 家族残留/pid 被复用）=锁已无人真持有，清
  rm -f "$LOCK"
  echo "[start-cored] stale-lock-reaped：锁 pid=$hpid 已非 cored（现=$comm）——残留清理" >&2
  log "stale-lock-reaped：锁 pid=$hpid 已非 cored（现=$comm），残留清理"
  return 0
}

gate_addr() { # 就绪探测目标：部署面 CORE_SYSTEM_ADDR（cored.env 已 source）；0.0.0.0 归一成 127.0.0.1
  local a="${START_CORED_GATE_ADDR:-${CORE_SYSTEM_ADDR:-127.0.0.1:36711}}"
  case "$a" in 0.0.0.0:*) a="127.0.0.1:${a##*:}" ;; esac
  printf '%s' "$a"
}

wait_ready() { # $1=child pid $2=addr —— ≤GATE_SECONDS 端口监听=0；child 提前死=1（快速失败不干等）
  local child="$1" addr="$2" i
  for i in $(seq 1 "$GATE_SECONDS"); do
    probe_addr "$addr" && return 0
    kill -0 "$child" 2>/dev/null || return 1
    sleep 1
  done
  return 1
}

run_cored() { # 直启路径（exec 原语义：信号直达 cored、进程树与旧版一致）
  cd /home/friddle/Project/self-recursive-agent/core_system_workservice || exit 1  # console web/dist 相对定位（2026-12-06）
  exec "${START_CORED_BIN:-/home/friddle/bin/cored}" \
    --docs /home/friddle/core-docs --docs-backend sqlite \
    --docs-db /home/friddle/core-ops/core-system-docs.db \
    --ops-db /home/friddle/core-ops/core-system.db \
    --allow-apply --metrics-source --secrets-db /home/friddle/core-ops/core-secrets.db \
    --session-watch-interval 10m --stall-threshold 10m \
    --design-repo core_design=/home/friddle/Project/self-recursive-agent/core_design \
    --design-repo core_system_instance=/home/friddle/Project/self-recursive-agent/core_system_instance \
    --code-repo core_system_workservice=/home/friddle/Project/self-recursive-agent/core_system_workservice \
    --code-repo connectops-gh=/home/friddle/Project/self-recursive-agent/connectops-gh \
    --self-heal-word 继续 \
    --outbound-exec "/home/friddle/bin/lark-cli outbound --envelope" \
    --scheme /home/friddle/core-ops/scheme-runtime.yaml \
    --verify-target "${CORE_SYSTEM_VERIFY_TARGET:-/home/friddle/Project/self-recursive-agent/core_system_workservice}"
}

if [ -n "${START_CORED_DRYRUN:-}" ]; then
  echo "[start-cored] dry-run: addr 选择与回写已生效，不启动 cored" >&2
  exit 0
fi

if ! reap_stale_lock; then
  exit 1  # 活实例在跑：显式失败退出（不双跑）
fi

if [ "${START_CORED_HEALTH_GATE:-}" = "skip" ]; then
  run_cored  # 健康闸内部 worker / 重试路径：exec 原语义
fi

# ===== 健康闸路径（默认）：cored 后台起 → ≤60s 监听闸 → 不 READY 告警+清锁重试一次 =====
ADDR=$(gate_addr)
log "start：健康闸 on，就绪目标=$ADDR"
START_CORED_HEALTH_GATE=skip bash "$SELF" &
CHILD=$!
trap 'kill -TERM "$CHILD" 2>/dev/null' TERM INT  # 信号转发直达 cored（保 restart 语义）
if wait_ready "$CHILD" "$ADDR"; then
  log "ready：$ADDR 已监听（≤${GATE_SECONDS}s）——前台陪跑"
  wait "$CHILD"; rc=$?
  log "exit：cored 退出 rc=$rc"
  trap - TERM INT
  exit "$rc"
fi
# 闸期未 READY（或 child 提前死）：告警 + 收尸 + 等 port 真释放 + 清锁 + 重试一次
log "start-cored-not-ready：${GATE_SECONDS}s 内 $ADDR 未监听（child=$(kill -0 "$CHILD" 2>/dev/null && echo 活 || echo 死)）"
echo "[start-cored] start-cored-not-ready：${GATE_SECONDS}s 内未出现 CORED_READY/监听——告警并自动重试一次（含清锁）" >&2
kill "$CHILD" 2>/dev/null
wait "$CHILD" 2>/dev/null
for i in 1 2 3 4 5; do probe_addr "$ADDR" || break; sleep 1; done  # 等垂死实例死透，防新旧抢锁
if probe_addr "$ADDR"; then
  echo "[start-cored] $ADDR 仍被占——放弃重试（避免与垂死实例抢锁），退出" >&2
  log "not-ready：$ADDR 仍被占，放弃重试"
  exit 1
fi
reap_stale_lock || exit 1
log "retry：清锁后重试启动（第二次，exec 前台——失败可见不静默）"
trap - TERM INT
START_CORED_HEALTH_GATE=skip exec bash "$SELF"
