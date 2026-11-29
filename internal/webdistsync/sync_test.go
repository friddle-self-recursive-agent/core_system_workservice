package webdistsync

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func writeArtifact(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFileMD5AndStates(t *testing.T) {
	dir := t.TempDir()
	writeArtifact(t, dir, "console.js", "abc")
	writeArtifact(t, dir, "console.css", "xyz")

	sum, size, err := FileMD5(filepath.Join(dir, "console.js"))
	if err != nil || size != 3 {
		t.Fatalf("FileMD5 失败或尺寸错: sum=%s size=%d err=%v", sum, size, err)
	}
	want := MD5String("abc")
	if sum != want {
		t.Fatalf("md5(abc)=%s，期望 %s", sum, want)
	}

	states, err := FileStates(dir, []string{"console.css", "console.js", "missing.js"})
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 3 || states[0].Name != "console.css" || states[1].Name != "console.js" {
		t.Fatalf("应按名字排序且不丢缺失项: %+v", states)
	}
	if states[2].MD5 != "" || states[2].Size != 0 {
		t.Fatalf("缺失文件应占空指纹行（参与判定）: %+v", states[2])
	}

	if _, _, err := FileMD5(filepath.Join(dir, "nope")); !os.IsNotExist(err) {
		t.Fatalf("不存在文件应显式返回 not-exist: %v", err)
	}
}

func TestDecideIdempotentAndChanged(t *testing.T) {
	dir := t.TempDir()
	srcDir, dstDir := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	for _, d := range []string{srcDir, dstDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	names := []string{"console.js", "console.css"}
	writeArtifact(t, srcDir, "console.js", "new-js")
	writeArtifact(t, srcDir, "console.css", "same-css")
	writeArtifact(t, dstDir, "console.js", "old-js")
	writeArtifact(t, dstDir, "console.css", "same-css")

	src, err := FileStates(srcDir, names)
	if err != nil {
		t.Fatal(err)
	}
	dst, err := FileStates(dstDir, names)
	if err != nil {
		t.Fatal(err)
	}

	d := Decide(src, dst, false)
	if d.Action != ActionSync || !reflect.DeepEqual(d.Changed, []string{"console.js"}) {
		t.Fatalf("单产物漂移应判 sync 且只列 console.js: %+v", d)
	}
	if d.SourceMD5 == d.TargetMD5 || d.SourceMD5 == "" {
		t.Fatalf("集合指纹应不同且非空: src=%s dst=%s", d.SourceMD5, d.TargetMD5)
	}

	// dry-run 只改标记，判定与指纹不变（脚本据此只打印不写入）。
	dr := Decide(src, dst, true)
	if dr.Action != d.Action || dr.SourceMD5 != d.SourceMD5 || !dr.DryRun {
		t.Fatalf("dry-run 不得改变判定: %+v vs %+v", dr, d)
	}

	// 目标补齐后→noop（重复执行不备份、不重载）。
	writeArtifact(t, dstDir, "console.js", "new-js")
	dst2, err := FileStates(dstDir, names)
	if err != nil {
		t.Fatal(err)
	}
	noop := Decide(src, dst2, false)
	if noop.Action != ActionNoop || len(noop.Changed) != 0 || noop.SourceMD5 != noop.TargetMD5 {
		t.Fatalf("md5 全一致应幂等 noop: %+v", noop)
	}

	// 目标整目录缺席→sync 且列出全部产物（不是静默跳过）。
	missing := Decide(src, nil, false)
	if missing.Action != ActionSync || len(missing.Changed) != 2 {
		t.Fatalf("目标全缺应 sync 全部产物: %+v", missing)
	}
	// 源空集→noop，显式原因（不误触发同步覆盖好 dist）。
	empty := Decide(nil, dst2, false)
	if empty.Action != ActionNoop || !strings.Contains(empty.Reason, "源 dist 无产物") {
		t.Fatalf("源空应 noop 且原因可见: %+v", empty)
	}
}

func TestAggregateMD5StableAndOrderIndependent(t *testing.T) {
	a := []FileState{{Name: "b.js", MD5: "2"}, {Name: "a.js", MD5: "1"}}
	b := []FileState{{Name: "a.js", MD5: "1"}, {Name: "b.js", MD5: "2"}}
	if AggregateMD5(a) != AggregateMD5(b) {
		t.Fatal("集合指纹应与输入顺序无关")
	}
	if AggregateMD5(nil) != "" {
		t.Fatal("空集指纹应为空串")
	}
	// 缺文件（空指纹）与有文件（非空指纹）必须不同。
	if AggregateMD5([]FileState{{Name: "a.js", MD5: "1"}}) == AggregateMD5([]FileState{{Name: "a.js"}}) {
		t.Fatal("缺产物不得与有产物同指纹")
	}
}

func TestBackupDirAndTraceEvent(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 34, 56, 0, time.UTC)
	got := BackupDir("/backups", now, "a0f81cc2deadbeef")
	want := filepath.Join("/backups", "20261129T123456Z-a0f81cc2")
	if got != want {
		t.Fatalf("备份目录名=%s，期望 %s", got, want)
	}
	if !strings.HasSuffix(BackupDir("/backups", now, ""), "-nosrc") {
		t.Fatalf("空指纹应有 nosrc 兜底: %s", BackupDir("/backups", now, ""))
	}

	d := Decision{Action: ActionSync, SourceMD5: "src", TargetMD5: "old", SourceCommit: "b30dfdf", DryRun: true}
	line, err := NewTraceEvent(now, d, "new", "test").Line()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(line, "\n") {
		t.Fatalf("审计行必须单行: %q", line)
	}
	var ev TraceEvent
	if err := json.Unmarshal([]byte(line), &ev); err != nil {
		t.Fatalf("审计行须合法 JSON: %v (%s)", err, line)
	}
	if ev.Event != "web-dist-sync" || ev.Action != "sync" || ev.SourceMD5 != "src" ||
		ev.TargetMD5Before != "old" || ev.TargetMD5After != "new" ||
		ev.SourceCommit != "b30dfdf" || !ev.DryRun || !strings.HasSuffix(ev.At, "Z") {
		t.Fatalf("审计字段漂移: %+v", ev)
	}

	failLine, err := FailedTraceEvent(now, "b30dfdf", "npm run build failed").Line()
	if err != nil {
		t.Fatal(err)
	}
	var fail TraceEvent
	if err := json.Unmarshal([]byte(failLine), &fail); err != nil || fail.Action != "failed" ||
		!strings.Contains(fail.Detail, "build") {
		t.Fatalf("失败审计行应 fail-loud: %s err=%v", failLine, err)
	}
}

func TestFeaturePresent(t *testing.T) {
	// #80 部署面实证：旧 dist 零 data-rn-logs，新 dist 命中 2。
	oldDist := []byte("<div data-rn-drawer></div><div data-rn-sess></div>")
	newDist := []byte("<div data-rn-drawer></div><div data-rn-sess></div><div data-rn-logs></div>")
	words := []string{"data-rn-sess", "data-rn-logs", "data-rn-drawer"}

	if ok, missing := FeaturePresent(oldDist, words...); ok || !reflect.DeepEqual(missing, []string{"data-rn-logs"}) {
		t.Fatalf("旧 dist 应缺 data-rn-logs: ok=%v missing=%v", ok, missing)
	}
	if ok, missing := FeaturePresent(newDist, words...); !ok || len(missing) != 0 {
		t.Fatalf("新 dist 三层特征词应全命中: ok=%v missing=%v", ok, missing)
	}
	if ok, _ := FeaturePresent([]byte("anything")); !ok {
		t.Fatal("空词表应视为全命中")
	}
}
