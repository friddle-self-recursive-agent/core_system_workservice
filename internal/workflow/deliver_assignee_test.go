// deliver_assignee_test.go —— 通知落到具体用户（req-approval-bind-user-feishu）：
// 送达受理时按 ResolveAssignee 解析绑定用户；解析不出=空（出站信封不带人锚，发送面
// 显式失败不猜默认人）。
package workflow

import (
	"testing"
	"time"
)

func TestDeliverAssignsUser(t *testing.T) {
	d := NewDeliveryLog(&DeliveryOptions{
		ResolveAssignee: func(rec TriggerRecord) (string, string) {
			if rec.Involved == "Proposal/global/p1" {
				return "friddle", "proposal-proposer"
			}
			return "", ""
		},
	})
	rec := TriggerRecord{Seq: 1, Type: "ApprovalNeeded", Involved: "Proposal/global/p1",
		Level: "warn", ReceivedAt: time.Now()}
	d.Deliver(rec, ExecutorBinding{Executor: ExecNotification, Target: "*"}, OriginRoute)

	rec2 := TriggerRecord{Seq: 2, Type: "Escalate", Involved: "Session/cored/s1",
		Level: "warn", ReceivedAt: time.Now()}
	d.Deliver(rec2, ExecutorBinding{Executor: ExecNotification, Target: "*"}, OriginCC)

	st := d.State()
	if len(st.Deliveries) != 2 {
		t.Fatalf("送达行数=%d（期望 2）", len(st.Deliveries))
	}
	if got := st.Deliveries[0]; got.Assignee != "friddle" || got.AssigneeBasis != "proposal-proposer" {
		t.Fatalf("送达绑定=%+v（期望 friddle/proposal-proposer）", got)
	}
	if got := st.Deliveries[1]; got.Assignee != "" || got.AssigneeBasis != "" {
		t.Fatalf("无解析结果=未绑定（不冒充），got=%+v", got)
	}
}

func TestDeliverWithoutResolverKeepsZero(t *testing.T) {
	d := NewDeliveryLog(&DeliveryOptions{})
	d.Deliver(TriggerRecord{Seq: 1, Type: "ApprovalNeeded", Involved: "Proposal/global/p1",
		Level: "warn", ReceivedAt: time.Now()}, ExecutorBinding{Executor: ExecNotification, Target: "*"}, OriginRoute)
	if got := d.State().Deliveries[0]; got.Assignee != "" || got.AssigneeBasis != "" {
		t.Fatalf("未装配解析面=零绑定（既有行为面零翻转），got=%+v", got)
	}
}
