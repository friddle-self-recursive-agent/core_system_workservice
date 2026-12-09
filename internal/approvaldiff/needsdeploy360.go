// needsdeploy360.go —— issue #360 close-on-merge 过早关闭的分型闸（merge≠deploy）。
//
// 现象（2026-12-08 实证）：#348（rt_run_records title 列 mariadb）与 #349（多仓维护）均被
// loop 以 close-on-merge 关闭，但生产 cored 二进制未更新（部署由外部执行），症状线上依旧
// → 两 issue 又被 reopen。同日多起，关闭/重开洗牌消耗 judge 拍与信任。
//
// 根因（§9j 反模式 6「无终判旁路」变体：终判判据用错了事实源）：close 判据=「merge 进
// main」——但 merge 只证明代码就绪，不证明产线运行。对常驻进程（cored/console），merge
// 后必须有部署事实才能关。
//
// 分型口径（issue 修法方向 1/2）：
//   - 纯仓内产物（文档/测试/无运行时语义）→ merge 即可关（#259 现状保留）；
//   - 运行时行为类修复（commit 触碰 internal/workflow|cmd/cored|web/src）→ 合并后不立即
//     关：标 needs-deploy（issue-label）+ 回评待办指引，保持 open 转 deploy 待办；产线换装
//     实证（GhDeployEvent 锚定该 merge commit——dedup=gh-deploy:<kind>[:<commit>]，runs
//     投影读面）落地后下一批走原关闭路，自动回评+关闭，不再 reopen。
//
// 证据与降级（R-ENG-15 静默失败禁令同族）：
//   - 触碰面判定用本机检出 git show --name-only（ResolveRepoDir 单点解析；查不了=checked
//     =false，不冒充结论——按既有行为关闭不翻转）；
//   - deploy 证据查 runs 投影（零外呼）；runs 缺席=无证据=needs-deploy 挂起（诚实挂起
//     不误关——deploy 由外部执行时 watch 桥/换装点发 GhDeployEvent 即解除）。
package approvaldiff

