package sessionchat

import "testing"

func TestMessageChannelPriority(t *testing.T) {
	for _, tc := range []struct {
		text, fixed string
		want        messageChannel
	}{
		{"提交任务，报个 bug", "", channelBug},
		{"跑个workflow pool-demo", "", channelWorkflow},
		{"提交任务，检查日志", "", channelTask},
		{"纯聊天，提交任务", "", channelChat},
		{"提交任务，检查日志", ModeChat, channelTask},
		{"跑个workflow pool-demo", ModeChat, channelWorkflow},
		{"提交 bug", ModeChat, channelBug},
	} {
		turn := messageTurn{text: tc.text, mode: ModeRoute{Fixed: tc.fixed, Modes: defaultModes()}}
		if got := turn.channel(); got != tc.want {
			t.Errorf("mode=%q message=%q: got %q, want %q", tc.fixed, tc.text, got, tc.want)
		}
	}
}
