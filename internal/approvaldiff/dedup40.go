// dedup40.go —— issue #40 judge 防重扇出（2026-11-29 批次3+文档差距波）：
// batch-judge briefing 的 issue 清单带「处理状态」标记，已处理项默认 defer，杜绝同一 issue
// 被多批重复修复（168 批修完 #22-#25、182 批又扇出重修的活体教训）。
//
// 状态判据（两条独立，命中任一=handled）：
//
//	① 回评记录：issue comments 含「已下发自动修复链」标记词 → 已有修复链处理记录；
//	  但若其后又有 reopened 事件（人重开=修没修对/重修诉求）→ 状态清零（re-fix 资格恢复，
//	  对应「重开即重修」——judge 状态标记按重开时间清零）。
//	② 在途扇出：runs 投影存在 dedup 锚 fanout:<parent>:<n> 且 run 未收敛（未落
//	  converged/failed 终态）→ 该 issue 已有在途修复链，不重复扇出。
//
// 执行面（双层）：
//   - 呈现层：状态注入 judge briefing（issue 行补 status 字段 + 系统词明示「默认 defer，
//     除非明确 re-fix 理由」）；
//   - 防越轨层：judge 对 handled 项判 fix 且理由无 re-fix 词形时，机械收敛回 defer
//     （理由固化防重依据——判决可审计，不依赖 LLM 自觉）。
//
// 用户明示（2026-11-29）：issue 不自动关闭——#40 的「修完自动关」（auto-close）部分
// **明确不实现**，回评说明即可；本文件只落防重半边。
package approvaldiff

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// fixCommentMarker 修复链回评标记词——与 I/examples/workflows/gh-issue-trigger.yaml 的
// issue-feedback 节点 body（「gh-issue-trigger 自动修复链已处理该 issue…」）同源；
// 改回评模板需同源改此处，否则 handled 判据静默失灵。兼容早期「已下发自动修复链」词形。
const fixCommentMarker = "自动修复链已处理"

var fixCommentMarkers = []string{fixCommentMarker, "已下发自动修复链"}

// ghAPIBase GitHub REST 基址（包内可注入——单测用 httptest 桩替换；生产恒 api.github.com，
// 不在测试里外呼 GitHub）。
var ghAPIBase = "https://api.github.com"

// reFixWords judge 明确 re-fix 理由的词形（理由含任一=承认重修正当，不机械收敛）。
var reFixWords = []string{"re-fix", "refix", "重开", "reopened", "重修", "修错", "修没修对", "未修对", "新评论"}

// inFlightStatuses 在途 run 状态词（终态 converged/failed/done//archived 之外的都算在途——
// triggered/running/suspended 均拦重复扇出）。
func inFlightStatus(status string) bool {
	switch status {
	case "converged", "failed", "done", "", "archived", "canceled":
		return false
	}
	return true
}

// issueKeys issue 批键提取（briefing JSON 行的 key 字段——状态判定的对齐锚）。
func issueKeys(issues []byte) []string {
	var rows []struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(issues, &rows); err != nil {
		return nil
	}
	keys := make([]string, 0, len(rows))
	for _, r := range rows {
		if r.Key != "" {
			keys = append(keys, r.Key)
		}
	}
	return keys
}

// issueHandlingState 单个 issue 的处理状态（briefing 注入与防越轨收敛共用词形）。
type issueHandlingState struct {
	Key          string   `json:"key"`                      // issue 号
	Handled      bool     `json:"handled"`                  // 命中任一判据=已处理/在途
	FixCommentAt string   `json:"fixCommentAt,omitempty"`   // 最近修复链回评时间（RFC3339，可空）
	Reopened     bool     `json:"reopened,omitempty"`       // 回评后被人重开=状态清零（re-fix 资格恢复）
	InFlight     []string `json:"inFlightFanout,omitempty"` // 在途扇出 run 锚（fanout:<parent>:<n>）
	Status       string   `json:"status"`                   // handled|handled-reopened|open（briefing 词面）
}

