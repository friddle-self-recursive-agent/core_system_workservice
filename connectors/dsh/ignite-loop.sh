#!/bin/bash
# 巡检点火：以 friddle 身份启动 core-headless 一轮 loop（任务=loop-next.md + 运行护栏，经文件 stdin）
cd /home/friddle || exit 1
HOLD=/home/friddle/.loop-hold
if [ -f "$HOLD" ]; then
  RA=$(tr -dc "0-9" < "$HOLD")
  NOW=$(date +%s)
  if [ -n "$RA" ] && [ "$NOW" -lt "$RA" ]; then
    echo "[ignite] $(date -u +%FT%TZ) 配额 hold 生效，跳过点火（resume_at=$(date -u -d @$RA +%FT%TZ)）" >> /home/friddle/logs/loop.log
    exit 0
  fi
fi
TASK=/home/friddle/.loop-task.md
{
  cat /home/friddle/loop-next.md
  echo
  echo "---"
  echo "## 运行护栏（巡检附加；与任务本体同等效力）"
  echo "1) 单次工具调用参数保持有界（经验阈值 ≤ 约 20k tokens）：写大文件请分块（先写骨架再分块追加/替换），不要用一个巨型 Write/工具参数一次性输出；超大单回复会触顶 max-tokens 截断并直接终止本轮会话（loop-55 首跑实证）。"
  echo "2) 若本轮以 max-tokens/截断结束：下轮按已有进度续跑，不要重做已完成部分（先 git status / git diff / 报告对账）。"
  echo "3) 每完成一个可验证子步就落盘（编辑文件/commit），避免全部进度集中在最后一次巨型输出。"
  echo "4) 若遇到 429/配额枯竭：立即写 GAP 并结束本轮（巡检会在配额恢复后重新点火），不要反复重试。"
  echo "5) 探针清场必须彻底且按标记判：探针对象命名一律带 l<轮次>- 前缀（如 l68-*），验收前必须全部删除；判据=`ls core-docs/global/agents core-docs/global/proposals core-docs/systems/*/workflows | grep -E \"^l[0-9]+-\"` 为空（不许用 *-probe* 命名绕过，loop-68 实证改了名就漏检）；报告写明清场范围与命令输出。"
  echo "6) 本轮结束不得自行 setsid 点火下一轮：改用 CLI 事件提交（/home/friddle/bin/corectl loop --dedup cli-next-$(date +%s)），由 wake 桥/pending 拉起；事件链路故障先修 bug，不得回退外部点火。"
} > "$TASK"
export PATH=/usr/local/lib/nodejs/node-v24.19.0-linux-x64/bin:/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin:/home/friddle/bin
export GOPROXY=https://goproxy.cn,direct
setsid nohup dsh --profile core-headless --permission-mode danger-full-access --approval-policy never - < "$TASK" >> /home/friddle/logs/loop.log 2>&1 &
exit 0
