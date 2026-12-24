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
# 降权入口（root 调用时转 friddle 身份重入——hostprog 启动的宿主程序继承同一非特权语境）
if [ "$(id -u)" = "0" ]; then
  exec sudo -u friddle -H bash "$SELF" "$@"
fi
# shellcheck shell=bash
# #247 根因修复（2026-12-02）：spawn 桥 addr 只认「真的在听」的那一个。
# 旧行为：无条件用 ~/.dsh/*.addr 覆盖 env —— 文件一旦漂移（桥 rebind 不回写），
# cored 就被指向死端口，service spawn 全部静默失败（run 1110-1112 空运行 71 分钟）。
# 新行为：候选=继承 env → 宿主 hostprog env → cored.env → addr 文件；逐个探活，取第一个可达；
# 命中后把值回写到 cored.env 与 addr 文件（三源收敛，下次不再靠运气）。
requested_scheme="${CORE_SYSTEM_SCHEME:-}"
. /home/friddle/.dsh/cored.env || true
scheme_path="${requested_scheme:-${CORE_SYSTEM_SCHEME:-/home/friddle/core-ops/scheme-runtime.yaml}}"
if [ -f "$scheme_path" ]; then export CORE_SYSTEM_SCHEME="$scheme_path"; fi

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
# POST /v1/system/restart（配置保存+自动重启）据此判定可安全 self-exit（由本脚本启动新进程）；
# 无本脚本直启（systemd/裸跑）=env 缺席，重启端点诚实 409「需手动启动」不盲退。
export CORE_SYSTEM_RESTART_SUPERVISED=1

# ===== #434（2026-12-09）：替换部署 dist 对齐闸——cored 与 console 前端版本一步对齐 =====
# 事故复盘（#434 实证，77 替换部署）：替换部署只升 cored 二进制，web/dist 还是旧 commit 时代构建
# → console 顶部「前端构建 1af96d9 与后端运行 9548589 版本不一致」黄条常驻。错在替换部署流程
# 「dist 重建 + rsync 插件仓 + 重启 dsh-core-system」三步靠人记得。
# 修法：启动前对齐检查——cored version.commit ≠ 部署面 dist version.json.commit 时自动
#   web npm build → rsync dist → 插件仓（--delay-updates 原子替换）→ 重启 dsh-core-system
#   → 回读校验；任一步失败=**红字提醒退出非零，绝不静默**。
# 参数化（默认值即部署面真值；验收可用临时目录桩跑，不碰在跑实例）：
#   START_CORED_DIST_ALIGN=skip     跳过对齐闸（离线排障）
#   START_CORED_DIST                部署面 dist（默认插件仓 core_system/web/dist）
#   START_CORED_RELOAD_CMD          dsh 重载命令（默认 sudo -n systemctl restart dsh-core-system）
#   START_CORED_NPM_BIN             node/npm 所在目录（默认 nvm v24.19.0）
WORKSERVICE_DIR="${START_CORED_WORKSERVICE:-/home/friddle/Project/self-recursive-agent/core_system_workservice}"
PLUGIN_DIST="${START_CORED_DIST:-/home/friddle/Project/self-recursive-agent/core_system_dsh_plugin/core_system/web/dist}"
RELOAD_CMD="${START_CORED_RELOAD_CMD:-sudo -n systemctl restart dsh-core-system}"
NPM_BIN_DIR="${START_CORED_NPM_BIN:-/home/friddle/.nvm/versions/node/v24.19.0/bin}"
CORED_BIN_PATH="${START_CORED_BIN:-/home/friddle/bin/cored}"

# ===== #460（2026-12-10）：版本构建闸——线上 bin 版本未注入时重建替换部署 =====
# 事故复盘（#460 现象①）：~/bin/cored 的构建入口散落，任何一条裸构建路径（无 -ldflags）产出的
# 二进制落到部署位后，/v1/version 全空（note=版本未注入）——版本面/前后端一致性 banner 失真。
# 修法：启动前把「版本未注入」也当成替换部署缺口——UNKNOWN=落后同形态（#29 口径：缺口不谎称对齐），
# 用 scripts/build-cored.sh（带戳构建+自证）重建替换部署，再走对齐闸；产物仍空=红字退出非零，
# 绝不静默带着无版本二进制启动。
GO_BIN="${START_CORED_GO:-/usr/local/go/bin/go}"
BUILD_ENTRY="${START_CORED_BUILD_ENTRY:-$WORKSERVICE_DIR/scripts/build-cored.sh}"

cored_version_raw() { # 完整 version 行（取不到=空串）
  timeout 5s "$CORED_BIN_PATH" version 2>/dev/null | head -1
}

