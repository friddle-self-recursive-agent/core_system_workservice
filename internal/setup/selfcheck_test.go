// selfcheck_test.go —— #248 docker 组透传 + 新实例自管自检。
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
	"syscall"
	"testing"
)

func unixDockerStub(t *testing.T, h http.HandlerFunc) (*DockerExec, string, func()) {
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
	return NewDockerExec(sock), sock, func() { srv.Close(); _ = os.Remove(sock) }
}

func TestCreateContainerAddsSocketGIDToGroupAdd(t *testing.T) {
	var create map[string]any
	d, sock, done := unixDockerStub(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/containers/create" {
			http.NotFound(w, r)
			return
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &create)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"Id":"cid-1"}`))
	})
	defer done()

	st, err := os.Stat(sock)
	if err != nil {
		t.Fatal(err)
	}
	wantGID := int(st.Sys().(*syscall.Stat_t).Gid)
	c := Component{
		Name: "cored", Image: "ghcr.io/x/cored:1",
		Volumes: []string{"cored-docs:/data/docs", "/var/run/docker.sock:/var/run/docker.sock"},
	}
	if _, err := d.createContainer(context.Background(), c, "cored-inst-cored"); err != nil {
		t.Fatalf("createContainer 失败：%v", err)
	}
	hostCfg, _ := create["HostConfig"].(map[string]any)
	groups, _ := hostCfg["GroupAdd"].([]any)
	if len(groups) != 1 || groups[0] != strconv.Itoa(wantGID) {
		t.Fatalf("GroupAdd 必须是运行期 socket gid=%d（不写死）：%v", wantGID, hostCfg["GroupAdd"])
	}
}

func TestCreateContainerWithoutSocketHasNoGroupAdd(t *testing.T) {
	var create map[string]any
	d, _, done := unixDockerStub(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &create)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"Id":"cid-2"}`))
	})
	defer done()
	c := Component{Name: "web", Image: "nginx:alpine", Volumes: []string{"web-data:/usr/share/nginx/html"}}
	if _, err := d.createContainer(context.Background(), c, "cored-inst-web"); err != nil {
		t.Fatal(err)
	}
	hostCfg, _ := create["HostConfig"].(map[string]any)
	if _, ok := hostCfg["GroupAdd"]; ok {
		t.Fatalf("不挂 docker socket 的容器不应补 GroupAdd：%v", hostCfg["GroupAdd"])
	}
}

func TestMountsDockerSocket(t *testing.T) {
	if !mountsDockerSocket([]string{"x:/data", "/var/run/docker.sock:/var/run/docker.sock"}) {
		t.Fatal("应识别 docker socket 挂载")
	}
	if mountsDockerSocket([]string{"/var/run/docker.sock:/other"}) {
		t.Fatal("挂到别的容器路径不算")
	}
	if mountsDockerSocket(nil) {
		t.Fatal("空卷列表不应命中")
	}
}

func stateServer(t *testing.T, body map[string]any) (*httptest.Server, int) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/setup/state" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(body)
	}))
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	return srv, port
}

func TestSelfManageCheckPassesWhenNewInstanceExecReady(t *testing.T) {
	srv, port := stateServer(t, map[string]any{"execMode": "docker", "execReady": true, "execWhy": ""})
	defer srv.Close()
	s := New("", "", nil, nil)
	msg, err := s.selfManageCheck(context.Background(), Component{Name: "cored", Ports: []int{port}})
	if err != nil || !strings.Contains(msg, "新实例可自管：是") {
		t.Fatalf("execReady=true 应通过：msg=%q err=%v", msg, err)
	}
}

func TestSelfManageCheckFailsWithExecWhy(t *testing.T) {
	srv, port := stateServer(t, map[string]any{
		"execMode": "docker", "execReady": false, "execWhy": "连不上 Docker Engine——检查 docker 服务与 socket 挂载",
	})
	defer srv.Close()
	s := New("", "", nil, nil)
	_, err := s.selfManageCheck(context.Background(), Component{Name: "cored", Ports: []int{port}})
	if err == nil || !strings.Contains(err.Error(), "新实例可自管：否") || !strings.Contains(err.Error(), "连不上 Docker Engine") {
		t.Fatalf("execReady=false 必须失败并带原因：%v", err)
	}
}

func TestSelfManageCheckUnreachableIsFailure(t *testing.T) {
	srv, port := stateServer(t, map[string]any{"execReady": true})
	srv.Close()
	s := New("", "", nil, nil)
	_, err := s.selfManageCheck(context.Background(), Component{Name: "cored", Ports: []int{port}})
	if err == nil || !strings.Contains(err.Error(), "新实例可自管：否") {
		t.Fatalf("读不到新实例必须如实失败：%v", err)
	}
}

func TestBuildStepsAddsSelfManageCheckForSelfInstallOnly(t *testing.T) {
	steps := BuildSteps([]Component{SelfInstallTemplate("")})
	found := false
	for _, s := range steps {
		if s.ID == "cored/selfcheck" && s.Phase == "Verifying" {
			found = true
		}
	}
	if !found {
		t.Fatalf("自装模板装完必须有自管自检步：%+v", steps)
	}
	plain := BuildSteps([]Component{{Name: "nginx", Image: "nginx:alpine"}})
	for _, s := range plain {
		if s.ID == "nginx/selfcheck" {
			t.Fatalf("普通组件不应有自管自检步：%+v", plain)
		}
	}
	up := SelfInstallTemplate("")
	up.Upgrade = true
	for _, s := range BuildSteps([]Component{up}) {
		if s.ID == "cored/selfcheck" {
			t.Fatalf("升级由助手/新进程收口，不应在旧进程里加自管自检步：%+v", BuildSteps([]Component{up}))
		}
	}
}
