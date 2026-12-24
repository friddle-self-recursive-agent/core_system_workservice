// extfix323.go —— 外部修复声明识别 + 验收分支 + 无草稿收敛静默告警（workservice #323）。
//
// 现象（2026-12-07 生产实证 run 28285–28294）：#320/#321/#322 已由人工修复+部署+实证
// （关闭评论带 commit=10c4db8/d4cd270 形态），循环判「门闸无待批稿——无草稿=无风险」后
// 静默收敛：不回帖、不关闭、不验收——已修复 issue 永久挂 open，「无草稿」理由对用户不可见。
//
// 三面修复：
//  1. 外部修复识别分支：issue 正文/评论命中「commit hash 形态 + 已 push/已部署/人工验收
//     关闭形态」=外部修复声明 → 不直接写稿，走验证分支；
//  2. 验证分支：VerifyCommit（装配层注入——面向声明 commit 的检出态跑既有 verify gate）
//     绿=回帖证据并关闭 issue（收口语义与 #259 同源）；不绿=回帖差距说明，转正常修复稿
//     路径（issue 保持 open，judge 可正常判 fix）；验证面缺席=checked=false，
//     issue 留给正常判定（缺口日志可见）；
//  3. 无草稿收敛静默告警：judge 计划里的 defer（无草稿收敛）项逐 issue 回帖收敛原因（判定内容/
//     为何无草稿/下一步）；bug 类 issue 的 defer 必须带不改码证据形态，无证据=机械转修复稿
//     （无草稿不得吞 bug——比失败更危险的静默不作为，R-ENG-15 静默失败禁令同族）。
package approvaldiff

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// extFixCommitRe 外部修复声明的 commit 形态（commit=<sha> 与独立 7–40 位十六进制词均收
// ——关闭评论两种形态都出现过；过短（<7）与过长的纯数字/日期形态不收，防误报）。
var extFixCommitRe = regexp.MustCompile(`(?:commit[=:\s]*|sha[=:\s]*|提交\s*)([0-9a-f]{7,40})`)

// extFixHexRe 纯十六进制形态（裸 token 校验）。
var extFixHexRe = regexp.MustCompile(`^[0-9a-f]+$`)

// extFixDeclareWords 外部修复声明形态（commit 形态与声明形态同正文命中才成立——
// 单有 hash 无声明词≠已修复声明）。
var extFixDeclareWords = []string{
	"已 push", "已push", "已推送", "已部署", "已合并", "已落地", "人工验收", "验收关闭",
	"已修复", "已修",
}

// extFixEvidenceWords bug 类 issue 无草稿收敛必须携带的不改码证据形态（#323 静默告警口径）。
var extFixEvidenceWords = []string{
	"证据", "复现", "无法复现", "预期行为", "设计如此", "非缺陷", "not a bug", "wontfix",
	"已实证", "已验证", "不涉及代码", "无需改码", "配置", "文档", "误报", "重复", "过期",
}

// Match whole words. "Unresolved" followed by a hexadecimal incident
// fingerprint is not a declaration, nor is the verifier's own failure reply.
var positiveFix = regexp.MustCompile(`(?i)\b(fixed|deployed|merged|closed via|resolved)\b`)
var negativeFix = regexp.MustCompile(`(?i)\b(not|never|isn't|wasn't|hasn't been)\s+(yet\s+)?(fixed|deployed|merged|closed via|resolved)\b`)

// externalFixDeclaration 扫描正文/评论文本：commit 形态 + 声明形态同命中 → 返回声明的
// commit sha。多 commit 形态取第一个（声明的修复提交）。
func externalFixDeclaration(body string) (string, bool) {
	low := strings.ToLower(body)
	if strings.HasPrefix(strings.TrimSpace(body), "【外部修复验收") {
		return "", false
	}
	declared := positiveFix.MatchString(negativeFix.ReplaceAllString(body, ""))
	for _, w := range extFixDeclareWords {
		if strings.Contains(low, strings.ToLower(w)) {
			declared = true
			break
		}
	}
	if !declared {
		return "", false
	}
	m := extFixCommitRe.FindStringSubmatch(body)
	if len(m) != 2 {
		sha, _ := extFixBareSha(body) // 裸 7–40 位十六进制形态（fixed in <sha> 等形态）
		return sha, sha != ""
	}
	return m[1], true
}

