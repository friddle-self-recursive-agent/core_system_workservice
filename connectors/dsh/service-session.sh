#!/bin/bash
# service 节点执行会话（宿主侧；2026-11-27 session 裁决——workflow.md §1.3：builtin service 的
# agent 用 session 执行）。stdin=载荷 JSON（service spawn 桥喂；固定命令，不拼任何载荷进 shell）。
# 载荷 = {spawnSeq,workflow,run,node,phase,service,op,agent,role,context[]}。
# 执行=单轮 dsh core-headless 会话（首轮=op + contextPassing 上下文；task-spawn.sh 同形）；
# 会话退出后发布 ServiceSessionCompleted（involved=Workflow/global/<wf>；error 级=失败不续行）。
# 本脚本前台等会话退出（单飞锁活性=本进程 pid——会话期间锁活，退出后陈旧可清）。
LOG=/home/friddle/logs/service-session.log
mkdir -p /home/friddle/logs
exec node /home/friddle/bin/service-session.mjs 2>>"$LOG"
