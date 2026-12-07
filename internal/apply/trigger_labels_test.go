// trigger_labels_test.go —— #336 待修 3：apply 通路结构化触发元数据 labels
// 校验、metadata.labels 写入与 apply_log 留痕回链单测。
package apply

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

func TestExtractAndMergeTriggerLabels(t *testing.T) {
	yamlDoc := []byte(`apiVersion: core/v1
kind: Agent
metadata:
  name: dev-1
  scope: global
  labels:
    core/trigger-run: "28886"
    core/trigger-issue: "Repository/global/core_system_workservice#336"
    core/trigger-kind: "rule-gap"
    core/lesson-repeat: "2"
spec:
  autoLevel: all
`)
	got, err := ExtractTriggerLabels(yamlDoc)
	if err != nil {
		t.Fatalf("ExtractTriggerLabels 失败: %v", err)
	}
	if got[LabelTriggerRun] != "28886" || got[LabelTriggerKind] != "rule-gap" || got[LabelLessonRepeat] != "2" {
		t.Fatalf("提取不匹配: %+v", got)
	}

	mdDoc := []byte("---\nname: rule-ctx\nscope: global\n---\n# 标题\n正文\n")
	merged, err := MergeTriggerLabelsIntoContent(mdDoc, map[string]string{
		LabelTriggerRun:   "28886",
		LabelTriggerEvent: "evt-336",
		LabelTriggerIssue: "Repository/global/core_system_workservice#336",
	})
	if err != nil {
		t.Fatalf("MergeTriggerLabelsIntoContent(MD) 失败: %v", err)
	}
	if !strings.Contains(string(merged), "# 标题\n正文") {
		t.Fatalf("MD 正文被破坏:\n%s", string(merged))
	}
	gotMD, err := ExtractTriggerLabels(merged)
	if err != nil {
		t.Fatalf("回读 MD 触发标签失败: %v", err)
	}
	if gotMD[LabelTriggerRun] != "28886" || gotMD[LabelTriggerEvent] != "evt-336" {
		t.Fatalf("回读 MD 触发标签不匹配: %+v", gotMD)
	}
}

func TestApplyTriggerLabelsPersistMetadataAndApplyLog(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()

	// 1. 通过 Options.TriggerLabels 写入：自动合并进对象 metadata.labels + apply_log 记结构化回链
	res, err := w.engine.Apply(ctx, &repository.Object{
		Kind: "Agent", Scope: "global", Name: "trig-agent",
		Content: agentYAML("trig-agent", ""),
	}, Options{
		FieldManager: "corectl:publish",
		TriggerLabels: map[string]string{
			LabelTriggerRun:   "28886",
			LabelTriggerEvent: "evt-336",
			LabelTriggerIssue: "Repository/global/core_system_workservice#336",
			LabelTriggerKind:  "rule-gap",
			LabelLessonRepeat: "2",
		},
	})
	if err != nil {
		t.Fatalf("Apply 携 TriggerLabels 失败: %v", err)
	}
	if res.TriggerLabels[LabelTriggerRun] != "28886" {
		t.Fatalf("回执未携带 TriggerLabels: %+v", res.TriggerLabels)
	}

	stored, err := w.repo.Get(ctx, "Agent", "global", "trig-agent")
	if err != nil {
		t.Fatalf("回读对象失败: %v", err)
	}
	gotMeta, err := ExtractTriggerLabels(stored.Content)
	if err != nil {
		t.Fatalf("回读落库 metadata.labels 失败: %v", err)
	}
	if gotMeta[LabelTriggerRun] != "28886" || gotMeta[LabelTriggerIssue] != "Repository/global/core_system_workservice#336" || gotMeta[LabelLessonRepeat] != "2" {
		t.Fatalf("对象 metadata.labels 未落全: %+v\ncontent:\n%s", gotMeta, string(stored.Content))
	}

	rows, err := w.ops.QueryApplies("Agent/global/trig-agent", 5)
	if err != nil || len(rows) == 0 {
		t.Fatalf("查询 apply_log 失败: rows=%d err=%v", len(rows), err)
	}
	wantSub := "core/trigger-run=28886;core/trigger-event=evt-336;core/trigger-issue=Repository/global/core_system_workservice#336;core/trigger-kind=rule-gap;core/lesson-repeat=2"
	if !strings.Contains(rows[0].ReasonRef, wantSub) {
		t.Fatalf("apply_log reason_ref 缺触发元数据三元组:\n got: %q\nwant contains: %q", rows[0].ReasonRef, wantSub)
	}

	// 2. 正文直接携带合法 labels（不传 Options.TriggerLabels）同样记入 apply_log
	contentWithLabels := []byte(`apiVersion: core/v1
kind: Agent
metadata:
  name: content-trig
  scope: global
  labels:
    core/trigger-run: "28890"
    core/trigger-issue: "Repository/global/core_system_workservice#336"
spec:
  autoLevel: all
`)
	if _, err := w.engine.Apply(ctx, &repository.Object{
		Kind: "Agent", Scope: "global", Name: "content-trig",
		Content: contentWithLabels,
	}, Options{FieldManager: "agent:judge", ReasonRef: "judge:rule-gap"}); err != nil {
		t.Fatalf("正文携带合法触发标签 Apply 失败: %v", err)
	}
	rows2, err := w.ops.QueryApplies("Agent/global/content-trig", 5)
	if err != nil || len(rows2) == 0 {
		t.Fatalf("查询 content-trig apply_log 失败: %v", err)
	}
	if !strings.Contains(rows2[0].ReasonRef, "judge:rule-gap|core/trigger-run=28890;core/trigger-issue=Repository/global/core_system_workservice#336") {
		t.Fatalf("apply_log reason_ref 未保留原前缀+附加触发元数据: %q", rows2[0].ReasonRef)
	}

	// 3. 非法词形拒绝（ErrTriggerLabelInvalid）
	badContent := []byte(`apiVersion: core/v1
kind: Agent
metadata:
  name: bad-trig
  scope: global
  labels:
    core/trigger-run: "not-digits"
spec:
  autoLevel: all
`)
	_, err = w.engine.Apply(ctx, &repository.Object{
		Kind: "Agent", Scope: "global", Name: "bad-trig",
		Content: badContent,
	}, Options{FieldManager: "agent:judge"})
	if !errors.Is(err, ErrTriggerLabelInvalid) {
		t.Fatalf("非法 core/trigger-run 应返回 ErrTriggerLabelInvalid，实得: %v", err)
	}
}
