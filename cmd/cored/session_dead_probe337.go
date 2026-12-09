// session_dead_probe337.go —— 死会话 transcript 提前落稿（issue #337 验收「回执超时前期
// 探针：结合 #331 的 transcript 落稿面，死会话应能留下最后输出辅助定因」）。
//
// 链路：引擎 Advance 拍对 service 挂起 run 做 pid 探活（internal/workflow serviceprobe337.go
// ——死=提前 service-retry/service-timeout）。本面=桥侧伴随动作：探活判死当拍**先于**旧投影
// 翻 stale 把死会话的 transcript/宿主日志按 #331 同词形落 SessionLog（spec.note 带
// [dead-session-probe] 词形）——死会话最后输出不被重试收口覆盖丢失，run 视图可展开直接定因。
//
// 触发词形（payload["deadSessionProbe"]，#337 结构化死证据）：
//
//	{anchor, pid, reason, note}   // anchor=pid:<n> 锚原文；reason=signal 0 死词形；note=上下文
//
// 读取面：SetDeadProbeReporter 注册（装配层 main.go 桥构建后注入）——宿主/调用面经
// ReportDeadSessionProbe 上报死亡证据并触发落稿；缺席（未注册/零词形）=零翻转不动作。
//
// 边界：只落稿不翻投影（投影收口归引擎闸；本面是证据留存伴随面）；读取失败=显式
// 「transcript 未捕获」词形照落稿（#312 同口径不冒充 raw）；同 run 同节点幂等（SessionLog
// 对象名复用 sessionRawDocName——带旧 RV 覆写，重试后仍死时以最后一次证据刷新）。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// deadSessionProbePayload 死会话探活证据词形（#337 结构化死证据——引擎侧 Evidence 同源）。
type deadSessionProbePayload struct {
	Anchor string `json:"anchor"` // 会话锚原文（pid:<n> 降级锚；空=投影未回填）
	PID    int    `json:"pid,omitempty"`
	Reason string `json:"reason"` // signal 0 死词形（人话因由）
	Note   string `json:"note,omitempty"` // 上下文（触发面/挂起时长等）
}

// parseDeadSessionProbePayload 载荷解析（非 map/字段残缺=ok=false——不冒充判定）。
func parseDeadSessionProbePayload(raw any) (deadSessionProbePayload, bool) {
	m, ok := raw.(map[string]any)
	if !ok {
		return deadSessionProbePayload{}, false
	}
	anchor, _ := m["anchor"].(string)
	reason, _ := m["reason"].(string)
	if strings.TrimSpace(reason) == "" {
		return deadSessionProbePayload{}, false
	}
	pid, _ := m["pid"].(float64)
	note, _ := m["note"].(string)
	return deadSessionProbePayload{Anchor: strings.TrimSpace(anchor), PID: int(pid), Reason: strings.TrimSpace(reason), Note: strings.TrimSpace(note)}, true
}

// ReportDeadSessionProbe 死会话探活证据上报入口（#337）：落稿死会话最后输出
// （transcript/宿主日志/prompt——#331 同源读取链），SessionLog spec.note 带
// [dead-session-probe] 词形。上报是伴随动作非闸门：落稿失败只 stderr 注记不翻转收口
// （收口动作在引擎闸已发生/将发生）。run=0/node 空=noop（无定位锚不落稿）。
func (b *serviceSpawnBridge) ReportDeadSessionProbe(runN int64, node string, p deadSessionProbePayload) {
	if b == nil || b.repo == nil || runN <= 0 || strings.TrimSpace(node) == "" {
		return
	}
	b.recordDeadProbeReported()
	spawnRec := b.deadProbeSpawnRecord(runN, node)
	if spawnRec == nil {
		b.logf("service 死会话探活落稿跳过（run=%d node=%s——无拉起投影定位锚，#331 侧车路径无从拼起）", runN, node)
		return
	}
	b.archiveDeadSessionTranscript(*spawnRec, runN, node, p)
}

// deadProbeSpawnRecord 从在途/最近投影定位死会话的读取锚（LogPath/Workflow/Node/Phase——
// 侧车与 prompt 路径词形由 Workflow_Run_Node 拼；最后一条命中优先）。
func (b *serviceSpawnBridge) deadProbeSpawnRecord(runN int64, node string) *workflow.ServiceSpawnRecord {
	st := b.spawns.State()
	for i := len(st.Records) - 1; i >= 0; i-- {
		r := st.Records[i]
		if r.Run == runN && r.Node == node {
			return &r
		}
	}
	return nil
}

