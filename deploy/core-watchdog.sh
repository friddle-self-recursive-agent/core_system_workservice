#!/bin/bash
# core-watchdog —— core_agent 看门狗（独立程序；2026-11-28 用户裁定：发现 core_agent[systemctl]
# 不在位 → 拉最新 core-workflow[构建换装] 并让服务起来；现阶段 1 小时一拍 systemd timer）。
# 三段职责（2026-11-28 workservice #29 修复「修完→上线」断环：旧逻辑仅服务 DOWN 时才换装，
#   正常运行时 push 进 main 的修复永远上不了线——本版把换装判据改为每拍比对版本，常态自收敛）：
#   ① 版本自收敛（每拍都跑，与在位无关）：六仓 pull --ff-only → 取 core_system_workservice
#      main HEAD → 读线上 bin 内建 commit（`cored version`，旧 bin 无此子命令=unknown=视为落后，
#      timeout 兜底防旧 bin 误启常驻）→ 落后才带 commit 戳构建 → md5 不同才换装（.bak 留档）→
#      记 SWAPPED；已对齐=跳过构建（不无谓换装/重启）。
#   ② 在位/平滑重启：DOWN 服务必重启；本拍换过 bin 则全部 SERVICES 平滑 restart（让新 bin
#      真正生效——这是断环根因的落点）；两者都不发生则不动服务。
#   ③ 自循环活性：最新会话账 mtime <40min=活；超 40min 且无 headless 进程且无 .loop-hold
#      （用户暂停闸，巡检误清教训）→ corectl loop 点火（只走 wake 桥正道，loop-96 交接契约
#      「只经 corectl loop；不得 setsid 自点火」）。
# 日志：~/.local/state/core-watchdog.log（一拍一行起，落账可查）。
# ③ gh-watch 桥在位+状态（issue #28）：gh-watch.service 纳入 SERVICES 在位检查（缺席→
#    发 HeartbeatLost attention 让断流上屏，不再静默→随 DOWN 一起 restart）；seen.json
#    固定 ~/.dsh/gh-watch-seen.json，按内容变化备份到 ~/.dsh/backup/（留最近 7 份）。
# 日志：~/.local/state/core-watchdog.log（一拍多行，落账可查；含 deployed_commit 部署留痕）。
LOG=/home/friddle/.local/state/core-watchdog.log
ROOT=/home/friddle/Project/self-recursive-agent
CTL=/home/friddle/bin/corectl
GO=/usr/local/go/bin/go
BIN=/home/friddle/bin/cored
SESS=/home/friddle/.dsh/sessions/--home-friddle--
REPO="$ROOT/core_system_workservice"
SERVICES="dsh-core-system dsh-kube-inner"
mkdir -p "$(dirname "$LOG")"
log() { echo "[$(date '+%Y-%m-%dT%H:%M:%S%z')] $*" >> "$LOG"; }
SERVICES="$SERVICES gh-watch"   # issue #28：gh-watch 纳入在位检查
SEEN=/home/friddle/.dsh/gh-watch-seen.json
SEEN_BK=/home/friddle/.dsh/backup

# gh-watch 断流告警：HeartbeatLost 人注意终态族（owner:agent→parent-agent+notification/*），
alert_bridge_lost() {
  HOME=/home/friddle "$CTL" --subject gh-watch-watchdog event publish \
    --type HeartbeatLost --involved ServiceInstance/systems/agent/gh-watch \
    --level error --dedup "gh-watch:down:$(date +%Y%m%d%H)" >>"$LOG" 2>&1 \
    && log "gh-watch 断流告警 HeartbeatLost 已发" \
    || log "gh-watch 断流告警发送失败（cored 未就绪；下拍重试）"
}

# ① 版本自收敛（每拍）——push→上线的环不再依赖服务 DOWN 或 workflow 发版边
for r in core_design core_system_workservice core_system_dsh_plugin core_system_instance; do
  git -C "$ROOT/$r" pull --ff-only -q >>"$LOG" 2>&1 || log "pull $r 失败（保留现版继续）"
