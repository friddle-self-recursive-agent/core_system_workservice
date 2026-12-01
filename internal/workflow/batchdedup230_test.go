// batchdedup230_test.go —— issue #230 验收：批触发事件按 dedupKey 分组，不再被父 run join 误吞。
package workflow

import (
	"bytes"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

func batch230Rec(dedup string, at time.Time) TriggerRecord {
	return TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", DedupKey: dedup,
		Involved: "Repository/global/core_system_workservice", Route: "workflows/gh-issue-trigger",
		Owner: "global", ReceivedAt: at,
	}
}

func batch230Bind() ExecutorBinding {
	return ExecutorBinding{Executor: ExecWorkflow, Target: "gh-issue-trigger"}
}

// 验收句 1：连续两次发不同 dedupKey 的批事件，必须各起一个 run。
// 既有的在途父 run 也不能把「另一个批次」join 掉（17:37 零 run 的回归锚）。
func Test230DifferentBatchDedupKeysEachStartRun(t *testing.T) {
	r := NewRunLog(&RunOptions{})
	t0 := time.Date(2026, 12, 1, 17, 37, 0, 0, time.UTC)

	r.StartRun(batch230Rec("batch-incubator-1", t0), batch230Bind())
	r.StartRun(batch230Rec("batch-incubator-2", t0.Add(time.Second)), batch230Bind())

	st := r.State()
	if len(st.Runs) != 2 || st.Started != 2 {
		t.Fatalf("不同 dedupKey 的两条批事件应各起一个 run：runs=%d started=%d", len(st.Runs), st.Started)
	}
	if st.BatchJoined != 0 {
		t.Fatalf("批事件不应走父 run join（issue #230）：batchJoined=%d", st.BatchJoined)
	}
	if st.BatchDeduped != 0 {
		t.Fatalf("不同 dedupKey 不应被分组去重：batchDeduped=%d", st.BatchDeduped)
	}
}

// 验收句 2：同 dedupKey 第二次才应被吞；吞掉必须留下可见计数与最近锚。
func Test230SameBatchDedupKeySwallowedVisible(t *testing.T) {
	r := NewRunLog(&RunOptions{})
	t0 := time.Date(2026, 12, 1, 17, 37, 0, 0, time.UTC)

	r.StartRun(batch230Rec("batch-incubator-1796146700", t0), batch230Bind())
	r.StartRun(batch230Rec("batch-incubator-1796146700", t0.Add(time.Minute)), batch230Bind())

	st := r.State()
	if len(st.Runs) != 1 || st.Started != 1 {
		t.Fatalf("同 dedupKey 窗口内第二次应被吞：runs=%d started=%d", len(st.Runs), st.Started)
	}
	if st.BatchDeduped != 1 {
		t.Fatalf("被吞次数应可见：batchDeduped=%d", st.BatchDeduped)
	}
	if len(st.BatchDedups) != 1 {
		t.Fatalf("最近被吞锚应可见：%+v", st.BatchDedups)
	}
	if got := st.BatchDedups[0]; got.Key != "batch-incubator-1796146700" || got.Type != "GhIssueEvent" {
		t.Fatalf("被吞锚词形不符：%+v", got)
	}
}

// 窗口外同键=下一批（不永吞）；负值窗口=分组去重关断。
func Test230BatchDedupWindowExpiresOrDisabled(t *testing.T) {
	r := NewRunLog(&RunOptions{})
	t0 := time.Date(2026, 12, 1, 17, 37, 0, 0, time.UTC)
	r.StartRun(batch230Rec("batch-incubator-1", t0), batch230Bind())
	r.StartRun(batch230Rec("batch-incubator-1", t0.Add(11*time.Minute)), batch230Bind())
	if st := r.State(); len(st.Runs) != 2 || st.BatchDeduped != 0 {
		t.Fatalf("窗口外同键应放行下一批：runs=%d deduped=%d", len(st.Runs), st.BatchDeduped)
	}

	off := NewRunLog(&RunOptions{ParentDedupWindow: -1})
	off.StartRun(batch230Rec("batch-incubator-1", t0), batch230Bind())
	off.StartRun(batch230Rec("batch-incubator-1", t0.Add(time.Second)), batch230Bind())
	if st := off.State(); len(st.Runs) != 2 || st.BatchDeduped != 0 {
		t.Fatalf("负值窗口应关断分组去重：runs=%d deduped=%d", len(st.Runs), st.BatchDeduped)
	}
}

// 有 issue 尾段的单 issue 事件与 timer 入口保持 #227 join 口径，不被 #230 改坏。
func Test230IssueAnchoredStillJoins(t *testing.T) {
	r := NewRunLog(&RunOptions{})
	t0 := time.Date(2026, 12, 1, 17, 37, 0, 0, time.UTC)
	first := batch230Rec("gh-issue:core_system_workservice:230", t0)
	first.Involved = "Repository/global/core_system_workservice#230"
	r.StartRun(first, batch230Bind())
	second := batch230Rec("gh-issue:core_system_workservice:229", t0.Add(time.Second))
	second.Involved = "Repository/global/core_system_workservice#229"
	r.StartRun(second, batch230Bind())

	if st := r.State(); len(st.Runs) != 1 || st.BatchJoined != 1 {
		t.Fatalf("有 issue 锚仍应 join 同批父 run：runs=%d joined=%d", len(st.Runs), st.BatchJoined)
	}
}