// archiveDeadSessionTranscript 死会话最后输出落稿（#331 同源读取链 findRawSessionSource/
// findSessionTranscript；全源缺席=显式未捕获词形照落稿，不冒充 raw——#312 同口径）。
func (b *serviceSpawnBridge) archiveDeadSessionTranscript(spawnRec workflow.ServiceSpawnRecord, runN int64, node string, p deadSessionProbePayload) {
	sessionID := p.Anchor
	if sessionID == "" {
		sessionID = spawnRec.Session // 载荷锚缺席=投影回填锚兜底（同一次拉起的锚）
	}
	srcPath, rawBytes := findRawSessionSource(spawnRec, sessionID)
	promptText := readSessionPromptText(spawnRec)
	trPath, transcript, trNote := findSessionTranscript(spawnRec, sessionID)
	if len(rawBytes) == 0 && strings.TrimSpace(transcript) == "" && strings.TrimSpace(promptText) == "" {
		if trNote == "" {
			trNote = sessionTranscriptUncapturedPrefix + "死会话侧车/宿主日志/prompt 全源缺席（会话锚=" + sessionID + "）"
		}
		b.logf("service 死会话探活 raw 全源缺席（run=%d node=%s session=%s）——落显式未捕获词形不冒充 raw（#337）: %s", runN, node, sessionID, trNote)
	}
	var promptPath string
	if promptText != "" {
		promptPath = sessionPromptPath(spawnRec)
	}
	docName := sessionRawDocName(runN, node)
	capturedAt := time.Now().UTC().Format(time.RFC3339Nano)
	// #333：死会话落稿同样写入结构化 spec.refs（从 runs 最新投影派生，与主落稿同口径）。
	latestRun := workflow.RunRecord{Run: runN, Workflow: spawnRec.Workflow}
	if b.runs != nil {
		for _, cur := range b.runs.State().Runs {
			if cur.Run == runN {
				latestRun = cur
				break
			}
		}
	}
	refs := buildSessionLogRefs(docName, latestRun, spawnRec, nil, ghOwnerOf(b.repo))
	note := fmt.Sprintf("[dead-session-probe] pid 探活=已死（%s）——死会话最后输出随探活判死提前落稿（#337：不等满挂起阈值；辅助定因）", p.Reason)
	if p.Note != "" {
		note += "；" + p.Note
	}
	content, err := buildSessionLogYAML(docName, latestRun, spawnRec,
		sessionID, srcPath, promptPath, promptText, trPath, transcript, trNote, capturedAt, string(rawBytes), refs)
	if err != nil {
		b.logf("service 死会话探活落稿序列化失败（run=%d node=%s）: %v", runN, node, err)
		return
	}
	// spec.note 词形补进 YAML（buildSessionLogYAML 无 note 键——块级追加保持字面量安全形态）。
	content = appendDeadProbeNoteYAML(content, note)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	obj := &repository.Object{Kind: "SessionLog", Scope: "global", Name: docName, Content: content}
	if old, gerr := b.repo.Get(ctx, "SessionLog", "global", docName); gerr == nil && old != nil {
		obj.ResourceVersion = old.ResourceVersion // 同对象幂等覆写（重试后仍死=刷新为最后一次证据）
	}
	if _, _, err := b.repo.Write(ctx, obj, "workflow-engine", fmt.Sprintf("dead-probe:run:%d:%s", runN, node)); err != nil {
		b.logf("service 死会话探活落稿失败（run=%d node=%s doc=%s——伴随动作不翻转收口）: %v", runN, node, docName, err)
		return
	}
	b.logf("service 死会话探活落稿完成（run=%d node=%s doc=%s session=%s src=%s bytes=%d）——死因/最后输出随 SessionLog 可查（#337）",
		runN, node, docName, sessionID, srcPath, len(rawBytes)+len(transcript)+len(promptText))
}

// appendDeadProbeNoteYAML spec.note 词形追加（yaml.Marshal 后块级插入——key 落在 spec 段尾；
// 已有 note 行=替换值，幂等不重复追加）。
func appendDeadProbeNoteYAML(content []byte, note string) []byte {
	s := string(content)
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines)+2)
	inserted := false
	for _, ln := range lines {
		if strings.HasPrefix(ln, "  note:") {
			out = append(out, deadProbeNoteLine(note))
			inserted = true
			continue
		}
		if !inserted && strings.HasPrefix(ln, "  format:") {
			out = append(out, deadProbeNoteLine(note))
			inserted = true
		}
		out = append(out, ln)
	}
	if !inserted {
		out = append(out, deadProbeNoteLine(note))
	}
	return []byte(strings.Join(out, "\n"))
}

// deadProbeNoteLine spec.note 行（引号安全词形——含冒号/括号的人话因由）。
func deadProbeNoteLine(note string) string {
	v := strings.ReplaceAll(note, `"`, `'`)
	return fmt.Sprintf("  note: %q", v)
}

// deadProbeEvidence 死证据 Evidence 文本（引擎轨迹行与载荷 reason 同源——JSON 词形可机读）。
func deadProbeEvidence(p deadSessionProbePayload) string {
	b, err := json.Marshal(map[string]any{
		"anchor": p.Anchor, "pid": p.PID, "reason": p.Reason, "note": p.Note,
		"word": "[dead-session-probe]",
	})
	if err != nil {
		return p.Reason
	}
	return string(b)
}