// suggest 默认动作词（handled 且未重开=defer；其余=由 judge 正常判定）。
func (s *issueHandlingState) suggest() string {
	if s.Handled && !s.Reopened {
		return "defer"
	}
	return ""
}

// handlingStatuses 批量判定 issue 处理状态：在途扇出查 runs 投影（零外呼），回评记录查
// GitHub REST（ghIssueFixState——缺 token/网络失败=查不到=不标记，诚实降级不误拦）。
func (r *Runner) handlingStatuses(ctx context.Context, run workflow.RunRecord, keys []string) map[string]*issueHandlingState {
	out := make(map[string]*issueHandlingState, len(keys))
	repo := involvedRepo(run.Involved)
	// ② 在途扇出：runs 投影 dedup 锚扫描（Runs 缺席或装配层注入 typed-nil 读面=查不到=不标记）。
	inFlight := map[string][]string{}
	if runsReadable(r.Runs) {
		for _, c := range r.Runs.State().Runs {
			if !strings.HasPrefix(c.DedupKey, "fanout:") {
				continue
			}
			if !inFlightStatus(c.Status) {
				continue
			}
			n := c.DedupKey[strings.LastIndexByte(c.DedupKey, ':')+1:]
			inFlight[n] = append(inFlight[n], c.DedupKey)
		}
	}
	for _, k := range keys {
		st := &issueHandlingState{Key: k}
		if anchors := inFlight[k]; len(anchors) > 0 {
			st.Handled = true
			st.InFlight = anchors
		}
		// ① 回评记录（REST；Generator/Repo 缺席或网络失败=skip——不把查不到当已处理）。
		// r.G 缺席（单测纯投影桩/装配未注入）时只走在途扇出判据，不冒充 REST 已查。
		if repo != "" && r.G != nil {
			lastFix, reopenedAfter, ok := r.G.ghIssueFixState(ctx, repo, k)
			if ok && !lastFix.IsZero() {
				st.Handled = true
				st.FixCommentAt = lastFix.UTC().Format(time.RFC3339)
				st.Reopened = reopenedAfter // 重开在回评之后=状态清零
			} else if ok && reopenedAfter && !st.Handled {
				// 无回评但重开过：正常进批（重开即重修），不标记。
			}
		}
		if st.Handled {
			if st.Reopened {
				st.Status = "handled-reopened"
			} else {
				st.Status = "handled"
			}
		} else {
			st.Status = "open"
		}
		out[k] = st
	}
	return out
}

// runsReadable 读面可用性判定：nil 接口与「接口装着 typed-nil 指针」（装配层漏注入的
// *RunLog）都视为缺席——State() 会直接解引用，漏判即 panic。反射只查指针 Kind，
// 不触碰实现细节，任何 ChildRunReader 实现同口径。
func runsReadable(runs ChildRunReader) bool {
	if runs == nil {
		return false
	}
	v := reflect.ValueOf(runs)
	return v.Kind() != reflect.Ptr || !v.IsNil()
}

