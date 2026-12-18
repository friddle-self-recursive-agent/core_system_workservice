// deliver286_test.go —— issue #286 送达面收敛验收：
// ① 通配 notification/* 绑定落具体用户 → 通道投影 AssigneeChannel 真值（未绑定保留 "*"）；
// ② failed 指数退避重试（尝试次数上限、逐次留账 Attempts/Error、成功即止、Close 取消退避）；
// ③ DefaultOutboundWorkers=4（并发缺省形态翻转）。
package workflow

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// flakyOutbound 前几次失败、之后成功的出站桩（重试收敛判据）。
type flakyOutbound struct {
	fails int32 // 前 fails 次调用失败，其后成功
	calls int32
}

func (f *flakyOutbound) Send(_ context.Context, _ DeliveryRecord) error {
	n := atomic.AddInt32(&f.calls, 1)
	if n <= f.fails {
		return errors.New("中继拒绝")
	}
	return nil
}

// TestDeliver286ChannelProjection ①：通配绑定 + 绑定到人 → 通道投影真值；未绑定 → 保留 "*"。
func TestDeliver286ChannelProjection(t *testing.T) {
	d := NewDeliveryLog(&DeliveryOptions{AssigneeChannel: "im/feishu"})
	d.Deliver(TriggerRecord{Seq: 1, Type: "ApprovalNeeded", Level: "warn", ReceivedAt: time.Now()},
		ExecutorBinding{Executor: ExecNotification, Target: Wildcard}, OriginRoute) // 未绑定
	var user, basis string
	d2 := NewDeliveryLog(&DeliveryOptions{
		AssigneeChannel: "im/feishu",
		ResolveAssignee: func(TriggerRecord) (string, string) { return "friddle", "role-holder" },
	})
	user, basis = "friddle", "role-holder" // 显式消费避免 unused 告警
	_ = user
	_ = basis
	d2.Deliver(TriggerRecord{Seq: 2, Type: "ApprovalNeeded", Level: "warn", ReceivedAt: time.Now()},
		ExecutorBinding{Executor: ExecNotification, Target: Wildcard}, OriginRoute)
	st := d.State()
	if st.Deliveries[0].Channel != Wildcard {
		t.Fatalf("未绑定送达通道应保留诚实形态 *: %+v", st.Deliveries[0])
	}
	st2 := d2.State()
	if st2.Deliveries[0].Channel != "im/feishu" {
		t.Fatalf("落人通配绑定通道应投影真值 im/feishu: %+v", st2.Deliveries[0])
	}
	if st2.Deliveries[0].Assignee != "friddle" {
		t.Fatalf("assignee 应落真值: %+v", st2.Deliveries[0])
	}
}

