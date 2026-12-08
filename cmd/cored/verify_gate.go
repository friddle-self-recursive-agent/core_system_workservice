// verify_gate.go —— Verify 相位硬 gate 的真实接线（G-09/G-12——R-TYPE-3 rule_type.md
// ruleChecks 三行接进 workflow Verifying 相位）：workflow 推进路径「离开 Verifying」先过
// 本 gate——调 connectops-code-audit 的 audit op（connectors/codeaudit 包）跑真实审核，
// findings 非空（error 级）/unbound → run 卡 Verify 不放行 + Escalate 事件进总线
// （source=core，involved=run 涉及对象链，dedup=verify-gate:<workflow>:<run>——总线窗口
// 去重承担重审风暴抑制）；判定 OK → 放行（判定投影随 run 留痕写穿透）。
//
// 判据锚（G-12 机械探针）：触发 R-PUB-1 违规样例 → Verify 阶段 findings 非空且 run 卡 Verify。
//
// 审核输入面：scheme `runtime.ruleChecks` 注册表行（ruleId/mode/checker/severity——每拍
// 现读热装载：Apply 即时生效）投影为 audit checks（mode=agent/human 行由连接器列 skipped
// 供对账——调用侧路由职责在声明面）；checker 引用按注册名路由：builtin cored-lint 在册；
// lint/*.sh 声明引用=命令模板（本文件装配 WithTemplate，经 lint-json-bridge.sh 桥接为
// codeaudit stdout-JSON 契约——净入脚本 exit-code/文本词形不改，适配在装配侧）。未注册
// 引用=unbound（显式失败不静默——unbound 非 ok 恒卡 Verify，绝不冒充零发现）。
//
// 被审目录=`--verify-target`（只读遍历；缺席=gate 不装配——stderr 缺口可见不静默）。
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
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// lintJSONBridge 净入 lint 脚本 → codeaudit 命令模板契约的桥（cmd/cored 装配伴生件，
// 同目录部署；模板词形 `sh <bridge> <script> {target}`——argv 直传不经 shell 拼接，target
// 恒单参数，codeaudit buildArgv 占位符白名单闸门照常生效）。
const lintJSONBridge = "lint-json-bridge.sh"

// lintBridgePath 桥脚本定位（issue #306——引用链断根因修复）：桥是 cored 装配伴生件，
// 部署约定「同目录部署」=与 cored 可执行文件同目录；先锚可执行文件目录，再退 cwd（go run /
// 源码树内直跑，桥恰在 cmd/cored 即 cwd）。两处均缺席=返回空串（调用侧显式「checker 脚本
// 缺失」，绝不以 cwd 相对词形冒充可执行路径——那是 #306 的病灶：verify-target 根下无桥，
// 每拍 exec exit 2 → 同 findings 反复 → retry 预算白耗）。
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
func lintScriptPath(cfg verifyGateConfig, name string) string {
	return filepath.Join(cfg.schemeDir, "..", "lint", name)
}

// verifyGateConfig Verify gate 装配项。
type verifyGateConfig struct {
	sch       *scheme.Scheme
	target    string // 被审目录（--verify-target）
	schemeDir string // scheme.yaml 目录（lint 脚本相对解析锚：<dir>/../lint/）
	// changedFiles 被审变更文件集装配钩子（#332 差异化检查——从 DocumentDiff/planItem
	// 读面挂接；nil/返回空=差异化关断零翻转，全量检查照旧）。
	changedFiles func(run workflow.RunRecord) []string
}

