// designfirst_test.go —— design 先行流程闸（issue #277 三批②）判据测试：
// ① 闸缺席（DesignDocs nil）/非目标 kind/程序化写（Subject nil）=零翻转放行；
// ② Workflow 无 designRef → DesignFirstError（锚 concepts/workflow.md）；
// ③ spec.designRef 指向在册文档 → 放行；指向不在册文档 → 拒绝；
// ④ DesignAck=true 确认重放 → 缺席也放行（tunable designAck 同词形）。
package apply

import (
	"errors"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
)

type fakeLister struct{ files []docrepo.File }

func (f fakeLister) List() ([]docrepo.File, error) { return f.files, nil }

var designFirstFixture = fakeLister{files: []docrepo.File{
	{Repo: "core_design", Path: "concepts/workflow.md", Sha: "a"},
	{Repo: "core_design", Path: "concepts/scheme.md", Sha: "b"},
}}

var httpSubject = &permission.Subject{User: "friddle", Roles: []string{"role/global/admin"}}

func wfBody(designRef string) []byte {
	dr := ""
	if designRef != "" {
		dr = "  designRef: \"" + designRef + "\"\n"
	}
	return []byte("apiVersion: core/v1\nkind: Workflow\nmetadata: {name: wf, scope: global}\nspec:\n" + dr)
}

func TestDesignFirstGateOffWhenListerNil(t *testing.T) {
	if err := designFirstCheck("Workflow", wfBody(""), nil, false, httpSubject); err != nil {
		t.Fatalf("闸缺席应零翻转放行, got %v", err)
	}
}

func TestDesignFirstGateSkipsOtherKindsAndProgrammatic(t *testing.T) {
	if err := designFirstCheck("Task", []byte("spec: {}"), designFirstFixture, false, httpSubject); err != nil {
		t.Fatalf("非目标 kind 应放行, got %v", err)
	}
	if err := designFirstCheck("Workflow", wfBody(""), designFirstFixture, false, nil); err != nil {
		t.Fatalf("程序化写（Subject nil）应豁免, got %v", err)
	}
}

func TestDesignFirstWorkflowMissingRefRejected(t *testing.T) {
	err := designFirstCheck("Workflow", wfBody(""), designFirstFixture, false, httpSubject)
	var dfe *DesignFirstError
	if !errors.As(err, &dfe) {
		t.Fatalf("缺席 designRef 应 DesignFirstError, got %v", err)
	}
	if dfe.Repo != "core_design" || dfe.Path != "concepts/workflow.md" {
		t.Fatalf("锚词形不符: %s/%s", dfe.Repo, dfe.Path)
	}
	if err = designFirstCheck("Scheme", []byte("spec: {}"), designFirstFixture, false, httpSubject); !errors.As(err, &dfe) {
		t.Fatalf("Scheme 同闸应拒绝, got %v", err)
	}
}

func TestDesignFirstValidRefPasses(t *testing.T) {
	cases := []string{
		"core_design/concepts/workflow.md#9c.1-gh-issue-trigger",
		"concepts/workflow.md", // 裸路径=core_design 缺省
	}
	for _, ref := range cases {
		if err := designFirstCheck("Workflow", wfBody(ref), designFirstFixture, false, httpSubject); err != nil {
			t.Fatalf("在册 designRef %q 应放行, got %v", ref, err)
		}
	}
}

func TestDesignFirstAbsentTargetRejected(t *testing.T) {
	err := designFirstCheck("Workflow", wfBody("core_design/concepts/absent.md"), designFirstFixture, false, httpSubject)
	var dfe *DesignFirstError
	if !errors.As(err, &dfe) {
		t.Fatalf("指向不在册文档应拒绝, got %v", err)
	}
	if dfe.Path != "concepts/absent.md" || dfe.Repo != "core_design" {
		t.Fatalf("解析词形不符: %s/%s", dfe.Repo, dfe.Path)
	}
}

func TestDesignFirstAckReplayPasses(t *testing.T) {
	if err := designFirstCheck("Workflow", wfBody(""), designFirstFixture, true, httpSubject); err != nil {
		t.Fatalf("designAck=true 确认重放应放行, got %v", err)
	}
}
