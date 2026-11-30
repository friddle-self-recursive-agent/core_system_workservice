#!/bin/bash
# 任务 spawn（宿主侧）：stdin=taskPath（TaskScheduler 生成的任务文件路径）；固定命令，不拼任何载荷进 shell
# 权限档=default-dsh-agent/v1 契约 spawn-agent 显式参数（2026-11-27 裁定）：读任务文件 permissionMode
# 字段（白名单校验），空/缺字段=契约缺省 danger-full-access（向后兼容旧 task 文件）。
read -r TASKFILE
[ -n "$TASKFILE" ] || { echo "[task-spawn] stdin 为空（期望 taskPath）"; exit 2; }
[ -f "$TASKFILE" ] || { echo "[task-spawn] 任务文件不存在: $TASKFILE"; exit 3; }
cd /home/friddle || exit 1
export PATH=/usr/local/lib/nodejs/node-v24.19.0-linux-x64/bin:/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin:/home/friddle/bin
export GOPROXY=https://goproxy.cn,direct
MODE=$(grep -m1 -E '^permissionMode:' "$TASKFILE" 2>/dev/null | sed -E 's/^permissionMode:[[:space:]]*//; s/"//g' | tr -d '[:space:]')
case "$MODE" in
  '') MODE=danger-full-access ;;
  *[!a-z-]*) MODE=danger-full-access ;;   # 白名单外字符=回落契约缺省
esac
LOG=/home/friddle/logs/task-$(basename "$TASKFILE" | tr -c 'A-Za-z0-9._-' '_').log
# BugDoc 502 修复：headless 执行体改由 task-agent-runner 监护（stdin 仍只递 taskPath，
# 固定命令零参数不拼 shell）。runner 负责瞬态 502 指数退避重试、lastAction 心跳、
# 重试上限后 failed+TaskStateChanged(failed)+Escalate；退出即回收不悬挂 running。
RUNNER=/home/friddle/Project/self-recursive-agent/core_system_dsh_plugin/plugin/src/bridges/task-agent-runner.mjs
printf '%s\n' "$TASKFILE" | setsid nohup env TASK_AGENT_MODE="$MODE" node "$RUNNER" >> "$LOG" 2>&1 &
echo "[task-spawn] spawned pid=$! task=$TASKFILE mode=$MODE runner=$(basename "$RUNNER") log=$LOG"
exit 0
