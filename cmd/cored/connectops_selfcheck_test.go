// connectops_selfcheck_test.go —— #228 启动自检验收：connectops=off 且 workflow 声明含
// 交付类节点（issue-comment/issue-close/repo-push/release-publish）→ Escalate 可见事件；
// 执行面已挂接 / 无交付声明 = 零事件（不制造噪声）。
package main

import (
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

const connectOpsSelfCheckScheme = `
apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: "core/scheme.yaml", spec: {version: "!string"}}
  eventTypes:
    - {type: Escalate, source: core, defaultLevel: error, dedup: "<agent>", route: root-agent}
`

const connectOpsSelfCheckWorkflow = `apiVersion: core/v1
kind: Workflow
metadata: {name: gh-issue-trigger, scope: global}
spec:
  phases:
    - {name: repo-push,      phase: Releasing, unit: connectops, connector: connectops-gh, op: repo-push}
    - {name: issue-feedback, phase: Feedback,  unit: connectops, connector: connectops-gh, op: issue-comment}
    - {name: verify,         phase: Verifying, unit: connectops, connector: connectops-code-audit, op: audit}
  transitions:
    - {from: Releasing, on: advance, to: Feedback}
`

func selfCheckRepo(content string) *fakeRepo {
	return &fakeRepo{objs: []*repository.Object{
		{Kind: "Workflow", Scope: "global", Name: "gh-issue-trigger", Content: []byte(content)},
	}}
}

func selfCheckScheme(t *testing.T) *scheme.Scheme {
	t.Helper()
	sch, err := scheme.Load([]byte(connectOpsSelfCheckScheme))
	if err != nil {
		t.Fatal(err)
	}
	return sch
}

// TestConnectOpsStartupCheckEscalatesDeliveryDecl connectops=off + 交付节点声明 → Escalate
// error（level 可拉起 root agent；dedup 键稳定且列出声明节点）。
func TestConnectOpsStartupCheckEscalatesDeliveryDecl(t *testing.T) {
	t.Setenv("CORE_SYSTEM_CONNECTOPS_RUN", "")
	bus := eventbus.NewBus(nil)
	ch, cancel := bus.Subscribe("Escalate")
	defer cancel()

	connectOpsStartupCheck(selfCheckRepo(connectOpsSelfCheckWorkflow), bus, selfCheckScheme(t), nil)

	select {
	case evt := <-ch:
		if evt.Type != "Escalate" || evt.Level != "error" || evt.Source != eventpub.SourceSystem {
			t.Fatalf("自检事件类型/级别/来源错：%+v", evt)
		}
		if !strings.Contains(evt.DedupKey, "connectops-off-delivery-decl:") ||
			!strings.Contains(evt.DedupKey, "issue-comment") ||
			!strings.Contains(evt.DedupKey, "repo-push") {
			t.Fatalf("自检事件 dedup 键应稳定列出交付节点，得 %q", evt.DedupKey)
		}
		if !strings.Contains(evt.Involved, "gh-issue-trigger") {
			t.Fatalf("自检事件 involved 应锚 workflow，得 %q", evt.Involved)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("connectops=off 且声明交付节点必须发 Escalate（缺口不静默）")
	}
}

// TestConnectOpsStartupCheckSilentWhenOn 执行面已挂接 = 零事件（自检不制造噪声）。
func TestConnectOpsStartupCheckSilentWhenOn(t *testing.T) {
	t.Setenv("CORE_SYSTEM_CONNECTOPS_RUN", "on")
	bus := eventbus.NewBus(nil)
	ch, cancel := bus.Subscribe("Escalate")
	defer cancel()

	connectOpsStartupCheck(selfCheckRepo(connectOpsSelfCheckWorkflow), bus, selfCheckScheme(t), nil)

	select {
	case evt := <-ch:
		t.Fatalf("connectops=on 不应发自检 Escalate，得 %+v", evt)
	case <-time.After(100 * time.Millisecond):
	}
}

// TestConnectOpsStartupCheckSilentWithoutDeliveryDecl 无交付节点声明 = 零事件（零翻转）。
func TestConnectOpsStartupCheckSilentWithoutDeliveryDecl(t *testing.T) {
	t.Setenv("CORE_SYSTEM_CONNECTOPS_RUN", "")
	bus := eventbus.NewBus(nil)
	ch, cancel := bus.Subscribe("Escalate")
	defer cancel()

	noDelivery := strings.ReplaceAll(connectOpsSelfCheckWorkflow, "op: repo-push", "op: issue-list")
	noDelivery = strings.ReplaceAll(noDelivery, "op: issue-comment", "op: issue-get")
	connectOpsStartupCheck(selfCheckRepo(noDelivery), bus, selfCheckScheme(t), nil)

	select {
	case evt := <-ch:
		t.Fatalf("无交付节点声明不应发自检 Escalate，得 %+v", evt)
	case <-time.After(100 * time.Millisecond):
	}
}

// TestWorkflowDeliveryNodesScansDecls 扫描判据：只收 unit=connectops ∧ 交付 op（audit 不入）。
func TestWorkflowDeliveryNodesScansDecls(t *testing.T) {
	hits := workflowDeliveryNodes(selfCheckRepo(connectOpsSelfCheckWorkflow))
	if len(hits) != 2 {
		t.Fatalf("应检出 2 个交付节点（repo-push/issue-comment），得 %+v", hits)
	}
	for _, h := range hits {
		if h.Op == "audit" {
			t.Fatalf("审计类 op 不应入交付集合：%+v", h)
		}
	}
}
