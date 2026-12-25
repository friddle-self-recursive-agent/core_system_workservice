// Package agentquestions —— 智能体提问（ask_user_question）的持久账 + 答案格式化。
//
// 设计目标（2026-12-17 用户令「这个逻辑一直没走通，一定要走通」）：
//
//	① 持久化：问题不随进程重启丢失（与 sessionchat 同款 <dir>/<id>.json 原子写）；
//	② 双来源：sessionchat（core 会话转录折叠）与 ConnectOps Agent Interface（worker
//	   问询上报）共用同一账与同一答案格式化器——「人机协同 → 智能体提问」一个面板读全；
//	③ 答案格式化：answers → 结构化 prompt 段（供 workflow 续行 / session 注入），
//	   选项映射回 label 描述，自定义答案显式标注（零编造）。
//
// 纯函数零 HTTP（node/Go 直测）；存储原子写；并发由调用方锁（apiserver 侧 s.mu 同款）。
package agentquestions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"
)

// Question 一道结构化问题（与 ask_user_question 载荷同形态，session.md §9.2）。
type Question struct {
	ID          string           `json:"id"`
	Question    string           `json:"question"`
	Header      string           `json:"header,omitempty"`
	Detail      string           `json:"detail,omitempty"`
	Options     []QuestionOption `json:"options,omitempty"`
	MultiSelect bool             `json:"multiSelect,omitempty"`
}

type QuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// AnswerItem 一条答案（与 chatFaces.answerQuestion / dsh userQuestions.answer 同形态）。
type AnswerItem struct {
	ID       string   `json:"id"`
	Selected []string `json:"selected,omitempty"`
	Custom   string   `json:"custom,omitempty"`
}

// Source 问题来源（session=core 会话；connector=ConnectOps Agent Interface 上报）。
type Source string

const (
	SourceSession   Source = "session"
	SourceConnector Source = "connector"
	SourceLifecycle Source = "lifecycle"
)

// Record 一条提问账（一个 callId 一条；answers 入库即 settled）。
type Record struct {
	ContextSummary string       `json:"contextSummary,omitempty"`
	Plan           string       `json:"plan,omitempty"`
	Stage          string       `json:"stage,omitempty"`
	Attempt        string       `json:"attempt,omitempty"`
	Executor       string       `json:"executor,omitempty"`
	Pod            string       `json:"pod,omitempty"`
	Target         string       `json:"target,omitempty"`
	Action         string       `json:"action,omitempty"`
	AgentSessionID string       `json:"agentSessionId,omitempty"`
	Preflight      bool         `json:"preflight,omitempty"`
	CallID         string       `json:"callId"`
	Source         Source       `json:"source"`
	SessionID      string       `json:"sessionId,omitempty"`     // session 来源=会话锚（点击跳转）
	SessionTitle   string       `json:"sessionTitle,omitempty"`  // 会话/任务标题
	Workspace      string       `json:"workspace,omitempty"`     // 工作区目录（展示用）
	Agent          string       `json:"agent,omitempty"`         // connector 来源=AgentRef
	Connector      string       `json:"connector,omitempty"`     // connector 名称（connectops-agent-*）
	Op             string       `json:"op,omitempty"`            // 发起的 op（或 reply op 提示）
	ResumeKey      string       `json:"resumeKey,omitempty"`     // CLI sessionId / 续行锚
	TerminalRoute  string       `json:"terminalRoute,omitempty"` // 终端续行入口（?agent-terminal=run/name）
	OpenBrowser    bool         `json:"openBrowser,omitempty"`   // 是否默认允许/提示打开浏览器或终端续行
	Run            int64        `json:"run,omitempty"`           // connector 来源=workflow run（续行锚）
	Workflow       string       `json:"workflow,omitempty"`
	Node           string       `json:"node,omitempty"`
	Questions      []Question   `json:"questions"`
	Answers        []AnswerItem `json:"answers,omitempty"` // 非空=settled
	AnswerText     string       `json:"answerText,omitempty"`
	AnsweredBy     string       `json:"answeredBy,omitempty"`
	Resumed        bool         `json:"resumed,omitempty"`
	ResumeError    string       `json:"resumeError,omitempty"`
	AskAt          int64        `json:"askAt"`
	AnswerAt       int64        `json:"answerAt,omitempty"`
	ExpiresAt      int64        `json:"expiresAt,omitempty"` // 迟答窗口（0=不限）
}

// Settled 该提问是否已有答案批。
func (r *Record) Settled() bool { return len(r.Answers) > 0 }

// Expired 迟答窗口已过（0=不限时）。
func (r *Record) Expired(now time.Time) bool {
	return r.ExpiresAt > 0 && now.UnixMilli() > r.ExpiresAt
}

