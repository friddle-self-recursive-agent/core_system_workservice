package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// matchingRuns enforces the turn's Run grants. A chat task's report also
// belongs to its originating conversation, not to the worker's CLI session.
func chatResultVisible(ctx context.Context, r workflow.RunRecord) bool {
	if !strings.HasPrefix(r.Involved, sessionchat.ChatTaskSessionScopePrefix) {
		return true
	}
	id := sessionchat.ChatOrigin(ctx)
	return id != "" && r.Involved == sessionchat.ChatTaskInvolved(id)
}

type chatReport struct {
	Node            string `json:"node"`
	Source          string `json:"source"`
	Text            string `json:"text"`
	SourceTruncated bool   `json:"sourceTruncated"`
}

// Only a visible agent reply or a named node's evidence is a report.
// In particular service-session.response may contain the entire transcript.
func archivedChatReport(r workflow.RunRecord, node string) (chatReport, error) {
	var latest *workflow.NodeArtifact
	for i, a := range slices.Backward(r.NodeArtifacts) {
		if (node == "" || a.Node == node) && (a.Kind == schemelib.ArtifactKindAgentReport || node != "" && a.Kind == schemelib.ArtifactKindNodeResult) {
			latest = &r.NodeArtifacts[i]
			break
		}
	}
	for _, s := range slices.Backward(r.LLMSnapshots) {
		if node != "" && s.Node != node || s.Kind != "connector-agent" && s.Kind != "service-session" && s.AgentReply == "" {
			continue
		}
		if latest != nil {
			start, _ := time.Parse(time.RFC3339Nano, latest.Attempt)
			at, _ := time.Parse(time.RFC3339Nano, s.At)
			if at.Before(start) {
				break
			}
		}
		if s.AgentReply != "" {
			return chatReport{s.Node, "agentReply", s.AgentReply, s.AgentReplyTrunc || s.FinishReason == "length"}, nil
		}
		if s.Kind == "connector-agent" && s.Response != "" && s.ResponseAbsent == "" {
			return chatReport{s.Node, "response", s.Response, s.ResponseTrunc || s.FinishReason == "length"}, nil
		}
		// The newest attempt has no reply. Do not substitute an older success.
		return chatReport{}, fmt.Errorf("最近一次 Agent 调用没有可读正文")
	}
	if latest != nil {
		if latest.Kind == schemelib.ArtifactKindNodeResult {
			var result struct {
				Evidence          json.RawMessage
				EvidenceTruncated bool
			}
			if json.Unmarshal([]byte(latest.Summary), &result) == nil && len(result.Evidence) > 0 && string(result.Evidence) != "null" {
				return chatReport{latest.Node, "nodeResult.evidence", string(result.Evidence), result.EvidenceTruncated}, nil
			}
		} else if latest.Role == "report" && latest.Summary != "" {
			// A historical summary has no reliable completeness marker.
			return chatReport{latest.Node, "agentReport.summary", latest.Summary, true}, nil
		}
	}
	return chatReport{}, fmt.Errorf("没有匹配的归档正文，请核对节点名或用 logs 查看摘要")
}

// Plain links to source lines or pull requests belong in a report. Reject
// embedded credentials and signed query strings before any pagination.
var chatReportSensitive = regexp.MustCompile(chatCredentialPattern + `|https?://[^/\s?#]*@|https?://[^\s?#]*\?`)

func chatRunResult(r workflow.RunRecord, args map[string]any) (string, error) {
	report, err := archivedChatReport(r, stringOf(args["node"]))
	if err != nil {
		return "", err
	}
	// Apply credential checks to the whole value before splitting it into pages.
	report.Text = workflow.RedactSecrets(report.Text)
	if chatReportSensitive.MatchString(report.Text) {
		return "", fmt.Errorf("结果中包含可能的凭据或敏感链接，不能通过聊天工具返回")
	}
	text := []rune(report.Text)
	var offset int
	if v, ok := args["offset"]; ok {
		n, ok := v.(float64)
		if !ok || n < 0 || n >= float64(len(text)) || n != math.Trunc(n) {
			return "", fmt.Errorf("offset 应为正文内的非负整数")
		}
		offset = int(n)
	}
	// Measure the encoded JSON including escapes. A cut inside a string would
	// corrupt the page and lose the cursor at the chat tool boundary.
	end := min(len(text), offset+sessionchat.ChatReportPageClip)
	for end > offset {
		report.Text = string(text[offset:end])
		page := struct {
			chatReport
			Run        int64 `json:"run"`
			Offset     int   `json:"offset"`
			NextOffset int   `json:"nextOffset,omitempty"`
			Total      int   `json:"total"`
			Complete   bool  `json:"complete"`
		}{chatReport: report, Run: r.Run, Offset: offset, Total: len(text), Complete: end == len(text) && !report.SourceTruncated}
		if end < len(text) {
			page.NextOffset = end
		}
		b, err := json.Marshal(page)
		if err != nil {
			return "", fmt.Errorf("结果编码失败")
		}
		if utf8.RuneCount(b) <= sessionchat.ChatReportPageClip {
			return string(b), nil
		}
		end = offset + (end-offset)/2
	}
	return "", fmt.Errorf("正文为空或无法分页")
}
