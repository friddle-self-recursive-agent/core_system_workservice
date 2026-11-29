// dev_deploy_repro_gate.go —— 「部署面 GUI 可复现」验收闸（issue #110，2026-11-29）。
//
// 背景：#80 前端 issue 源码已实现、test 全绿、issue 已 CLOSED，但 dsh 挂载的
// dist 是旧产物——用户打开 GUI 看不到三层抽屉。旧关闭条件「源码测试全绿」
// 不足以证明交付。用户裁决：每次前端 issue 关闭条件增加一条「部署面 GUI 可复现」
// （截图或 HTTP 取 dist 特征词），GhIssueEvent 触发的前端批次须自带该验收项。
//
// 边界：**追加式、opt-in**（不进 developerGateReqs 的强制三闸）：
//   - 不翻转任何运行行为，不改动 dev_gate_lint.go 既有三闸与在册 ServiceDesc；
//   - 调用方（GhIssueEvent 前端批次装配点 / acceptance 作业自检）对「涉及 web/**
//     的批次」显式调本闸，把缺口暴露在出口，由人/上层决定拦截或告警。
//   - 词形复用 gateHit（AND across families / OR within family），与三闸同源。
package main

import (
	"fmt"
	"strings"
)

// deployReproReq 验收项词料：三族须同时在场——① 验收项声明 ② 判据（dist 特征词/
// HTTP/截图）③ 作用面（web/** 前端产物）。仅匹配文本，不执行任何命令。
var deployReproReq = devGateRequire{
	ID:    "deploy-repro-gate",
	Title: "部署面 GUI 可复现验收项（#110）",
	Any: [][]string{
		{"部署面复现", "部署面 GUI 可复现", "部署面 gui", "部署面复现验收"},
		{"dist 特征词", "http 取 dist", "data-rn-logs", "截图", "gui 复现"},
		{"web/**", "前端", "console.js", "web dist"},
	},
}

// deployReproClause 可直接粘贴进 ServiceDesc spec.ops[].job 的验收项文本（对账锚）。
// 前端批次的 develop/acceptance 作业须含本条款；部署面复现证据=截图或 HTTP 取 dist 特征词。
const deployReproClause = `部署面复现验收项（#110）：凡涉及 web/** 的前端 issue，关闭前须在部署面 GUI 复现——截图或 HTTP 取 dist 特征词（如 #80 的 data-rn-sess/data-rn-logs/data-rn-drawer 三层抽屉锚），不再只以源码测试全绿为准；同步闸 deploy/web-dist-sync.sh --dry-run 可核 md5/备份/重载/留痕。`

// LintDeployReproAcceptance 前端批次「部署面复现」验收项 lint：
// developer 系且作业非空时，缺任一族词形=返回显式缺口；其余=不适用（nil）。
// 与 LintDeveloperJob 三闸正交：本函数只核新增验收项，不重复核 build/push/交付。
func LintDeployReproAcceptance(service, op, job string) []string {
	if !isDeveloperService(service) || strings.TrimSpace(job) == "" {
		return nil // 非 developer 系或作业缺席=不适用（诚实不越权）
	}
	_ = op // 本闸按作业文本判在场，不因 op 名收窄：develop/acceptance 均可携带该验收项
	if !gateHit(strings.ToLower(job), deployReproReq.Any) {
		return []string{fmt.Sprintf("%s: %s 缺声明载体（GhIssueEvent 前端批次须自带）", deployReproReq.ID, deployReproReq.Title)}
	}
	return nil
}

// LintFrontendBatchJob 前端批次一次性自检 = 既有三闸 + 部署面复现验收闸。
// GhIssueEvent 触发的批次装配点可据此在派发前把全部缺口显式暴露（fail-visible）。
func LintFrontendBatchJob(service, op, job string) []string {
	gaps := LintDeveloperJob(service, op, job)
	return append(gaps, LintDeployReproAcceptance(service, op, job)...)
}