// extFixBareSha 裸 commit 形态：字段级纯 7–40 位十六进制 token（无 commit= 前缀——
// 「fixed in 10c4db8」形态；带非十六进制边缘字符的字段不收，防 hash 误报）。
func extFixBareSha(body string) (string, bool) {
	for _, f := range strings.FieldsFunc(body, func(r rune) bool {
		switch r {
		case ' ', '\n', '\t', '，', '。', '；', '：', '、', '（', '）', '(', ')', '[', ']', '「', '」', '"', '\'', '`', '*', '>', '<':
			return true
		}
		return false
	}) {
		f = strings.Trim(f, ".,;:!?")
		if n := len(f); n >= 7 && n <= 40 && extFixHexRe.MatchString(f) {
			return f, true
		}
	}
	return "", false
}

// ExternalFixDeclaration 识别面导出（cmd/cored 回归测试同源校验用——形态漂移即测试红）。
func ExternalFixDeclaration(body string) (string, bool) { return externalFixDeclaration(body) }

// hasExtFixEvidence bug 类 issue 的 defer 理由是否携带不改码证据形态（#323 静默告警）。
func hasExtFixEvidence(reason string) bool {
	low := strings.ToLower(reason)
	for _, w := range extFixEvidenceWords {
		if strings.Contains(low, strings.ToLower(w)) {
			return true
		}
	}
	return false
}

// isBugIssue bug 类 issue 判定（title/body 形态——bug( 前缀是本仓 issue 标题惯用形态，
// 顶层标签 bug 同收；元数据缺席（空 title/body）=保守按 bug 类处理——宁可转修复稿，
// 不静默吞 bug）。
func isBugIssue(title, body string) bool {
	text := strings.ToLower(title + "\n" + body)
	if strings.TrimSpace(title) == "" && strings.TrimSpace(body) == "" {
		return true
	}
	return strings.Contains(text, "bug")
}

// CommentIssueViaOps 经 connectops-gh issue-comment 回帖 issue（#323 收敛原因回帖面）。
// 连接器/op 缺席=显式错误。
func CommentIssueViaOps(ctx context.Context, repo, key, body string) error {
	c, ok := ghOpsConnector()
	if !ok {
		return fmt.Errorf("connectops-gh 未注册（issue-comment 数据面缺席）")
	}
	if !ghOpsHave(c, "issue-comment") {
		return fmt.Errorf("connectops-gh 未声明 issue-comment op")
	}
	// #342：ghParams.number 声明是 int——key（issue 号）先归一，字符串直传必然
	// params 不可解析（judge 验收差距回帖实证）。归一失败=显式缺口错误，不猜测不编造。
	numN, err := ghOpsNumber(key)
	if err != nil {
		return fmt.Errorf("connectops-gh/issue-comment #%s: %w", key, err)
	}
	if _, err := c.Invoke(ctx, "issue-comment", ghOpsParams(repo, map[string]any{
		"number": numN, "body": body,
	})); err != nil {
		return fmt.Errorf("connectops-gh/issue-comment #%s: %w", key, err)
	}
	return nil
}

