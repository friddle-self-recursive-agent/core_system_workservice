// Repository audits are scoped to the repository named by an external fix.
// No process-wide audit target is inferred from the installation directory.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/codeaudit"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/approvaldiff"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// lintJSONBridge 净入 lint 脚本 → codeaudit 命令模板契约的桥（cmd/cored 装配伴生件，
// 同目录部署；模板形态 `sh <bridge> <script> {target}`——argv 直传不经 shell 拼接，target
// 恒单参数，codeaudit buildArgv 占位符白名单闸门照常生效）。
const lintJSONBridge = "lint-json-bridge.sh"

// lintBridgePath 桥脚本定位（issue #306——引用链断根因修复）：桥是 cored 装配伴生件，
// 部署约定「同目录部署」=与 cored 可执行文件同目录；先锚可执行文件目录，再退 cwd（go run /
// 源码树内直跑，桥恰在 cmd/cored 即 cwd）。两处均缺席=返回空串（调用侧显式「checker 脚本
// 缺失」，绝不以 cwd 相对形态谎称可执行路径——那是 #306 的病灶：审计目录 根下无桥，
// 每轮 exec exit 2 → 同 findings 反复 → retry 预算白耗）。
func lintBridgePath() string {
	if exe, err := os.Executable(); err == nil {
		if p, err := filepath.Abs(filepath.Join(filepath.Dir(exe), lintJSONBridge)); err == nil {
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
	}
	p, err := filepath.Abs(lintJSONBridge)
	if err != nil {
		return ""
	}
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

// lintScriptPath lint 脚本绝对路径（<schemeDir>/../lint/<name>——与注册表扫描同锚）。
func lintScriptPath(cfg repoAuditConfig, name string) string {
	return filepath.Join(cfg.schemeDir, "..", "lint", name)
}

// repoAuditConfig Verify gate 装配项。
type repoAuditConfig struct {
	sch       *scheme.Scheme
	target    string // 被审目录（审计目录）
	schemeDir string // scheme.yaml 目录（lint 脚本相对解析锚：<dir>/../lint/）
	// changedFiles 被审变更文件集装配钩子（#332 差异化检查——从 DocumentDiff/planItem
	// 读面挂接；nil/返回空=差异化关断零翻转，全量检查照旧）。
	changedFiles func(run workflow.RunRecord) []string
}

func newRepoAudit(cfg repoAuditConfig) *repoAudit {
	if cfg.sch == nil {
		return nil
	}
	opts := []codeaudit.Option{codeaudit.WithSchemePath(cfg.schemePath())}
	for ref, tmpl := range lintTemplateRegistry(cfg) {
		opts = append(opts, codeaudit.WithTemplate(ref, tmpl))
	}
	conn := codeaudit.New(opts...)
	// V-18：同步覆盖 ops 注册表实例，使 Verify gate 与 /v1/code-audit/findings 共用同一结果 LRU。
	connectors.RegisterOpsConnector(conn)
	return &repoAudit{cfg: cfg, conn: conn}
}

// lintTemplateRegistry 扫描 <schemeDir>/../lint/*.sh → checker 引用→命令模板注册表。
// scheme runtime.ruleChecks 的 checker 引用统一为 `lint/<脚本名>`；逐脚本只有实际存在才
// 注册。
// 新增 lint 脚本零代码接入——「新增文件默认受检」在装配面自动生效，修复「规则已注册、
// 模板未装配」这类规则→验证链断在装配面的问题（issue #50）。
func lintTemplateRegistry(cfg repoAuditConfig) map[string]string {
	dir := filepath.Join(cfg.schemeDir, "..", "lint")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return map[string]string{} // 目录不可读=空注册集，引用 unbound 显式失败（可见不静默）
	}
	reg := make(map[string]string, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sh") {
			continue
		}
		if tmpl := lintTemplate(cfg, e.Name()); tmpl != "" {
			reg["lint/"+e.Name()] = tmpl
		}
	}
	return reg
}

// schemePath 注册表面路径（cored-lint 后端所需）。
func (c *repoAuditConfig) schemePath() string { return c.sch.Source }

