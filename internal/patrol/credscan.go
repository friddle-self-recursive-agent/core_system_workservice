// credscan.go —— L6 Provider 明文凭据「全库周期扫描告警」（provider.md 规则 2：
// secret 只允许引用式取值，出现明文=权限系统拒绝+全库扫描告警）。
//
// 复用写面同一闸门：repository.CheckCredentialSource（=checkCredentialSource 导出形），
// 扫描与写面零第二实现漂移——凡 spec.auth.secret.source 非 secret:/env:/vault:/keychain:
// 引用式即发现。告警走既有 ApprovedNeeded 注册类型（source=core、warn、route notification/*
// ——D/core/scheme.yaml 全 agent 禁改，故不新增事件类型，注册闸门前置：未注册不发布）。
//
// 缺省关断：interval<=0 / Root 空 / Sink 缺席 / 事件类型未注册 → 零扫描零事件零副作用；
// 装配层显式构造并挂定时器才生效（与 patrol.go ReconcileTick 同纪律）。
package patrol

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// 告警事件词（与 scheme.yaml eventTypes ApprovalNeeded 行同源；source=core=巡检自产）。
const (
	CredentialAlertEventType   = schemelib.EventTypeApprovalNeeded
	CredentialAlertEventSource = "core"
	CredentialAlertLevel       = "warn"
)

// CredentialFinding 一条明文凭据发现（path=docsRoot 相对路径，slash 分隔）。
type CredentialFinding struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	Scope  string `json:"scope"`
	Name   string `json:"name"`
	Detail string `json:"detail"`
}

// CredentialScanResult 一轮扫描结果（机械对账锚点：扫了多少文件、命中几条、实发几条告警）。
type CredentialScanResult struct {
	At        time.Time           `json:"at"`
	Files     int                 `json:"files"`
	Scanned   int                 `json:"scanned"`
	Findings  []CredentialFinding `json:"findings"`
	Published int                 `json:"published"`
}

// CredentialSink 告警出站口（*eventbus.Bus 满足；nil=只出结果不投递）。
type CredentialSink interface {
	Publish(*eventbus.Event) error
}

// CredentialScanner 全库凭据明文扫描器（并发安全；零值不可用——经 NewCredentialScanner 构建）。
type CredentialScanner struct {
	Root     string
	Scheme   *scheme.Scheme
	Sink     CredentialSink
	Interval time.Duration

	mu   sync.Mutex
	last CredentialScanResult
}

// NewCredentialScanner 构建扫描器（Root 空/Interval<=0=关断）。
func NewCredentialScanner(root string, sch *scheme.Scheme, sink CredentialSink, interval time.Duration) *CredentialScanner {
	return &CredentialScanner{Root: root, Scheme: sch, Sink: sink, Interval: interval}
}

// Enabled 是否开启：interval>0 ∧ Root 非空 ∧ Sink 在场 ∧ 事件类型已注册（注册闸门前置）。
func (c *CredentialScanner) Enabled() bool {
	if c == nil || strings.TrimSpace(c.Root) == "" || c.Interval <= 0 || c.Sink == nil || c.Scheme == nil {
		return false
	}
	_, err := c.Scheme.LookupEventType(CredentialAlertEventType)
	return err == nil
}

// Run 周期扫描主循环（ctx 取消即退场；关断=零事件零扫描）。
func (c *CredentialScanner) Run(ctx context.Context) {
	if !c.Enabled() {
		return
	}
	tk := time.NewTicker(c.Interval)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			_, _ = c.Scan(ctx) // 扫描失败不中断下一轮（可丢语义，下一轮照常）
		}
	}
}

