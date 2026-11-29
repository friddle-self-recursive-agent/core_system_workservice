#!/bin/bash
# selfupdate_core.sh —— issue #41「自更新声明面」的部署侧参考实现（2026-11-29）。
#
# 声明的换装序列（顺序即契约，缺一步=不得声称已上线）：
#   pull --ff-only → build（带 commit 戳）→ md5 比对 → 换装（.bak 留档/原子 mv）
#   → restart（新 bin 只有重启后生效）→ 探针（在位 + commit 回读 + 可选 HTTP 探针）
#   → 留痕（每步一行的审计账）。
#
# 幂等去抖（三层，任一命中就不换装/不重启）：
#   ① 版本已对齐（线上 bin 内建 commit == main HEAD）→ 跳过构建；
#   ② 构建产物 md5 == 在装 bin md5 → 跳过换装；
#   ③ flock 单飞 + 去抖窗口（默认 5 分钟，同窗口重复调用只记 skipped）。
#
# 安全边界：**默认 dry-run**——只把将执行的动作写进审计账，不换装、不 restart。
# 只有部署侧显式 `SELFUPDATE_APPLY=1` 才进入真实换装/重启；设计仓/单测机永远不置该变量。
# 公开仓不含内网地址/真实路径/凭据：全部走 env，缺省用 $HOME 相对路径。
#
# 用法：
#   bash deploy/selfupdate_core.sh                 # dry-run：声明面 + 审计留痕
#   SELFUPDATE_APPLY=1 bash deploy/selfupdate_core.sh   # 仅部署侧：真实换装+重启+探针
set -u

ROOT="${CORE_ROOT:-$HOME/Project/self-recursive-agent}"
REPO="$ROOT/core_system_workservice"
BIN="${CORED_BIN:-$HOME/bin/cored}"
GO="${CORE_GO:-$HOME/sdk/go/bin/go}"
STATE_DIR="${CORE_STATE_DIR:-$HOME/.local/state}"
LOG="$STATE_DIR/core-selfupdate.log"
LOCK="$STATE_DIR/core-selfupdate.lock"
STAMP="$STATE_DIR/core-selfupdate.last"
REPOS="${CORE_SYNC_REPOS:-core_design core_system_workservice core_system_dsh_plugin core_system_instance}"
SERVICES="${CORE_SERVICES:-dsh-core-system dsh-kube-inner}"
DEBOUNCE_SEC="${CORE_DEBOUNCE_SEC:-300}"
APPLY="${SELFUPDATE_APPLY:-0}"
PROBE_URL="${CORE_PROBE_URL:-}"       # 可选 HTTP 探针地址（部署侧配置；空=只查在位/commit）

mkdir -p "$STATE_DIR" 2>/dev/null || true
log() { echo "[$(date '+%Y-%m-%dT%H:%M:%S%z')] $*" >>"$LOG"; }
say() { echo "$*"; log "$*"; }

# ③ 去抖窗口：窗口内重复调用=幂等跳过（即使在 dry-run 也留痕）。
now=$(date +%s)
if [ -f "$STAMP" ]; then
  last=$(cat "$STAMP" 2>/dev/null || echo 0)
  case "$last" in ''|*[!0-9]*) last=0;; esac
  if [ $((now - last)) -lt "$DEBOUNCE_SEC" ]; then
    say "DEBOUNCED: 距上次调用 $((now - last))s < ${DEBOUNCE_SEC}s——跳过（幂等去抖）"
    exit 0
  fi
fi
printf '%s\n' "$now" >"$STAMP" 2>/dev/null || log "去抖戳写入失败（继续，降级为仅锁单飞）"

# flock 单飞：并发调用直接退出（第二拍不重复换装）。
exec 9>"$LOCK" 2>/dev/null || { log "锁文件不可写——中止（不冒并发换装风险）"; exit 1; }
if ! flock -n 9; then
  say "SKIPPED: 已有自更新在途（flock 未拿到）——跳过"
  exit 0
fi

log "BEGIN apply=$APPLY root=$ROOT bin=$BIN"
[ -d "$REPO/.git" ] || { say "ABORT: 代码仓缺席 $REPO（不编造换装）"; exit 1; }

# ① pull --ff-only（只快进；分叉=失败显式退出，不 merge/reset）。
step_pull() {
  local r
  for r in $REPOS; do
    if [ -d "$ROOT/$r/.git" ]; then
      git -C "$ROOT/$r" pull --ff-only -q >>"$LOG" 2>&1 \
        && log "pull $r ok" \
        || log "pull $r 失败（保留现版继续；分叉需人工）"
    else
      log "pull $r 跳过（仓缺席）"
    fi
  done
}