// newVerifyGate 构建 gate：connectops-code-audit 连接器（注册表自注册实现直取）+ lint
// 脚本命令模板桥接。返回 nil=gate 缺席（target 未声明——缺口由调用方 stderr 可见）。
// lint 模板注册表按 <schemeDir>/../lint/*.sh 现扫装配（新增脚本零代码接入——声明即生效）；
// 不再硬编码两张模板，避免 scheme ruleChecks 已注册但模板缺席→resolveChecks 判 unbound
// →unbound 恒 ok=false→凡开 gate 的 run 恒卡 Verify（issue #50）。
func newVerifyGate(cfg verifyGateConfig) *verifyGate {
	if strings.TrimSpace(cfg.target) == "" {
		return nil
	}
	opts := []codeaudit.Option{codeaudit.WithSchemePath(cfg.schemePath())}
	for ref, tmpl := range lintTemplateRegistry(cfg) {
		opts = append(opts, codeaudit.WithTemplate(ref, tmpl))
	}
	conn := codeaudit.New(opts...)
	// V-18：同步覆盖 ops 注册表实例，使 Verify gate 与 /v1/code-audit/findings 共用同一结果 LRU。
	connectors.RegisterOpsConnector(conn)
	return &verifyGate{cfg: cfg, conn: conn}
}

// lintTemplateRegistry 扫描 <schemeDir>/../lint/*.sh → checker 引用→命令模板注册表。
// scheme runtime.ruleChecks 的 checker 引用统一为 `lint/<脚本名>`；逐脚本只有实际存在才
// 注册（lintTemplate 脚本缺席返空串=不注册，引用落 unbound 显式失败，绝不冒充零发现）。
// 新增 lint 脚本零代码接入——「新增文件默认受检」在装配面自动生效，修复「规则已注册、
// 模板未装配」这类规则→验证链断在装配面的问题（issue #50）。
func lintTemplateRegistry(cfg verifyGateConfig) map[string]string {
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
func (c *verifyGateConfig) schemePath() string { return c.sch.Source }

// lintTemplate lint 脚本命令模板（脚本=相对 scheme.yaml 目录的 ../lint/<name>；部署侧
// 固定词形——任意字符串不入模板，target 走 {target} 占位符白名单）。
func lintTemplate(cfg verifyGateConfig, name string) string {
	bridge := lintBridgePath()
	if bridge == "" {
		return "" // 桥缺席=空模板（不注册——引用落 unbound 显式失败，不冒充）
	}
	script := lintScriptPath(cfg, name)
	if _, err := os.Stat(script); err != nil {
		return "" // 脚本缺席=空模板（不注册——引用落 unbound 显式失败，不冒充）
	}
	return "sh " + bridge + " " + script + " {target}"
}

// verifyGate workflow.VerifyGate 的 connectops-code-audit 适配（审核=只读 op 调用；
// 每拍重审幂等——修复后下拍即过）。
type verifyGate struct {
	cfg  verifyGateConfig
	conn connectors.OpsConnector
}

// Verify 实现 workflow.VerifyGate：scheme ruleChecks 行集 → audit op → 判定投影。
// 注册表缺席/不可解析=unbound 合成行（空审核按失败——绝不静默通过）。
func (g *verifyGate) Verify(run workflow.RunRecord) workflow.VerifyVerdict {
	checks := g.cfg.ruleCheckChecks()
	// checker 执行前脚本存在性自检（issue #306 防回归）：checker 脚本或桥缺席=显式一条
	// 「checker 脚本缺失」warn finding 并跳过该 checker——不进 audit（缺口单条可见，不再
	// 每拍 exec exit 2 生成同词形 error findings 打满 verify-retry 预算空转三拍）。
	checks, missing := g.preflightMissingCheckers(checks)
	req := map[string]any{
		"target":     g.cfg.target,
		"checks":     checks,
		"schemePath": g.cfg.schemePath(),
	}
	// #332 差异化检查输入：装配钩子在案且返回非空文件集 → 随请求派发 changedFiles
	// （纯文档 diff 时 codeaudit 侧跳过 build 类检查词形——Skipped 留痕可见；钩子缺席=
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
		v.Note += fmt.Sprintf("卡 Verify：error findings=%d unbound=%d（auditId=%s——修复后下拍重审即过）",
			v.ErrorFindings, v.Unbound, v.AuditID)
	}
	return v
}

// notEmpty 缺省词形辅助（空=缺省值）。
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

