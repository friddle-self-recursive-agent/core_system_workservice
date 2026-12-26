// scheme_tunable_test.go —— scheme 可调字段读/写面单测（issue #290）。
//
// 覆盖四闸：①读面值投影（fixture scheme 带 spec.runtime.taskScheduler 段——关键坑
// 防线：runtime 段必须在 spec 之下，读面 Spec.Runtime 同源）；②只读部署 405（applier
// 缺席）带「只读」形态；③白名单+类型+越界 400 且原文件不动；④写闭环：备份落盘 +
// YAML 精改只动白名单叶子 + 原子写 + sch.Replace 内存热刷新（scheduler 每轮 ConfigOf
// 现读——下一轮生效零重启的用户令「scheme 中如何修改 6 个核心开发的并发……用浏览器操作」）。
package apiserver

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// tunableFixture 带 spec.runtime.taskScheduler 段的 scheme 声明（#290 关键坑 fixture——
// 无此段的旧 fixture 掩盖了「写顶层 runtime 造幽灵段」的回读恒不符 bug）。
const tunableFixture = `apiVersion: core/v1
kind: Scheme
metadata:
  name: test-scheme
spec:
  version: "0"
  kinds:
    - kind: Scheme
      storage: scheme/{name}.yaml
  runtime:
    taskScheduler:
      enabled: true
      maxConcurrent: 10
      perService: 6
      perRepo: 6
      maxAttempts: 2
`

// fakeTunableApplier 最小 Applier 假体（本面只把它当「写面在册」判据，不真 apply）。
type schemeTunableApplier struct{}

func (schemeTunableApplier) Apply(_ context.Context, _ *repository.Object, _ apply.Options) (*apply.Result, error) {
	return nil, nil
}

func (schemeTunableApplier) ApplyDraft(_ context.Context, _, _, _ string, _ apply.Options) (*apply.Result, error) {
	return nil, nil
}

func newTunableServer(t *testing.T, withApplier bool) (*httptest.Server, *scheme.Scheme, string) {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "scheme.yaml")
	if err := os.WriteFile(src, []byte(tunableFixture), 0o644); err != nil {
		t.Fatalf("写 fixture 失败: %v", err)
	}
	sch, err := scheme.LoadFile(src) // LoadFile 填 Source——写面依赖来源文件在册
	if err != nil {
		t.Fatalf("载入 fixture 失败: %v", err)
	}
	var applier Applier
	if withApplier {
		applier = schemeTunableApplier{}
	}
	ts := httptest.NewServer(New(sch, nil, applier, nil, nil, nil, nil, nil, nil))
	t.Cleanup(ts.Close)
	return ts, sch, src
}

func tunablePost(t *testing.T, ts *httptest.Server, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/v1/scheme/tunable", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	ts.Config.Handler.ServeHTTP(rec, req)
	return rec
}