// LastScan 最近一轮结果快照。
func (c *CredentialScanner) LastScan() CredentialScanResult {
	if c == nil {
		return CredentialScanResult{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.last
	r.Findings = append([]CredentialFinding(nil), c.last.Findings...)
	return r
}

// Scan 一轮全库扫描：遍历 Root 下 .yaml/.yml（忽略 .git），逐文件走写面同闸，
// 命中即产出发现 + 自产告警事件（类型未注册时不发事件，发现照常投影）。
func (c *CredentialScanner) Scan(ctx context.Context) (CredentialScanResult, error) {
	res := CredentialScanResult{At: time.Now()}
	if c == nil || strings.TrimSpace(c.Root) == "" {
		return res, nil // 关断面：零扫描零发现
	}
	registered := c.Scheme != nil
	if registered {
		if _, err := c.Scheme.LookupEventType(CredentialAlertEventType); err != nil {
			registered = false
		}
	}
	walkErr := filepath.WalkDir(c.Root, func(path string, d os.DirEntry, ferr error) error {
		if ferr != nil {
			return ferr
		}
		if ctx != nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if ext != ".yaml" && ext != ".yml" {
			return nil
		}
		res.Files++
		raw, err := os.ReadFile(path)
		if err != nil {
			return err // IO 错误=整轮失败（诚实暴露，不静默跳过）
		}
		doc := credentialDocNode(raw)
		if doc == nil {
			return nil // 不可解析/非映射=本闸不判（结构校验归 scheme/apply）
		}
		kind := scalarField(doc, "kind")
		if !hasSecretSource(doc) {
			return nil // 无凭据声明=不适用（零误报）
		}
		res.Scanned++
		checkErr := repository.CheckCredentialSource(kind, doc)
		if kind != schemelib.KindProvider && checkErr == nil {
			// 非 Provider 对象的 spec.auth.secret.source 同样按凭据闸口径判（全库面）——
			// 传 Provider 复用同闸，避免「换个 kind 藏明文」的漂移绕过。
			checkErr = repository.CheckCredentialSource(schemelib.KindProvider, doc)
		}
		if checkErr == nil {
			return nil
		}
		{
			rel, _ := filepath.Rel(c.Root, path)
			scope, name := credentialAnchor(doc, d.Name())
			f := CredentialFinding{Path: filepath.ToSlash(rel), Kind: kind, Scope: scope, Name: name, Detail: checkErr.Error()}
			res.Findings = append(res.Findings, f)
			if c.Sink != nil && registered {
				evt := &eventbus.Event{
					Type:     CredentialAlertEventType,
					Source:   CredentialAlertEventSource,
					Involved: "Provider/" + scope + "/" + name,
					DedupKey: "credential:" + f.Path + ":" + shortHash(f.Path+f.Detail),
					Level:    CredentialAlertLevel,
				}
				if c.Sink.Publish(evt) == nil {
					res.Published++
				}
			}
		}
		return nil
	})
	c.mu.Lock()
	c.last = res
	c.mu.Unlock()
	return res, walkErr
}

// credentialDocNode 取文档根映射节点（YAML 全文 / MD frontmatter 两形态同源）。
func credentialDocNode(raw []byte) *yaml.Node {
	text := string(raw)
	if strings.HasPrefix(text, "---") {
		lines := strings.Split(text, "\n")
		for i := 1; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == "---" {
				var node yaml.Node
				if yaml.Unmarshal([]byte(strings.Join(lines[1:i], "\n")), &node) != nil || len(node.Content) == 0 {
					return nil
				}
				if node.Content[0].Kind == yaml.MappingNode {
					return node.Content[0]
				}
				return nil
			}
		}
	}
	var node yaml.Node
	if yaml.Unmarshal(raw, &node) != nil || len(node.Content) == 0 {
		return nil
	}
	if node.Content[0].Kind != yaml.MappingNode {
		return nil
	}
	return node.Content[0]
}

// scalarField 映射取标量字符串（缺席/非标量=空）。
func scalarField(m *yaml.Node, key string) string {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key && m.Content[i+1].Kind == yaml.ScalarNode {
			return strings.TrimSpace(m.Content[i+1].Value)
		}
	}
	return ""
}

// hasSecretSource spec.auth.secret.source 是否在场（在场的文档才进闸——Writing 面同结构）。
func hasSecretSource(doc *yaml.Node) bool {
	for i, key := range []string{"spec", "auth", "secret", "source"} {
		var next *yaml.Node
		for j := 0; j+1 < len(doc.Content); j += 2 {
			if doc.Content[j].Value == key {
				next = doc.Content[j+1]
				break
			}
		}
		if next == nil {
			return false
		}
		if i == 3 {
			return true // source 在场即可（值形态由凭据闸判，不在此预断）
		}
		if next.Kind != yaml.MappingNode {
			return false
		}
		doc = next
	}
	return false
}

// credentialAnchor 告警 involved 锚（metadata.scope/name 优先，缺席用文件名兜底——
// 绝不发明假对象名，只做事件 involved 三段投影）。
func credentialAnchor(doc *yaml.Node, filename string) (scope, name string) {
	var meta *yaml.Node
	for i := 0; i+1 < len(doc.Content); i += 2 {
		if doc.Content[i].Value == "metadata" && doc.Content[i+1].Kind == yaml.MappingNode {
			meta = doc.Content[i+1]
			break
		}
	}
	if meta != nil {
		scope = scalarField(meta, "scope")
		name = scalarField(meta, "name")
	}
	if scope == "" {
		scope = "global"
	}
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename))
	}
	return scope, name
}

func shortHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])[:12]
}
