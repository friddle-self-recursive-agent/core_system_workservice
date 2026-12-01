// Package ghwatch —— GitHub Issue 事件源内置化（2026-11-30 用户裁决：
// 「gh 改成 cored 内置 scheme 读取配置。cored 自动拉起 event。在调用 gh-connect 的命令获得。
// 其中循环肯定是 workflow 自己内部遍历 event 来的。其中有修改、记录 timer、触发 event、
// 再调用 connectOps 的命令或 cli 获得完整数据。service systemctl 管理的都去掉」）。
//
// 职责边界（与外部 gh-watch 桥同语义、零引擎旁路）：
//   - scheme 读取配置：spec.runtime.ghIssueWatch（interval/repos/label/state/seenPath/
//     owner/maxPerPoll/pollTimeout/mode）——不读则不启动（关断=零轮询零事件，规则 10 保险丝同款）；
//   - 内部 timer 到点触发：patrol.Ticker/heartbeat 同款装配范式；
//   - 数据经 connectops 契约：connectors.LookupOpsConnector("connectops-gh") Invoke
//     "issue-list"（cli 或 http 由 ConnectorOps config.mode 声明——声明值注入零明文）；
//   - 事件进总线同一条主干：source=connector（scheme eventTypes GhIssueEvent 行 source
//     声明同源——服务侧判定审计事实）、dedupKey=gh-issue:<repo>:<num>（scheme 行同源）、
//     involved=Repository/global/<repo>#<num>（watch 桥同词形）；进程内存幂等集 +
//     可选 seen 文件持久化（重启不重放老 issue）。
//
// 关断纪律：connectops-gh 缺席 / issue-list 不在声明集 / scheme 未注册 GhIssueEvent /
// runtime.ghIssueWatch 缺席——任一即不启动，缺口经 stderr 装配锚可见（fail-closed）。
package ghwatch

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// SchemeConfigKey scheme spec.runtime 下的配置键（用户裁决「scheme 读取配置」）。
const SchemeConfigKey = "ghIssueWatch"

// EventType 事件类型（scheme eventTypes GhIssueEvent 行注册名同源，零新类型）。
const EventType = "GhIssueEvent"

// EventSource 服务侧判定恒 connector（scheme GhIssueEvent 行 source=connector 同源）。
const EventSource = "connector"

// ConnectorName 数据面连接器（cored 不 import 连接器仓——经注册表契约取用）。
const ConnectorName = "connectops-gh"

// DedupKey scheme GhIssueEvent 行声明词形 gh-issue:<repo>:<num>。
func DedupKey(repo string, number int) string {
	return fmt.Sprintf("gh-issue:%s:%d", repo, number)
}

// Config scheme runtime.ghIssueWatch 声明（全部可配，缺省保守）。
type Config struct {
	Interval string   `json:"interval,omitempty" yaml:"interval,omitempty"` // 轮询间隔（Go duration；空=不启动）
	Repos    []string `json:"repos,omitempty" yaml:"repos,omitempty"`       // 仓名列表（必填非空才启动）
	Label    string   `json:"label,omitempty" yaml:"label,omitempty"`       // 只产带此标签的 issue（空=不过滤）
	State    string   `json:"state,omitempty" yaml:"state,omitempty"`       // issue 状态过滤（缺省 open）
	SeenPath string   `json:"seenPath,omitempty" yaml:"seenPath,omitempty"` // 幂等状态文件（空=仅进程内存）
	Owner    string   `json:"owner,omitempty" yaml:"owner,omitempty"`       // org（连接器 config.owner 已注入时可不填）
	// MaxPerPoll 单轮最多发布事件数（防首次启动重放风暴；0=缺省 20）。
	MaxPerPoll int `json:"maxPerPoll,omitempty" yaml:"maxPerPoll,omitempty"`
	// PollTimeout 单拍数据面时限（Go duration；0=缺省 30s——cli 通道零自超时、http 通道
	// client 超时随声明可长可短，单拍无界=挂死整个轮询 ticker（#205 连拍失败根因半边）；
	// 到点取消=本拍显式失败下一拍照常，间隔节奏不丢拍）。
	PollTimeout string `json:"pollTimeout,omitempty" yaml:"pollTimeout,omitempty"`
}

