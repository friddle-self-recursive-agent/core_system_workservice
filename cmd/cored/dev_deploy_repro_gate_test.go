package main

import (
	"strings"
	"testing"
)

// TestDeployReproClauseSelfHit 对账锚：随代码落地的条款文本自身必须过闸，
// 防止「文档说有、lint 判无」的假合规。
func TestDeployReproClauseSelfHit(t *testing.T) {
	if got := LintDeployReproAcceptance("developer-system", "develop", deployReproClause); len(got) != 0 {
		t.Fatalf("随附验收条款应零缺口，得到 %v", got)
	}
	if got := LintDeployReproAcceptance("builtin-developer-system", "acceptance", deployReproClause); len(got) != 0 {
		t.Fatalf("builtin 同名族应同账，得到 %v", got)
	}
}

func TestLintDeployReproAcceptanceGateByFamily(t *testing.T) {
	// 三族任一缺席=缺口（AND across families）。
	cases := []struct {
		name, job string
	}{
		{"缺声明载体", "凡涉及 web/** 的前端 issue，HTTP 取 dist 特征词 data-rn-logs 核对。"},
		{"缺判据", "凡涉及 web/** 的前端 issue，关闭前须做部署面复现验收。"},
		{"缺作用面", "关闭前须在部署面复现：HTTP 取 dist 特征词 data-rn-logs。"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := LintDeployReproAcceptance("developer-system", "develop", tc.job)
			if len(got) != 1 || !strings.Contains(got[0], "deploy-repro-gate") {
				t.Fatalf("欲单缺口 deploy-repro-gate，得到 %v", got)
			}
		})
	}
	if got := LintDeployReproAcceptance("developer-system", "develop", "随便写点别的"); len(got) != 1 {
		t.Fatalf("三族全缺应报单缺口，得到 %v", got)
	}
}

func TestLintDeployReproAcceptanceScope(t *testing.T) {
	if got := LintDeployReproAcceptance("deploy-system", "develop", ""); got != nil {
		t.Fatalf("非 developer 系应不适用（nil），得到 %v", got)
	}
	if got := LintDeployReproAcceptance("developer-system", "develop", "  "); got != nil {
		t.Fatalf("空作业应不适用（nil），得到 %v", got)
	}
}

func TestLintFrontendBatchJobAddsOnlyReproGate(t *testing.T) {
	// 在册三闸作业（devJobFull）不因本闸新增而破坏既有零缺口结论。
	if got := LintDeveloperJob("developer-system", "develop", devJobFull); len(got) != 0 {
		t.Fatalf("既有三闸应仍零缺口: %v", got)
	}
	// 前端批次缺复现条款→恰好一处新缺口；三闸仍在场。
	one := LintFrontendBatchJob("developer-system", "develop", devJobFull)
	if len(one) != 1 || !strings.Contains(one[0], "deploy-repro-gate") {
		t.Fatalf("前端批次应单缺口 deploy-repro-gate，得到 %v", one)
	}
	// 补齐条款→全绿（3 闸 + 复现闸）。
	full := LintFrontendBatchJob("developer-system", "develop", devJobFull+"\n"+deployReproClause)
	if len(full) != 0 {
		t.Fatalf("补齐验收条款应零缺口，得到 %v", full)
	}
}