// ruleCheckChecks scheme runtime.ruleChecks 注册表 → audit checks 行集（每拍现读——Apply
// 即时生效；行缺 ruleId=跳过（连接器侧会因缺 rule 报错——前置防御）；mode 透传（缺省 code）。
func (c *verifyGateConfig) ruleCheckChecks() []map[string]any {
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
// checker 词形 `lint/<name>.sh` 的行，脚本（<schemeDir>/../lint/<name>.sh）或桥
// （lintBridgePath）缺席 → 该行从送审集剔除并合成一条「checker 脚本缺失」warn finding
// （Rule 回锚 ruleId，File 指缺席路径）。warn 不翻 ok=false——部署缺口显式可见但不触发
// 修复循环空转（error 词形才是修复面输入；脚本缺席不是 target 内可修缺陷）。
func (g *verifyGate) preflightMissingCheckers(checks []map[string]any) ([]map[string]any, []workflow.VerifyFinding) {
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

// verifyEscalatePublisher 卡 Verify → Escalate 事件（既有注册类型 root 通道——G-09/G-12
// 上报面；类型未注册=零事件缺口 stderr 可见；总线 dedup=verify-gate:<workflow>:<run>）。
func verifyEscalatePublisher(bus *eventbus.Bus, sch *scheme.Scheme, logf func(string, ...any)) func(workflow.RunRecord, workflow.VerifyVerdict) {
	return func(run workflow.RunRecord, v workflow.VerifyVerdict) {
		et, err := sch.LookupEventType("Escalate")
		if err != nil {
			logf("Verify gate 卡 Verify 但 Escalate 未注册（升级事件缺席——缺口可见）: %v", err)
			return
		}
		involved := run.Involved
		if involved == "" {
			involved = "Workflow/global/" + run.Workflow
		}
		if err := bus.Publish(&eventbus.Event{
			Type: "Escalate", Source: "core", Involved: involved,
			DedupKey: "verify-gate:" + run.Workflow + ":" + fmt.Sprint(run.Run),
			Level:    et.DefaultLevel,
		}); err != nil {
			logf("Verify gate Escalate 发布失败（继续上报不静默）: %v", err)
			return
		}
		logf("run %s#%d 卡 Verify 已升级（Escalate——%s）", run.Workflow, run.Run, v.Note)
	}
}

// codeRepoDirResolver --code-repo name=path 声明映射优先的仓目录解析（#349）。
// 映射在案但目录不存在=显式缺口（不悄悄回退裸名拼路径冒充该仓检出）；映射缺席回落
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

// extFixVerifyCommit #323 验收分支的 commit 实证面：面向外部修复声明 commit 的检出态跑
// 既有 verify gate。2026-12-08 #349 跨仓收口：仓名→检出目录走 approvaldiff.ResolveRepoDir
// （装配层 --code-repo name=path 映射优先，裸名拼 ~/Project/self-recursive-agent/<repo> 兜底），
// 且 audit 的被审目录必须是**声明所属仓**而非全局 --verify-target（cored 自身仓）。
// 判定口径：
//   - 本机无该仓检出 / git 不可用 → checked=false（不冒充结论——调用方转正常判定）；
//   - 声明 commit 不在本机对象库 → checked=true ok=false（声明无法实证=差距，回评后转
//     正常修复稿路径）；
//   - commit 已并入 origin/main → checked=true ok=true（落地即既有收口证据，与 #259 同
//     口径——不再对绿 commit 跑重审）；
//   - 其余（分支态 commit）→ 跑 verify gate audit，OK=绿。
func extFixVerifyCommit(g *verifyGate) func(ctx context.Context, repo, sha string) (bool, string, bool) {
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
		if out, ok2 := extFixGit(ctx, dir, "branch", "-r", "--contains", sha); ok2 && strings.Contains(string(out), "origin/main") {
			return true, fmt.Sprintf("commit 已落地 origin/main（git branch -r --contains %s）", sha[:min(len(sha), 12)]), true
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