// ghIssueWatchConfig 从 scheme spec.runtime 读 ghIssueWatch 声明（缺席=零值=关断）。
func ghIssueWatchConfig(runtime map[string]any) (Config, bool) {
	raw, ok := runtime[SchemeConfigKey]
	if !ok {
		return Config{}, false
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return Config{}, false
	}
	cfg := Config{}
	if v, ok := m["interval"].(string); ok {
		cfg.Interval = v
	}
	if v, ok := m["repos"].([]any); ok {
		for _, r := range v {
			if rs, ok := r.(string); ok && strings.TrimSpace(rs) != "" {
				cfg.Repos = append(cfg.Repos, strings.TrimSpace(rs))
			}
		}
	}
	if v, ok := m["label"].(string); ok {
		cfg.Label = v
	}
	if v, ok := m["state"].(string); ok {
		cfg.State = v
	}
	if v, ok := m["seenPath"].(string); ok {
		cfg.SeenPath = v
	}
	if v, ok := m["owner"].(string); ok {
		cfg.Owner = v
	}
	if v, ok := m["maxPerPoll"].(int); ok {
		cfg.MaxPerPoll = v
	}
	if v, ok := m["pollTimeout"].(string); ok {
		cfg.PollTimeout = v
	}
	return cfg, true
}

// Lister 数据面（connectops-gh issue-list 经 OpsConnector 契约；测试可替身）。
type Lister interface {
	Issues(ctx context.Context, repo, state string) ([]IssueRef, error)
}

// IssueRef 事件指针集（事件只带指针不带内容——event.md 规则 2；judge 经 connectops
// issue-list/issue-get 取全文，既有 op 语义）。
type IssueRef struct {
	Repo   string   `json:"repo"`
	Number int      `json:"number"`
	State  string   `json:"state"`
	Title  string   `json:"title"`
	Labels []string `json:"labels"`
}

// connectorLister connectops-gh issue-list 契约适配（owner 由连接器 config.owner 注入时
// params 不带 owner——Invoke 内补全；显式 Owner 声明值优先）。
type connectorLister struct {
	c     connectors.OpsConnector
	owner string
}

// NewConnectorLister 以注册表连接器构造 Lister（c 缺席=false）。
func NewConnectorLister(c connectors.OpsConnector, owner string) (Lister, bool) {
	if c == nil {
		return nil, false
	}
	ops := c.Ops()
	ok := false
	for _, o := range ops {
		if o == "issue-list" {
			ok = true
			break
		}
	}
	if !ok {
		return nil, false
	}
	return &connectorLister{c: c, owner: owner}, true
}