// Store 持久账（dir 为空=纯内存）。Key=CallID。
type Store struct {
	mu      sync.Mutex
	dir     string
	all     map[string]*Record
	waiters map[string][]chan *Record
	now     func() time.Time
	// OnPending 新问询挂起登记回调（human-collab.md §4 透传缺口收口——2026-12-17 用户令「智能体
	// 提问也要到得了 user 的通知流」）：Put 落一条 pending（未 settled）记录后同步回调，
	// 装配层据此自产 AgentQuestionAsked 事件进总线（route notification/*——声明面随行）。
	// 回调内部不得再调本 Store（零重入）；nil=不回调（旧装配零翻转）。回调返回不阻断记账
	// （事件是通知不是事实——事实在账）。
	OnPending func(rec *Record)
}

// New 构建账（dir 为空=纯内存，重启即丢）。
func New(dir string) *Store {
	s := &Store{
		dir:     dir,
		all:     map[string]*Record{},
		waiters: map[string][]chan *Record{},
		now:     time.Now,
	}
	s.load()
	return s
}

// SetNow 测试注水时刻。
func (s *Store) SetNow(f func() time.Time) { s.now = f }

func safeFileName(callID string) string {
	clean := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			return r
		}
		return '_'
	}, callID)
	if clean == "" || clean == "." || clean == ".." || strings.Contains(clean, "..") || len(clean) > 80 {
		sum := sha256.Sum256([]byte(callID))
		return "q-" + hex.EncodeToString(sum[:12])
	}
	return clean
}

func (s *Store) pathOf(callID string) string {
	if s.dir == "" {
		return ""
	}
	return filepath.Join(s.dir, safeFileName(callID)+".json")
}

func (s *Store) load() {
	if s.dir == "" {
		return
	}
	ents, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		buf, err := os.ReadFile(filepath.Join(s.dir, e.Name()))
		if err != nil {
			continue
		}
		var rec Record
		if err := json.Unmarshal(buf, &rec); err != nil || rec.CallID == "" {
			continue
		}
		s.all[rec.CallID] = &rec
	}
}

func (s *Store) persist(rec *Record) error {
	p := s.pathOf(rec.CallID)
	if p == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	buf, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, buf, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// Put 记录/更新一条提问（同 CallID 覆盖；调用方决定覆盖语义——上报幂等）。
func (s *Store) Put(rec *Record) error {
	if rec == nil || rec.CallID == "" {
		return fmt.Errorf("提问账缺 callId")
	}
	if rec.AskAt == 0 && s.now != nil {
		rec.AskAt = s.now().UnixMilli()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if prior := s.all[rec.CallID]; prior != nil && (prior.Attempt != "" || rec.Attempt != "") {
		if prior.Source != rec.Source || prior.Plan != rec.Plan || prior.Run != rec.Run || prior.Node != rec.Node || prior.Attempt != rec.Attempt || prior.Target != rec.Target || prior.Action != rec.Action || !reflect.DeepEqual(prior.Questions, rec.Questions) {
			return fmt.Errorf("callId 已属于另一请求")
		}
		return nil
	}
	// A caller cannot supply an authoritative model summary.
	rec.ContextSummary = ""
	if err := s.persist(rec); err != nil {
		return err
	}
	s.all[rec.CallID] = rec
	// 挂起登记即透传（锁外语义无效——回调在持锁区间内同步执行：回调零重入 Store 即无死锁；
	// 事件发布是可丢通知，失败不回滚记账）。
	if s.OnPending != nil && !rec.Settled() {
		s.OnPending(rec)
	}
	return nil
}

// Get 读一条（缺席=nil）。settled/expired 记录保留在账（已决记录面可读）。
func (s *Store) Get(callID string) *Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.all[callID]; r != nil {
		snapshot := *r
		return &snapshot
	}
	return nil
}

// Settle 落答案批（未在账/已 settled=错误；已过期=拒绝迟答并返回记录供 closed 形态）。
func (s *Store) Settle(callID string, answers []AnswerItem) (*Record, error) {
	return s.SettleBy(callID, answers, "")
}

// SettleBy 落答案批并记作答主体与格式化文本，同时唤醒所有正在等待该 callId 的续行方。
func (s *Store) SettleBy(callID string, answers []AnswerItem, answeredBy string) (*Record, error) {
	s.mu.Lock()
	rec, ok := s.all[callID]
	if !ok {
		s.mu.Unlock()
		return nil, fmt.Errorf("询问不在账（callId=%s）", callID)
	}
	if rec.Settled() {
		s.mu.Unlock()
		return rec, fmt.Errorf("该询问已作答（callId=%s）", callID)
	}
	now := s.now()
	if rec.Expired(now) {
		s.mu.Unlock()
		return rec, fmt.Errorf("迟答窗口已过（callId=%s）", callID)
	}
	next := *rec
	rec = &next
	rec.Answers = answers
	rec.AnswerText = AnswerText(rec, answers)
	rec.AnsweredBy = strings.TrimSpace(answeredBy)
	rec.AnswerAt = now.UnixMilli()
	err := s.persist(rec)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	s.all[callID] = rec
	chans := s.waiters[callID]
	delete(s.waiters, callID)
	clone := *rec
	s.mu.Unlock()
	if err == nil {
		for _, ch := range chans {
			select {
			case ch <- &clone:
			default:
			}
			close(ch)
		}
	}
	return rec, err
}

// Withdraw 关闭一条因计划被取代而失效的提问：不选任何选项，只留说明与操作者，
// 因此没有续行方能把它当成恢复决定消费。已作答或不在账的记录原样保留。
func (s *Store) Withdraw(callID, note, by string) error {
	s.mu.Lock()
	rec, ok := s.all[callID]
	if !ok || rec.Settled() {
		s.mu.Unlock()
		return nil
	}
	next := *rec
	rec = &next
	rec.Answers = make([]AnswerItem, 0, len(rec.Questions))
	for _, q := range rec.Questions {
		rec.Answers = append(rec.Answers, AnswerItem{ID: q.ID, Custom: strings.TrimSpace(note)})
	}
	rec.AnswerText = AnswerText(rec, rec.Answers)
	rec.AnsweredBy = strings.TrimSpace(by)
	rec.AnswerAt = s.now().UnixMilli()
	err := s.persist(rec)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	s.all[callID] = rec
	chans := s.waiters[callID]
	delete(s.waiters, callID)
	clone := *rec
	s.mu.Unlock()
	for _, ch := range chans {
		select {
		case ch <- &clone:
		default:
		}
		close(ch)
	}
	return nil
}

// MarkResumed 记录续行结果（成功或显式失败原因），并落盘。
func (s *Store) MarkResumed(callID string, resumed bool, resumeErr string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.all[callID]
	if !ok {
		return fmt.Errorf("询问不在账（callId=%s）", callID)
	}
	rec.Resumed = resumed
	rec.ResumeError = strings.TrimSpace(resumeErr)
	return s.persist(rec)
}

// HasWaiter 是否有活着的续行方正在等待该 callId（用于决定是否走异步续行回调）。
func (s *Store) HasWaiter(callID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.waiters[callID]) > 0
}

