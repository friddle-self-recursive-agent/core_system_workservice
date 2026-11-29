// git_delete_test.go —— #17 git 后端 ObjectDeleter 缺口补齐：删除走同一串行写队列、
// 乐观锁校验、git commit 留痕，缺席/冲突/无主写入零静默降级。
package repository

import (
	"context"
	"errors"
	"testing"
)

var _ ObjectDeleter = (*GitRepo)(nil)

func TestGitDeleteLifecycle(t *testing.T) {
	r := newRepo(t)
	ctx := context.Background()
	obj := &Object{Kind: "Agent", Scope: "global", Name: "to-delete", Content: agentYAML("to-delete", ""), ResourceVersion: 0}
	rv, action, err := r.Write(ctx, obj, "console:test", "")
	if err != nil || action != "create" || rv != 1 {
		t.Fatalf("前置写入失败：rv=%d action=%s err=%v", rv, action, err)
	}
	before := r.commitCount(t)
	got, err := r.Delete("Agent", "global", "to-delete", rv, "console:delete", "issue-17")
	if err != nil || got != rv {
		t.Fatalf("删除应返回被删 rv=%d，得 %d err=%v", rv, got, err)
	}
	if _, err := r.Get(ctx, "Agent", "global", "to-delete"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("删除后 Get 应缺席：%v", err)
	}
	if after := r.commitCount(t); after <= before {
		t.Fatalf("删除应留 git commit：before=%d after=%d", before, after)
	}
	if _, err := r.Delete("Agent", "global", "to-delete", 0, "console:delete", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("重复删除应显式缺席：%v", err)
	}
}

func TestGitDeleteGuards(t *testing.T) {
	r := newRepo(t)
	ctx := context.Background()
	if _, err := r.Delete("Agent", "global", "x", 0, "", ""); !errors.Is(err, ErrNoFieldManager) {
		t.Fatalf("无 fieldManager 删除应拒绝：%v", err)
	}
	if _, err := r.Delete("NoSuchKind", "global", "x", 0, "console:delete", ""); !errors.Is(err, ErrNotRegistered) {
		t.Fatalf("未注册 kind 删除应拒绝：%v", err)
	}
	obj := &Object{Kind: "Agent", Scope: "global", Name: "guarded", Content: agentYAML("guarded", "")}
	if _, _, err := r.Write(ctx, obj, "console:test", ""); err != nil {
		t.Fatalf("前置写入失败：%v", err)
	}
	if _, err := r.Delete("Agent", "global", "guarded", 99, "console:delete", ""); err == nil {
		t.Fatal("错误 expectRV 应乐观锁冲突")
	} else {
		var ce *ConflictError
		if !errors.As(err, &ce) || ce.Current != 1 {
			t.Fatalf("冲突应带现值 r1：%v", err)
		}
	}
	if _, err := r.Get(ctx, "Agent", "global", "guarded"); err != nil {
		t.Fatalf("冲突不得误删现值：%v", err)
	}
	// 不带 expectRV（0=不设防）删除在册对象照走。
	if _, err := r.Delete("Agent", "global", "guarded", 0, "console:delete", ""); err != nil {
		t.Fatalf("不设防删除应成功：%v", err)
	}
}