// lintTemplate lint 脚本命令模板（脚本=相对 scheme.yaml 目录的 ../lint/<name>；部署侧
// 固定形态——任意字符串不入模板，target 走 {target} 占位符白名单）。
func lintTemplate(cfg repoAuditConfig, name string) string {
	bridge := lintBridgePath()
	if bridge == "" {
		return "" // 桥缺席=空模板
	}
	script := lintScriptPath(cfg, name)
	if _, err := os.Stat(script); err != nil {
		return "" // 脚本缺席=空模板
	}
	return "sh " + bridge + " " + script + " {target}"
}

// repoAudit workflow.VerifyGate 的 connectops-code-audit 适配（审核=只读 op 调用；
// 每轮重审幂等——修复后下轮即过）。
type repoAudit struct {
	cfg  repoAuditConfig
	conn connectors.OpsConnector
}

// Verify 实现 workflow.VerifyGate：scheme ruleChecks 行集 → audit op → 判定投影。
// 注册表缺席/不可解析=unbound 合成行（空审核按失败——绝不静默通过）。
func (g *repoAudit) Verify(run workflow.RunRecord) workflow.VerifyVerdict {
	if strings.TrimSpace(g.cfg.target) == "" {
		return workflow.VerifyVerdict{Note: "缺少本次代码审计的仓库"}
	}
	checks := g.cfg.ruleCheckChecks()
	// checker 执行前脚本存在性自检（issue #306 防回归）：checker 脚本或桥缺席=显式一条
	// 「checker 脚本缺失」warn finding 并跳过该 checker——不进 audit（缺口单条可见，不再
	// 每轮 exec exit 2 生成同形态 error findings 打满 verify-retry 预算空运行三轮）。
	checks, missing := g.preflightMissingCheckers(checks)
	req := map[string]any{
		"target":     g.cfg.target,
		"checks":     checks,
		"schemePath": g.cfg.schemePath(),
	}
	// #332 差异化检查输入：装配钩子在案且返回非空文件集 → 随请求派发 changedFiles
	// （纯文档 diff 时 codeaudit 侧跳过 build 类检查形态——Skipped 留痕可见；钩子缺席=
	// 零翻转全量照旧）。
	if g.cfg.changedFiles != nil {
		if files := g.cfg.changedFiles(run); len(files) > 0 {
			req["changedFiles"] = files
		}
	}
	params, err := json.Marshal(req)
	if err != nil {
		return workflow.VerifyVerdict{OK: false, Note: "audit 参数编码失败: " + err.Error()}
	}
	out, err := g.conn.Invoke(context.Background(), codeaudit.OpAudit, params)
	if err != nil {
		return workflow.VerifyVerdict{OK: false, Note: "connectops-code-audit 调用失败（显式失败不静默）: " + err.Error()}
	}
	var res codeaudit.Result
	if err := json.Unmarshal(out, &res); err != nil {
		return workflow.VerifyVerdict{OK: false, Note: "audit 结果不可解析（显式失败）: " + err.Error()}
	}
	v := workflow.VerifyVerdict{
		OK:      res.OK,
		AuditID: res.AuditID,
		Unbound: len(res.Unbound),
	}
	// #353 P2 验收证据结构化：逐 checker 一行证据稿（fail=error/warn 行、通过=pass 行、
	// agent/human 模式=显式 skipped 行——绿的时候证据面不再为空，条件逐条可复盘）。
	failedRules := map[string]bool{}
	for _, f := range res.Findings {
		failedRules[f.Rule] = true
		v.Findings = append(v.Findings, workflow.VerifyFinding{
			Rule: f.Rule, Severity: f.Severity, File: f.File, Line: f.Line, Message: f.Message,
		})
		if f.Severity == "error" {
			v.ErrorFindings++
		} else {
			v.WarnFindings++
		}
	}
	for _, mf := range missing {
		v.Findings = append(v.Findings, mf)
		v.WarnFindings++
	}
	// unbound 合成行（unbound=未生效不是跳过——恒 fail 面）。
	for _, ub := range res.Unbound {
		v.Findings = append(v.Findings, workflow.VerifyFinding{
			Rule: ub.Rule, Severity: "error", Message: "checker 未绑定（unbound——未生效不是跳过）：" + ub.Reason,
		})
	}
	// mode≠code 的 skipped 行（对账可见——调用侧路由职责在声明面）。
	for _, sk := range res.Skipped {
		v.Findings = append(v.Findings, workflow.VerifyFinding{
			Rule: sk.Rule, Severity: "pass", Message: "mode=" + sk.Mode + " 不经 code-audit（调用侧路由）: " + sk.Reason,
		})
	}
	// 通过 checker 的 pass 行（无 findings 的注册 checker=通过证据在案）。
	passed := map[string]bool{}
	for _, f := range v.Findings {
		passed[f.Rule] = true
	}
	for _, row := range checks {
		rule, _ := row["rule"].(string)
		if rule == "" || passed[rule] {
			continue
		}
		mode, _ := row["mode"].(string)
		v.Findings = append(v.Findings, workflow.VerifyFinding{
			Rule: rule, Severity: "pass", Message: "checker 通过（mode=" + notEmpty(mode, "code") + "，零 findings）",
		})
		v.PassChecks++
	}
	if note := skippedNote(res.Skipped); note != "" {
		v.Note = note + "；"
	}
	if v.OK {
		v.Note += fmt.Sprintf("audit ok（auditId=%s", v.AuditID)
		if v.PassChecks > 0 {
			v.Note += fmt.Sprintf("，%d 条 checker pass 证据在案", v.PassChecks)
		}
		v.Note += "）"
	} else {
		v.Note += fmt.Sprintf("卡 Verify：error findings=%d unbound=%d（auditId=%s——修复后下轮重审即过）",
			v.ErrorFindings, v.Unbound, v.AuditID)
	}
	return v
}