import (
	"context"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// runtimeFaceDirs 运行时行为面目录（#360 分型判据——触碰任一前缀的改动=产线换装才生效）。
var runtimeFaceDirs = []string{"internal/workflow", "cmd/cored", "cmd/console", "web/src"}

// ghDeployEvent360Type deploy 事实事件类型（scheme 事件表注册词形——未注册=触发面永不命中）。
const ghDeployEvent360Type = "GhDeployEvent"

// ghDeployDedupPrefix360 deploy 事件 dedup 词形前缀（dedup=gh-deploy:<kind>[:<commit>]；
// 发词方与读词方同文件同源——词形漂移即测试红）。
const ghDeployDedupPrefix360 = "gh-deploy:"

// needsDeployLabel needs-deploy 标签词形（issue 修法方向 2：合并后不立即关，标 needs-deploy
// 转 deploy 待办——console/查询面可按标签检索待部署清单）。
const needsDeployLabel = "needs-deploy"

// runtimeDeployKinds360 deploy 事件的合法类型词形（常驻进程族——随产线换装才生效的面）。
var runtimeDeployKinds360 = []string{"cored", "console"}

// ghDeployKind360 deploy 类型词形在册判定（词形外=不冒充部署事实）。
func ghDeployKind360(k string) bool {
	for _, w := range runtimeDeployKinds360 {
		if k == w {
			return true
		}
	}
	return false
}

// ghDeployDedupKey360 deploy 事件 dedup 键（kind 必在；commit 缺席=旧词形）。
func ghDeployDedupKey360(kind, commit string) string {
	if strings.TrimSpace(commit) == "" {
		return ghDeployDedupPrefix360 + kind
	}
	return ghDeployDedupPrefix360 + kind + ":" + strings.TrimSpace(commit)
}

// runtimeFaceFile 改动文件是否触碰运行时行为面（前缀词形——目录级匹配）。
func runtimeFaceFile(path string) bool {
	for _, d := range runtimeFaceDirs {
		if strings.HasPrefix(path, d+"/") {
			return true
		}
	}
	return false
}

// NeedsDeployByFiles 改动文件集分型判据（导出面——runs 投影 files 词形与 commit 现查同口径）。
func NeedsDeployByFiles(files []string) bool {
	for _, f := range files {
		if runtimeFaceFile(strings.TrimSpace(f)) {
			return true
		}
	}
	return false
}

// commitTouchesRuntimeFaces 判定 merge commit 是否触碰运行时行为面（#360 分型——
// 本机检出 git show --name-only，ResolveRepoDir 单点解析仓→检出目录）。
// touched=true 触碰；checked=false 本机无法判定（无检出/git 错/超时）——调用方不得据此
// 降级（维持既有行为面：按纯仓内产物关闭），也不得冒充「已判定不触碰」。
func commitTouchesRuntimeFaces(ctx context.Context, repo, sha string) (touched, checked bool) {
	sha = strings.TrimSpace(sha)
	if sha == "" {
		return false, false
	}
	dir, ok := ResolveRepoDir(repo)
	if !ok {
		return false, false
	}
	out, ok := gitBounded(ctx, dir, "show", "--name-only", "--pretty=format:", sha)
	if !ok {
		return false, false
	}
	for _, f := range strings.Split(string(out), "\n") {
		if runtimeFaceFile(strings.TrimSpace(f)) {
			return true, true
		}
	}
	return false, true
}

// CommitTouchesRuntimeFaces 判定面导出（cmd/cored repo-push 对账闸与 judge 侧同一判据
// 单点——双路径零分叉，词形漂移即测试红）。
func CommitTouchesRuntimeFaces(ctx context.Context, repo, sha string) (touched, checked bool) {
	return commitTouchesRuntimeFaces(ctx, repo, sha)
}

// ghDeployEvent360 runs 投影 deploy 事件词形解析：Type=GhDeployEvent 且
// dedup=gh-deploy:<kind>[:<commit>]。commit 缺席=旧词形（读侧以 Relations.Commits 兜底）。
// 返回 (kind, commit, ok)。
func ghDeployEvent360(c workflow.RunRecord) (kind, commit string, ok bool) {
	if c.Type != ghDeployEvent360Type || !strings.HasPrefix(c.DedupKey, ghDeployDedupPrefix360) {
		return "", "", false
	}
	segs := strings.Split(strings.TrimPrefix(c.DedupKey, ghDeployDedupPrefix360), ":")
	if len(segs) == 0 || !ghDeployKind360(segs[0]) {
		return "", "", false
	}
	if len(segs) >= 2 {
		commit = strings.TrimSpace(segs[1])
	}
	return segs[0], commit, true
}

// sameCommit360 commit 比对词形：一方（≥7 位）是另一方前缀即同 commit
// （merge 取证给短 sha、deploy 事件可带全 sha——词形无关）。
func sameCommit360(a, b string) bool {
	a, b = strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
	if len(a) < 7 || len(b) < 7 {
		return false
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	return strings.HasPrefix(b, a)
}

// DeployEvidenceFor runs 投影查产线换装实证（#360：deploy 事件锚定 merge commit——
// dedup 尾段 commit 与待证 commit 前缀匹配；dedup 旧词形（无 commit 尾段）时以
// Relations.Commits 兜底匹配）。返回 (ok, kind, commit)：ok=false=无实证（不冒充已部署）。
// runs 缺席=查不到=无证据（诚实挂起；deploy 面由外部执行时发 GhDeployEvent 即解除）。
func DeployEvidenceFor(runs ChildRunReader, sha string) (ok bool, kind, commit string) {
	if !runsReadable(runs) {
		return false, "", ""
	}
	for _, c := range runsBoundedOrEmpty(runs).Runs {
		k, dsha, isDeploy := ghDeployEvent360(c)
		if !isDeploy {
			continue
		}
		if dsha != "" {
			if sameCommit360(dsha, sha) {
				return true, k, dsha
			}
			continue
		}
		// 旧词形兜底：deploy run 登记的 commit 关联图里找待证 commit。
		for _, ref := range c.Relations.Commits {
			if sameCommit360(ref.SHA, sha) {
				return true, k, ref.SHA
			}
		}
	}
	return false, "", ""
}

// needsDeployHoldBody needs-deploy 挂起回评词形（#360 待办指引——幂等锚【needs-deploy】；
// 不含修复链回评标记词，不冒充 handled 证据）。
func needsDeployHoldBody(st *issueHandlingState) string {
	return "【needs-deploy】修复 commit=" + st.MergedCommit + " 已并入 origin/main，但触碰运行时行为面" +
		"（internal/workflow|cmd/cored|web/src）——merge≠deploy，产线未跑上新代码不关 issue" +
		"（#360 close-on-merge 分型）。待产线换装+重启实证（deploy 事件锚定该 commit，" +
		"/v1/version 与之对齐）后下一拍自动回评并关闭。"
}

// needsDeployDeferAnchors needs-deploy 词形计划项的挂起锚（#360——deferLedgerBump 消费，
// run 视图挂起因由行可见）。非 needs-deploy 词形=零行（词形外零翻转）。
func needsDeployDeferAnchors(reason string) string {
	if !strings.Contains(strings.ToLower(reason), "needs-deploy") {
		return ""
	}
	return "  anchors:\n    - 【needs-deploy】merge≠deploy——产线未跑上新代码，保持 open 转 deploy 待办（#360 close-on-merge 分型）\n"
}
