package contextidx

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

// h7_* 前缀：H7 humanScore 全链机械锚（合成/边界/幂等/解析回读/投影）。

func TestH7SynthesizeImportanceAnchorsHuman(t *testing.T) {
	h0, h100, h55 := 0, 100, 55
	cases := []struct {
		name string
		base int
		lvl  string
		hum  *int
		want int
	}{
		{"未评分=声明分原值", 80, "L1", nil, 80},
		{"显式 0 分锚定（α_H=0.60）", 80, "L1", &h0, 32},
		{"显式满分锚定", 80, "L1", &h100, 92},
		{"中间分锚定", 70, "L2", &h55, 61},
		{"L0 宪法保底不被低分挤出", 95, "L0", &h0, 95},
		{"缺省层级取声明分", 40, "", nil, 40},
		{"层级基准兜底", 0, "L3", nil, 40},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := SynthesizeImportance(c.base, c.lvl, c.hum); got != c.want {
				t.Fatalf("SynthesizeImportance = %d, want %d", got, c.want)
			}
		})
	}
}

func TestH7PatchHumanScoreIdempotentAndParsedBack(t *testing.T) {
	src := []byte("---\napiVersion: core/v1\nkind: Rule\nmetadata:\n  name: demo\n  level: L1\n  importance: 80\n---\n# 正文\n")
	patched, err := PatchHumanScore(src, 100, "确认这条规则很重要")
	if err != nil {
		t.Fatal(err)
	}
	text := string(patched)
	if !strings.Contains(text, "humanScore: 100") || !strings.Contains(text, "importance: 80") {
		t.Fatalf("补丁只应写 humanScore、不写回合成分: %s", text)
	}
	if !strings.Contains(text, "# 人工评分：确认这条规则很重要") {
		t.Fatalf("人话说明未落注释: %s", text)
	}
	again, err := PatchHumanScore(patched, 100, "确认这条规则很重要")
	if err != nil || string(again) != text {
		t.Fatalf("非幂等: err=%v\n%s\n---\n%s", err, text, string(again))
	}

	d := ParseDoc(&repository.Object{Kind: "Rule", Scope: "global", Name: "demo", Content: patched})
	if d == nil || d.HumanScore == nil || *d.HumanScore != 100 || d.Importance != 92 {
		t.Fatalf("解析回读失败: %+v", d)
	}
	if d.Level != "L1" {
		t.Fatalf("level 未解析: %q", d.Level)
	}
}

func TestH7PatchHumanScoreZeroAndInvalid(t *testing.T) {
	src := []byte("---\nimportance: 70\n---\nbody\n")
	patched, err := PatchHumanScore(src, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	// 显式 0 分：合成 70*0.4 + 0*0.6 = 28（与未评分的 70 严格区分）。
	d := ParseDoc(&repository.Object{Kind: "Rule", Scope: "global", Name: "z", Content: patched})
	if d == nil || d.HumanScore == nil || *d.HumanScore != 0 || d.Importance != 28 {
		t.Fatalf("显式 0 分解析失败: %+v", d)
	}
	if strings.Contains(string(patched), "importance: 28") {
		t.Fatalf("合成分不得写回正文（否则二次解析漂移）: %s", patched)
	}
	if _, err := PatchHumanScore(src, -1, ""); err == nil {
		t.Fatal("负数评分应拒绝")
	}
	if _, err := PatchHumanScore(src, 101, ""); err == nil {
		t.Fatal(">100 评分应拒绝")
	}
}

func TestH7DocViewHumanScoreProjection(t *testing.T) {
	h := 60
	b, err := json.Marshal(DocView{Kind: "Rule", Scope: "global", Name: "a", HumanScore: &h})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"humanScore":60`) {
		t.Fatalf("评分应投影: %s", b)
	}
	b, err = json.Marshal(DocView{Kind: "Rule", Scope: "global", Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "humanScore") {
		t.Fatalf("未评分不得投影为 0（omitempty 指针）: %s", b)
	}
}
