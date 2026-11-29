// h5_credscan_test.go —— L6 全库凭据明文周期扫描可证伪单测：明文必检出+告警，
// 引用式零误报，非 Provider 藏明文同样检出，未注册事件类型不发明事件，缺省关断。
package patrol

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

type h5CredSink struct{ events []*eventbus.Event }

func (s *h5CredSink) Publish(e *eventbus.Event) error {
	cp := *e
	s.events = append(s.events, &cp)
	return nil
}

const h5CredScheme = `apiVersion: core/v1
kind: Scheme
metadata: {name: h5-cred, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Provider, builtin: true, storage: global/providers/<name>.yaml}
  eventTypes:
    - {type: ApprovalNeeded, source: "permission|core", defaultLevel: warn, dedup: "<rule>:<obj>", route: notification/*}
`

const h5NoCredScheme = `apiVersion: core/v1
kind: Scheme
metadata: {name: h5-nocred, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Provider, builtin: true, storage: global/providers/<name>.yaml}
  eventTypes:
    - {type: ReconcileTick, source: core, defaultLevel: info, dedup: "reconcile:<at>", route: dead-letter}
`

func h5CredScanner(t *testing.T, files map[string]string, rawScheme string, interval time.Duration) (*CredentialScanner, *h5CredSink) {
	t.Helper()
	root := t.TempDir()
	for p, c := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("建目录: %v", err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatalf("写文件: %v", err)
		}
	}
	sch, err := scheme.Load([]byte(rawScheme))
	if err != nil {
		t.Fatalf("载入 scheme: %v", err)
	}
	sink := &h5CredSink{}
	return NewCredentialScanner(root, sch, sink, interval), sink
}

func TestH5CredentialPlaintextDetectedAndAlerted(t *testing.T) {
	c, sink := h5CredScanner(t, map[string]string{
		"global/providers/bad.yaml": `apiVersion: core/v1
kind: Provider
metadata: {name: bad, scope: global}
spec:
  auth:
    secret: {source: "ghp_literal_secret_value"}
`,
	}, h5CredScheme, time.Minute)
	if !c.Enabled() {
		t.Fatal("扫描器应开启")
	}
	res, err := c.Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if res.Files != 1 || res.Scanned != 1 || len(res.Findings) != 1 || res.Published != 1 {
		t.Fatalf("明文凭据扫描结果不符：%+v", res)
	}
	if !strings.Contains(res.Findings[0].Detail, "auth.secret.source") {
		t.Fatalf("发现未复用写面凭据闸判定：%+v", res.Findings[0])
	}
	if len(sink.events) != 1 || sink.events[0].Type != CredentialAlertEventType ||
		sink.events[0].Source != CredentialAlertEventSource || sink.events[0].Involved != "Provider/global/bad" ||
		!strings.HasPrefix(sink.events[0].DedupKey, "credential:") {
		t.Fatalf("告警事件形态不符：%+v", sink.events)
	}
	if last := c.LastScan(); len(last.Findings) != 1 || last.Published != 1 {
		t.Fatalf("LastScan 不可观测：%+v", last)
	}
}

func TestH5CredentialReferenceZeroFindings(t *testing.T) {
	c, sink := h5CredScanner(t, map[string]string{
		"global/providers/good.yaml": `apiVersion: core/v1
kind: Provider
metadata: {name: good, scope: global}
spec:
  auth:
    secret: {source: "secret:gh-token"}
`,
	}, h5CredScheme, time.Minute)
	res, err := c.Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if res.Files != 1 || len(res.Findings) != 0 || len(sink.events) != 0 {
		t.Fatalf("引用式凭据应零发现零告警：%+v", res)
	}
}

func TestH5CredentialPlaintextUnderOtherKindDetected(t *testing.T) {
	c, _ := h5CredScanner(t, map[string]string{
		"global/workservices/ws/workservice.yaml": `apiVersion: core/v1
kind: WorkService
metadata: {name: ws, scope: global}
spec:
  auth:
    secret: {source: "plaintext-under-other-kind"}
`,
	}, h5CredScheme, time.Minute)
	res, err := c.Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(res.Findings) != 1 || !strings.Contains(res.Findings[0].Detail, "plaintext-under-other-kind") {
		t.Fatalf("换 kind 藏明文未被检出：%+v", res)
	}
}

func TestH5CredentialUnregisteredTypeNoEventStillFinding(t *testing.T) {
	c, sink := h5CredScanner(t, map[string]string{
		"global/providers/bad.yaml": `apiVersion: core/v1
kind: Provider
metadata: {name: bad, scope: global}
spec:
  auth:
    secret: {source: "literal-secret"}
`,
	}, h5NoCredScheme, time.Minute)
	if c.Enabled() {
		t.Fatal("未注册告警类型时扫描器应关断")
	}
	res, err := c.Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(res.Findings) != 1 || res.Published != 0 || len(sink.events) != 0 {
		t.Fatalf("未注册不发明事件、发现照常：%+v", res)
	}
}

func TestH5CredentialDisabledByDefault(t *testing.T) {
	c, sink := h5CredScanner(t, map[string]string{}, h5CredScheme, 0)
	if c.Enabled() {
		t.Fatal("interval=0 应缺省关断")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.Run(ctx) // 关断面：零扫描零事件（不阻塞）
	res, _ := c.Scan(context.Background())
	if res.Files != 0 || len(sink.events) != 0 {
		t.Fatalf("关断却产生扫描/事件：%+v", res)
	}
}
