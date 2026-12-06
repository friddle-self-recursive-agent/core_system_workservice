// applydoc_idempotent_test.go —— apply-doc 落稿幂等回归（2026-12-04 run 25482 事故）：
//   - 现场同一 DocumentDiff（rv=1）已落库，inner doc-apply 再盲 create → 乐观锁 409
//     （repository.ErrAlreadyExists）→ inner 失败 → sub:plan-item run 卡 Planning
//     （inner-retry 循环）。既有「跳过落稿」判重只挡 Get 命中路径，Get 兜底缺席/并发
//     竞速窗口漏网；
//   - writeApplyDoc 单点：先读后写；Write 撞 ErrAlreadyExists 也收敛到同一跳过语义
//     （defer/fix 两路径共用），无盲 create；
//   - runApplyDoc defer 项全链：文档已在库（rv=1）→ 重放不报错、不重写。
package approvaldiff

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// applyDocStubRepo 写入可编程桩：getErr 控制 Get 行为，obj 在册=Write 撞 ErrAlreadyExists。
type applyDocStubRepo struct {
	obj    *repository.Object // Get 命中对象（nil=缺席）
	getErr error              // 非 nil 则 Get 返回该错（兜底缺席模拟）
	writes int
}

func (f *applyDocStubRepo) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.obj != nil && f.obj.Kind == kind && f.obj.Scope == scope && f.obj.Name == name {
		return f.obj, nil
	}
	return nil, repository.ErrNotFound
}
func (f *applyDocStubRepo) List(context.Context, string, string) ([]*repository.Object, error) {
	return nil, nil
}
func (f *applyDocStubRepo) Write(_ context.Context, _ *repository.Object, _, _ string) (int64, string, error) {
	f.writes++
	if f.obj != nil {
		return 0, "", repository.ErrAlreadyExists // 库里已有 → 乐观锁 409（现场词形）
	}
	return 1, "create", nil
}
func (f *applyDocStubRepo) Watch(context.Context) (<-chan string, error) { return nil, nil }
func (f *applyDocStubRepo) Close() error                                 { return nil }

func applyDocTestRunner(repo repository.Repository) *Runner {
	return &Runner{G: &Generator{Repo: repo, Logf: func(string, ...any) {}}, Repo: repo}
}

func TestApplyDocIdempotentSkipOnExists(t *testing.T) {
	repo := &applyDocStubRepo{obj: &repository.Object{Kind: "DocumentDiff", Scope: "global",
		Name: "inneragent-doc-apply-repository-global-core-system-workservice-263-263", ResourceVersion: 1}}
	r := applyDocTestRunner(repo)
	run := workflow.RunRecord{Run: 25482, Involved: "Repository/global/core-system-workservice"}
	item := &planItem{Key: "263", Action: "fix", Title: "修复", Reason: "值得修"}
	docName := "inneragent-doc-apply-repository-global-core-system-workservice-263-263"
	if err := r.writeApplyDoc(context.Background(), run, item, docName, "content", "apply-doc:25482"); err != nil {
		t.Fatalf("对象在册应幂等跳过，得 err=%v", err)
	}
	if repo.writes != 0 {
		t.Fatalf("在册对象不应触发 Write，得 %d 次", repo.writes)
	}
}

// 现场词形：Get 兜底缺席（非 NotFound 错误也放行到 Write）→ Write 撞 ErrAlreadyExists
// → 必须收敛为跳过+成功语义，不再 409 冒泡。
func TestApplyDocIdempotentRaceAlreadyExists(t *testing.T) {
	for _, gerr := range []error{nil, repository.ErrNotFound, errors.New("读兜底抖动")} {
		repo := &applyDocStubRepo{getErr: gerr, obj: &repository.Object{ResourceVersion: 1}}
		r := applyDocTestRunner(repo)
		run := workflow.RunRecord{Run: 25482, Involved: "Repository/global/core-system-workservice"}
		item := &planItem{Key: "263", Action: "fix", Title: "修复", Reason: "值得修"}
		if err := r.writeApplyDoc(context.Background(), run, item,
			"inneragent-doc-apply-repository-global-core-system-workservice-263-263", "content", "reason"); err != nil {
			t.Fatalf("getErr=%v：ErrAlreadyExists 应按幂等跳过收敛，得 err=%v", gerr, err)
		}
		if repo.writes != 1 {
			t.Fatalf("getErr=%v：应走到 Write 一次，得 %d 次", gerr, repo.writes)
		}
	}
}

// 真实写失败（非 exists）不得被吞——缺口可见。
func TestApplyDocRealWriteErrorStillFails(t *testing.T) {
	tr := &errWriteRepo{applyDocStubRepo: &applyDocStubRepo{getErr: repository.ErrNotFound}}
	r := applyDocTestRunner(tr)
	run := workflow.RunRecord{Run: 1}
	item := &planItem{Key: "1", Action: "fix"}
	if err := r.writeApplyDoc(context.Background(), run, item, "doc-x", "c", "r"); err == nil {
		t.Fatalf("真实写失败应冒泡")
	}
}

type errWriteRepo struct{ *applyDocStubRepo }

func (e *errWriteRepo) Write(context.Context, *repository.Object, string, string) (int64, string, error) {
	return 0, "", fmt.Errorf("落库抖动")
}

// defer 项全链重放：文档已在库（rv=1）→ runApplyDoc 不报错不重写（inner 可续行）。
func TestApplyDocDeferReplayExistingDoc(t *testing.T) {
	repo := &applyDocStubRepo{obj: &repository.Object{Kind: "DocumentDiff", Scope: "global",
		Name: "inneragent-doc-apply-repository-global-core-system-workservice-263", ResourceVersion: 1}}
	memo := workflow.NewRunMemo()
	memo.Set(25482, "planItem", map[string]any{"key": "263", "action": "defer", "title": "修复", "reason": "已收敛"})
	r := &Runner{G: &Generator{Repo: repo, Logf: func(string, ...any) {}}, Memo: memo, Repo: repo}
	run := workflow.RunRecord{Run: 25482, Involved: "Repository/global/core-system-workservice"}
	node := workflow.NodeView{Name: "doc-apply", Op: "apply-doc"}
	out, err := r.runApplyDoc(run, node)
	if err != nil {
		t.Fatalf("重放已落库 defer 稿应幂等成功，得 err=%v", err)
	}
	if out != "defer" {
		t.Fatalf("defer 项 decision 应为 defer，得 %q", out)
	}
	// #275：在册判定稿不重写；唯一允许的 Write=专用 defer 账的 run 留痕（账按 run 去重，
	// 重放第二次起零写——见 deferledger275_test.go TestDeferReplayLedgerIdempotent）。
	if repo.writes > 1 {
		t.Fatalf("在册对象不应重写，判定稿+账至多 1 次写，得 %d 次 Write", repo.writes)
	}
}