// notEmpty 缺省形态辅助（空=缺省值）。
func notEmpty(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

// skippedNote agent/human 规则行摘要（对账可见——非本 gate 职责，列出让声明面可见）。
func skippedNote(sk []codeaudit.Skipped) string {
	if len(sk) == 0 {
		return ""
	}
	names := make([]string, 0, len(sk))
	for _, s := range sk {
		names = append(names, s.Rule)
	}
	return "mode≠code 规则不经 code-audit（调用侧路由）: " + strings.Join(names, ",")
}

// ruleCheckChecks scheme runtime.ruleChecks 注册表 → audit checks 行集（每轮现读——Apply
// 即时生效；行缺 ruleId=跳过（连接器侧会因缺 rule 报错——前置防御）；mode 透传（缺省 code）。
func (c *repoAuditConfig) ruleCheckChecks() []map[string]any {
	rows, _ := c.sch.Spec.Runtime["ruleChecks"].([]any)
	checks := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		m, ok := r.(map[string]any)
		if !ok {
			continue
		}
		rule, _ := m["ruleId"].(string)
		if rule == "" {
			continue
		}
		row := map[string]any{"rule": rule}
		if v, ok := m["mode"].(string); ok && v != "" {
			row["mode"] = v
		}
		if v, ok := m["checker"].(string); ok && v != "" {
			row["checker"] = v
		}
		if v, ok := m["severity"].(string); ok && v != "" {
			row["severity"] = v
		}
		checks = append(checks, row)
	}
	return checks
}

