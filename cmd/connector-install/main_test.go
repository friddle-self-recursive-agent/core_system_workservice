package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConnectorInstallCLIListCatalogAndDefaultsDryRun346(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "out.json")
	errPath := filepath.Join(dir, "err.txt")

	outF, err := os.Create(outPath)
	if err != nil {
		t.Fatal(err)
	}
	errF, err := os.Create(errPath)
	if err != nil {
		t.Fatal(err)
	}
	code := run([]string{"--list-catalog", "--json"}, outF, errF)
	_ = outF.Close()
	_ = errF.Close()
	if code != 0 {
		errRaw, _ := os.ReadFile(errPath)
		t.Fatalf("--list-catalog 应返回 0，得 %d: %s", code, string(errRaw))
	}
	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var catalog map[string]any
	if err := json.Unmarshal(raw, &catalog); err != nil {
		t.Fatalf("--list-catalog 输出非 JSON: %v\n%s", err, string(raw))
	}
	if !strings.Contains(string(raw), "connectops-ldap") || !strings.Contains(string(raw), "third-party") {
		t.Fatalf("清单输出应含 third-party connectops-ldap:\n%s", string(raw))
	}

	// --defaults 干跑（--offline 零网络）
	outF2, _ := os.Create(filepath.Join(dir, "def.txt"))
	errF2, _ := os.Create(filepath.Join(dir, "def.err"))
	code2 := run([]string{"--defaults", "--offline", "--skip-objects"}, outF2, errF2)
	_ = outF2.Close()
	_ = errF2.Close()
	if code2 != 0 {
		errRaw, _ := os.ReadFile(filepath.Join(dir, "def.err"))
		t.Fatalf("--defaults 干跑应返回 0，得 %d: %s", code2, string(errRaw))
	}
	defOut, _ := os.ReadFile(filepath.Join(dir, "def.txt"))
	if !strings.Contains(string(defOut), "connectops-ldap") && !strings.Contains(string(defOut), "stand-user-system") {
		t.Fatalf("--defaults 干跑输出应覆盖 connectops-ldap:\n%s", string(defOut))
	}
}