// ghIssueExternalFix 拉 issue 正文+评论扫描外部修复声明（GitHub REST——与 ghIssueFixState
// 同一数据面与降级口径：网络/凭证缺席=ok=false，不标记）。返回 (sha, ok)。
func (g *Generator) ghIssueExternalFix(ctx context.Context, repo, num string) (string, bool) {
	if repo == "" || num == "" {
		return "", false
	}
	if !strings.Contains(repo, "/") {
		if owner := g.ghOwner(ctx); owner != "" {
			repo = owner + "/" + repo
		}
	}
	client := &http.Client{Timeout: 10 * time.Second}
	mk := func(url string) *http.Request {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil
		}
		// #329 GH 凭据面统一经 secretRef → secrets-db（env 仅降级后备）；声明 ref 解析失败=显式缺口。
		tok, _, tokErr := g.ghToken()
		if tokErr != nil {
			g.trace("gh 凭据解析失败（外部修复扫描）: " + tokErr.Error())
			return nil
		}
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		return req
	}
	var bodies []string
	if req := mk(fmt.Sprintf(ghAPIBase+"/repos/%s/issues/%s", repo, num)); req != nil {
		if resp, err := client.Do(req); err == nil {
			if resp.StatusCode == http.StatusOK {
				var is struct {
					Title string `json:"title"`
					Body  string `json:"body"`
				}
				if json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&is) == nil {
					bodies = append(bodies, is.Title, is.Body)
				}
			}
			_ = resp.Body.Close()
		}
	}
	if req := mk(fmt.Sprintf(ghAPIBase+"/repos/%s/issues/%s/comments?per_page=50", repo, num)); req != nil {
		if resp, err := client.Do(req); err == nil {
			if resp.StatusCode == http.StatusOK {
				var cs []struct {
					Body string `json:"body"`
				}
				if json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&cs) == nil {
					for _, c := range cs {
						bodies = append(bodies, c.Body)
					}
				}
			}
			_ = resp.Body.Close()
		}
	}
	if len(bodies) == 0 {
		return "", false // 正文与评论都取不到=无法判定
	}
	for _, b := range bodies {
		if sha, ok := externalFixDeclaration(b); ok {
			return sha, true
		}
	}
	return "", true // 读到了但无声明
}

// extFixAcceptance 外部修复声明验收分支（#323 面 1+2——handlingStatuses 之后、briefing
// 注入之前逐 issue 执行）：
//   - 声明 + 验证绿：回帖证据 + 关闭 issue（收口语义与 #259 同源），状态 ext-fixed，
//     计划期与已合入项同路剔除（不建子 run）；
//   - 声明 + 验证不绿：回帖差距说明（转正常修复稿路径），状态 ext-fix-verify-failed，
//     issue 保持 open，judge briefing 明示可下发修复；
//   - 声明 + 验证面缺席（checked=false）：，零翻转（缺口日志可见）。
//   - 无声明：零翻转（正常判定路径不变）。
func (r *Runner) extFixAcceptance(ctx context.Context, repo string, states map[string]*issueHandlingState) {
	if r == nil || repo == "" || len(states) == 0 || ctx.Err() != nil {
		return
	}
	for _, st := range states {
		if ctx.Err() != nil {
			return // #231 同口径：预算到点即停，保留已验收部分
		}
		if st.Handled || st.Merged || st.Reopened {
			continue // 已处理/已合入/已重开——不走验收分支
		}
		lookup := r.DeclarationLookup
		if lookup == nil && r.G != nil {
			lookup = r.G.ghIssueExternalFix // 缺省数据面（REST——与 ghIssueFixState 同降级口径）
		}
		if lookup == nil {
			continue
		}
		sha, ok := lookup(ctx, repo, st.Key)
		if !ok {
			continue // 读不到=无法判定（诚实降级）
		}
		if sha == "" {
			continue // 读了但无声明——正常路径
		}
		if r.VerifyCommit == nil {
			if r.G != nil && r.G.Logf != nil {
				r.G.Logf("judge: issue #%s 命中外部修复声明（commit=%s）但验证面缺席（VerifyCommit 未装配）——，转正常判定", st.Key, sha)
			}
			continue
		}
		green, note, checked := r.VerifyCommit(ctx, repo, sha)
		if !checked {
			if r.G != nil && r.G.Logf != nil {
				r.G.Logf("judge: issue #%s 声明 commit=%s 无法实证（%s）——，转正常判定", st.Key, sha, note)
			}
			continue
		}
		if green {
			body := "【外部修复验收】issue 评论文命中外部修复声明（commit=" + sha + "），verify 实证绿：" +
				note + "——按收口语义关闭本 issue（#323 验收分支；如需重开请 reopen 并说明）。"
			if r.IssueComment != nil {
				if err := r.IssueComment(ctx, repo, st.Key, body); err != nil && r.G != nil && r.G.Logf != nil {
					r.G.Logf("judge: issue #%s 验收回帖失败（关闭照常，缺口留痕）: %v", st.Key, err)
				}
			}
			if r.IssueClose != nil {
				if err := r.IssueClose(ctx, repo, st.Key); err != nil {
					if r.G != nil && r.G.Logf != nil {
						r.G.Logf("judge: issue #%s 验收绿但关闭失败（留缺口下批重试）: %v", st.Key, err)
					}
				} else {
					st.Handled = true
					st.ExtFixed = true
					st.ExtCommit = sha
					st.Status = "ext-fixed"
					if r.G != nil && r.G.Logf != nil {
						r.G.Logf("judge: issue #%s 外部修复验收绿（commit=%s）→ 已回帖证据并关闭", st.Key, sha)
					}
					continue
				}
			}
			// 关闭面缺席/失败：不算验收完成——维持正常判定路径。
			continue
		}
		// 验证不绿：回帖差距说明，转正常修复稿路径（issue 保持 open）。
		st.ExtVerifyFailed = true
		st.ExtCommit = sha
		st.Status = "ext-fix-verify-failed"
		body := "【外部修复验收未过】issue 评论文命中外部修复声明（commit=" + sha + "），verify 实证不绿：" +
			note + "——回帖差距后转正常修复稿路径（issue 保持 open，修复链可正常下发；#323 验收分支）。"
		if r.IssueComment != nil {
			if err := r.IssueComment(ctx, repo, st.Key, body); err != nil && r.G != nil && r.G.Logf != nil {
				r.G.Logf("judge: issue #%s 验收差距回帖失败（缺口留痕）: %v", st.Key, err)
			}
		}
		if r.G != nil && r.G.Logf != nil {
			r.G.Logf("judge: issue #%s 声明 commit=%s 验证不绿（%s）→ 回帖差距，转修复稿路径", st.Key, sha, note)
		}
	}
}

