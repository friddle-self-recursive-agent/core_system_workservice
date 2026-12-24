#!/bin/bash
# cored-self-upgrade.sh —— cored 节点自动重启升级「最后一公里」执行件（issue #372，2026-12-09）。
#
# 背景：#360 close-on-merge 分型已把「运行时面修复合并 main」标 needs-deploy 转 deploy 待办，
# close 链（DeployEvidence360→VersionCoversFix→回帖+close）与 deploy 事实事件（GhDeployEvent）
# 都已就位——缺的正是产线侧「构建→替换部署→READY→版本实证」这一段自动化（此前全部人工执行，
# #360 reopen 洗牌的根源之一）。本脚本 = 该段的独立引导执行件：
#
#   声明的替换部署序列（顺序即契约，缺一步=不得声称已上线，同 deploy/selfupdate_core.sh 七步账）：
#     ① pull --ff-only 同步基线（失败=显式缺口不部署，保留现版）
#     ② 版本对齐判定：线上 bin 内建 commit == 目标 commit → aligned noop（不构建不替换部署）
#     ③ 构建：go build -ldflags 注入 -X main.buildCommit=<目标>（失败=显式缺口形态不部署）
#     ④ 替换部署：原子 mv（rename，勿 cp 覆盖在途）+ .bak 留档 + 锁清理（start-cored.sh #361 闸）
#     ⑤ 重启：start-cored.sh（自带 stale-lock 清闸 + 60s READY 健康闸——#361 形态全复用）
#     ⑥ 校验：READY ≤60s + `cored version` commit==目标 + HTTP /v1/version api 200 且
#        injected commit 与目标前缀一致（三判据任一缺席=unverified=回滚）
#     ⑦ 失败回滚：.bak 原子换回 + 重启 + 留痕（ escalate 语义=非 0 退出码 + 状态文件，
#        由 cored 侧启动对账读出并发 Escalate 事件——缺口可见不静默）
#
# 鸡生蛋保险（issue 通路第 5 条）：本脚本以独立进程运行（cored 侧 setsid 派生）——cored
# 自我重启期间脚本不随父进程死亡；替换部署/重启由 start-cored.sh 启动新 cored 接续。链状态经
# 持久化跨重启恢复（cored 启动对账 selfupgrade_boot.go 读本脚本的审计账/状态文件兜底重派）。
#
# 频控（issue 通路第 6 条）：flock 单飞 + 升级冷却窗（同节点两轮只跑一次；在途=skip 不堆单）。
#
# 安全边界：**默认 dry-run**——只写审计账不动二进制不重启（与 selfupdate_core.sh 同款纪律，
# 设计仓/单测机永远不置 SELFUPGRADE_APPLY=1）；真实路径全部 env 参数化（缺省值=部署面真值，
# 与 start-cored.sh 同款「默认值即部署面真值」），测试经临时目录注入，绝不碰在跑实例。
#
# 用法：
#   bash cored-self-upgrade.sh --target <commit>    # dry-run：声明序列+留痕，不动现版
#   SELFUPGRADE_APPLY=1 bash cored-self-upgrade.sh --target <commit>   # 真实替换部署+重启+校验
#   （--target 缺席=取 <repo>/origin/HEAD——repo-push 合并后自动派发的缺省目标）
set -u

TARGET=""
DRYRUN_STAMP=""
while [ $# -gt 0 ]; do
  case "$1" in
    --target) TARGET="${2:-}"; shift 2 ;;
    --dry-run-stamp) DRYRUN_STAMP="${2:-}"; shift 2 ;;   # 测试注入：dry-run 时间戳可锚定
    *) echo "cored-self-upgrade: 未知参数 $1（--target <commit>）" >&2; exit 2 ;;
  esac
done

ROOT="${CORE_ROOT:-$HOME/Project/self-recursive-agent}"
REPO="${CORED_REPO:-$ROOT/core_system_workservice}"
BIN="${CORED_BIN:-$HOME/bin/cored}"
GO="${CORE_GO:-/usr/local/go/bin/go}"
if [ -z "${CORE_GO:-}" ] && [ ! -x "$GO" ]; then GO=go; fi
export GOTOOLCHAIN="${GOTOOLCHAIN:-auto}"
START="${CORED_START:-$HOME/bin/start-cored.sh}"
STATE_DIR="${CORED_SELFUPGRADE_STATE:-$HOME/.local/state}"
LOG="$STATE_DIR/cored-self-upgrade.log"
LOCK="$STATE_DIR/cored-self-upgrade.lock"
STAMP="$STATE_DIR/cored-self-upgrade.last"        # 冷却窗戳（任一终态都写——防抖）
RESULT="$STATE_DIR/cored-self-upgrade.result"     # 最近一次结果（cored 启动对账读面）
COOLDOWN_SEC="${CORED_SELFUPGRADE_COOLDOWN:-1800}"  # 同节点升级冷却窗（缺省 30m）
READY_SECONDS="${CORED_SELFUPGRADE_READY:-60}"      # READY 判定窗（#361 同款 60s）
API_ADDR="${CORE_SYSTEM_ADDR:-127.0.0.1:36711}"     # /v1/version api 探针地址
API_TOKEN_FILE="${CORE_SYSTEM_TOKEN_FILE:-}"        # 统一认证闸 token 文件（可选；缺席=不带凭据探测）
APPLY="${SELFUPGRADE_APPLY:-0}"

