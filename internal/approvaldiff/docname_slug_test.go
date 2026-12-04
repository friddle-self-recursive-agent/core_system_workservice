package approvaldiff

import (
	"regexp"
	"testing"
)

// nameSeg 与 internal/repository 的寻址闸门同形（`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`）。
// 2026-12-04 事故：计划项键是对象锚（DocumentDiff/global/landing-opt-32-…）时，
// 旧 slugKey 保留大写 → 文档名被闸门判死 → apply-doc 整批落稿失败。
var repoNameSeg = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)

func TestSlugKeyAlwaysAddressable(t *testing.T) {
	cases := []string{
		"DocumentDiff/global/landing-opt-32-approval-preview-effect",
		"opt-26-EMPTY_field noise",
		"--Boundary--",
		"../escape",
		"中文关键字",
		"",
	}
	for _, in := range cases {
		got := slugKey(in)
		if !repoNameSeg.MatchString(got) {
			t.Fatalf("slugKey(%q)=%q 不可寻址", in, got)
		}
		if len(got) > 40 {
			t.Fatalf("slugKey(%q) 超长 %d", in, len(got))
		}
	}
	if got := slugKey("DocumentDiff/global/landing-x"); got != "documentdiff-global-landing-x" {
		t.Fatalf("大小写折叠: %q", got)
	}
	// 文档名整体（node+anchor+item）也必须可寻址。
	anchor := anchorSlug("DocumentDiff/global/landing-opt-32-approval-preview-effect", 23970)
	full := "inneragent-doc-apply-" + anchor + "-" + slugKey("DocumentDiff/global/landing-opt-32-approval-preview-effect")
	if !repoNameSeg.MatchString(full) {
		t.Fatalf("整名不可寻址: %q", full)
	}
}
