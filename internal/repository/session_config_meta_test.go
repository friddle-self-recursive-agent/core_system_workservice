package repository

import "testing"

// ParseSidecarMeta 侧车只读投影（2026-11-28 metadatainfo 展示批）三形态+缺席诚实。
func TestParseSidecarMeta(t *testing.T) {
	content := `# 元数据侧车（R-DOC-6）：正文以同名 .md 为准；导出/GitHub 镜像保留
tags:
  - {tag: console, tag_type: surface}
  - {tag: style, tag_type: domain}
  - domain:ux
  - bare
importance: 93
`
	tags, imp, ok := ParseSidecarMeta(content)
	if !ok {
		t.Fatal("有侧车内容应 ok")
	}
	if imp != 93 {
		t.Fatalf("importance=93, got %d", imp)
	}
	if len(tags) != 4 {
		t.Fatalf("4 tags, got %d: %+v", len(tags), tags)
	}
	if tags[0].Tag != "console" || tags[0].TagType != "surface" {
		t.Fatalf("map 形态解析错: %+v", tags[0])
	}
	if tags[2].Tag != "ux" || tags[2].TagType != "domain" {
		t.Fatalf("domain:b 前缀形态解析错: %+v", tags[2])
	}
	if tags[3].Tag != "bare" || tags[3].TagType != "" {
		t.Fatalf("bare 形态解析错: %+v", tags[3])
	}
	if _, _, ok := ParseSidecarMeta("# 只有注释\n"); ok {
		t.Fatal("两缺应 ok=false")
	}
	if _, _, ok := ParseSidecarMeta(""); ok {
		t.Fatal("空侧车应 ok=false")
	}
	if _, imp, ok := ParseSidecarMeta("importance: 77\n"); !ok || imp != 77 {
		t.Fatalf("仅 importance 应 ok 且 77: %v %d", ok, imp)
	}
}

func TestSidecarMetadataScores(t *testing.T) {
	m, ok := ReadSidecarMetadata(`tags:
  - {tag: release, tag_type: stage, relevance: 0}
  - tag: bug
    tagType: topic
    relevance: 65
  - kind:Task
tagRelevance: {kind:Task: 83}
importance: 0
`)
	if !ok || len(m.Tags) != 3 || m.Importance == nil || *m.Importance != 0 {
		t.Fatal(m)
	}
	if m.Tags[0].TagType != "stage" || m.Tags[0].Relevance == nil || *m.Tags[0].Relevance != 0 || m.Tags[1].TagType != "topic" || *m.Tags[1].Relevance != 65 || m.Tags[2].Relevance != nil || m.TagRelevance["kind:Task"] != 83 {
		t.Fatal(m)
	}
	nested, ok := ReadSidecarMetadata("metadata: {tags: {topic: [a, b], kind: Goal}}")
	if !ok || nested.Importance != nil || len(nested.Tags) != 3 || nested.Tags[0].Tag != "Goal" || nested.Tags[2].TagType != "topic" {
		t.Fatal(nested)
	}
}
