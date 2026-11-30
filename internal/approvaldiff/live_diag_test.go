package approvaldiff

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// TestLiveChatDiag 真网关诊断（非 CI 测试——env CORE_DIAG_LIVE=1 才跑）：
// 用真实 provider 配置（openai-default@sqlite）+ 真秘密库走一次 chat，打印全链错误。
func TestLiveChatDiag(t *testing.T) {
	if os.Getenv("CORE_DIAG_LIVE") != "1" {
		t.Skip("非活体诊断模式")
	}
	dbPath := os.Getenv("CORE_DOCS_DB")
	if dbPath == "" {
		dbPath = "/home/friddle/core-ops/core-system-docs.db"
	}
	sch, err := scheme.LoadFile("/home/friddle/Project/self-recursive-agent/core_design/core/scheme.yaml")
	if err != nil {
		t.Fatalf("scheme 载入失败: %v", err)
	}
	repo, err := repository.OpenSQLite(dbPath, sch, &repository.Options{}, "")
	if err != nil {
		t.Fatalf("打开文档库失败: %v", err)
	}
	defer repo.Close()
	obj, err := repo.Get(context.Background(), "Provider", "global", "openai-default")
	if err != nil {
		t.Fatalf("Provider 读取失败: %v", err)
	}
	t.Logf("Provider rv=%d base 摘要=%d bytes", obj.ResourceVersion, len(obj.Content))
	gg := &Generator{Repo: repo}
	obj, gerr := repo.Get(context.Background(), "Provider", "global", "openai-default")
	if gerr != nil {
		t.Fatalf("Provider 读取失败: %v", gerr)
	}
	t.Logf("Provider rv=%d bytes=%d", obj.ResourceVersion, len(obj.Content))
	cfg, err := gg.provider()
	if err != nil {
		t.Fatalf("provider 解析失败: %v", err)
	}
	t.Logf("cfg: base=%s secret=%s model=%s", cfg.BaseURL, cfg.SecretSrc, cfg.Model)
	if os.Getenv("MAGPIE_GATEWAY_KEY") == "" && os.Getenv("GH_TOKEN") != "" {
		// env 未带 key 时从 gh-token 文件兜（诊断机执行器负责 source）
		_ = os.Setenv("MAGPIE_GATEWAY_KEY", os.Getenv("MAGPIE_GATEWAY_KEY"))
	}
	reply := gg.chat(context.Background(), cfg, cfg.Model,
		"你是诊断助手", "只回复两个字母：OK")
	t.Logf("reply 长度=%d 前 200=%q", len(reply), truncDiag(reply, 200))
	if reply == "" {
		t.Fatalf("空回复")
	}
}

func truncDiag(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

var _ = time.Now
