package apiserver

import (
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

// TestSidecarSeedParses #176 环节 3：缺省侧车内容与 ParseSidecarMeta/Bump/Merge 同源
// （tags 派生自路径段、importance 缺省 50——生成即入 tag 数据源，存量全断课题收口）。
func TestSidecarSeedParses(t *testing.T) {
	seed := sidecarSeedOf("concepts/cli.md")
	tags, imp, ok := repository.ParseSidecarMeta(seed)
	if !ok {
		t.Fatalf("#176 生成的缺省侧车应可解析: %q", seed)
	}
	if imp != 50 {
		t.Fatalf("#176 缺省 importance 应 50，得 %d", imp)
	}
	if len(tags) < 2 {
		t.Fatalf("#176 路径段派生 tags 应≥2（concepts+cli）: %+v", tags)
	}
	for _, tg := range tags {
		if tg.TagType != "domain" {
			t.Fatalf("#176 派生 tags 应 domain 词形: %+v", tg)
		}
	}
	if _, delta, ok2 := repository.BumpSidecarImportance(seed, 5); !ok2 || delta != 5 {
		t.Fatalf("#176 生成侧车应可增量演化（Bump）: ok=%v delta=%d", ok2, delta)
	}
	if _, added := repository.MergeSidecarTags(seed, []string{"extra"}); len(added) != 1 {
		t.Fatalf("#176 生成侧车应可增量演化（Merge）: %+v", added)
	}
	if !strings.Contains(seed, "domain:cli") || !strings.Contains(seed, "domain:concepts") {
		t.Fatalf("#176 派生 tags 应含路径两段: %q", seed)
	}
}