// issue-list 响应行（连接器声明形状——issue-list op result）。
type issueListRow struct {
	Number int    `json:"number"`
	State  string `json:"state"`
	Title  string `json:"title"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
}

// Issues invoke connectops-gh issue-list（op 语义同 gh-watch 桥消费面）。
func (l *connectorLister) Issues(ctx context.Context, repo, state string) ([]IssueRef, error) {
	params := map[string]any{"repo": repo, "state": state}
	if l.owner != "" {
		params["owner"] = l.owner
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	out, err := l.c.Invoke(ctx, "issue-list", raw)
	if err != nil {
		return nil, fmt.Errorf("connectops-gh invoke 失败（通道词以声明 mode 为准——错误词内含通道事实）: %w", err)
	}
	var rows []issueListRow
	if err := json.Unmarshal(out, &rows); err != nil {
		return nil, fmt.Errorf("issue-list 响应不可解析: %w", err)
	}
	refs := make([]IssueRef, 0, len(rows))
	for _, it := range rows {
		labels := make([]string, 0, len(it.Labels))
		for _, lb := range it.Labels {
			labels = append(labels, lb.Name)
		}
		refs = append(refs, IssueRef{Repo: repo, Number: it.Number, State: it.State, Title: it.Title, Labels: labels})
	}
	return refs, nil
}

// seenState 幂等账（seen[dedupKey]=首产时间；与外部桥同形——迁移零改造）。
type seenState struct {
	Seen map[string]string `json:"seen"`
}

// Watcher 内置事件源（cored 装配层持有；零值不可用，经 New 构建）。
type Watcher struct {
	bus   *eventbus.Bus
	sch   *scheme.Scheme
	list  Lister
	cfg   Config
	state string // seen 文件路径（空=仅内存）

	mu   sync.Mutex
	seen map[string]string
}

// RuntimeMap scheme runtime 直读（装配层传 sch.Spec.Runtime 的快照——Scheme 锁内部管理，
// 装配层在启动单线程窗口读取，零并发写面）。
func RuntimeMap(s *scheme.Scheme) map[string]any {
	if s == nil {
		return nil
	}
	return s.Spec.Runtime
}

// Enabled 装配判据：scheme 配置在案 ∧ interval 可解析 ∧ repos 非空 ∧ 数据面可用 ∧
// GhIssueEvent 已注册（任一缺席=不启动，缺口由装配锚 stderr 可见）。
func Enabled(runtime map[string]any, sch *scheme.Scheme, reg func(string) (connectors.OpsConnector, bool)) (Config, Lister, bool) {
	cfg, ok := ghIssueWatchConfig(runtime)
	if !ok || strings.TrimSpace(cfg.Interval) == "" || len(cfg.Repos) == 0 {
		return Config{}, nil, false
	}
	if _, err := time.ParseDuration(cfg.Interval); err != nil {
		return Config{}, nil, false
	}
	if cfg.PollTimeout != "" {
		if _, err := time.ParseDuration(cfg.PollTimeout); err != nil {
			return Config{}, nil, false
		}
	}
	c, ok := reg(ConnectorName)
	if !ok {
		return Config{}, nil, false
	}
	list, ok := NewConnectorLister(c, cfg.Owner)
	if !ok {
		return Config{}, nil, false
	}
	if sch != nil {
		if _, err := sch.LookupEventType(EventType); err != nil {
			return Config{}, nil, false
		}
	}
	return cfg, list, true
}

// New 构建 Watcher（装载 seen 文件；损坏=显式错误由装配锚可见，不悄悄清零）。
func New(bus *eventbus.Bus, sch *scheme.Scheme, list Lister, cfg Config, statePath string) (*Watcher, error) {
	w := &Watcher{bus: bus, sch: sch, list: list, cfg: cfg, state: statePath,
		seen: map[string]string{}}
	if statePath != "" {
		data, err := os.ReadFile(statePath)
		if err == nil {
			var st seenState
			if err := json.Unmarshal(data, &st); err != nil {
				return nil, fmt.Errorf("ghwatch: seen 文件损坏: %w", err)
			}
			if st.Seen != nil {
				w.seen = st.Seen
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	return w, nil
}

// Interval 轮询间隔（Enabled 已验可解析；防御性再断）。
func (w *Watcher) Interval() time.Duration {
	d, err := time.ParseDuration(w.cfg.Interval)
	if err != nil || d <= 0 {
		return time.Minute
	}
	return d
}

// save 落盘（temp+rename 原子；空路径=仅内存）。
func (w *Watcher) save() {
	if w.state == "" {
		return
	}
	st := seenState{Seen: w.seen}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(w.state), 0o755)
	tmp := w.state + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, w.state)
}

// PollBudget 单拍数据面时限（#205：cli 通道零自超时、http 通道 client 超时随声明面漂移——
// 单拍无界=挂死轮询 ticker 零食入；缺省 30s 给足 issue-list 常规秒级余量，显式声明可覆盖）。
func (w *Watcher) PollBudget() time.Duration {
	if strings.TrimSpace(w.cfg.PollTimeout) == "" {
		return 30 * time.Second
	}
	d, err := time.ParseDuration(w.cfg.PollTimeout)
	if err != nil || d <= 0 {
		return 30 * time.Second
	}
	return d
}

// PollOnce 一轮扫描发布（返回本拍新产事件 dedupKey；发布失败不落 seen——下拍重试）。
func (w *Watcher) PollOnce(ctx context.Context) ([]string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	budget := w.PollBudget()
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	state := w.cfg.State
	if state == "" {
		state = "open"
	}
	repos := append([]string(nil), w.cfg.Repos...)
	sort.Strings(repos)
	max := w.cfg.MaxPerPoll
	if max <= 0 {
		max = 20
	}
	var out []string
	for _, repo := range repos {
		refs, err := w.list.Issues(ctx, repo, state)
		if err != nil {
			return out, fmt.Errorf("issue-list repo=%s: %w（%s）", repo, err, channelDiagnosis())
		}
		sort.Slice(refs, func(i, j int) bool { return refs[i].Number < refs[j].Number })
		for _, it := range refs {
			if w.cfg.Label != "" && !hasLabel(it.Labels, w.cfg.Label) {
				continue
			}
			key := DedupKey(it.Repo, it.Number)
			if _, ok := w.seen[key]; ok {
				continue
			}
			if len(out) >= max {
				return out, nil
			}
			involved := fmt.Sprintf("Repository/%s/%s#%d", "global", it.Repo, it.Number)
			et, err := w.sch.LookupEventType(EventType)
			if err != nil {
				return out, err
			}
			e := eventbus.Event{
				Type:     EventType,
				Source:   EventSource,
				Involved: involved,
				DedupKey: key,
				Level:    et.DefaultLevel,
			}
			if err := w.bus.Publish(&e); err != nil {
				return out, fmt.Errorf("publish %s: %w", key, err)
			}
			w.seen[key] = time.Now().UTC().Format(time.RFC3339)
			out = append(out, key)
		}
	}
	w.save()
	return out, nil
}

// Run 常驻轮询（ctx 取消退场；单拍失败只记 stderr，下一拍照常到点）。失败行旁挂
// 进程内通道事实（#205 方向 1/3：mode+gh CLI 在缺席+token 在缺席——不再让「http 超时」
// 一句孤立词形误导方向；缺口事实本进程自证，零跨进程探查）。
func (w *Watcher) Run(ctx context.Context, logf func(string, ...any)) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	t0 := time.Now()
	t := time.NewTicker(w.Interval())
	defer t.Stop()
	// #205 连续失败熔断/退避：单拍超时修完仍可能每拍都超时（通道硬缺口如 gh CLI 缺席）——
	// 连拍全失败零恢复=loop 食入的另一半。连败≥3 跳拍退避（interval×2^k，封顶 10min），
	// 成功即归零；熔断只延拍不杀 loop（退避期间 ticker 照常到点，跳过数据面）。
	failStreak := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if failStreak >= 3 {
				backoff := w.Interval() * time.Duration(1<<uint(failStreak-2))
				if backoff > 10*time.Minute {
					backoff = 10 * time.Minute
				}
				if time.Since(t0) < backoff {
					continue
				}
			}
			t0 = time.Now()
			keys, err := w.PollOnce(ctx)
			if err != nil {
				failStreak++
				if failStreak == 3 {
					logf("ghwatch: 连败 %d 拍=熔断退避（跳拍 interval×2^k 封顶 10min；通道面 %s）", failStreak, channelDiagnosis())
				}
				logf("ghwatch: 本拍失败（已发布 %d 条；连败 %d；下拍重试；通道面 %s）: %v", len(keys), failStreak, channelDiagnosis(), err)
				continue
			}
			failStreak = 0
			if len(keys) > 0 {
				logf("ghwatch: 本拍发布 %d 条: %v", len(keys), keys)
			}
		}
	}
}

// channelDiagnosis 连接器通道事实一行（缺口自证零网络探查——执行面：mode 声明词 +
// gh CLI 是否在 PATH + GH_TOKEN env 是否在场；只出事实词形零值不落日志，provider.md 规则 2）。
// 本进程 env 即 cored 进程 env——cli 报 http 误导的根因在这里一眼可见。
func channelDiagnosis() string {
	mode := ""
	if c, ok := connectors.LookupOpsConnector(ConnectorName); ok {
		if m, ok := c.(interface{ ConfigSnapshot() map[string]any }); ok {
			if v, _ := m.ConfigSnapshot()["mode"].(string); v != "" {
				mode = v
			}
		}
	}
	if mode == "" {
		mode = "cli(缺省)"
	}
	cli := "在册"
	if _, err := exec.LookPath("gh"); err != nil {
		cli = "缺席（mode:cli 将显式失败）"
	}
	token := "缺席"
	if os.Getenv("GH_TOKEN") != "" {
		token = "在场"
	}
	return fmt.Sprintf("mode=%s gh CLI=%s GH_TOKEN=%s", mode, cli, token)
}

func hasLabel(labels []string, want string) bool {
	for _, l := range labels {
		if l == want {
			return true
		}
	}
	return false
}
