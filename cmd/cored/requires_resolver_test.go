package main

import (
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

func connectorDoc(name, repo, ops string) *repository.Object {
	return &repository.Object{Kind: "ConnectorOps", Scope: "global", Name: name, Content: []byte(
		"apiVersion: core/v1\nkind: ConnectorOps\nmetadata: {name: " + name + ", scope: global}\n" +
			"spec:\n  workservice: chrome-driverless\n  repo: " + repo + "\n  ops: " + ops + "\n")}
}

func TestConnectOpsRequireResolver(t *testing.T) {
	repo := &fakeRepo{objs: []*repository.Object{
		connectorDoc("chrome-driverless-ops", "github.com/friddle/chrome-driverless", "[screenshot, probe]"),
	}}
	resolve := connectOpsRequireResolver(repo)

	if ok, detail := resolve("github.friddle/chrome-driverless", "screenshot"); !ok {
		t.Fatalf("在册+op 覆盖应满足: %s", detail)
	}
	if ok, detail := resolve("https://github.com/friddle/chrome-driverless", ""); !ok {
		t.Fatalf("op 空=整个连接器在册即可: %s", detail)
	}
	if ok, detail := resolve("github.com/friddle/chrome-driverless", "navigate"); ok || !strings.Contains(detail, "navigate") {
		t.Fatalf("op 缺应拒绝并指明，got ok=%v detail=%s", ok, detail)
	}
	if ok, detail := resolve("github.com/friddle/chrome-missing", "screenshot"); ok || !strings.Contains(detail, "未在册") {
		t.Fatalf("未在册应拒绝，got ok=%v detail=%s", ok, detail)
	}
}

func TestConnectOpsRequireResolverSourceRepoAndDirectName(t *testing.T) {
	repo := &fakeRepo{objs: []*repository.Object{
		{Kind: "ConnectorOps", Scope: "global", Name: "gh", Content: []byte(
			"apiVersion: core/v1\nkind: ConnectorOps\nmetadata: {name: gh, scope: global}\n" +
				"spec:\n  workservice: gh\n  source: {repo: github.com/friddle-self-recursive-agent/connectops-gh}\n  ops: [issue-list]\n")},
	}}
	resolve := connectOpsRequireResolver(repo)
	if ok, detail := resolve("github.com/friddle-self-recursive-agent/connectops-gh", "issue-list"); !ok {
		t.Fatalf("source.repo 匹配失败: %s", detail)
	}
	// 对象名直连（非 repo 形态）也认。
	if ok, detail := resolve("gh", "issue-list"); !ok {
		t.Fatalf("对象名直连匹配失败: %s", detail)
	}
}

func TestConnectOpsRequireResolverFrontmatter(t *testing.T) {
	repo := &fakeRepo{objs: []*repository.Object{
		{Kind: "ConnectorOps", Scope: "global", Name: "chrome-driverless-ops", Content: []byte(
			"---\napiVersion: core/v1\nkind: ConnectorOps\nmetadata: {name: chrome-driverless-ops, scope: global}\n" +
				"spec:\n  repo: github.com/friddle/chrome-driverless\n  ops: [screenshot]\n---\n# body\n")},
	}}
	if ok, detail := connectOpsRequireResolver(repo)("github.com/friddle/chrome-driverless", "screenshot"); !ok {
		t.Fatalf("frontmatter 形态解析失败: %s", detail)
	}
}

func TestConnectOpsRequireResolverNilRepo(t *testing.T) {
	if ok, detail := connectOpsRequireResolver(nil)("github.com/a/b", ""); ok || !strings.Contains(detail, "文档库不可达") {
		t.Fatalf("repo 缺席应 fail-closed，got ok=%v detail=%s", ok, detail)
	}
}
