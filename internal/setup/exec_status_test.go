// exec_status_test.go —— issue #241：execMode/execReady/execWhy 读面 + 提交前真执行就绪闸。
package setup

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// getSetup 打一次 /v1/setup/* 并解回包。
func getSetup(t *testing.T, s *Service, path string) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	mux := http.NewServeMux()
	s.Register(mux)
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s 回包不是 JSON：%v（%s）", path, err, rec.Body.String())
	}
	return out
}

// 缺省（未开 --install-exec）= 模拟模式：读面必须明确说「模拟」，不冒充真执行。
func TestExecInfoMockDefault(t *testing.T) {
	s := New("", "", nil, nil)
	mode, ready, why := s.ExecInfo()
	if mode != "mock" || ready {
		t.Fatalf("缺省应为 mock 且真执行未就绪：%s %v", mode, ready)
	}
	if !strings.Contains(why, "模拟") || !strings.Contains(why, "install-exec=docker") {
		t.Fatalf("模拟模式原因应可操作：%q", why)
	}
}

// 真执行但 socket 缺席：ready=false + 人话原因；不回显自定义 socket 路径（部署侧资产）。
func TestExecInfoDockerMissingSocket(t *testing.T) {
	custom := filepath.Join(t.TempDir(), "custom-docker.sock")
	s := New("", "", nil, nil)
	s.Exec = NewDockerExec(custom)
	s.ExecMode = "docker"
	mode, ready, why := s.ExecInfo()
	if mode != "docker" || ready {
		t.Fatalf("docker 缺 socket 应为 docker/not-ready：%s %v", mode, ready)
	}
	if !strings.Contains(why, "socket") || !strings.Contains(why, "/var/run/docker.sock") {
		t.Fatalf("原因应给出挂载提示：%q", why)
	}
	if strings.Contains(why, custom) {
		t.Fatalf("原因回显了部署侧 socket 路径：%q", why)
	}
}

// socket 可连=ready；这条用真实 unix listener 验证探针不是只看文件存在。
func TestExecInfoDockerReady(t *testing.T) {
	dir, err := os.MkdirTemp("", "st")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("建 unix listener 失败：%v", err)
	}
	defer ln.Close()
	s := New("", "", nil, nil)
	s.Exec = NewDockerExec(sock)
	s.ExecMode = "docker"
	mode, ready, why := s.ExecInfo()
	if mode != "docker" || !ready || why != "" {
		t.Fatalf("可连 socket 应 ready 且无原因：%s %v %q", mode, ready, why)
	}
}

// /v1/setup/state 与 /v1/setup/install 两个读面必须同源暴露 execMode/execReady/execWhy。
func TestSetupReadFacesExposeExec(t *testing.T) {
	custom := filepath.Join(t.TempDir(), "absent.sock")
	s := New("", "", nil, nil)
	s.Exec = NewDockerExec(custom)
	s.ExecMode = "docker"
	for _, path := range []string{"/v1/setup/state", "/v1/setup/install"} {
		out := getSetup(t, s, path)
		if out["execMode"] != "docker" {
			t.Fatalf("%s execMode=%v（want docker）", path, out["execMode"])
		}
		if out["execReady"] != false {
			t.Fatalf("%s execReady=%v（want false）", path, out["execReady"])
		}
		if why := StringOf(out["execWhy"]); !strings.Contains(why, "socket") {
			t.Fatalf("%s execWhy=%q（应含 socket 提示）", path, why)
		}
	}
}

// 真执行 socket 不可用：Apply 在写 scheme 之前就失败（不发安装），错误可操作。
func TestApplyRejectsDockerNotReady(t *testing.T) {
	root := t.TempDir()
	scheme := filepath.Join(root, "scheme.yaml")
	s := New(filepath.Join(root, "setup.json"), scheme, nil, nil)
	s.Exec = NewDockerExec(filepath.Join(root, "absent.sock"))
	s.ExecMode = "docker"
	st, err := s.Apply(t.Context(), ProviderCfg{BaseURL: "https://x/v1", APIKey: "sk-x", Model: "m"}, "本机", "小", nil, "auto")
	if err == nil || !strings.Contains(err.Error(), "真执行不可用") {
		t.Fatalf("应拒绝不ready的真执行：err=%v", err)
	}
	if st.Phase != "Failed" || !strings.Contains(st.LastError, "socket") {
		t.Fatalf("失败态未落 lastError：%+v", st)
	}
	if _, statErr := os.Stat(scheme); !os.IsNotExist(statErr) {
		t.Fatalf("预检失败不应先写 scheme：stat=%v", statErr)
	}
}

// StringOf 小工具（nil 安全）。
func StringOf(v any) string {
	s, _ := v.(string)
	return s
}