// silentDeferIssueNumber 无草稿收敛原因回帖 issue 号归一（#343）：
// ghParams.number 声明是 int——defer 项 planItem.Key 曾以字符串直传装配点，连接器侧
// unmarshal 失败（实证：无草稿收敛原因回帖发不出，缺口留痕缺声）。#342 归一落在
// CommentIssueViaOps/CloseIssueViaOps/ghIssueGetViaOps 三个装配点，但本调用点在回帖
// 前未归一——此处补齐。复用 ghOpsNumber（含 #n 形态）；非法形态=显式缺口错误
// （沿用「不猜测不编造 issue 号」纪律，调用方跳过回帖并留显式缺口日志）。
func silentDeferIssueNumber(v any) (int, error) {
	n, err := ghOpsNumber(v)
	if err != nil {
		return 0, fmt.Errorf("无草稿收敛原因回帖 issue 号归一失败: %w", err)
	}
	return n, nil
}

// guardSilentDefer 无草稿收敛静默告警（#323 面 3——judge 计划定形后、入库前执行）：
//   - bug 类 defer 理由无不改码证据形态 → 机械转 fix（无草稿不得吞 bug）；
//   - 任意 defer 理由空 → 补缺省原因形态（不静默）。
//   - 回帖逐 defer 项收敛原因（判定内容/为何无草稿/下一步）到 issue（IssueComment 缺席=
//     缺口日志，不阻断计划入库）。返回机械转 fix 数。
func (r *Runner) guardSilentDefer(ctx context.Context, items []planItem, meta map[string]batchIssueMeta, repo string) int {
	if r == nil {
		return 0
	}
	converted := 0
	for i := range items {
		if items[i].Action != "defer" {
			continue
		}
		// #345 bind-friddle 项：待人工裁决或已驳回的项不得被 bug 静默告警转 fix，也不得每轮刷屏回帖。
		// 仅首次落草稿（bindCreated=true）时向原 issue 发一次带审批锚与可选方案的引导回帖。
		if items[i].BindFriddle {
			if items[i].bindCreated && r.IssueComment != nil && repo != "" {
				if numN, numErr := silentDeferIssueNumber(items[i].Key); numErr == nil {
					optsLine := ""
					if len(items[i].BindOptions) > 0 {
						optsLine = "；可选方案：" + strings.Join(items[i].BindOptions, " / ")
					}
					body := "【bind-friddle 人工裁决已入审批中心】裁决点：" + firstLine(items[i].BindTitle) +
						"；审批项：" + strings.TrimSpace(items[i].BindProposal) + optsLine +
						"；下一步：请在审批中心批准（选定方案后自动派发修复链）或驳回（自动回帖原因，不再 defer 空运行）（#345）。"
					if err := r.IssueComment(ctx, repo, strconv.Itoa(numN), body); err != nil && r.G != nil && r.G.Logf != nil {
						r.G.Logf("judge: issue #%s bind-friddle 引导回帖失败（缺口留痕）: %v", items[i].Key, err)
					}
				}
			}
			continue
		}
		m := meta[items[i].Key]
		bug := isBugIssue(m.Title, m.Body)
		reason := strings.TrimSpace(items[i].Reason)
		if bug && !hasExtFixEvidence(reason) {
			items[i].Action = "fix"
			items[i].Reason = "无草稿收敛静默告警（#323）：bug 类 issue 的 defer 必须携带不改码证据，" +
				"原理由不构成证据——机械转正常修复稿路径；原 defer 理由：" + mergeReason(reason)
			converted++
			continue
		}
		if reason == "" {
			items[i].Reason = "无草稿收敛（#323 静默告警）：judge 未给出理由——本次不下发修复，保持 open 等待进一步输入"
		}
		// 回帖收敛原因（判定内容/为何无草稿/下一步）；IssueComment 缺席=缺口日志。
		if r.IssueComment != nil && repo != "" {
			// #343：回帖前先归一 issue 号（ghParams.number 声明 int）。#342 的归一
			// 只在 CommentIssueViaOps/CloseIssueViaOps/ghIssueGetViaOps 三个装配点，
			// 本调用点仍以字符串 key 直传——连接器侧 unmarshal 失败、回帖发不出。
			// 非法形态=显式缺口：跳过回帖、留缺口日志，不猜测不编造 issue 号。
			numN, numErr := silentDeferIssueNumber(items[i].Key)
			if numErr != nil {
				if r.G != nil && r.G.Logf != nil {
					r.G.Logf("judge: issue #%s 无草稿收敛原因回帖跳过（issue 号非法——%v；显式缺口不猜测）", items[i].Key, numErr)
				}
				continue
			}
			next := "保持 open，等待外部输入或后续批次重新判定"
			if !bug && hasExtFixEvidence(items[i].Reason) || reason != "" && !bug {
				next = "保持 open（无需改码的判定理由已随本回帖留痕）"
			}
			body := "【无草稿收敛原因】判定内容：issue「" + firstLine(m.Title) + "」经批量研判本次不下发修复；" +
				"为何无草稿：" + strings.TrimSpace(items[i].Reason) + "；下一步：" + next + "（#323 无草稿收敛静默告警）。"
			if err := r.IssueComment(ctx, repo, strconv.Itoa(numN), body); err != nil {
				if r.G != nil && r.G.Logf != nil {
					r.G.Logf("judge: issue #%s 无草稿收敛原因回帖失败（缺口留痕）: %v", items[i].Key, err)
				}
			}
		} else if r.G != nil && r.G.Logf != nil {
			r.G.Logf("judge: issue #%s 无草稿收敛（回帖面缺席——%s）", items[i].Key, strings.TrimSpace(items[i].Reason))
		}
	}
	return converted
}

// RepoDir 本机检出目录查询（导出面——cmd/cored #323 验收分支与包内 gitLandState 同源）。
// ok=false=本机无该仓检出（诚实降级——调用方不得据此谎称结论）。
func RepoDir(repo string) (string, bool) { return repoDir(repo) }

// firstLine 标题首行（回帖词面收敛）。
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	if len(s) > 120 {
		// #544 rune 边界截断（字节中段切多字节=非法 UTF-8 进回帖词面）。
		end := 0
		size := 0
		for i, c := range s {
			w := utf8.RuneLen(c)
			if w < 0 {
				w = 3
			}
			if size+w > 120 {
				break
			}
			size += w
			end = i + len(string(c))
		}
		s = s[:end]
	}
	return s
}
