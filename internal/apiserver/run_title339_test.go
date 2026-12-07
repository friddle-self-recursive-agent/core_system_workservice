// run_title339_test.go —— issue #339 run 任务名读面验收：
//   - slim 投影（runsStorePayloadSlimWith/before）恒带轻键 title；
//   - 全量词形（runsPayloadWith）带 title+titleSource；
//   - POST /v1/workflows/runs/{run}/title 人工重命名端到端（manual 标记 + 引擎写穿透）。
package apiserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func Test339SlimPayloadCarriesTitle(t *testing.T) {
	rows := []runtimestore.RunRow{{
		Run: 10, Workflow: "gh-issue-trigger", Phase: "Executing", Status: "running",
		Title: "#339 run 缺任务名", Involved: "Repository/global/core_system_workservice#339",
		StartedAt: "2026-12-07T15:00:00Z",
	}}
	p := runsStorePayloadSlimWith(rows, nil, true)
	item := p["runs"].([]map[string]any)[0]
	if item["title"] != "#339 run 缺任务名" {
		t.Fatalf("slim 投影缺 title: %v", item["title"])
	}
	if item["slim"] != true {
		t.Fatalf("slim 判别器丢失")
	}
	p2 := runsStorePayloadBefore(rows, true, false, 0)
	item2 := p2["runs"].([]map[string]any)[0]
	if item2["title"] != "#339 run 缺任务名" {
		t.Fatalf("before 分页投影缺 title: %v", item2["title"])
	}
}

func Test339FullPayloadCarriesTitleSource(t *testing.T) {
	r := workflow.RunRecord{Run: 1, Workflow: "wf", Status: "running", Title: "修复审批链路", TitleSource: "manual"}
	p := runsPayloadWith(workflow.RunState{Runs: []workflow.RunRecord{r}}, nil)
	item := p["runs"].([]map[string]any)[0]
	if item["title"] != "修复审批链路" || item["titleSource"] != "manual" {
		t.Fatalf("全量词形缺 title/titleSource: %v %v", item["title"], item["titleSource"])
	}
	// 瘦裁降级路（slimRunsPayload）不裁 title。
	hot := runsPayloadWith(workflow.RunState{Runs: []workflow.RunRecord{r}}, nil)
	hot = slimRunsPayload(hot)
	if hot["runs"].([]map[string]any)[0]["title"] != "修复审批链路" {
		t.Fatal("瘦裁误删 title")
	}
}

func Test339RenameTitleEndpoint(t *testing.T) {
	rl := workflow.NewRunLog(&workflow.RunOptions{})
	rl.StartRun(workflow.TriggerRecord{Seq: 1, Type: "DocApplied", DedupKey: "a:1",
		ReceivedAt: time.Now(), Route: "owner-workflow", Involved: "Document/core/手册"},
		workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "developer-loop"})
	runNo := rl.State().Runs[0].Run

	sch := testSchemeRaw(t, wfFaceFixture)
	ts := httptest.NewServer(New(sch, nil, nil, nil, fakeTriggers{}, rl, nil, nil, nil))
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/workflows/runs/"+itoa339(runNo)+"/title",
		strings.NewReader(`{"title":"手工任务名"}`))
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("rename 状态码: %d", res.StatusCode)
	}
	var body map[string]any
	_ = json.NewDecoder(res.Body).Decode(&body)
	if body["title"] != "手工任务名" || body["titleSource"] != "manual" {
		t.Fatalf("rename 响应词形不符: %v", body)
	}
	rec := rl.State().Runs[0]
	if rec.Title != "手工任务名" || rec.TitleSource != "manual" {
		t.Fatalf("引擎词形未落 manual: %q %q", rec.Title, rec.TitleSource)
	}
	// 空名=400；不在册 run=404。
	req2, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/workflows/runs/"+itoa339(runNo)+"/title",
		strings.NewReader(`{"title":"  "}`))
	res2, _ := http.DefaultClient.Do(req2)
	if res2.StatusCode != http.StatusBadRequest {
		t.Fatalf("空名应 400: %d", res2.StatusCode)
	}
	res2.Body.Close()
	req3, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/workflows/runs/999999/title",
		strings.NewReader(`{"title":"x"}`))
	res3, _ := http.DefaultClient.Do(req3)
	if res3.StatusCode != http.StatusNotFound {
		t.Fatalf("不在册应 404: %d", res3.StatusCode)
	}
	res3.Body.Close()
}

func itoa339(n int64) string {
	return strconv.FormatInt(n, 10)
}
