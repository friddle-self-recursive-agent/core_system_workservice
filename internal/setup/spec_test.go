// spec_test.go —— #240 推荐组件必须是可执行规格（容器端口/卷/健康路径/镜像可探测/端口冲突）。
package setup

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type probeExec struct {
	*fakeExec
	found map[string]bool
}

func newProbe(found map[string]bool) *probeExec {
	return &probeExec{fakeExec: &fakeExec{}, found: found}
}

func (p *probeExec) ImageExists(_ context.Context, image string) (bool, error) {
	return p.found[image], nil
}

func (p *probeExec) PortPublished(_ context.Context, _ int) (bool, error) { return false, nil }

// 根因回归：nginx 容器内监听 80；推荐/提交必须写 containerPort=80，不能把宿主 18099 当容器端口。
func TestNormalizeFillsContainerPortForKnownImage(t *testing.T) {
	comps, problems := NormalizeComponents(context.Background(), []Component{
		{Name: "web", Image: "nginx:alpine", Ports: []int{18099}},
	}, newProbe(map[string]bool{"nginx:alpine": true}), func(int) bool { return true })
	if len(problems) != 0 {
		t.Fatalf("不应有硬阻塞：%v", problems)
	}
	c := comps[0]
	if c.ContainerPort != 80 {
		t.Fatalf("nginx 容器端口应补成 80（ghcr 实测 connection reset 根因）：%d", c.ContainerPort)
	}
	if c.HealthPath != "/" {
		t.Fatalf("健康路径应补缺省 /：%q", c.HealthPath)
	}
	if c.ImageState != ImageStateOK {
		t.Fatalf("镜像探测通过应标 ok：%q", c.ImageState)
	}
}

func TestNormalizeFlagsMissingImageAsHardProblem(t *testing.T) {
	comps, problems := NormalizeComponents(context.Background(), []Component{
		{Name: "cored", Image: "fio/cored:latest", Ports: []int{36711}},
	}, newProbe(map[string]bool{}), func(int) bool { return true })
	if comps[0].ImageState != ImageStateMissing {
		t.Fatalf("不存在的镜像必须标 missing：%q", comps[0].ImageState)
	}
	if len(problems) != 1 || !strings.Contains(problems[0], "fio/cored:latest") {
		t.Fatalf("不存在镜像应是硬阻塞并带镜像名：%v", problems)
	}
	if len(comps[0].Warnings) == 0 || !strings.Contains(strings.Join(comps[0].Warnings, "；"), "不存在") {
		t.Fatalf("页面要能看到可改的标红原因：%v", comps[0].Warnings)
	}
}

func TestNormalizeRemovesConflictingHostPortsButKeepsCored(t *testing.T) {
	busy := map[int]bool{80: true, 443: true, 36711: true}
	free := func(p int) bool { return !busy[p] }
	comps, problems := NormalizeComponents(context.Background(), []Component{
		{Name: "web", Image: "nginx:alpine", Ports: []int{80, 443, 18099}},
		{Name: "cored", Image: "ghcr.io/x/cored:latest", Ports: []int{36711}},
	}, newProbe(map[string]bool{"nginx:alpine": true, "ghcr.io/x/cored:latest": true}), free)
	if len(problems) != 0 {
		t.Fatalf("端口冲突是自动修正不是硬阻塞：%v", problems)
	}
	if got := comps[0].Ports; len(got) != 1 || got[0] != 18099 {
		t.Fatalf("占用端口 80/443 应从推荐中移除，只留 18099：%v", got)
	}
	if len(comps[0].Warnings) != 2 {
		t.Fatalf("每个被移除的端口都要标黄：%v", comps[0].Warnings)
	}
	if got := comps[1].Ports; len(got) != 1 || got[0] != 36711 {
		t.Fatalf("cored 自身端口是升级场景，不算冲突：%v", got)
	}
}

func TestNormalizeUnknownImageWhenNoProbe(t *testing.T) {
	comps, problems := NormalizeComponents(context.Background(), []Component{
		{Name: "web", Image: "nginx:alpine", Ports: []int{18099}},
	}, nil, nil)
	if len(problems) != 0 {
		t.Fatalf("无探测面不应假装镜像不存在：%v", problems)
	}
	if comps[0].ImageState != ImageStateUnknown {
		t.Fatalf("无探测面必须标 unknown（诚实缺口）：%q", comps[0].ImageState)
	}
}

// 提交前预检：镜像不存在时不得先写 scheme / 落任何安装状态。
func TestApplyRejectsMissingImageBeforeSchemeWrite(t *testing.T) {
	root := t.TempDir()
	scheme := root + "/scheme.yaml"
	s := New(root+"/setup.json", scheme, nil, nil)
	s.Exec = newProbe(map[string]bool{})
	s.ExecMode = "docker"
	_, err := s.Apply(context.Background(), ProviderCfg{BaseURL: "https://x/v1", APIKey: "sk-x", Model: "m"},
		"本机", "小团队", []Component{{Name: "web", Image: "fio/nginx:latest", Ports: []int{18099}}}, "auto")
	if err == nil || !strings.Contains(err.Error(), "组件不可安装") || !strings.Contains(err.Error(), "fio/nginx:latest") {
		t.Fatalf("不存在的镜像应在写状态前拒绝并点名：%v", err)
	}
	if st := s.Snapshot(); st.Phase != "Failed" || !strings.Contains(st.LastError, "fio/nginx:latest") {
		t.Fatalf("失败态应留可审的 lastError：%+v", st)
	}
}

func TestValidateComponentsEndpointShapes(t *testing.T) {
	s := New("", "", nil, nil)
	s.Exec = newProbe(map[string]bool{"nginx:alpine": true})
	mux := http.NewServeMux()
	s.Register(mux)
	body := `{"components":[{"name":"web","image":"nginx:alpine","ports":[18099]}]}`
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/setup/components/validate", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("校验端点应 200：%d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		OK         bool        `json:"ok"`
		Components []Component `json:"components"`
		Errors     []string    `json:"errors"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("回包不是 JSON：%v", err)
	}
	if !out.OK || len(out.Components) != 1 || out.Components[0].ContainerPort != 80 {
		t.Fatalf("校验回包应带规范化后的组件：%+v", out)
	}
}