bin_version_injected() { # 0=版本面已注入（commit/buildTime 至少一项真实非 unknown）
  local line
  line=$(cored_version_raw)
  [ -n "$line" ] || return 1
  # 旧形态兼容：commit= 与 built=（buildTime）字段在册且非 unknown 才算注入（缺字段=未注入）
  echo "$line" | grep -qE 'commit=(unknown)?( |$)' && return 1
  echo "$line" | grep -qE '(^| )built=unknown( |$)' && return 1
  return 0
}

ensure_version_bin() { # 版本闸：0=线上 bin 版本面可用；1=重建替换部署失败（调用方红字退出非零）
  # 验收桩/排障显式跳过：桩 cored 的 version 行无真实 commit（commit= 空≠unknown），
  # 不跳会把桩二进制当「版本未注入」重建替换部署，桩锁/端口行为全被替换（#460 回归教训）。
  if [ "${START_CORED_VERSION_GATE:-on}" = "skip" ]; then
    log "version-gate: skip（START_CORED_VERSION_GATE=skip）——桩/排障显式跳过，不重建替换部署"
    return 0
  fi
  if bin_version_injected; then
    log "version-gate: ok（$(cored_version_raw | cut -c1-120)）"
    return 0
  fi
  echo "[start-cored] version-gate：线上 bin 版本未注入（$(cored_version_raw | cut -c1-80)）——#460 重建替换部署（scripts/build-cored.sh 带戳+自证）" >&2
  log "version-gate: 版本未注入——带戳重建开始"
  local tmpnew="${CORED_BIN_PATH}.new-460"
  if ! bash "$BUILD_ENTRY" -o "$tmpnew" >>"$LOG" 2>&1; then
    red "version-gate 失败：带戳重建失败（详见 $LOG）——线上二进制版本面缺口未修复，请人工跑 bash $BUILD_ENTRY -o $CORED_BIN_PATH 后重启"
    return 1
  fi
  if ! cp -a "$CORED_BIN_PATH" "${CORED_BIN_PATH}.bak-460-$(date +%s)" 2>/dev/null; then
    red "version-gate 失败：线上 bin 留档失败（$CORED_BIN_PATH）——不覆盖替换部署"
    return 1
  fi
  if ! mv -f "$tmpnew" "$CORED_BIN_PATH"; then
    red "version-gate 失败：替换部署 mv 失败（$tmpnew → $CORED_BIN_PATH）"
    return 1
  fi
  chmod +x "$CORED_BIN_PATH" 2>/dev/null || true
  if ! bin_version_injected; then
    red "version-gate 失败：替换部署后 version 读面仍空——构建入口产物违约（build-cored.sh 自证应已拦），绝不静默启动"
    return 1
  fi
  green "version-gate: 替换部署完成（$(cored_version_raw | cut -c1-100)）——版本面已注入"
  log "version-gate: swapped ok（$(cored_version_raw | cut -c1-120)）"
  return 0
}

red()  { printf '\033[31m[start-cored] %s\033[0m\n' "$*" >&2; }  # 红字：对齐失败绝不静默
green(){ printf '\033[32m[start-cored] %s\033[0m\n' "$*" >&2; }

cored_commit() { # cored 二进制自报 commit（短 7 位；取不到=空串）
  timeout 5s "$CORED_BIN_PATH" version 2>/dev/null \
    | sed -n 's/.*commit=\([^[:space:]]*\).*/\1/p' | head -1 | cut -c1-7
}

dist_commit() { # 部署面 dist/version.json 的 commit（短 7 位；文件缺/坏=空串）
  local f="$PLUGIN_DIST/version.json"
  [ -r "$f" ] || { echo ""; return 0; }
  "$NPM_BIN_DIR/node" - "$f" <<'NODE' 2>/dev/null
const fs = require('fs');
try {
  const v = JSON.parse(fs.readFileSync(process.argv[2], 'utf8'));
  console.log(String(v.commit || '').slice(0, 7));
} catch (e) { /* 坏 JSON=空串（缺席形态，不编造） */ }
NODE
}

