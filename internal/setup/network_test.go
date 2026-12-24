package setup

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

type fakeObjects struct {
	rows map[string][]*repository.Object
}

func (f *fakeObjects) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	for _, o := range f.rows[kind] {
		if o.Scope == scope && o.Name == name {
			return o, nil
		}
	}
	return nil, nil
}

func (f *fakeObjects) List(_ context.Context, kind, _ string) ([]*repository.Object, error) {
	return f.rows[kind], nil
}

// #250 验收主链：Provider/global/host-mihomo(kind=network) + MirrorSource/global/usalong
// → 安装组件自动带 HTTPS_PROXY/NO_PROXY，且 registry mirror 被解析出来。
func TestResolveNetworkInjectsProxyAndMirror(t *testing.T) {
	svc := New("", "", nil, nil)
	svc.Objects = &fakeObjects{rows: map[string][]*repository.Object{
		"Provider": {{
			Kind: "Provider", Scope: "global", Name: "host-mihomo",
			Content: []byte(`apiVersion: core/v1
kind: Provider
metadata:
  name: host-mihomo
  scope: global
spec:
  kind: network
  trustLevel: trusted
  config:
    proxy:
      http: http://127.0.0.1:7890
      https: http://127.0.0.1:7890
      noProxy: ["localhost", "127.0.0.1", "::1"]
    dns:
      servers: ["223.5.5.5"]
`),
		}},
		"MirrorSource": {{
			Kind: "MirrorSource", Scope: "global", Name: "usalong",
			Content: []byte(`apiVersion: core/v1
kind: MirrorSource
metadata:
  name: usalong
  scope: global
spec:
  dockerRegistry: https://usalong.example.com
  npm: https://registry.npmmirror.com
`),
		}},
	}}
	nc := svc.resolveNetwork(context.Background())
	if nc.Provider != "host-mihomo" || nc.Proxy != "http://127.0.0.1:7890" {
		t.Fatalf("network provider 未解析：%+v", nc)
	}
	if nc.MirrorSource != "usalong" || nc.DockerRegistry != "https://usalong.example.com" {
		t.Fatalf("mirror source 未解析：%+v", nc)
	}
	if len(nc.NoProxy) != 3 {
		t.Fatalf("noProxy 应保留三项：%+v", nc.NoProxy)
	}
	comps := applyNetworkToComponents([]Component{
		{Name: "cored", Image: "img:1"},
		{Name: "keep", Image: "img:2", Env: []string{"HTTPS_PROXY=http://explicit:1"}},
	}, nc)
	got := strings.Join(comps[0].Env, ",")
	for _, want := range []string{"HTTP_PROXY=http://127.0.0.1:7890", "HTTPS_PROXY=http://127.0.0.1:7890", "NO_PROXY=localhost,127.0.0.1,::1"} {
		if !strings.Contains(got, want) {
			t.Fatalf("组件 env 缺 %q：%s", want, got)
		}
	}
	if !strings.Contains(strings.Join(comps[1].Env, ","), "HTTPS_PROXY=http://explicit:1") {
		t.Fatalf("组件显式声明优先，不应被覆盖：%v", comps[1].Env)
	}
}

// 没有全局对象时零注入（不编造代理）。
func TestResolveNetworkEmptyWithoutObjects(t *testing.T) {
	svc := New("", "", nil, nil)
	nc := svc.resolveNetwork(context.Background())
	if !nc.Empty() {
		t.Fatalf("无对象时应为空：%+v", nc)
	}
	if env := networkEnv(nc); len(env) != 0 {
		t.Fatalf("空配置不应产生 env：%v", env)
	}
}

// MirrorSource 独立 Kind 优先于 network Provider 内嵌 mirror（用户显式建模优先）。
func TestMirrorSourceWinsOverProviderEmbeddedMirror(t *testing.T) {
	svc := New("", "", nil, nil)
	svc.Objects = &fakeObjects{rows: map[string][]*repository.Object{
		"Provider": {{
			Kind: "Provider", Scope: "global", Name: "host-mihomo",
			Content: []byte("apiVersion: core/v1\nkind: Provider\nmetadata:\n  name: host-mihomo\nspec:\n  kind: network\n  config:\n    mirror:\n      dockerRegistry: https://embedded.example.com\n"),
		}},
		"MirrorSource": {{
			Kind: "MirrorSource", Scope: "global", Name: "usalong",
			Content: []byte("apiVersion: core/v1\nkind: MirrorSource\nmetadata:\n  name: usalong\nspec:\n  dockerRegistry: https://usalong.example.com\n"),
		}},
	}}
	nc := svc.resolveNetwork(context.Background())
	if nc.DockerRegistry != "https://usalong.example.com" || nc.MirrorSource != "usalong" {
		t.Fatalf("独立 MirrorSource 应优先：%+v", nc)
	}
}

func TestMirrorImageOnlyRewritesDockerHub(t *testing.T) {
	cases := []struct{ image, mirror, want string }{
		{"nginx:1.27", "https://usalong.example.com", "usalong.example.com/library/nginx:1.27"},
		{"library/nginx:1.27", "usalong.example.com/", "usalong.example.com/library/nginx:1.27"},
		{"docker.io/bitnami/redis:7", "usalong.example.com", "usalong.example.com/bitnami/redis:7"},
		{"ghcr.io/foo/bar:1", "usalong.example.com", "ghcr.io/foo/bar:1"},
		{"nginx:1.27", "", "nginx:1.27"},
	}
	for _, c := range cases {
		if got := mirrorImage(c.image, c.mirror); got != c.want {
			t.Fatalf("mirrorImage(%q,%q)=%q，期望 %q", c.image, c.mirror, got, c.want)
		}
	}
}

// 代理 URL 带凭据时：State 投影去 userinfo，容器 env 仍用原值（凭据只进运行时）。
func TestProxyCredentialsOnlyInEnv(t *testing.T) {
	svc := New("", "", nil, nil)
	svc.Objects = &fakeObjects{rows: map[string][]*repository.Object{
		"Provider": {{
			Kind: "Provider", Scope: "global", Name: "host-mihomo",
			Content: []byte("kind: Provider\nspec:\n  kind: network\n  config:\n    proxy:\n      http: http://user:pass@127.0.0.1:7890\n"),
		}},
	}}
	nc := svc.resolveNetwork(context.Background())
	if strings.Contains(nc.Proxy, "user:pass") {
		t.Fatalf("State 投影不应带凭据：%q", nc.Proxy)
	}
	if !strings.Contains(strings.Join(networkEnv(nc), ","), "HTTP_PROXY=http://user:pass@127.0.0.1:7890") {
		t.Fatalf("容器 env 应保留原代理地址：%v", networkEnv(nc))
	}
}

func TestMirrorSourceMixedFlatAndSpec(t *testing.T) {
	m, err := parseMirrorSource([]byte("npm: old\nspec: {npm: new, apt: apt-url, go: go-url, dockerRegistry: repo}\n"))
	if err != nil || m.Npm != "old" || m.Go != "go-url" || m.Apt != "apt-url" || m.DockerRegistry != "repo" {
		t.Fatalf("%+v %v", m, err)
	}
}