// TestDeliver286RetryBackoff ②：前两次失败第三次成功——Attempts=3、终态 sent、
// Error=最近一次失败原因留账。
func TestDeliver286RetryBackoff(t *testing.T) {
	f := &flakyOutbound{fails: 2} // 前两次失败、第三次成功
	d := NewDeliveryLog(&DeliveryOptions{
		Outbound: f, RetryAttempts: 3, RetryBackoff: time.Millisecond, RetryMaxWait: 5 * time.Millisecond,
	})
	d.Deliver(TriggerRecord{Seq: 1, Type: "DocApplied", Level: "info", ReceivedAt: time.Now()},
		ExecutorBinding{Executor: ExecNotification, Target: "mail-chan"}, OriginRoute)
	deadline := time.After(3 * time.Second)
	for {
		st := d.State()
		if len(st.Deliveries) == 1 && st.Deliveries[0].Status == DeliverSent {
			r := st.Deliveries[0]
			if r.Attempts != 3 {
				t.Fatalf("重试后 attempts 应 3: %+v", r)
			}
			if r.Error != "中继拒绝" {
				t.Fatalf("应逐次留账最近失败原因: %+v", r)
			}
			if st.Sent != 1 || st.Failed != 0 {
				t.Fatalf("计数应 sent=1 failed=0（中间失败不计终态）: %+v", st)
			}
			return
		}
		select {
		case <-deadline:
			t.Fatalf("重试收敛未在时限内 sent: %+v", d.State())
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// TestDeliver286RetryExhausted ②：尝试耗尽=终态 failed，Error=最近失败原因。
func TestDeliver286RetryExhausted(t *testing.T) {
	var calls int32
	stub := failOutbound{fn: func() error { atomic.AddInt32(&calls, 1); return errors.New("恒失败") }}
	d := NewDeliveryLog(&DeliveryOptions{
		Outbound: stub, RetryAttempts: 2, RetryBackoff: time.Millisecond, RetryMaxWait: 2 * time.Millisecond,
	})
	d.Deliver(TriggerRecord{Seq: 1, Type: "DocApplied", Level: "info", ReceivedAt: time.Now()},
		ExecutorBinding{Executor: ExecNotification, Target: "mail-chan"}, OriginRoute)
	deadline := time.After(3 * time.Second)
	for {
		st := d.State()
		if st.Failed == 1 {
			r := st.Deliveries[0]
			if r.Status != DeliverFailed || r.Attempts != 2 || r.Error != "恒失败" {
				t.Fatalf("耗尽形态不符（failed/attempts=2/Error 留账）: %+v", r)
			}
			if atomic.LoadInt32(&calls) != 2 {
				t.Fatalf("实际调用应恰 2 次: %d", calls)
			}
			return
		}
		select {
		case <-deadline:
			t.Fatalf("耗尽未在时限内 failed: %+v", d.State())
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// TestDeliver286CloseCancelsBackoff ②：Close 取消退避——挂起重试的送达终局 failed 不空运行。
func TestDeliver286CloseCancelsBackoff(t *testing.T) {
	block := make(chan struct{})
	stub := failOutbound{fn: func() error { <-block; return errors.New("挂死") }}
	d := NewDeliveryLog(&DeliveryOptions{
		Outbound: stub, RetryAttempts: 5, RetryBackoff: time.Hour, RetryMaxWait: time.Hour,
	})
	d.Deliver(TriggerRecord{Seq: 1, Type: "DocApplied", Level: "info", ReceivedAt: time.Now()},
		ExecutorBinding{Executor: ExecNotification, Target: "mail-chan"}, OriginRoute)
	time.Sleep(50 * time.Millisecond) // 等首轮 Send 挂死进入
	close(block)                      // 放行首轮 → 失败 → 进小时级退避
	time.Sleep(30 * time.Millisecond)
	start := time.Now()
	d.Close() // 取消退避：不小时空运行
	if el := time.Since(start); el > 3*time.Second {
		t.Fatalf("Close 应取消退避即刻返回，实耗 %s", el)
	}
}

// failOutbound 函数注入出站桩。
type failOutbound struct{ fn func() error }

func (f failOutbound) Send(context.Context, DeliveryRecord) error { return f.fn() }

// TestDeliver286WorkerDefault ③：缺省出站协程数=4（并发化——风暴积压收敛）。
func TestDeliver286WorkerDefault(t *testing.T) {
	d := NewDeliveryLog(&DeliveryOptions{Outbound: failOutbound{fn: func() error { return nil }}})
	defer d.Close()
	if d.opts.OutboundWorkers != DefaultOutboundWorkers || DefaultOutboundWorkers != 4 {
		t.Fatalf("缺省 workers 应 4（issue #286 ③）: %d", d.opts.OutboundWorkers)
	}
}

func TestDeliveryRetiresApprovalBeforeRetry(t *testing.T) {
	out := &flakyOutbound{fails: 1}
	d := NewDeliveryLog(&DeliveryOptions{Outbound: out, RetryBackoff: time.Millisecond, RetryAttempts: 3,
		StillPending: func(DeliveryRecord) bool { return atomic.LoadInt32(&out.calls) == 0 }})
	defer d.Close()
	d.Deliver(TriggerRecord{Seq: 1, Type: "ApprovalNeeded", Level: "warn", ReceivedAt: time.Now()}, ExecutorBinding{Executor: ExecNotification, Target: Wildcard}, OriginRoute)
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		st := d.State()
		if st.Filtered == 1 {
			if st.Sent != 0 || st.Failed != 0 || st.Deliveries[0].Status != DeliverRetired || st.Deliveries[0].Attempts != 1 {
				t.Fatal(st)
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal(d.State())
}