mkdir -p "$STATE_DIR" 2>/dev/null || true
log() { echo "[$(date '+%Y-%m-%dT%H:%M:%S%z')] $*" >>"$LOG"; }
say() { echo "$*"; log "$*"; }
now() { date +%s; }

# ── 留痕：七步账逐项一行（缺任一步=不得声称已上线；cored 启动对账按 RESULT 形态分流）──
PULL_R="skip" BUILD_R="skip" SWAP_R="skip" RESTART_R="skip" PROBE_R="skip" ROLLBACK_R="none"
finish() { # $1=verdict(ok|noop|failed)  $2=note
  printf '%s\t%s\t%s\t%s\n' "$(date -u '+%Y-%m-%dT%H:%M:%SZ')" "$1" "${TARGET:-$TARGET_SHA}" "${2:-}" >"$RESULT" 2>/dev/null \
    || log "结果文件写入失败（对账面缺席——留痕降级）"
  now=$(now); printf '%s\n' "$now" >"$STAMP" 2>/dev/null || true
  log "AUDIT pull=[$PULL_R] build=[$BUILD_R] swap=[$SWAP_R] restart=[$RESTART_R] probe=[$PROBE_R] rollback=[$ROLLBACK_R]"
  log "END verdict=$1"
  say "cored-self-upgrade: verdict=$1 ${2:-}"
  case "$1" in
    ok) exit 0 ;;
    *)  exit 1 ;;
  esac
}

[ -d "$REPO/.git" ] || finish failed "ABORT: 代码仓缺席 $REPO（不编造替换部署）"
[ -x "$BIN" ] || finish failed "ABORT: 线上二进制缺席 $BIN（不谎称升级）"

# ── flock 单飞：并发调用直接退出（第二轮不重复替换部署——issue 通路 6「升级中不堆单」）──
exec 9>"$LOCK" 2>/dev/null || { log "ABORT: 锁文件不可写 $LOCK"; finish failed "锁不可写"; }
if ! flock -n 9; then
  say "SKIPPED: 已有升级在途（flock 未拿到）——跳过（单飞不堆单）"
  log "END verdict=inflight"
  exit 0
fi

# ── 冷却窗：窗内已有终态=skip（幂等去抖；caller 下一轮再来）──
if [ -f "$STAMP" ]; then
  last=$(tr -d '[:space:]' <"$STAMP" 2>/dev/null || echo 0)
  case "$last" in ''|*[!0-9]*) last=0 ;; esac
  n=$(now)
  if [ $((n - last)) -lt "$COOLDOWN_SEC" ]; then
    say "SKIPPED: 冷却窗内（距上次 $((n - last))s < ${COOLDOWN_SEC}s）——跳过"
    log "END verdict=cooldown"
    exit 0
  fi
fi

log "BEGIN apply=$APPLY target=${TARGET:-<origin/HEAD>} repo=$REPO bin=$BIN"

# ── ① pull --ff-only（只快进；分叉=显式缺口不部署）──
if git -C "$REPO" pull --ff-only -q >>"$LOG" 2>&1; then
  PULL_R="ok"
else
  finish failed "pull --ff-only 失败（分叉需人工）——显式缺口不部署"
fi

# ── 目标 commit：--target 优先；缺席=origin/HEAD ──
TARGET_SHA="$TARGET"
if [ -z "$TARGET_SHA" ]; then
  TARGET_SHA=$(git -C "$REPO" rev-parse --verify 'refs/remotes/origin/HEAD^{commit}' 2>/dev/null ||
    git -C "$REPO" rev-parse --verify 'refs/remotes/origin/main^{commit}' 2>/dev/null ||
    git -C "$REPO" rev-parse --verify 'refs/remotes/origin/master^{commit}' 2>/dev/null || echo "")
fi
case "$TARGET_SHA" in
  ''|*[!0-9a-fA-F]*) finish failed "目标 commit 不可解析（'${TARGET_SHA:-空}'）——不谎称升级目标" ;;