// annotateIssueBatch briefing 状态注入：issue 行 JSON 补 handling 字段 + 尾部状态清单
// （judge 词面可读——LLM 不必从 raw JSON 自行提取）。
func annotateIssueBatch(issues []byte, states map[string]*issueHandlingState) []byte {
	var rows []map[string]any
	if err := json.Unmarshal(issues, &rows); err != nil || len(rows) == 0 {
		return issues // 批词形不可解析=原样透传（不冒充状态）
	}
	var lines []string
	for _, row := range rows {
		k, _ := row["key"].(string)
		st, ok := states[k]
		if !ok || st.Status == "open" {
			continue
		}
		row["handling"] = st.Status
		line := "- issue #" + k + "："
		if st.Reopened {
			line += "曾有修复链回评但 issue 已被重开（re-fix 资格恢复，可正常判定）"
		} else {
			line += "已有修复链处理记录/在途扇出 → 默认 defer"
			if len(st.InFlight) > 0 {
				line += "（在途：" + strings.Join(st.InFlight, ", ") + "）"
			}
			if st.FixCommentAt != "" {
				line += "（回评 " + st.FixCommentAt + "）"
			}
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return issues // 全 open：原样透传（不输出空清单——judge briefing 词形零扰动）
	}
	out, err := json.Marshal(rows)
	if err != nil {
		return issues
	}
	var b strings.Builder
	b.WriteString("\n处理状态清单（judge 防重扇出）：\n")
	for _, line := range lines {
		b.WriteString(line + "\n")
	}
	return append(out, []byte(b.String())...)
}

// guardHandledFixes 防越轨收敛：judge 对 handled（未重开）项判 fix 且理由无 re-fix 词形
// → 机械改 defer（理由固化防重依据）。返回改写数。
func guardHandledFixes(items []planItem, states map[string]*issueHandlingState) int {
	n := 0
	for i := range items {
		if items[i].Action != "fix" {
			continue
		}
		st, ok := states[items[i].Key]
		if !ok || !st.Handled || st.Reopened {
			continue
		}
		low := strings.ToLower(items[i].Reason)
		reFix := false
		for _, w := range reFixWords {
			if strings.Contains(low, w) || strings.Contains(items[i].Reason, w) {
				reFix = true
				break
			}
		}
		if reFix {
			continue // judge 明确给出 re-fix 理由——放行
		}
		items[i].Action = "defer"
		items[i].Reason = "judge 防重扇出：该 issue 已有修复链处理记录/在途扇出（#" + items[i].Key +
			"），默认 defer 不重复下发；judge 原判 fix 但未给出明确 re-fix 理由" +
			mergeReason(items[i].Reason)
		n++
	}
	return n
}

// mergeReason 保留 judge 原理由（空=省略）。
func mergeReason(reason string) string {
	if strings.TrimSpace(reason) == "" {
		return ""
	}
	return "（原理由：" + reason + "）"
}

// hasFixMarker 回评文本判据（多词形兼容：现行模板词 + 早期词形）。
func hasFixMarker(body string) bool {
	for _, m := range fixCommentMarkers {
		if strings.Contains(body, m) {
			return true
		}
	}
	return false
}

// ghIssueFixState GitHub REST 查单 issue 回评记录与重开事件：
// 返回 (最近修复链回评时间, 回评后是否被重开, ok)。ok=false=网络/凭证缺席（不标记）。
func (g *Generator) ghIssueFixState(ctx context.Context, repo, num string) (time.Time, bool, bool) {
	if repo == "" || num == "" {
		return time.Time{}, false, false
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
		if tok := strings.TrimSpace(os.Getenv("GH_TOKEN")); tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		return req
	}
	// 回评：取最近 50 条（标记词匹配 + 最近标记时间）。
	lastFix := time.Time{}
	if req := mk(fmt.Sprintf(ghAPIBase+"/repos/%s/issues/%s/comments?per_page=50", repo, num)); req != nil {
		if resp, err := client.Do(req); err == nil {
			if resp.StatusCode == http.StatusOK {
				var cs []struct {
					Body      string    `json:"body"`
					CreatedAt time.Time `json:"created_at"`
				}
				if json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&cs) == nil {
					for _, c := range cs {
						if c.CreatedAt.After(lastFix) && hasFixMarker(c.Body) {
							lastFix = c.CreatedAt
						}
					}
				}
			}
			_ = resp.Body.Close()
		}
	}
	if lastFix.IsZero() {
		return time.Time{}, false, true // 无修复链回评：ok（未标记），重开事件无需再看
	}
	// 重开事件：任一 reopened 晚于最近修复链回评=状态清零。
	reopenedAfter := false
	if req := mk(fmt.Sprintf(ghAPIBase+"/repos/%s/issues/%s/events?per_page=50", repo, num)); req != nil {
		if resp, err := client.Do(req); err == nil {
			if resp.StatusCode == http.StatusOK {
				var evs []struct {
					Event     string    `json:"event"`
					CreatedAt time.Time `json:"created_at"`
				}
				if json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&evs) == nil {
					for _, e := range evs {
						if e.Event == "reopened" && e.CreatedAt.After(lastFix) {
							reopenedAfter = true
							break
						}
					}
				}
			}
			_ = resp.Body.Close()
		}
	}
	return lastFix, reopenedAfter, true
}
