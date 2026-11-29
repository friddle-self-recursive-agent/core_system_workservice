// deployhealth_test.go —— builtin-deploy-system 健康探针/版本可见 op 的机械锚。
// 断言：①判据逐条留证；②观测不符/执行失败=ok:false（不冒充常绿）；③目标只能静态声明
// （params 临时改目标=拒）；④version 缺席=显式缺口；⑤已注册为 builtin OpsConnector。
package deployhealth

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
)

type fakeRunner struct {
	mu    sync.Mutex
	out   map[string]string
	errs  map[string]error
	calls []string
}

func (f *fakeRunner) Run(_ context.Context, binary string, args ...string) ([]byte, error) {
	key := strings.Join(append([]string{binary}, args...), " ")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, key)
	if e := f.errs[key]; e != nil {
		return []byte("partial-output"), e
	}
	if s, ok := f.out[key]; ok {
		return []byte(s), nil
	}
	return nil, fmt.Errorf("未预期的命令: %s", key)
}

func (f *fakeRunner) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

const sampleConfig = `{
  "channel": "local",
  "probes": [
    {"name":"service-active","argv":["systemctl","is-active","dsh-core-system"],"expect":"active"},
    {"name":"port-listen","argv":["ss","-ltn"],"contains":":43547"}
  ],
  "versionArgv": ["dsh","--version"],
  "timeoutSec": 1
}`

func sampleRunner() *fakeRunner {
	return &fakeRunner{
		out: map[string]string{
			"systemctl is-active dsh-core-system": "active\n",
			"ss -ltn":                             "LISTEN 0 4096 *:43547 *:*\n",
			"dsh --version":                       "dsh 1.2.3\n",
		},
		errs: map[string]error{},
	}
}

func TestDeployHealthProbeOpAggregatesEvidence(t *testing.T) {
	r := sampleRunner()
	c := New(WithRunner(r))
	if err := c.ApplyConfig([]byte(sampleConfig)); err != nil {
		t.Fatal(err)
	}
	if err := c.Probe(context.Background()); err != nil {
		t.Fatalf("声明面已有两条判据，Probe 应可达: %v", err)
	}
	out, err := c.Invoke(context.Background(), OpHealth, nil)
	if err != nil {
		t.Fatalf("healthprobe op 应可执行: %v", err)
	}
	var got struct {
		OK      bool    `json:"ok"`
		Channel string  `json:"channel"`
		Checks  []Check `json:"checks"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if !got.OK || got.Channel != "local" || len(got.Checks) != 2 {
		t.Fatalf("healthprobe 须回传逐条结论与渠道标签，得 %s", out)
	}
	for _, ch := range got.Checks {
		if !ch.OK || ch.Observed == "" || len(ch.Argv) == 0 {
			t.Fatalf("每条判据须带观测证据，得 %+v", ch)
		}
	}
	if got.Checks[0].Name != "service-active" || !strings.Contains(got.Checks[1].Observed, "43547") {
		t.Fatalf("判据观测值错位: %+v", got.Checks)
	}
	ver, err := c.Invoke(context.Background(), OpVersion, []byte(`{}`))
	if err != nil {
		t.Fatalf("version op 应可执行: %v", err)
	}
	var v struct {
		Version string `json:"version"`
		OK      bool   `json:"ok"`
	}
	if err := json.Unmarshal(ver, &v); err != nil || !v.OK || v.Version != "dsh 1.2.3" {
		t.Fatalf("version 须回读声明命令输出，得 %s err=%v", ver, err)
	}
	if len(r.seen()) != 3 {
		t.Fatalf("应恰好执行两条判据 + 一条版本命令，得 %v", r.seen())
	}
}

func TestDeployHealthProbeFailureVisible(t *testing.T) {
	r := sampleRunner()
	r.out["systemctl is-active dsh-core-system"] = "inactive\n"
	r.errs["ss -ltn"] = fmt.Errorf("exit 1")
	c := New(WithRunner(r))
	if err := c.ApplyConfig([]byte(sampleConfig)); err != nil {
		t.Fatal(err)
	}
	out, err := c.Invoke(context.Background(), OpHealth, nil)
	if err != nil {
		t.Fatalf("判据失败是结果不是调用错误: %v", err)
	}
	var got struct {
		OK     bool    `json:"ok"`
		Checks []Check `json:"checks"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got.OK {
		t.Fatalf("观测不符/命令失败必须 ok:false，得 %s", out)
	}
	if !strings.Contains(got.Checks[0].Observed, "inactive") || got.Checks[0].Error == "" {
		t.Fatalf("不符须回传观测值与原因，得 %+v", got.Checks[0])
	}
	if got.Checks[1].Error == "" || !strings.Contains(got.Checks[1].Error, "exit 1") {
		t.Fatalf("执行失败须显式上抛，得 %+v", got.Checks[1])
	}
}

func TestDeployHealthRejectsAdHocTargetAndUnknownOp(t *testing.T) {
	c := New(WithRunner(sampleRunner()))
	if err := c.ApplyConfig([]byte(sampleConfig)); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := c.Invoke(ctx, OpHealth, []byte(`{"argv":["rm","-rf","/"]}`)); err == nil {
		t.Fatal("不接受调用方临时改判据目标（防变成任意命令代理）")
	}
	if _, err := c.Invoke(ctx, "exec", nil); err == nil {
		t.Fatal("未知 op 须显式拒绝")
	}
}

func TestDeployHealthMissingDeclarationIsExplicit(t *testing.T) {
	c := New(WithRunner(sampleRunner()))
	ctx := context.Background()
	if err := c.Probe(ctx); err == nil || !strings.Contains(err.Error(), "probes") {
		t.Fatalf("零声明 Probe 须显式缺口，得 %v", err)
	}
	if _, err := c.Invoke(ctx, OpHealth, nil); err == nil || !strings.Contains(err.Error(), "probes") {
		t.Fatalf("零声明 healthprobe 须显式缺口，得 %v", err)
	}
	if err := c.ApplyConfig([]byte(`{"probes":[{"name":"n","argv":["systemctl","is-active","x"]}]}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Invoke(ctx, OpVersion, nil); err == nil || !strings.Contains(err.Error(), "versionArgv") {
		t.Fatalf("版本可见缺声明面须显式缺口，得 %v", err)
	}
}

func TestDeployHealthApplyConfigRejectsBadArgv(t *testing.T) {
	for i, raw := range []string{
		`{"probes":[{"name":"n","argv":[]}]}`,
		`{"probes":[{"name":"n","argv":["systemctl",""]}]}`,
		`{"probes":[{"name":"","argv":["true"]}]}`,
		`{"probes":[{"name":"n","argv":["true\nwhoami"]}]}`,
		`{"probes":[{"name":"n","argv":["true"]}],"versionArgv":["dsh\nrm -rf /"]}`,
	} {
		if err := New().ApplyConfig([]byte(raw)); err == nil {
			t.Fatalf("非法声明 #%d 须在装配期拒绝: %s", i, raw)
		}
	}
}

func TestDeployHealthRegisteredAsBuiltin(t *testing.T) {
	c, ok := connectors.LookupOpsConnector(TypeName)
	if !ok {
		t.Fatal("deploy-healthprobe 未注册为 builtin OpsConnector")
	}
	if !connectors.HasOp(c, OpHealth) || !connectors.HasOp(c, OpVersion) {
		t.Fatalf("注册实例须声明 healthprobe+version，得 %v", c.Ops())
	}
}
