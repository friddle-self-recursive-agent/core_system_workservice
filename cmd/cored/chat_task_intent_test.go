package main

import (
	"encoding/json"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/aliyunsystemone"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
)

func TestChatTaskJudgeUsesSeparateChoices(t *testing.T) {
	const text = "旧数据处理下，做完找一条验证下"
	driver := developerJudgeConnector{invoke: func(input []byte) ([]byte, error) {
		var q aliyunsystemone.Request
		if err := json.Unmarshal(input, &q); err != nil {
			t.Fatal(err)
		}
		var state map[string]string
		if json.Unmarshal(q.State, &state) != nil || len(state) != 1 || state["message"] != text || len(q.Choices) != 2 || q.Choices["chat"] == "" || q.Choices["task"] == "" {
			t.Fatal("invalid task choices")
		}
		return json.Marshal(aliyunsystemone.Verdict{Decision: "task", Confidence: .98, Model: "fixture"})
	}}
	decision, err := judgeChatMode(t.Context(), driver, []string{sessionchat.ModeChat, sessionchat.ModeTask}, text)
	if err != nil || decision.Mode != "task" || decision.Confidence == nil || *decision.Confidence != .98 {
		t.Fatal(decision, err)
	}
}