align_web_dist() { # 0=对齐（或本就一致）；1=对齐失败（调用方红字退出非零）
  if [ "${START_CORED_DIST_ALIGN:-on}" = "skip" ]; then
    log "dist-align: skip（START_CORED_DIST_ALIGN=skip）"
    return 0
  fi
  local csha dsha
  csha=$(cored_commit)
  dsha=$(dist_commit)
  if [ -z "$csha" ]; then
    red "dist-align：cored version 取不到 commit（bin=$CORED_BIN_PATH）——版本一致性无法自动判定，请人工核验 dist（黄条横幅会在不一致时报错）"
    return 0 # 无从比对不拦启动（前端横幅兜底可见），但不谎称「已对齐」
  fi
  if [ "$csha" = "$dsha" ]; then
    log "dist-align: ok（cored=$csha == dist=${dsha:-<缺席>}）"
    return 0
  fi
  echo "[start-cored] dist-align：版本不一致（cored=$csha ≠ dist=${dsha:-<缺席>}）——自动重建+同步+重启 dsh-core-system（#434 替换部署一步化）" >&2
  log "dist-align: mismatch（cored=$csha dist=${dsha:-<缺席>}）——开始自动对齐"
  # ① web npm build（node/npm 走 nvm 固定路径，不赌 PATH）
  if ! ( export PATH="$NPM_BIN_DIR:$PATH"
         cd "$WORKSERVICE_DIR/web" && npm run build ) >>"$LOG" 2>&1; then
    red "dist-align 失败①：web npm build 失败（详见 $LOG）——dist 仍是旧构建（${dsha:-<缺席>}），console 黄条将持续；请人工跑 bash $WORKSERVICE_DIR/web/rebuild-console.sh"
    return 1
  fi
  # ② rsync dist → 插件仓（--delay-updates 原子替换：复制期间不出半截文件）
  mkdir -p "$PLUGIN_DIST"
  if ! rsync -a --delay-updates "$WORKSERVICE_DIR/web/dist/" "$PLUGIN_DIST/"; then
    red "dist-align 失败②：rsync $WORKSERVICE_DIR/web/dist/ → $PLUGIN_DIST 失败——部署面 dist 仍是旧构建，console 黄条将持续；请人工同步后重启 dsh-core-system"
    return 1
  fi
  # ③ 重启 dsh-core-system（宿主重载新 dist；失败不静默）
  if ! bash -c "$RELOAD_CMD" >>"$LOG" 2>&1; then
    red "dist-align 失败③：重启 dsh-core-system 失败（cmd=$RELOAD_CMD，详见 $LOG）——新 dist 已就位但宿主未重载，请人工重启；console 黄条将持续到重载完成"
    return 1
  fi
  # ④ 回读校验：部署面 dist 的 commit 必须已等于 cored commit（自证闭环，不谎称成功）
  dsha=$(dist_commit)
  if [ "$csha" != "$dsha" ]; then
    red "dist-align 失败④：同步后回读 dist commit=${dsha:-<缺席>} ≠ cored=$csha——对齐未生效，请人工核验 $PLUGIN_DIST/version.json"
    return 1
  fi
  green "dist-align: 已对齐（cored=$csha == dist=$dsha）——build+rsync+重启 dsh-core-system 完成"
  log "dist-align: aligned（cored=$csha dist=$dsha）"
  return 0
}

# ===== #361（2026-12-08）：死 pid 锁自动清闸 + 启动健康闸（READY 告警 + 一次含清锁重试） =====
# 事故复盘：过载僵死的 cored 被 pkill（SIGKILL）后 ~/.dsh/cored.lock 残留死 pid，
# 后续 start-cored.sh 启动静默挂死：进程在、单线程、零 socket、:36711 永不监听、
# 无 CORED_READY、无任何错误形态——api 断联 25 分钟靠外部巡检才发现。
# 修法三层（本脚本 1+2，cored 侧 3 兜底优雅退出场景）：
#   1. stale-lock 闸：启动前检测锁——pid 死/无效=自动清理+告警形态 stale-lock-reaped；
#      pid 活且是真 cored=报错退出（不重复执行）；pid 活但非 cored（pid 被复用）=视为残留清理。
#   2. 启动健康闸：start 后 60s 未出现 CORED_READY/监听 → 告警形态 start-cored-not-ready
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
  if [ "$comm" = "cored" ]; then  # 真 cored 在跑：不重复执行
    echo "[start-cored] 锁被活实例持有：pid=$hpid cored——不重复执行，退出" >&2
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
    --scheme "$scheme_path" \
    --verify-target "${CORE_SYSTEM_VERIFY_TARGET:-/home/friddle/Project/self-recursive-agent/core_system_workservice}"
}

if [ -n "${START_CORED_DRYRUN:-}" ]; then
  echo "[start-cored] dry-run: addr 选择与回写已生效，不启动 cored（dist 对齐闸不跑——不写盘不构建）" >&2
  exit 0
fi

if ! reap_stale_lock; then
  exit 1  # 活实例在跑：显式失败退出（不重复执行）
fi

# ===== #434 替换部署 dist 对齐闸（dry-run 与锁闸之后：先裁决单例归属，再动 dist——
# 活实例持锁/重复执行拒启时不重建；对齐失败红字退出非零，绝不静默带着旧 dist 启动） =====
# #460 版本闸在其前：版本未注入=先带戳重建替换部署（UNKNOWN=落后同形态），再对齐 dist。
log "version-gate: 开始检查（bin=$CORED_BIN_PATH）"
if ! ensure_version_bin; then
  log "version-gate: FAILED——退出非零（版本缺口未闭环，绝不静默启动）"
  exit 1
fi
log "dist-align: 开始检查（cored=$CORED_BIN_PATH dist=$PLUGIN_DIST）"
if ! align_web_dist; then
  log "dist-align: FAILED——退出非零（替换部署三步未闭环，绝不带着旧 dist 静默启动）"
  exit 1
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