// ① 读面值投影：字段表白名单五叶 + 当前真实值现读 spec.runtime（非计数投影）。
func TestSchemeTunableGetProjection(t *testing.T) {
	ts, _, _ := newTunableServer(t, true)
	req := httptest.NewRequest(http.MethodGet, "/v1/scheme/tunable", nil)
	rec := httptest.NewRecorder()
	ts.Config.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d body=%s", rec.Code, rec.Body.String())
	}
	var got struct {
		Fields []struct {
			Path      string `json:"path"`
			Type      string `json:"type"`
			Min       *int   `json:"min"`
			HotReload bool   `json:"hotReload"`
		} `json:"fields"`
		Values struct {
			TaskScheduler map[string]any `json:"taskScheduler"`
		} `json:"values"`
		HotReload bool `json:"hotReload"`
		Writable  bool `json:"writable"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("解码失败: %v", err)
	}
	// #270 B1：白名单扩入 runGovernance 段（10 键——judge-run-visibility + debug 两叶）
	// + pageAudit 独立组 2 叶——5+10+16+12+2+4+4=53…按实数断言 54。#544 追加 agentCli 2
	// 叶 + stall.timeout 1 叶=57。模型账号池巡检周期 1 叶=58。系统协助配置 2 叶=60。
	// 远程界面策略（spec.runtime.surfaces）追加 12 叶=72；系统树/文档层级上限 2 叶=74。
	if len(got.Fields) != 74 {
		t.Fatalf("白名单字段数=%d，期望 74（#290 5 + B1 10 + B2 16 + B3/B5 12 + pageAudit 2 + B4 4 + #274 verify 4 + #544 agentCli 2 + stall 1 + judgeOnly 1 + modelPool 1 + assistance 2 + tree 2 + surfaces 12）", len(got.Fields))
	}
	wantVals := map[string]any{"enabled": true, "maxConcurrent": float64(10), "perService": float64(6), "perRepo": float64(6), "maxAttempts": float64(2)}
	for k, want := range wantVals {
		if got.Values.TaskScheduler[k] != want {
			t.Errorf("当前值 %s=%v，期望 %v", k, got.Values.TaskScheduler[k], want)
		}
	}
	if !got.Writable || !got.HotReload {
		t.Errorf("writable=%v hotReload=%v，期望均 true", got.Writable, got.HotReload)
	}
	for _, f := range got.Fields {
		// 非热字段白名单：#270 B1 semanticDedup（装配期）+ #270 B2 scheduler/sessionWatch
		// 全段。
		nonHot := map[string]bool{"runGovernance.ingest.semanticDedup": true,
			"runGovernance.debug.fanoutJoin": true, "runGovernance.debug.sweep": true}
		for _, f := range append(append(tunableSchedulerFields(), tunableSessionWatchFields()...), tunableNotifyFacesFields()...) {
			nonHot[f.Path] = true
		}
		nonHot["approval.timeout"] = true
		nonHot["approval.proposalAutoApprove"] = true
		if !f.HotReload && !nonHot[f.Path] {
			t.Errorf("字段 %s 未标热生效", f.Path)
		}
	}
}

// ② 只读部署（applier 缺席）：POST=405 带「只读」形态；GET writable=false 带原因。
func TestSchemeTunableReadOnly405(t *testing.T) {
	ts, _, _ := newTunableServer(t, false)
	rec := tunablePost(t, ts, map[string]any{"values": map[string]any{"taskScheduler": map[string]any{"perRepo": 10}}})
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST = %d，期望 405；body=%s", rec.Code, rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte("只读")) {
		t.Fatalf("405 词面缺「只读」: %s", rec.Body.String())
	}
	req := httptest.NewRequest(http.MethodGet, "/v1/scheme/tunable", nil)
	rec2 := httptest.NewRecorder()
	ts.Config.Handler.ServeHTTP(rec2, req)
	var got struct {
		Writable       bool   `json:"writable"`
		ReadOnlyReason string `json:"readOnlyReason"`
	}
	_ = json.Unmarshal(rec2.Body.Bytes(), &got)
	if got.Writable || got.ReadOnlyReason == "" {
		t.Fatalf("只读投影 writable=%v reason=%q", got.Writable, got.ReadOnlyReason)
	}
}

// ③ 白名单+类型+越界 400，且原文件不动（任一环校验失败零落盘）。
func TestSchemeTunablePostValidation400FileUntouched(t *testing.T) {
	ts, _, src := newTunableServer(t, true)
	before, _ := os.ReadFile(src)
	cases := []struct {
		name string
		vals map[string]any
	}{
		{"白名单外字段", map[string]any{"leaseTtl": "30m"}},
		{"越界 Min=1", map[string]any{"perRepo": 0}},
		{"类型错 bool 收 int", map[string]any{"maxConcurrent": "ten"}},
		{"类型错 int 收 bool", map[string]any{"enabled": "yes"}},
	}
	for _, c := range cases {
		rec := tunablePost(t, ts, map[string]any{"values": map[string]any{"taskScheduler": c.vals}})
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: POST=%d 期望 400 body=%s", c.name, rec.Code, rec.Body.String())
		}
	}
	after, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("读原文件失败: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("校验失败后原文件被改动")
	}
}

// ④ 写闭环：备份落盘 + 只动白名单叶子 + 落盘真值 + Replace 热刷新（内存现读新值）。
func TestSchemeTunableWriteLoop(t *testing.T) {
	ts, sch, src := newTunableServer(t, true)
	rec := tunablePost(t, ts, map[string]any{
		"values":       map[string]any{"taskScheduler": map[string]any{"perService": 10, "perRepo": 10, "maxConcurrent": 14}},
		"fieldManager": "console#290",
		"reasonRef":    "issue#290",
		"designAck":    true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		AppliedCount int    `json:"appliedCount"`
		Backup       string `json:"backup"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.AppliedCount != 3 {
		t.Errorf("appliedCount=%d 期望 3", resp.AppliedCount)
	}
	if b, err := os.ReadFile(resp.Backup); err != nil || !bytes.Contains(b, []byte("perService: 6")) {
		t.Errorf("备份缺失或不完整（%s）: err=%v", resp.Backup, err)
	}
	// 落盘真值：改动叶已更新、未动叶原值保留。
	disk, err := scheme.LoadFile(src)
	if err != nil {
		t.Fatalf("改后载入失败: %v", err)
	}
	rt := disk.Spec.Runtime["taskScheduler"].(map[string]any)
	if rt["perService"] != 10 || rt["maxConcurrent"] != 14 {
		t.Errorf("落盘值不符: %v", rt)
	}
	if rt["enabled"] != true || rt["maxAttempts"] != 2 {
		t.Errorf("未动叶被误改: %v", rt)
	}
	// 内存热刷新：Replace 后 sch 现读（scheduler ConfigOf 同一读面）即新值——零重启生效。
	if got := sch.Spec.Runtime["taskScheduler"].(map[string]any)["perRepo"]; got != 10 {
		t.Errorf("热刷新后内存 perRepo=%v 期望 10", got)
	}
}

// ⑤ design 先行闸（issue #277 C）：无 designAck=409 reason=design-first（400 形态判据优先）；
// 带 designAck=true 重放=原写闭环。
func TestSchemeTunableDesignFirstGate(t *testing.T) {
	ts, _, src := newTunableServer(t, true)
	body := map[string]any{"values": map[string]any{"taskScheduler": map[string]any{"perRepo": 10}}}
	rec := tunablePost(t, ts, body)
	if rec.Code != http.StatusConflict {
		t.Fatalf("POST=%d 期望 409 body=%s", rec.Code, rec.Body.String())
	}
	var got struct {
		Reason    string `json:"reason"`
		DesignDoc struct {
			Repo string `json:"repo"`
			Path string `json:"path"`
		} `json:"designDoc"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got.Reason != "design-first" || got.DesignDoc.Path != "concepts/scheme.md" {
		t.Fatalf("409 形态不符: %s", rec.Body.String())
	}
	if b, err := os.ReadFile(src); err != nil || bytes.Contains(b, []byte("perRepo: 10")) {
		t.Fatalf("闸拦截后原文件不该被改: err=%v", err)
	}
	body["designAck"] = true
	rec = tunablePost(t, ts, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("designAck=true 重放 POST=%d 期望 200 body=%s", rec.Code, rec.Body.String())
	}
}