// 验收句 3（现场可见性）：17:37 的复盘痛点是「日志里什么都没有」。受理侧必须留
// batch-accepted 行且带 run 序号，丢弃侧留 dropped: dedup-group 行——两条行互斥，
// 三条现场路径（事件没到 / 被分组吞 / 已受理 run=N）才可判。同时校验词形不放大：
// 单 issue 事件与 timer 入口不落批事件行。
func Test230BatchAcceptAndDropLogLines(t *testing.T) {
	var buf bytes.Buffer
	prevOut, prevFlags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
	})

	r := NewRunLog(&RunOptions{})
	t0 := time.Date(2026, 12, 1, 17, 37, 0, 0, time.UTC)

	r.StartRun(batch230Rec("batch-incubator-A", t0), batch230Bind())
	r.StartRun(batch230Rec("batch-incubator-B", t0.Add(time.Second)), batch230Bind())
	r.StartRun(batch230Rec("batch-incubator-B", t0.Add(2*time.Second)), batch230Bind())

	out := buf.String()
	if got := strings.Count(out, "batch-accepted"); got != 2 {
		t.Fatalf("异键两条批事件应各落一行受理行：got=%d log=%q", got, out)
	}
	if !strings.Contains(out, "run=1") || !strings.Contains(out, "run=2") {
		t.Fatalf("受理行须带 run 序号回指 runs 查询面：%q", out)
	}
	if got := strings.Count(out, "dropped: dedup-group"); got != 1 {
		t.Fatalf("同键第二次应恰好落一行丢弃行：got=%d log=%q", got, out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "dropped: dedup-group") && strings.Contains(line, "batch-incubator-A") {
			t.Fatalf("异 dedupKey 不得被吞（丢弃行指向 A）：%q", line)
		}
	}

	// 词形不放大：单 issue 锚与 timer 入口不落批事件的两条行。
	buf.Reset()
	single := batch230Rec("gh-issue:core_system_workservice:230", t0)
	single.Involved = "Repository/global/core_system_workservice#230"
	r.StartRun(single, batch230Bind())
	timer := batch230Rec("timer-resync-1", t0.Add(3*time.Second))
	timer.Involved = "Workflow/global/gh-issue-trigger"
	r.StartRun(timer, batch230Bind())
	if got := buf.String(); got != "" {
		t.Fatalf("单 issue / timer 入口不应落批事件行：%q", got)
	}
}

// 验收句 1/2 的接线级回归（issue #230 现场路径）：事件走真实总线和 TriggerHub 派发，
// 而不是直接调 StartRun。异 dedupKey 必须各起一个 run；同 dedupKey（总线窗口外、
// 引擎分组窗口内）只起一个，且在 run 查询面留下 batchDeduped 锚。
func Test230BatchEventsThroughHubEachDedupKeyStartsRun(t *testing.T) {
	b := eventbus.NewBus(&eventbus.Options{DedupWindow: time.Nanosecond}) // 让同键也到引擎闸，测分组口径本身
	runs := NewRunLog(&RunOptions{})
	h := NewTriggerHub(nil)
	h.BindRuns(runs)
	h.WireExecutor(ExecWorkflow)
	defer h.AttachDispatch(b, []scheme.DispatchRule{
		{On: "GhIssueEvent", For: "any", Dispatch: "workflows/gh-issue-trigger"},
	})()

	publish := func(dedup string) {
		t.Helper()
		ev := eventbus.Event{
			Type: "GhIssueEvent", Source: "human", Level: "info",
			Involved: "Repository/global/core_system_workservice", DedupKey: dedup,
		}
		if err := b.Publish(&ev); err != nil {
			t.Fatalf("发布批事件 %s: %v", dedup, err)
		}
	}

	// 异键两次 = 两个批次，各起一个 run（17:37 零 run 的接线级回归锚）。
	publish("batch-incubator-100")
	publish("batch-incubator-200")
	waitState(t, h, 2)
	st := runs.State()
	if len(st.Runs) != 2 || st.Started != 2 {
		t.Fatalf("异 dedupKey 的两条批事件应各起一个 run：runs=%d started=%d", len(st.Runs), st.Started)
	}
	if st.BatchJoined != 0 || st.BatchDeduped != 0 {
		t.Fatalf("异键不应走 join/分组去重：joined=%d deduped=%d", st.BatchJoined, st.BatchDeduped)
	}

	// 同键第二次（总线窗口已过）= 同批次重复：只保留一个 run，丢弃可见。
	time.Sleep(2 * time.Millisecond)
	publish("batch-incubator-300")
	time.Sleep(2 * time.Millisecond)
	publish("batch-incubator-300")
	waitState(t, h, 4)
	st = runs.State()
	if len(st.Runs) != 3 || st.Started != 3 {
		t.Fatalf("同 dedupKey 第二次应被吞（只保留首个 run）：runs=%d started=%d", len(st.Runs), st.Started)
	}
	if st.BatchDeduped != 1 || len(st.BatchDedups) != 1 {
		t.Fatalf("被吞必须可见：batchDeduped=%d drops=%+v", st.BatchDeduped, st.BatchDedups)
	}
	if got := st.BatchDedups[0]; got.Key != "batch-incubator-300" || got.Involved != "Repository/global/core_system_workservice" {
		t.Fatalf("被吞锚词形不符：%+v", got)
	}
}
