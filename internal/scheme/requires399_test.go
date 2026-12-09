package scheme

import (
	"reflect"
	"strings"
	"testing"
)

// TestInstallArgvTable #399 律五：安装命令表单点声明（argv 对象化零 shell 内联）。
func TestInstallArgvTable(t *testing.T) {
	look := func(bin string) (string, error) {
		if bin == "apt-get" {
			return "/usr/bin/apt-get", nil
		}
		return "", &lookupErr{}
	}
	got := InstallArgv("docker", "linux", look)
	if !reflect.DeepEqual(got, []string{"sudo", "apt-get", "install", "-y", "docker.io"}) {
		t.Fatalf("docker/linux argv=%v", got)
	}
	if got := InstallArgv("docker", "darwin", look); !reflect.DeepEqual(got, []string{"brew", "install", "--cask", "docker"}) {
		t.Fatalf("docker/darwin argv=%v", got)
	}
	if got := InstallArgv("gh", "linux", look); got != nil {
		t.Fatalf("linux 非 docker 工具应走人读指引（argv=nil）得 %v", got)
	}
	hint := InstallHint("docker", "linux", look)
	if strings.Contains(hint, ";") || strings.Contains(hint, "&&") {
		t.Fatalf("hint 不应携带 shell 复合词形: %q", hint)
	}
}

type lookupErr struct{}

func (*lookupErr) Error() string { return "not found" }
