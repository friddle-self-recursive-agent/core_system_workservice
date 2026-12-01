// i18n36_inbox_test.go —— #36 GET /v1/inbox locale 钩子机械锚：Accept-Language=en →
// context → digest 译词（复合串含动态锚只译已知短语）；zh/无头原样；class/link 机读词零漂移。
package apiserver

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/flowbind"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
)

type i36InboxBody struct {
	Locale string `json:"locale"`
	Count  int    `json:"count"`
	Items  []struct {
		Class  string `json:"class"`
		Kind   string `json:"kind"`
		Digest string `json:"digest"`
		Link   string `json:"link"`
	} `json:"items"`
	Reports struct {
		Count int `json:"count"`
		Items []struct {
			Class  string `json:"class"`
			Digest string `json:"digest"`
		} `json:"items"`
	} `json:"reports"`
}

func i36GetInbox(t *testing.T, url, accept string) i36InboxBody {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if accept != "" {
		req.Header.Set("Accept-Language", accept)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/inbox=%d", res.StatusCode)
	}
	var body i36InboxBody
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	return body
}

func i36DigestOf(b i36InboxBody, class, kind string) string {
	for _, it := range b.Items {
		if it.Class == class && it.Kind == kind {
			return it.Digest
		}
	}
	return ""
}

func TestI36InboxDigestLocale(t *testing.T) {
	ts, sy, dl := newSpawnServer(t)
	dl.Approvals = sy
	dl.Dispatch(flowbind.DispatchRecord{Kind: flowbind.DispatchKindWorkflow, Workflow: "wf-a",
		Scope: "global", Connector: "wf-a", RV: 1, AutoLevel: flowbind.DispatchAutoLevel, At: time.Now()})
	url := ts.URL + "/v1/inbox"

	zh := i36GetInbox(t, url, "")
	if zh.Locale != "zh" {
		t.Fatalf("无 Accept-Language locale=%q（期望 zh 恒等）", zh.Locale)
	}
	zhDigest := i36DigestOf(zh, flowbind.InboxClassApprovalNeeded, "dispatch")
	if zhDigest != "派单待批（wf-a · autoLevel=ask）" {
		t.Fatalf("zh digest=%q", zhDigest)
	}

	en := i36GetInbox(t, url, "en-US,en;q=0.9,zh;q=0.8")
	if en.Locale != "en" {
		t.Fatalf("en locale=%q", en.Locale)
	}
	enDigest := i36DigestOf(en, flowbind.InboxClassApprovalNeeded, "dispatch")
	if enDigest != "Dispatch pending (wf-a · autoLevel=ask)" {
		t.Fatalf("en digest=%q（期望短语级译文+动态锚原样）", enDigest)
	}
	// 机读语义零漂移：行数/深链/分类词与 zh 同拍一致。
	if en.Count != zh.Count || len(en.Items) != len(zh.Items) {
		t.Fatalf("en/zh 行数漂移: %d/%d", en.Count, zh.Count)
	}
	for i := range en.Items {
		if en.Items[i].Class != zh.Items[i].Class || en.Items[i].Link != zh.Items[i].Link {
			t.Fatalf("第 %d 行 class/link 漂移: %+v vs %+v", i, en.Items[i], zh.Items[i])
		}
	}
}

func TestI36InboxDigestInvolvedAbsent(t *testing.T) {
	ts, _, ev := newInboxServer(t)
	if err := ev.AppendEvent(opslog.EventLog{Ts: time.Now(), EventID: "ev-absent", Type: "Escalate",
		Involved: "", Severity: "warn"}); err != nil {
		t.Fatal(err)
	}
	en := i36GetInbox(t, ts.URL+"/v1/inbox", "en")
	var found string
	// 2026-12-01 报告类拆桶：Escalate 行落 reports（不占待处理计数）——locale 翻译两桶都覆盖。
	for _, it := range en.Items {
		if it.Digest == "Escalate · (involved absent)" {
			found = it.Digest
		}
	}
	for _, it := range en.Reports.Items {
		if it.Digest == "Escalate · (involved absent)" {
			found = it.Digest
		}
	}
	if found == "" {
		t.Fatalf("involved 缺席 digest 未译（items+reports 双桶均缺）: %+v", en.Items)
	}
}

func TestI36InboxUnsupportedLanguageFallsBack(t *testing.T) {
	ts, _, _ := newInboxServer(t)
	fr := i36GetInbox(t, ts.URL+"/v1/inbox", "fr-FR,fr;q=0.9")
	if fr.Locale != "zh" {
		t.Fatalf("未注册语言 locale=%q（期望默认 zh）", fr.Locale)
	}
}