// Wait 挂起等待 callId 被作答；若已 settled 直接返回，若过期或 ctx 取消则返回错误。
func (s *Store) Wait(ctx context.Context, callID string) (*Record, error) {
	s.mu.Lock()
	rec, ok := s.all[callID]
	if !ok {
		s.mu.Unlock()
		return nil, fmt.Errorf("询问不在账（callId=%s）", callID)
	}
	if rec.Settled() {
		clone := *rec
		s.mu.Unlock()
		return &clone, nil
	}
	now := s.now()
	if rec.Expired(now) {
		s.mu.Unlock()
		return nil, fmt.Errorf("迟答窗口已过（callId=%s）", callID)
	}
	ch := make(chan *Record, 1)
	s.waiters[callID] = append(s.waiters[callID], ch)
	var deadline <-chan time.Time
	var timer *time.Timer
	if rec.ExpiresAt > 0 {
		rem := time.Until(time.UnixMilli(rec.ExpiresAt))
		if rem <= 0 {
			rem = time.Millisecond
		}
		timer = time.NewTimer(rem)
		deadline = timer.C
	}
	s.mu.Unlock()

	cleanup := func() {
		if timer != nil {
			timer.Stop()
		}
		s.mu.Lock()
		list := s.waiters[callID]
		for i, c := range list {
			if c == ch {
				s.waiters[callID] = append(list[:i], list[i+1:]...)
				break
			}
		}
		if len(s.waiters[callID]) == 0 {
			delete(s.waiters, callID)
		}
		s.mu.Unlock()
	}

	select {
	case settled, ok := <-ch:
		if timer != nil {
			timer.Stop()
		}
		if !ok || settled == nil {
			return nil, fmt.Errorf("询问等待通道提前关闭（callId=%s）", callID)
		}
		return settled, nil
	case <-deadline:
		cleanup()
		return nil, fmt.Errorf("迟答窗口已过（callId=%s）", callID)
	case <-ctx.Done():
		cleanup()
		return nil, ctx.Err()
	}
}

// Pending 未作答且未过期的提问（按 askAt 降序；limit<=0=全量）。
func (s *Store) Pending(limit int) []*Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	out := make([]*Record, 0, len(s.all))
	for _, rec := range s.all {
		if !rec.Settled() && !rec.Expired(now) {
			snapshot := *rec
			out = append(out, &snapshot)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AskAt > out[j].AskAt })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// Decided 已决记录（settled 或 expired；按 answerAt/askAt 降序）。
func (s *Store) Decided(limit int) []*Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	out := make([]*Record, 0, len(s.all))
	for _, rec := range s.all {
		if rec.Settled() || rec.Expired(now) {
			out = append(out, rec)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].AnswerAt, out[j].AnswerAt
		if a == 0 {
			a = out[i].ExpiresAt
		}
		if b == 0 {
			b = out[j].ExpiresAt
		}
		return a > b
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}