# ② build（带 commit 戳，与 cored version 判据同源）。
step_build() {
  local sha="$1" out="$2"
  # #107：版本号取 web/package.json 声明（不另立版本号）；缺席=空串=读面「版本未注入」。
  local bv ver_ld=""
  bv=$(sed -n 's/.*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$REPO/web/package.json" 2>/dev/null | head -1)
  if [ -n "$bv" ]; then ver_ld=" -X main.buildVersion=v$bv"; fi
  (cd "$REPO" && "$GO" build \
      -ldflags "-X main.buildCommit=$sha -X main.buildTime=$(date -u +%Y-%m-%dT%H:%M:%SZ)$ver_ld" \
      -o "$out" ./cmd/cored) >>"$LOG" 2>&1
}

md5of() { md5sum "$1" 2>/dev/null | cut -d' ' -f1; }

pull_result="dry-run:pull --ff-only × ${REPOS}"
build_result="dry-run:go build -ldflags commit=<HEAD> ./cmd/cored"
swap_result="dry-run:md5 比对 → .bak 留档 → 原子 mv $BIN"
restart_result="dry-run:systemctl restart × ${SERVICES}"
probe_result="dry-run:is-active + cored version 回读 + 可选 HTTP 探针"
audit_result="dry-run:审计账 $LOG（本行已实写）"

if [ "$APPLY" = "1" ]; then
  step_pull
  head_sha=$(git -C "$REPO" rev-parse HEAD 2>/dev/null || echo "")
  [ -n "$head_sha" ] || { say "ABORT: main HEAD 不可读（不换装）"; exit 1; }
  # 版本判据：旧 bin 无 version 子命令=unknown=落后；timeout 防误启常驻。
  cur_sha=$(timeout 5s "$BIN" version 2>/dev/null | sed -n 's/.*commit=\([^[:space:]]*\).*/\1/p')
  [ -n "$cur_sha" ] || cur_sha=unknown
  if [ "$cur_sha" = "$head_sha" ]; then
    say "SKIPPED: 版本已对齐 commit=$head_sha（①幂等：不构建/不换装/不重启）"
    exit 0
  fi
  log "版本落后：线上 commit=$cur_sha HEAD=$head_sha"

  tmp="$STATE_DIR/cored-selfupdate-new"
  if step_build "$head_sha" "$tmp"; then
    build_result="build ok commit=$head_sha"
    old_md5=$(md5of "$BIN")
    new_md5=$(md5of "$tmp")
    if [ -n "$old_md5" ] && [ "$old_md5" = "$new_md5" ]; then
      say "SKIPPED: md5 相同（$new_md5）——②幂等：不换装（commit 戳差异不构成二进制差异）"
      rm -f "$tmp"
      exit 0
    fi
    if cp -a "$BIN" "$BIN.bak-selfupdate-$(date +%s)" \
       && mv "$tmp" "$BIN.new" && mv "$BIN.new" "$BIN"; then
      chmod +x "$BIN" 2>/dev/null || true
      swap_result="SWAPPED commit=$head_sha md5 $old_md5 -> $new_md5（.bak 留档）"
      log "$swap_result"
    else
      say "ABORT: 换装失败（保留现版；下拍重试）"
      rm -f "$tmp" "$BIN.new" 2>/dev/null || true
      exit 1
    fi
  else
    say "ABORT: 构建失败（保留现版；不动服务）"
    exit 1
  fi

  # 排空闸（issue #82）：restart 前查在跑 service 会话，非静止点=中止换装（保护在跑 developer 会话）。
  # W5DRAIN_URL 缺席=闸未装配，按既有行为继续（诚实降级不伪造静止点）。
  if [ -n "${W5DRAIN_URL:-}" ]; then
    gate=$(timeout 10s curl -sf -X POST "${W5DRAIN_URL%/}/w5drain/gate" 2>/dev/null || echo GATE_UNREACHABLE)
    case "$gate" in
      *'"allowed":true'*|*allowed*true*)
        log "drain-gate ok: 静止点放行" ;;
      *)
        log "ABORT: drain-gate 拒绝换装（在跑 service 会话未排空或闸不可达）: $gate"
        exit 1 ;;
    esac
  else
    log "drain-gate 缺席（W5DRAIN_URL 未配）——跳过排空闸（#82 待装配面）"
  fi

  # restart：只有真实换装后才滚服务（新 bin 不重启=未生效）。
  for s in $SERVICES; do
    sudo systemctl restart "$s" >>"$LOG" 2>&1 \
      && log "restart $s ok" || log "restart $s 失败（探针会暴露）"
  done
  sleep 5
  restart_result="restart × ${SERVICES} 已发（逐项结果见审计账）"

  # 探针：在位 + commit 回读 + 可选 HTTP；任一失败=显式 unverified，不冒充上线。
  probe_ok=1
  for s in $SERVICES; do
    systemctl is-active --quiet "$s" || { log "PROBE FAIL: $s 不在位"; probe_ok=0; }
  done
  deployed=$(timeout 5s "$BIN" version 2>/dev/null | sed -n 's/.*commit=\([^[:space:]]*\).*/\1/p')
  if [ "$deployed" != "$head_sha" ]; then
    log "PROBE FAIL: bin commit=$deployed != HEAD=$head_sha"
    probe_ok=0
  fi
  if [ -n "$PROBE_URL" ]; then
    code=$(curl -fsS -o /dev/null -w '%{http_code}' --max-time 5 "$PROBE_URL" 2>/dev/null || echo 000)
    [ "$code" = "200" ] || { log "PROBE FAIL: HTTP $code"; probe_ok=0; }
  fi
  probe_result="probe $([ "$probe_ok" = 1 ] && echo PASS || echo FAIL/UNVERIFIED)"
else
  log "DRY-RUN: 未置 SELFUPDATE_APPLY=1——不换装、不 restart（仅声明序列与留痕）"
fi

# 留痕：七步逐项一行，可对账（缺任一步=不得声称上线完成）。
log "AUDIT pull=[$pull_result]"
log "AUDIT build=[$build_result]"
log "AUDIT md5+swap=[$swap_result]"
log "AUDIT restart=[$restart_result]"
log "AUDIT probe=[$probe_result]"
log "AUDIT trail=$LOG"
say "END apply=$APPLY"