done
HEAD_SHA=$(git -C "$REPO" rev-parse HEAD 2>/dev/null || echo "")
# #107：版本号取 web/package.json 的声明值（不另立版本号/不编造）；包.json 缺席=空串，
# 注入空串=读面归一成「版本未注入」，与 commit 注入同源但各自独立降级。
BUILD_VER=$(sed -n 's/.*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$REPO/web/package.json" 2>/dev/null | head -1)
VER_LD=""
if [ -n "$BUILD_VER" ]; then VER_LD=" -X main.buildVersion=v$BUILD_VER"; fi
# timeout 兜底：旧 bin 不认 version 子命令会被 flag 忽略而误启常驻，5s 后杀掉→空串→unknown→换装。
CUR_SHA=$(timeout 5s "$BIN" version 2>/dev/null | sed -n 's/.*commit=\([^[:space:]]*\).*/\1/p')
[ -z "$CUR_SHA" ] && CUR_SHA=unknown
SWAPPED=0
if [ -n "$HEAD_SHA" ] && { [ "$CUR_SHA" = "unknown" ] || [ "$CUR_SHA" != "$HEAD_SHA" ]; }; then
  log "版本落后：线上 commit=$CUR_SHA main HEAD=$HEAD_SHA —— 带戳构建+按需换装"
  if (cd "$REPO" && "$GO" build \
        -ldflags "-X main.buildCommit=$HEAD_SHA -X main.buildTime=$(date -u +%Y-%m-%dT%H:%M:%SZ)$VER_LD" \
        -o /tmp/cored-wd-new ./cmd/cored) >>"$LOG" 2>&1; then
    new=$(md5sum /tmp/cored-wd-new 2>/dev/null | cut -d' ' -f1)
    if [ -n "$old" ] && [ "$old" != "$new" ]; then
      cp -a "$BIN" "$BIN.bak-wd-$(date +%s)" \
        && mv /tmp/cored-wd-new "$BIN.new" && chown friddle:friddle "$BIN.new" && mv "$BIN.new" "$BIN" \
        && SWAPPED=1 \
        && log "bin 换装完成 deployed_commit=$HEAD_SHA md5 $old -> $new" \
        || log "bin 换装失败（保留现版，下拍重试）"
    else
      log "构建产物 md5 同现版（$new），不换装"
      rm -f /tmp/cored-wd-new
    fi
  else
    log "构建失败 —— 保留现版，下拍重试（不动服务）"
  fi
else
  log "版本已对齐 commit=$CUR_SHA（无需换装）"
fi

# ② 在位检查 + 换装后平滑重启（新 bin 只有 restart 后才真正生效）
DOWN=""
for s in $SERVICES; do
  systemctl is-active --quiet "$s" || DOWN="$DOWN $s"
done
if [ "$SWAPPED" = "1" ]; then
  log "本拍换过 bin —— 平滑 restart 全部服务让新 commit=$HEAD_SHA 生效"
  for s in $SERVICES; do
    sudo systemctl restart "$s" && log "restart(post-swap) $s ok" || log "restart(post-swap) $s 失败"
  done
  sleep 5 # 服务起来再查循环
elif [ -n "$DOWN" ]; then
  log "DOWN:${DOWN} —— 重启缺席服务（保留现版 bin）"
  for s in $DOWN; do
    sudo systemctl restart "$s" && log "restart $s ok" || log "restart $s 失败"
  done
  sleep 5 # 服务起来再查循环
fi

# ①b gh-watch 幂等状态备份（重启不重产事件；仅在内容变化时留档，保留最近 7 份）
if [ -f "$SEEN" ]; then
  mkdir -p "$SEEN_BK" 2>/dev/null || true
  last=$(ls -1t "$SEEN_BK"/gh-watch-seen.json.bak-* 2>/dev/null | head -1)
  if [ -z "$last" ] || ! cmp -s "$SEEN" "$last"; then
    cp -a "$SEEN" "$SEEN_BK/gh-watch-seen.json.bak-$(date +%Y%m%d%H%M%S)" \
      && log "gh-watch seen 状态备份 ok" || log "gh-watch seen 状态备份失败"
    ls -1t "$SEEN_BK"/gh-watch-seen.json.bak-* 2>/dev/null | tail -n +8 | xargs -r rm -f
  fi
fi

# ② 自循环活性（账目真相源=会话账 mtime；投影只作参考——2026-11-28 盲区教训）
# ③ 自循环活性（账目真相源=会话账 mtime；投影只作参考——2026-11-28 盲区教训）
if [ -z "$recent" ] && ! pgrep -f 'profile core-headless' >/dev/null 2>&1 \
   && [ ! -f /home/friddle/.loop-hold ]; then
  if HOME=/home/friddle "$CTL" loop --dedup "wd-$(date +%s)" >>"$LOG" 2>&1; then
    log "自循环停滞（>40min 无账目推进且无 headless）→ LoopRequested 点火已发"
  else
    log "LoopRequested 点火失败（wake 桥缺席？服务刚重启未就绪，下拍重试）"
  fi
fi
log "拍完成 DOWN=[${DOWN:-none}] swapped=$SWAPPED deployed_commit=[$CUR_SHA] recent_session=[${recent:+alive}]"
