package workflow

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// BridgeReceipt returns only the matched root's public result, never the raw
// provider response, worker logs, nested runs or the user's request.
type BridgeReceipt struct {
	Run                      int64
	EventID, Status, Summary string
}

func (r *RunLog) BridgeReceipt(involved, kind, name, key, event string, run int64) (BridgeReceipt, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var result BridgeReceipt
	for i := len(r.ring) - 1; i >= 0; i-- {
		v := &r.ring[i]
		if v.ParentRun != 0 || v.ReplayOf != 0 || v.Type != kind || v.Workflow != name || v.Involved != involved || v.DedupKey != key || v.EventID == "" || event != "" && event != v.EventID || run > 0 && v.Run != run {
			continue
		}
		if result.Run != 0 {
			return BridgeReceipt{}, false
		}
		result = BridgeReceipt{Run: v.Run, EventID: v.EventID, Status: v.visibleStatus()}
		for j := len(v.NodeArtifacts) - 1; j >= 0; j-- {
			a := v.NodeArtifacts[j]
			if kind == schemelib.EventTypeBugReport && a.Kind == schemelib.ArtifactKindNodeResult && a.Role == "result" {
				var id struct {
					Issue  int64
					Reused bool
				}
				if json.Unmarshal([]byte(a.Summary), &id) == nil && id.Issue > 0 {
					verb := "已创建"
					if id.Reused {
						verb = "已关联已有"
					}
					result.Summary = fmt.Sprintf("%s Issue #%d", verb, id.Issue)
					break
				}
			}
			if a.Kind == schemelib.ArtifactKindAgentReport && a.Role == "report" && a.Summary != "" {
				result.Summary = a.Summary
				break
			}
		}
		if result.Status == schemelib.RunStatusFailed || result.Status == schemelib.RunStatusError {
			result.Summary = blockedReason(result.Summary)
			if n := len(v.History); n > 0 {
				last := v.History[n-1]
				if last.On == "agentcli-error" {
					result.Summary = "Agent 执行器启动或运行失败，请在 cored 检查执行器配置。"
					if last.Note == "ConnectorOps Agent 执行器未启用" {
						result.Summary = last.Note
					}
				}
			}
			if n := len(v.NodeVerdicts); n > 0 {
				result.Summary = v.NodeVerdicts[n-1].Note
			}
		} else if result.Status == schemelib.RunStatusConverged || result.Status == schemelib.RunStatusDone || result.Status == schemelib.RunStatusSuccess || result.Status == schemelib.RunStatusOk {
			for _, a := range v.NodeArtifacts {
				if a.Kind == schemelib.ArtifactKindNodeResult && a.Role == "result" && a.Node == "source" {
					if revisions := revisionSummary(a.Summary); revisions != "" {
						result.Summary = revisions
					}
				}
			}
		}
	}
	return result, result.Run > 0
}

func blockedReason(report string) string {
	s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(report), "```json"))
	raw, _, _ := strings.Cut(s, "```")
	var v struct{ Status, Reason string }
	if json.Unmarshal([]byte(strings.TrimSpace(raw)), &v) != nil || (v.Status != "blocked" && v.Status != "failed") {
		return ""
	}
	return strings.TrimSpace(v.Reason)
}

var revisionHash = regexp.MustCompile("^[a-f0-9]{40}$")

func revisionSummary(raw string) string {
	var v struct {
		Verified                 bool
		Kind, Repository, Branch string
		Evidence                 []struct{ Commit, Title, Date string }
	}
	if json.Unmarshal([]byte(raw), &v) != nil || !v.Verified || v.Kind != "recent-commits" || v.Repository == "" || v.Branch == "" || len(v.Evidence) == 0 || len(v.Evidence) > 10 {
		return ""
	}
	lines := []string{fmt.Sprintf("%s · %s · 最近 %d 条提交", v.Repository, v.Branch, len(v.Evidence))}
	for _, r := range v.Evidence {
		if !revisionHash.MatchString(r.Commit) || r.Date == "" || strings.ContainsAny(r.Title+r.Date, "\n\r") {
			return ""
		}
		lines = append(lines, fmt.Sprintf("%s   %s\n%s", r.Date, r.Commit[:8], r.Title))
	}
	return strings.Join(lines, "\n\n")
}
