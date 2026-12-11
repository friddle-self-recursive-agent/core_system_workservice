// netcheck_test.go —— #249 网络配置透传 + 新实例内网络自检。
package setup

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// dockerStub 用 unix socket 起一个假的 Docker Engine（只实现本测试用到的端点）。
func dockerStub(t *testing.T, h http.HandlerFunc) (*DockerExec, func()) {
	t.Helper()
	dir := t.TempDir()
	sock := filepath.Join(dir, "docker.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("建 unix listener 失败：%v", err)
	}
	srv := httptest.NewUnstartedServer(h)
	srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	return NewDockerExec(sock), func() { srv.Close(); _ = os.Remove(sock) }
}

func TestCreateContainerCarriesExtraHostsEnvAndNetworks(t *testing.T) {
	var create map[string]any
	var connected string
	d, done := dockerStub(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/containers/create":
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &create)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"Id":"cid-1"}`))
		case strings.HasPrefix(r.URL.Path, "/networks/") && strings.HasSuffix(r.URL.Path, "/connect"):
			b, _ := io.ReadAll(r.Body)
			connected = string(b)
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	})
	defer done()

	c := Component{
		Name: "cored", Image: "ghcr.io/x/cored:1", NetworkMode: "bridge",
		Env:           []string{"TZ=Asia/Shanghai", "HTTPS_PROXY=http://127.0.0.1:7890"},
		ExtraHosts:    []string{"magpie.tools.<yicoson-domain>:127.0.0.1"},
		ExtraNetworks: []string{"core-net"},
	}
	id, err := d.createContainer(context.Background(), c, "cored-inst-cored")
	if err != nil || id != "cid-1" {
		t.Fatalf("createContainer id=%q err=%v", id, err)
	}
	hostCfg, _ := create["HostConfig"].(map[string]any)
	if hostCfg == nil {
		t.Fatalf("缺 HostConfig：%v", create)
	}
	hosts, _ := hostCfg["ExtraHosts"].([]any)
	if len(hosts) != 1 || hosts[0] != "magpie.tools.<yicoson-domain>:127.0.0.1" {
		t.Fatalf("ExtraHosts 未透传到 HostConfig：%v", hostCfg["ExtraHosts"])
	}
	env, _ := create["Env"].([]any)
	if len(env) != 2 || env[1] != "HTTPS_PROXY=http://127.0.0.1:7890" {
		t.Fatalf("Env 未透传到容器：%v", create["Env"])
	}
	if !strings.Contains(connected, `"Container":"cid-1"`) {
		t.Fatalf("额外网络未接入：%q", connected)
	}
}

func TestNormalizeNetworkSpecDropsBadEntriesAndHostNetworks(t *testing.T) {
	comps, problems := NormalizeComponents(context.Background(), []Component{{
		Name: "cored", Image: "img:1", NetworkMode: "host",
		ExtraHosts:    []string{"magpie.tools.<yicoson-domain>:127.0.0.1", "not-a-host-entry"},
		ExtraNetworks: []string{"core-net"},
	}}, nil, nil)
	if len(problems) != 0 {
		t.Fatalf("网络配置错误应是标黄不是硬阻塞：%v", problems)
	}
	c := comps[0]
	if len(c.ExtraHosts) != 1 || c.ExtraHosts[0] != "magpie.tools.<yicoson-domain>:127.0.0.1" {
		t.Fatalf("非法 extraHosts 应被丢弃：%v", c.ExtraHosts)
	}
	if len(c.ExtraNetworks) != 0 {
		t.Fatalf("host 模式不应保留 extraNetworks：%v", c.ExtraNetworks)
	}
	joined := strings.Join(c.Warnings, "；")
	if !strings.Contains(joined, "extraHosts") || !strings.Contains(joined, "host") {
		t.Fatalf("丢弃/忽略项必须标黄：%v", c.Warnings)
	}
}

// #465 回归锚：占位符 host（含 <>，Docker 不校验 host 段）必须保留；IP 段非法的条目
// 逐条丢弃，不得把合法项一并清空（存量 bug：整集变空）。
func TestNormalizeExtraHostsKeepsPlaceholderHostDropsBadIP(t *testing.T) {
	comps, _ := NormalizeComponents(context.Background(), []Component{{
		Name: "cored", Image: "img:1",
		ExtraHosts: []string{
			"magpie.tools.<yicoson-domain>:127.0.0.1", // 合法：host 段任意非空白，IP 段合法
			"api.example.com:[::1]",                   // 合法：IPv6 括号形式
			"bad.example.com:not-an-ip",               // 非法：IP 段不是 IP
			"no-colon-entry",                          // 非法：没有 host:ip 形式
		},
	}}, nil, nil)
	got := comps[0].ExtraHosts
	want := []string{"magpie.tools.<yicoson-domain>:127.0.0.1", "api.example.com:[::1]"}
	if len(got) != len(want) {
		t.Fatalf("应保留合法占位符/IPv6 条目、只丢非法项：got=%v want=%v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("条目 %d 不符：got=%v want=%v", i, got, want)
		}
	}
}

func TestProbeNetworkAnyHTTPResponseMeansReachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Fatalf("应探测 baseUrl+/models：%s", r.URL.Path)
		}
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer srv.Close()

	s := New("", "", nil, nil)
	res := s.probeNetwork(context.Background(), srv.URL+"/v1", false)
	if !res.OK || res.Status != http.StatusUnauthorized {
		t.Fatalf("401 证明网络通，应 ok=true/status=401：%+v", res)
	}

	closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := closed.URL
	closed.Close()
	bad := s.probeNetwork(context.Background(), closedURL+"/v1", false)
	if bad.OK || !strings.Contains(bad.Error, "网络未通") {
		t.Fatalf("传输失败必须标网络未通：%+v", bad)
	}
	if empty := s.probeNetwork(context.Background(), "", false); empty.OK {
		t.Fatalf("空 baseUrl 不能判通过：%+v", empty)
	}
}

func TestSelfNetworkCheckRunsInsideNewInstance(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/setup/netcheck" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_ = json.NewEncoder(w).Encode(NetCheckResult{OK: true, Target: "https://magpie.tools.<yicoson-domain>:18080/v1/models", Status: 200, LatencyMS: 12})
	}))
	defer srv.Close()

	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	d := &DockerExec{}
	msg, err := d.SelfNetworkCheck(context.Background(), Component{Name: "cored", Ports: []int{port}},
		"https://magpie.tools.<yicoson-domain>:18080/v1", false)
	if err != nil || !strings.Contains(msg, "网络自检通过（新实例内）") {
		t.Fatalf("新实例内自检应通过：msg=%q err=%v", msg, err)
	}
	if got["baseUrl"] != "https://magpie.tools.<yicoson-domain>:18080/v1" {
		t.Fatalf("自检请求应带配置的 baseUrl：%v", got)
	}
}

func TestSelfNetworkCheckFailureCarriesNetworkUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(NetCheckResult{OK: false, Error: "网络未通：dial tcp 203.0.113.220:18080: i/o timeout"})
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	d := &DockerExec{}
	_, err := d.SelfNetworkCheck(context.Background(), Component{Name: "cored", Ports: []int{port}}, "https://x/v1", false)
	if err == nil || !strings.Contains(err.Error(), "网络未通") {
		t.Fatalf("自检失败必须带网络未通原因：%v", err)
	}
}

func TestSelfNetworkCheckOldImageFallsBackToInstallerProbe(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	d := &DockerExec{}
	msg, err := d.SelfNetworkCheck(context.Background(), Component{Name: "cored", Ports: []int{port}}, upstream.URL+"/v1", false)
	if err != nil || !strings.Contains(msg, "旧镜像改由安装器进程探测") {
		t.Fatalf("旧镜像应回退安装器探测并标注位置：msg=%q err=%v", msg, err)
	}
}

func TestComponentOfVerificationStepKeepsPorts(t *testing.T) {
	comps := []Component{{Name: "cored", SelfInstall: true, Ports: []int{36711}}}
	for _, id := range []string{"cored/pull", "cored/up", "cored/health", "cored/netcheck", "cored/selfcheck", "cored/cleanup"} {
		c := componentOfLocked(comps, id)
		if c.Name != "cored" || len(c.Ports) != 1 || c.Ports[0] != 36711 {
			t.Fatalf("步骤 %s 必须解析回原组件（否则网络自检没有端口可打）：%+v", id, c)
		}
	}
}

func TestBuildStepsAddsNetCheckForSelfInstallOnly(t *testing.T) {
	steps := BuildSteps([]Component{SelfInstallTemplate("")})
	found := false
	for _, s := range steps {
		if s.ID == "cored/netcheck" && s.Phase == "Verifying" {
			found = true
		}
	}
	if !found {
		t.Fatalf("自装模板装完必须有网络自检步：%+v", steps)
	}
	plain := BuildSteps([]Component{{Name: "nginx", Image: "nginx:alpine"}})
	for _, s := range plain {
		if s.ID == "nginx/netcheck" {
			t.Fatalf("普通组件不应有网络自检步：%+v", plain)
		}
	}
}
