// machine430_test.go —— #430 machine 维度留痕：安装台账 Provider/Machine 字段 +
// run trace machineOffline 侧车投影 + offline 词形。
package install

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLedgerRecord_MachineFields(t *testing.T) {
	rec := MarketLedgerRecord{
		At: "2026-12-09T13:00:00Z", Key: "connectops-codex", Kind: "component-install",
		Package: "github.com/friddle/connectops-codex", Version: "1.0.0", Source: "market",
		Provider: "n77", Machine: "ssh://friddle@10.10.32.77",
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatalf("台账行序列化: %v", err)
	}
	line := string(raw)
	if !strings.Contains(line, `"provider":"n77"`) || !strings.Contains(line, `"machine":"ssh://friddle@10.10.32.77"`) {
		t.Fatalf("machine 维度字段缺席: %s", line)
	}
	// 非 machine 维度安装：字段缺席零翻转（omitempty）。
	raw2, _ := json.Marshal(MarketLedgerRecord{At: "t", Key: "k", Kind: "component-install", Package: "p", Source: "m"})
	if strings.Contains(string(raw2), "provider") || strings.Contains(string(raw2), "machine") {
		t.Fatalf("非 machine 维度不应带 machine 字段: %s", raw2)
	}
}

func TestLedgerAppendContains_MachineRecord(t *testing.T) {
	path := t.TempDir() + "/ledger.jsonl"
	if _, err := LedgerAppend(path, MarketLedgerRecord{At: "t", Key: "k", Kind: "component-install",
		Package: "p", Source: "m", Provider: "n77", Machine: "ssh://h"}); err != nil {
		t.Fatalf("落账: %v", err)
	}
	if !LedgerContains(path, "k") {
		t.Fatal("machine 维度台账行应可被在账判定命中")
	}
}
