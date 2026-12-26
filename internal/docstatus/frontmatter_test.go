package docstatus

import (
	"slices"
	"testing"
)

func TestParseFrontmatterAndSidecarPrecedence(t *testing.T) {
	fm := ParseFrontmatter([]byte("---\nsystem: app\ndocType: ReferenceDoc\nmetadata:\n  docScope: devops\nenvironment: dev, test\n---\n# Body\n"))
	if fm.DocType != "ReferenceDoc" || fm.DocScope != "devops" || !slices.Equal(fm.Environments, []string{"dev", "test"}) {
		t.Fatalf("parsed frontmatter: %+v", fm)
	}
	root := ParseFrontmatter([]byte("---\ndocType: Desc\ndocumentScope: Devops\nenvironments: [Dev, prod]\n---\n"))
	if root.DocType != "Desc" || root.DocScope != "devops" || !slices.Equal(root.Environments, []string{"dev", "prod"}) {
		t.Fatalf("root frontmatter: %+v", root)
	}
	if MergeScope("general", "devops") != "general" || MergeScope("", "devops") != "devops" {
		t.Fatal("sidecar docScope must win over frontmatter")
	}
	if got := MergeEnvironments([]string{"test"}, []string{"dev"}); !slices.Equal(got, []string{"test"}) {
		t.Fatalf("sidecar environments must win: %v", got)
	}
	if got := MergeEnvironments(nil, []string{"Dev"}); !slices.Equal(got, []string{"dev"}) {
		t.Fatalf("frontmatter environments fallback: %v", got)
	}
}
