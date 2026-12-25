package setup

import "testing"

func TestChatTaskDispatch(t *testing.T) {
	s := loadDefaultScheme350(t)
	if _, err := s.LookupEventType("ChatTaskSubmitted"); err != nil {
		t.Fatal(err)
	}
	for _, r := range s.DispatchRules() {
		if r.On == "ChatTaskSubmitted" && r.For == "any" && r.Dispatch == "workflows/simple-task" && s.WorkflowInstalled("simple-task", false) {
			return
		}
	}
	t.Fatal("chat requires an installed simple-task target")
}
