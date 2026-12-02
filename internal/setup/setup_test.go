package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// BuildSteps 三拍形状：每组件 pull/up/health，相位词取 default-task 词汇（Executing/Verifying）。
func TestBuildStepsPhases(t *testing.T) {
	steps := BuildSteps([]Component{{Name: "cored", Image: "img:1", Ports: []int{36711}}})
	if len(steps) != 3 {
		t.Fatalf("每组件三拍，实得 %d", len(steps))
	}
	if steps[0].ID != "cored/pull" || steps[1].ID != "cored/up" || steps[2].ID != "cored/health" {
		t.Fatalf("步骤 id 形状不符：%v %v %v", steps[0].ID, steps[1].ID, steps[2].ID)
	}
	if steps[0].Phase != "Executing" || steps[2].Phase != "Verifying" {
		t.Fatalf("相位词应取 default-task 词汇：%q %q", steps[0].Phase, steps[2].Phase)
	}
	for _, s := range steps {
		if s.MCP == nil || !s.MCP.Mock {
			t.Fatalf("步骤必须带 MCP 模拟调用记录（mock=true 诚实标注）：%+v", s)
		}
		if s.Status != "pending" {
			t.Fatalf("初始状态应为 pending：%q", s.Status)
		}
	}
}

// 首启状态：零值 State 必须报 needsSetup（页面据此自动落向导）。
func TestStateNeedsSetupWhenEmpty(t *testing.T) {
	s := New("", "", nil, nil)
	rec := httptest.NewRecorder()
	mux := http.NewServeMux()
	s.Register(mux)
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/setup/state", nil))
	var out struct {
		NeedsSetup bool `json:"needsSetup"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("回包不是 JSON：%v（%s）", err, rec.Body.String())
	}
	if !out.NeedsSetup {
		t.Fatalf("未初始化时必须 needsSetup=true：%s", rec.Body.String())
	}
}

// 秘密回显红线：即便 State 里存过 key，Snapshot 也必须清空。
func TestSnapshotNeverEchoesKey(t *testing.T) {
	s := New("", "", nil, nil)
	s.State.Initialized = true
	s.State.Provider = ProviderCfg{BaseURL: "https://x/v1", APIKey: "sk-secret-value", Model: "m"}
	st := s.Snapshot()
	if st.Provider.APIKey != "" {
		t.Fatalf("Snapshot 回显了 key：%q", st.Provider.APIKey)
	}
}

// parseJSONBlock 容忍代码围栏与前缀解释文字（模型常见回文形状）。
func TestParseJSONBlockTolerant(t *testing.T) {
	var out struct {
		Components []Component `json:"components"`
	}
	raw := "好的，结果如下：\n```json\n{\"components\":[{\"name\":\"cored\",\"why\":\"核心\"}]}\n```\n以上。"
	if err := parseJSONBlock(raw, &out); err != nil {
		t.Fatalf("应能抠出 JSON：%v", err)
	}
	if len(out.Components) != 1 || out.Components[0].Name != "cored" {
		t.Fatalf("解析结果不符：%+v", out.Components)
	}
}

// stripTags 把 Bing 结果块压成一行人话（标题/摘要提取用的基础件）。
func TestStripTags(t *testing.T) {
	got := stripTags("<li class=\"b_algo\"><h2><a href=\"#\">标题</a></h2>  摘要 文本 </li>")
	if strings.Contains(got, "<") || strings.Contains(got, "  ") {
		t.Fatalf("压平结果不符：%q", got)
	}
	if !strings.Contains(got, "标题") || !strings.Contains(got, "摘要") {
		t.Fatalf("丢了正文：%q", got)
	}
}

// ---- #242 失败回滚 / 留痕 / 从失败步重试 ----

type fakeExec struct {
	mu        sync.Mutex
	calls     []string
	present   bool
	healthErr error
	healthN   int // Health 第 N 次调用仍失败（0=一次也不失败）
}

func (f *fakeExec) note(s string) {
	f.mu.Lock()
	f.calls = append(f.calls, s)
	f.mu.Unlock()
}

func (f *fakeExec) Pull(_ context.Context, image string) (string, error) {
	f.note("pull:" + image)
	return "pulled", nil
}
func (f *fakeExec) Up(_ context.Context, c Component) (string, error) {
	f.note("up:" + c.Name)
	return "up", nil
}
func (f *fakeExec) Health(_ context.Context, c Component) (string, error) {
	f.note("health:" + c.Name)
	f.mu.Lock()
	f.healthN++
	n := f.healthN
	f.mu.Unlock()
	if n == 1 && f.healthErr != nil {
		return "", f.healthErr
	}
	return "ok", nil
}
func (f *fakeExec) RemoveContainer(_ context.Context, c Component) (string, error) {
	f.note("rm-container:" + containerName(c))
	return "removed", nil
}
func (f *fakeExec) RemoveImage(_ context.Context, image string) (string, error) {
	f.note("rm-image:" + image)
	return "removed", nil
}
func (f *fakeExec) ImagePresent(_ context.Context, _ string) (bool, error) { return f.present, nil }

func (f *fakeExec) callsCopy() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

type fakeRuns struct {
	mu   sync.Mutex
	rows []string
}

func (f *fakeRuns) Start(string, string, string) (int64, error) { return 7, nil }
func (f *fakeRuns) Advance(int64) (string, string)              { return "", "" }
func (f *fakeRuns) Snapshot(int64) (string, string)             { return "", "" }
func (f *fakeRuns) Record(runID int64, on, note string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rows = append(f.rows, fmt.Sprintf("%d|%s|%s", runID, on, note))
	return nil
}

func (f *fakeRuns) has(sub string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.rows {
		if strings.Contains(r, sub) {
			return true
		}
	}
	return false
}

func failedInstallFixture(exec *fakeExec, policy string) *Service {
	svc := New("", "", nil, nil)
	svc.Exec = exec
	svc.State = State{
		Initialized:    true,
		Phase:          "Executing",
		RollbackPolicy: policy,
		Components:     []Component{{Name: "web", Image: "nginx:alpine", Ports: []int{18099}}},
		Steps:          BuildSteps([]Component{{Name: "web", Image: "nginx:alpine", Ports: []int{18099}}}),
		OwnedImages:    map[string]bool{"nginx:alpine": true},
	}
	svc.State.Steps[0].Status = "done"
	svc.State.Steps[1].Status = "done"
	svc.State.Steps[2].Status = "failed"
	svc.State.LastError = "健康探查失败"
	return svc
}

func TestFailureAutoRollbackReverseOrderAndHistory(t *testing.T) {
	fe := &fakeExec{}
	svc := failedInstallFixture(fe, RollbackPolicyAuto)
	fr := &fakeRuns{}
	svc.Runs = fr
	svc.State.Run = 7
	svc.finishFailed(2)

	got := fe.callsCopy()
	want := []string{"rm-container:cored-inst-web"}
	if len(got) != 1 || got[0] != want[0] {
		t.Fatalf("回滚应删容器、保留已成功拉取的镜像（重试不重拉）：got=%v want=%v", got, want)
	}
	st := svc.Snapshot()
	if st.Rollback == nil || st.Rollback.Containers != 1 || st.Rollback.Images != 0 {
		t.Fatalf("回滚投影应计 1 容器 / 0 镜像（成功拉取保留）：%+v", st.Rollback)
	}
	if st.Steps[0].Status != "done" || st.Steps[1].Status != "rolled-back" {
		t.Fatalf("拉取应保留 done、起服务应标 rolled-back：%q %q", st.Steps[0].Status, st.Steps[1].Status)
	}
	if st.Steps[2].Status != "failed" {
		t.Fatalf("失败步骤应保持 failed（不冒充已回滚）：%q", st.Steps[2].Status)
	}
	if st.Running {
		t.Fatalf("补偿结束后 running 必须归零")
	}
	if !fr.has("|rollback|") || !fr.has("已回滚 1 项（容器 1 / 镜像 0）") {
		t.Fatalf("回滚必须落 run history（on=rollback，note=回了什么）：%+v", fr.rows)
	}
}

func TestFailureNeverKeepsResourcesAndMarksVisible(t *testing.T) {
	fe := &fakeExec{}
	svc := failedInstallFixture(fe, RollbackPolicyNever)
	svc.finishFailed(2)

	if calls := fe.callsCopy(); len(calls) != 0 {
		t.Fatalf("never 策略不得执行任何删除：%v", calls)
	}
	st := svc.Snapshot()
	if st.Rollback == nil || !st.Rollback.Skipped || st.Rollback.RetainedContainers != 1 || st.Rollback.RetainedImages != 0 {
		t.Fatalf("never 应显示保留现场：%+v", st.Rollback)
	}
	if st.Steps[0].Status != "done" || st.Steps[1].Status != "done" {
		t.Fatalf("never 不应改步骤状态：%q %q", st.Steps[0].Status, st.Steps[1].Status)
	}
}

func TestFailureAskWaitsThenManualRollback(t *testing.T) {
	fe := &fakeExec{}
	svc := failedInstallFixture(fe, RollbackPolicyAsk)
	svc.finishFailed(2)
	if calls := fe.callsCopy(); len(calls) != 0 {
		t.Fatalf("ask 在确认前不得删资源：%v", calls)
	}
	if st := svc.Snapshot(); st.Rollback == nil || !st.Rollback.Pending {
		t.Fatalf("ask 应落待确认回滚：%+v", st.Rollback)
	}
	if _, err := svc.RollbackNow(); err != nil {
		t.Fatalf("确认回滚应受理：%v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if st := svc.Snapshot(); !st.Running {
			if st.Rollback == nil || st.Rollback.Pending || st.Rollback.Containers != 1 || st.Rollback.Images != 0 {
				t.Fatalf("人工确认后应完成回滚：%+v", st.Rollback)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("人工确认回滚超时")
}

func TestRetryFromFailedStepKeepsSuccessfulPull(t *testing.T) {
	fe := &fakeExec{healthErr: errors.New("端口未通")}
	svc := failedInstallFixture(fe, RollbackPolicyNever) // 不回滚：pull/up 仍是 done，重试只该重跑 health
	svc.State.Steps[2].Status = "failed"
	svc.finishFailed(2)
	fe.healthN = 1 // 失败现场已发生一次；重试那次应通过

	if _, err := svc.Retry("web/health"); err != nil {
		t.Fatalf("重试应受理：%v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if st := svc.Snapshot(); st.Phase == "Done" {
			for _, c := range fe.callsCopy() {
				if strings.HasPrefix(c, "pull:") || strings.HasPrefix(c, "up:") {
					t.Fatalf("已成功步骤不应重跑：%v", fe.callsCopy())
				}
			}
			if got := fe.callsCopy(); len(got) != 1 || got[0] != "health:web" {
				t.Fatalf("应只重跑失败的 health 一步：%v", got)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("重试后应走到 Done，当前 %+v", svc.Snapshot().Phase)
}

func TestRetryAfterAutoRollbackReupsWithoutRepulling(t *testing.T) {
	fe := &fakeExec{healthErr: errors.New("容器内端口配错")}
	svc := failedInstallFixture(fe, RollbackPolicyAuto)
	svc.finishFailed(2)
	fe.healthN = 1 // 失败现场已发生一次；重试那次应通过
	if st := svc.Snapshot(); st.Steps[0].Status != "done" || st.Steps[1].Status != "rolled-back" {
		t.Fatalf("容器应回滚、已成功拉取应保留 done：%q %q", st.Steps[0].Status, st.Steps[1].Status)
	}

	if _, err := svc.Retry(""); err != nil {
		t.Fatalf("重试应受理：%v", err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if st := svc.Snapshot(); st.Phase == "Done" {
			got := fe.callsCopy()
			joined := strings.Join(got, ",")
			for _, want := range []string{"rm-container:cored-inst-web", "up:web", "health:web"} {
				if !strings.Contains(joined, want) {
					t.Fatalf("重试应补齐容器/健康步 %q：%s", want, joined)
				}
			}
			if strings.Contains(joined, "pull:") || strings.Contains(joined, "rm-image:") {
				t.Fatalf("重试不得重跑已成功的拉取/删镜像：%v", got)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("回滚后重试应走到 Done，当前 %+v", svc.Snapshot().Phase)
}

func TestFailedPullCleansPartialImage(t *testing.T) {
	fe := &fakeExec{}
	svc := New("", "", nil, nil)
	svc.Exec = fe
	svc.State = State{
		Initialized:    true,
		Phase:          "Executing",
		RollbackPolicy: RollbackPolicyAuto,
		Components:     []Component{{Name: "web", Image: "nginx:alpine"}},
		Steps:          BuildSteps([]Component{{Name: "web", Image: "nginx:alpine"}}),
		OwnedImages:    map[string]bool{"nginx:alpine": true},
	}
	svc.State.Steps[0].Status = "failed"
	svc.finishFailed(0)
	if got := fe.callsCopy(); len(got) != 1 || got[0] != "rm-image:nginx:alpine" {
		t.Fatalf("拉取失败应清理半截镜像层：%v", got)
	}
	st := svc.Snapshot()
	if st.Rollback == nil || st.Rollback.Images != 1 || st.Steps[0].Status != "failed" {
		t.Fatalf("失败拉取回滚投影不符（步骤保持 failed）：%+v step=%q", st.Rollback, st.Steps[0].Status)
	}
}

func TestFailedUpRemovesCreatedContainer(t *testing.T) {
	fe := &fakeExec{}
	svc := failedInstallFixture(fe, RollbackPolicyAuto)
	// 端口冲突形态：pull done、up failed（容器 create 成功但 start 失败，容器可能残留）。
	svc.State.Steps[1].Status = "failed"
	svc.State.Steps[2].Status = "pending"
	svc.finishFailed(1)
	got := fe.callsCopy()
	if len(got) != 1 || got[0] != "rm-container:cored-inst-web" {
		t.Fatalf("起服务失败也必须清理已 create 的容器：%v", got)
	}
	st := svc.Snapshot()
	if st.Steps[1].Status != "failed" {
		t.Fatalf("失败步骤应保持 failed（红色证据不抹）：%q", st.Steps[1].Status)
	}
	if st.Rollback == nil || st.Rollback.Containers != 1 {
		t.Fatalf("回滚投影应计残容器：%+v", st.Rollback)
	}
}

func TestNormalizeRollbackPolicy(t *testing.T) {
	if p, err := NormalizeRollbackPolicy(""); err != nil || p != RollbackPolicyAuto {
		t.Fatalf("缺省应为 auto：%q %v", p, err)
	}
	for _, bad := range []string{"sometimes", "Auto"} {
		if _, err := NormalizeRollbackPolicy(bad); err == nil {
			t.Fatalf("非法策略 %q 应拒绝", bad)
		}
	}
}