// preflightMissingCheckers checker 执行前脚本存在性自检（issue #306 防回归）：mode=code 且
// checker 形态 `lint/<name>.sh` 的行，脚本（<schemeDir>/../lint/<name>.sh）或桥
// （lintBridgePath）缺席 → 该行从送审集剔除并合成一条「checker 脚本缺失」warn finding
// （Rule 回锚 ruleId，File 指缺席路径）。warn 不翻 ok=false——部署缺口显式可见但不触发
// 修复循环空运行（error 形态才是修复面输入；脚本缺席不是 target 内可修缺陷）。
func (g *repoAudit) preflightMissingCheckers(checks []map[string]any) ([]map[string]any, []workflow.VerifyFinding) {
	bridge := lintBridgePath()
	kept := make([]map[string]any, 0, len(checks))
	missing := []workflow.VerifyFinding{}
	for _, row := range checks {
		if row["mode"] != "code" {
			kept = append(kept, row)
			continue
		}
		ref, _ := row["checker"].(string)
		name := strings.TrimPrefix(ref, "lint/")
		script := lintScriptPath(g.cfg, name)
		if bridge != "" && strings.HasSuffix(ref, ".sh") && strings.HasPrefix(ref, "lint/") {
			if _, err := os.Stat(script); err == nil {
				kept = append(kept, row)
				continue
			}
		}
		rule, _ := row["rule"].(string)
		absent := script
		if bridge == "" {
			absent = lintJSONBridge + "（桥）"
		}
		missing = append(missing, workflow.VerifyFinding{
			Rule: rule, Severity: "warn", File: absent, Line: 0,
			Message: "checker 脚本缺失: " + ref + "（" + absent + "）——跳过该 checker，补齐部署后重审（issue #306）",
		})
	}
	if len(missing) == 0 {
		return checks, nil
	}
	return kept, missing
}

// codeRepoDirResolver --code-repo name=path 声明映射优先的仓目录解析（#349）。
// 映射在案但目录不存在=显式缺口（不悄悄回退裸名拼路径谎称该仓检出）；映射缺席回落
// approvaldiff.RepoDir 的 CORE_DEV_ROOT/home 约定（存量部署零翻转）。装配期一次性注入
// approvaldiff，跨仓 handled 落地校验与外部修复 commit 实证共用同一口径。
func codeRepoDirResolver(codeRepos map[string]string) func(string) (string, bool) {
	return func(repo string) (string, bool) {
		if d := strings.TrimSpace(codeRepos[repo]); d != "" {
			if st, err := os.Stat(d); err == nil && st.IsDir() {
				return d, true
			}
			return "", false
		}
		return approvaldiff.RepoDir(repo)
	}
}

// Only inspect the owning repository of an explicit external fix.
func extFixVerifyCommit(g *repoAudit) func(ctx context.Context, repo, sha string) (bool, string, bool) {
	if g == nil {
		return nil
	}
	return func(ctx context.Context, repo, sha string) (bool, string, bool) {
		name := repo
		if i := strings.LastIndex(repo, "/"); i >= 0 && i+1 < len(repo) {
			name = repo[i+1:]
		}
		dir, ok := approvaldiff.ResolveRepoDir(name)
		if !ok {
			return false, "本机无该仓检出——无法面向 commit 检出态实证（--code-repo 未映射且缺省约定目录缺席）", false
		}
		if out, ok2 := extFixGit(ctx, dir, "cat-file", "-t", sha); !ok2 || strings.TrimSpace(string(out)) != "commit" {
			return false, "声明 commit 不在本机对象库（fetch 后仍不可查）——无法实证", true
		}
		if out, ok2 := extFixGit(ctx, dir, "branch", "-r", "--contains", sha); ok2 && approvaldiff.ContainsBase(string(out), approvaldiff.OriginBase(ctx, dir)) {
			return true, fmt.Sprintf("commit 已落地 远端默认分支（git branch -r --contains %s）", sha[:min(len(sha), 12)]), true
		}
		// #349：同一份规则集换个被审目录重跑——commit 属于哪个仓就审哪个仓的检出。
		// 连接池/模板/scheme 复用，仅覆盖 target 并卸掉本 run 的差异化文件集钩子
		//（外部 commit 审的是声明仓，不是当前 cored run 的变更面）。
		gRepo := *g
		gRepo.cfg = g.cfg
		gRepo.cfg.target = dir
		gRepo.cfg.changedFiles = nil
		v := gRepo.Verify(workflow.RunRecord{Run: 0})
		note := v.Note
		if note == "" {
			note = fmt.Sprintf("verify gate audit：ok=%v error=%d warn=%d", v.OK, v.ErrorFindings, v.WarnFindings)
		}
		return v.OK, note, true
	}
}

// extFixGit 带预算的本机 git 调用（#323 验收分支——judge ctx 内执行，禁交互）。
func extFixGit(ctx context.Context, dir string, args ...string) ([]byte, bool) {
	runCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_PAGER=cat")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return nil, false
	}
	return out, true
}
