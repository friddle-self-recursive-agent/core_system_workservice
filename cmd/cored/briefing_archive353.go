// briefing_archive353.go —— #353 P1：briefing/预制上下文全文侧车落稿（判据：产物应能
// 还原流程——「决策基于什么输入」必须可审计）。
//
// 会话当时看到什么（briefing 实体、contextPack 装配包全文、job 作业声明）此前零留档，
// 只能翻宿主日志碰运气。本件在 service 派发时把「会话输入面」全文无损包装为 SessionLog
// 对象落 docs DB（不摘要不加工——与 #276 raw session 落稿同款纪律）：
//   - 对象名 run<N>-<node>-briefing（同 run 同节点幂等锚，重派覆写留最新词形）；
//   - spec.briefing/spec.contextPack/spec.job 三段全文 + spec.contextPackNote（装配摘要）；
//   - RecordRawSession 登记 RawSessionRef（Role=briefing 侧车）→ run 页节点卡可展开；
//   - 失败闸路径（issue 不可读/作业缺席）先落稿再终止——被拦截会话的「本来会看到什么」
//     也留痕，复盘闸判定有据。
//
// 落稿失败只 stderr 注记不阻断派发（旁路留痕面——主链零翻转）。
package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"gopkg.in/yaml.v3"
)

// briefingDocName briefing 侧车对象名（同 run 同节点幂等锚——重派覆写留最新词形）。
func briefingDocName(runN int64, node string) string {
	return "run" + fmt.Sprint(runN) + "-" + slugNodeFor353(node) + "-briefing"
}

// slugNodeFor353 节点名 slug 化（与 sessionRawDocName 同词形规则——非 [a-z0-9-] 折 '-'）。
func slugNodeFor353(node string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(node)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		slug = "node"
	}
	return slug
}

// archiveBriefing 把派发会话的输入面（briefing/contextPack/job）全文落 SessionLog 侧车。
// repo/runs 缺席=零动作（旁路面不阻断派发）；返回 docName（落稿成功）或空串（缺席/失败）。
func archiveBriefing(repo repository.Repository, runs *workflow.RunLog, run workflow.RunRecord,
	node string, phase string, brief, cp map[string]any, job string, note string) string {
	if repo == nil || runs == nil || run.Run <= 0 {
		return ""
	}
	if len(brief) == 0 && len(cp) == 0 && strings.TrimSpace(job) == "" {
		return "" // 三面全空=无输入面可落（不落空壳冒充已留档）
	}
	docName := briefingDocName(run.Run, node)
	capturedAt := time.Now().UTC().Format(time.RFC3339Nano)
	cpPrompt := ""
	if cp != nil {
		if p, ok := cp["prompt"].(string); ok {
			cpPrompt = p
		}
	}
	doc := struct {
		APIVersion string `yaml:"apiVersion"`
		Kind       string `yaml:"kind"`
		Metadata   struct {
			Name   string            `yaml:"name"`
			Scope  string            `yaml:"scope"`
			Labels map[string]string `yaml:"labels"`
		} `yaml:"metadata"`
		Spec struct {
			Run             int64           `yaml:"run"`
			Workflow        string          `yaml:"workflow"`
			Node            string          `yaml:"node"`
			Phase           string          `yaml:"phase"`
			Status          string          `yaml:"status"`
			CapturedAt      string          `yaml:"capturedAt"`
			Format          string          `yaml:"format"`
			Note            string          `yaml:"note,omitempty"`
			Briefing        map[string]any  `yaml:"briefing,omitempty"`
			ContextPack     map[string]any  `yaml:"contextPack,omitempty"`
			ContextPackText string          `yaml:"contextPackText,omitempty"`
			Job             string          `yaml:"job,omitempty"`
			Involved        string          `yaml:"involved,omitempty"`
		} `yaml:"spec"`
	}{APIVersion: "core/v1", Kind: "SessionLog"}
	doc.Metadata.Name = docName
	doc.Metadata.Scope = "global"
	doc.Metadata.Labels = map[string]string{
		"core/origin": "workflow-engine",
		"run":         fmt.Sprint(run.Run),
		"role":        "briefing",
	}
	doc.Spec.Run = run.Run
	doc.Spec.Workflow = run.Workflow
	doc.Spec.Node = node
	doc.Spec.Phase = phase
	doc.Spec.Status = "briefing" // 派发输入面词形（非会话实录——只读留痕）
	doc.Spec.CapturedAt = capturedAt
	doc.Spec.Format = "raw"
	doc.Spec.Note = note
	doc.Spec.Briefing = brief
	doc.Spec.ContextPack = cp
	doc.Spec.ContextPackText = cpPrompt // #353：装配包注入正文全文（prompt 段——agent 直接读到的字面量）
	doc.Spec.Job = strings.TrimSpace(job)
	doc.Spec.Involved = run.Involved
	content, err := yaml.Marshal(&doc)
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	obj := &repository.Object{
		Kind:    "SessionLog",
		Scope:   "global",
		Name:    docName,
		Content: content,
	}
	if old, gerr := repo.Get(ctx, "SessionLog", "global", docName); gerr == nil && old != nil {
		obj.ResourceVersion = old.ResourceVersion // 同 run 同节点重入带旧 RV 覆写（最新词形胜出）
	}
	if _, _, err := repo.Write(ctx, obj, "workflow-engine", fmt.Sprintf("briefing:run:%d:%s", run.Run, node)); err != nil {
		return ""
	}
	// RawSessionRef 登记（role=briefing 侧车）→ run 页节点卡 artifacts 可展开。
	cpCacheKey := ""
	if cp != nil {
		if k, ok := cp["cacheKey"].(string); ok {
			cpCacheKey = k
		}
	}
	sum := "briefing keys=" + strings.Join(mapKeysSorted(brief), ",")
	if cpCacheKey != "" {
		sum += " cacheKey=" + cpCacheKey
	}
	if strings.TrimSpace(job) != "" {
		sum += " job在案"
	}
	runs.RecordRawSession(run.Run, workflow.RawSessionRef{
		Node: node, Phase: phase,
		DocKind: "SessionLog", DocScope: "global", DocName: docName,
		Bytes:      len(content),
		CapturedAt: capturedAt,
	})
	if art, ok := any(runs).(interface {
		RecordArtifact(runID int64, art workflow.NodeArtifact) bool
	}); ok {
		art.RecordArtifact(run.Run, workflow.NodeArtifact{
			Node: node, Phase: phase, Kind: "SessionLog", Scope: "global",
			Name: docName, Role: "briefing", Summary: sum, At: capturedAt,
		})
	}
	return docName
}

// mapKeysSorted map 键名排序（summary 词形确定性）。
func mapKeysSorted(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// briefingNote353 落稿注记词形（#353 溯源——谁在什么闸前落的输入面留档）。
func briefingNote353(gate string) string {
	if strings.TrimSpace(gate) == "" {
		return "service 派发输入面全文留档（#353：briefing/contextPack/job——会话决策基于什么输入可审计）"
	}
	return "service 派发输入面全文留档（#353；派发被闸拦截——拦截因由见 run 轨迹，本文档=被拦截会话本会看到的输入）: " + strings.TrimSpace(gate)
}
