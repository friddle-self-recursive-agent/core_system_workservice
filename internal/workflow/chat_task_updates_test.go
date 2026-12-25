package workflow

import "testing"

func TestChatTaskUpdateIsolation(t *testing.T) {
	r := &RunLog{ring: []RunRecord{
		{Run: 1, EventID: "e", Type: ChatTaskEvent, Workflow: "w", Involved: "Session/cored/s", Status: RunConverged},
		{Run: 2, EventID: "e", ParentRun: 1, Type: ChatTaskEvent},
		{Run: 3, EventID: "e", Type: "Other"},
		{Run: 4, EventID: "unrelated", Type: ChatTaskEvent},
	}}
	result := r.ChatTaskUpdates(map[string]string{"e": "s"})
	if len(result) != 1 || result[0].Run != 1 || result[0].Status != "converged" || result[0].Involved != "Session/cored/s" {
		t.Fatal(result)
	}
}
