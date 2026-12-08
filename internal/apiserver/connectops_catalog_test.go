// connectops_catalog_test.go —— issue #346：GET /v1/connectops/catalog 读面测试。
package apiserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/install"
)

func TestConnectOpsCatalogEndpoint346(t *testing.T) {
	artDir := t.TempDir()
	ldapDir := filepath.Join(artDir, "connectops-ldap")
	if err := os.MkdirAll(filepath.Join(ldapDir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ldapDir, "bin", "ldap-cli"), []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	verBytes, _ := json.Marshal(install.InstalledVersion{
		Name: "connectops-ldap", Source: install.SourceThirdParty, Binary: "ldap-cli",
		BinaryPath: filepath.Join(ldapDir, "bin", "ldap-cli"), Version: "v0.1.0", WhichPath: install.PathGHRelease,
	})
	_ = os.WriteFile(filepath.Join(ldapDir, "version.json"), verBytes, 0o644)
	trBytes, _ := json.Marshal(install.InstallTrace{
		Connector: "connectops-ldap", Source: install.SourceThirdParty, WhichPath: install.PathGHRelease, Version: "v0.1.0",
	})
	_ = os.WriteFile(filepath.Join(ldapDir, "install-trace.json"), trBytes, 0o644)

	t.Setenv("CORED_CONNECTORS_DIR", artDir)
	t.Setenv("CORED_CONNECTORS_MANIFEST", "")

	mux := http.NewServeMux()
	registerConnectOpsRoutes(mux, nil, nil)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/connectops/catalog", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/connectops/catalog 应 200，得 %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Official   []install.CatalogViewItem `json:"official"`
		ThirdParty []install.CatalogViewItem `json:"thirdParty"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("响应非 JSON: %v", err)
	}
	if len(out.Official) == 0 {
		t.Fatal("official 段不应为空")
	}
	var found *install.CatalogViewItem
	for i := range out.ThirdParty {
		if out.ThirdParty[i].Name == "connectops-ldap" {
			found = &out.ThirdParty[i]
		}
	}
	if found == nil {
		t.Fatalf("thirdParty 段缺 connectops-ldap: %+v", out.ThirdParty)
	}
	if found.Source != install.SourceThirdParty || !found.Enabled || !found.Installed || found.WhichPath != install.PathGHRelease {
		t.Fatalf("connectops-ldap 视图字段不符: %+v", found)
	}
}