esac
TARGET_SHA=$(git -C "$REPO" rev-parse --verify "$TARGET_SHA^{commit}" 2>/dev/null || echo "")
[ -n "$TARGET_SHA" ] || finish failed "目标 commit 不在仓内——不谎称升级目标"
HEAD_SHA=$(git -C "$REPO" rev-parse HEAD 2>/dev/null || echo "")
log "target commit=$TARGET_SHA repo HEAD=$HEAD_SHA"

# ── ② 版本对齐判定（旧 bin 无 version 子命令=unknown=视为落后，timeout 兜底防误启常驻）──
CUR_SHA=$(timeout 5s "$BIN" version 2>/dev/null | sed -n 's/.*commit=\([^[:space:]]*\).*/\1/p')
[ -z "$CUR_SHA" ] && CUR_SHA=unknown
prefix_eq() { # $1=a $2=b（≥7 位前缀命中即同 commit——短全 SHA 形态无关）
  a=$(printf '%s' "$1" | tr 'A-F' 'a-f'); b=$(printf '%s' "$2" | tr 'A-F' 'a-f')
  [ ${#a} -ge 7 ] && [ ${#b} -ge 7 ] || return 1
  if [ ${#a} -gt ${#b} ]; then t=$a; a=$b; b=$t; fi
  case "$b" in "$a"*) return 0 ;; *) return 1 ;; esac
}
if prefix_eq "$CUR_SHA" "$TARGET_SHA"; then
  log "AUDIT verdict=aligned 线上 commit=$CUR_SHA 已是目标——noop（不构建不替换部署）"
  finish ok "aligned: 线上 commit=$CUR_SHA == 目标——noop"
fi
log "版本落后：线上 commit=$CUR_SHA 目标=$TARGET_SHA —— 进入构建段"
if [ "$APPLY" != "1" ]; then
  log "DRY-RUN: 未置 SELFUPGRADE_APPLY=1——不构建、不替换部署、不重启（声明序列+留痕）"
  finish ok "dry-run: 版本落后 commit=$CUR_SHA→目标=$TARGET_SHA（SELFUPGRADE_APPLY=1 才真实替换部署）"
fi

# ── ③ 构建（带 -ldflags commit 戳；版本号取 web/package.json 声明不另造）──
# Validate the checked-out revision after pull and before replacing anything.
if [ -z "${CORE_SYSTEM_SCHEME:-}" ] && [ -f "$HOME/core-ops/scheme-runtime.yaml" ]; then
  export CORE_SYSTEM_SCHEME="$HOME/core-ops/scheme-runtime.yaml"
fi
if ! make -C "$REPO" GO="$GO" deploy-check >>"$LOG" 2>&1; then
  BUILD_R="deploy-check failed"
  finish failed "Scheme 校验失败，保留当前二进制"
fi
TMPBIN="$STATE_DIR/cored-self-upgrade-new"
BUILD_VER=$(sed -n 's/.*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$REPO/web/package.json" 2>/dev/null | head -1)
VER_LD=""
[ -n "$BUILD_VER" ] && VER_LD=" -X main.buildVersion=v$BUILD_VER"
if (cd "$REPO" && "$GO" build \
      -ldflags "-X main.buildCommit=$TARGET_SHA -X main.buildTime=$(date -u '+%Y-%m-%dT%H:%M:%SZ')$VER_LD" \
      -o "$TMPBIN" ./cmd/cored) >>"$LOG" 2>&1; then
  BUILD_R="ok commit=$TARGET_SHA"
else
  finish failed "构建失败——显式缺口不部署（保留现版；下轮重试）"
fi
NEW_MD5=$(md5sum "$TMPBIN" 2>/dev/null | cut -d' ' -f1)
[ -n "$NEW_MD5" ] || finish failed "构建产物不可读（$TMPBIN）——不替换部署"

# ── ④ 替换部署：.bak 留档 + 原子 mv（rename 语义，勿 cp 覆盖在途；Text file busy 免疫）──
BAK="$BIN.bak-selfup-$(now)"
if cp -a "$BIN" "$BAK" && mv "$TMPBIN" "$BIN.new" && mv -f "$BIN.new" "$BIN"; then
  chmod +x "$BIN" 2>/dev/null || true
  SWAP_R="ok md5=$NEW_MD5 bak=$BAK"
  log "替换部署完成 deployed_target=$TARGET_SHA（.bak=$BAK）"
else
  rm -f "$TMPBIN" "$BIN.new" 2>/dev/null || true
  finish failed "替换部署失败（保留现版；下轮重试）"
fi

# ── ⑤ 重启：start-cored.sh（#361 清锁/READY 闸复用；测试注入临时启动脚本）──
RESTART_R="ok"
if [ -n "${CORED_SELFUPGRADE_NO_RESTART:-}" ]; then
  RESTART_R="skipped(env)——测试面"
  log "restart 跳过（CORED_SELFUPGRADE_NO_RESTART 注入——替换部署面单测）"
elif [ -x "$START" ]; then
  if bash "$START" >>"$LOG" 2>&1; then
    log "restart ok（start-cored.sh 健康闸路径）"
  else
    log "restart 失败（rc!=0）——进入回滚段"
    RESTART_R="failed"
  fi
else
  log "start-cored.sh 缺席 $START（显式缺口——不重启，进入回滚段）"
  RESTART_R="failed"
fi

# ── ⑥ 校验：READY 窗内 `cored version` commit==目标 + HTTP /v1/version api 200 且 commit 前缀一致 ──
version_sha() { # $1=bin 路径——timeout 兜底防旧 bin 误启常驻
  timeout 5s "$1" version 2>/dev/null | sed -n 's/.*commit=\([^[:space:]]*\).*/\1/p'
}
api_token_hdr() { # 统一认证闸 token 头（token 文件缺席/不可读=空串——无凭据探测，api 401=校验失败不谎称）
  if [ -n "$API_TOKEN_FILE" ] && [ -r "$API_TOKEN_FILE" ]; then
    tr -d '[:space:]' <"$API_TOKEN_FILE" 2>/dev/null
  fi
}
api_version_json() { # GET /v1/version 原文（token 在册=带头；缺席=裸探）
  tok=$(api_token_hdr)
  if [ -n "$tok" ]; then
    curl -s -m 5 -H "Authorization: Bearer $tok" "http://$API_ADDR/v1/version" 2>/dev/null
  else
    curl -s -m 5 "http://$API_ADDR/v1/version" 2>/dev/null
  fi
}
api_commit() { # /v1/version 的 shortCommit 字段（injected 版本实证读面）
  api_version_json | sed -n 's/.*"shortCommit"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -1
}
api_ok() { # HTTP 200 判据（-f 语义：4xx/5xx 非 0）
  tok=$(api_token_hdr)
  if [ -n "$tok" ]; then
    curl -s -f -o /dev/null -m 5 -H "Authorization: Bearer $tok" "http://$API_ADDR/v1/version" 2>/dev/null
  else
    curl -s -f -o /dev/null -m 5 "http://$API_ADDR/v1/version" 2>/dev/null
  fi
}

probe_pass=0
if [ "$RESTART_R" = "ok" ]; then
  i=1
  while [ "$i" -le "$READY_SECONDS" ]; do
    vsha=$(version_sha "$BIN")
    ac=$(api_commit)
    if prefix_eq "$vsha" "$TARGET_SHA" && [ -n "$ac" ] \
       && prefix_eq "$ac" "$TARGET_SHA" && api_ok; then
      probe_pass=1
      api_commit="$ac"
      break
    fi
    sleep 1
    i=$((i + 1))
  done
fi

if [ "$probe_pass" = "1" ]; then
  PROBE_R="PASS commit=$TARGET_SHA（version+api 双判据）"
  log "READY+版本实证：bin commit=$(version_sha "$BIN") api shortCommit=$api_commit——升级完成"
  finish ok "deployed target=$TARGET_SHA md5=$NEW_MD5（READY+版本实证通过）"
fi

# ── ⑦ 校验失败/重启失败：自动回滚 .bak（原子换回）+ 重启回滚版 + 留痕（escalate=非 0 退出）──
log "PROBE FAIL: probe_pass=$probe_pass restart=$RESTART_R——进入回滚段"
PROBE_R="FAIL (restart=$RESTART_R probe_pass=$probe_pass)"
if [ -f "$BAK" ]; then
  if mv -f "$BAK" "$BIN"; then
    chmod +x "$BIN" 2>/dev/null || true
    ROLLBACK_R="ok（.bak 已换回）"
    log "回滚完成：$BIN 已还原（md5=$(md5sum "$BIN" 2>/dev/null | cut -d' ' -f1)）"
  else
    ROLLBACK_R="FAIL（.bak 换回失败——人工介入）"
  fi
else
  ROLLBACK_R="skip（.bak 缺席）"
fi
if [ -z "${CORED_SELFUPGRADE_NO_RESTART:-}" ] && [ -x "$START" ]; then
  bash "$START" >>"$LOG" 2>&1 && log "回滚版重启 ok" || log "回滚版重启失败（下轮对账重试）"
fi
finish failed "升级失败已回滚 target=$TARGET_SHA（restart=$RESTART_R probe=$PROBE_R rollback=$ROLLBACK_R）"
