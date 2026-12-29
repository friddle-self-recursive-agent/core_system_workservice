package report

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

const (
	TypeDaily = "WorkflowDailyReport"
	DailyRule = "RuleScheme/global/workflow-report-v1"
)

var dailyInputs = []string{"source", "revision", "stage", "outcome", "evidence"}
var dailySections = []string{"统计范围", "工作流进度", "开发进度", "新增", "已解决", "重新打开", "仍在处理", "验收与阻塞", "依据"}

// DailyBody keeps publication scope separate from workflow completion,
// ticket state and development evidence. Empty sections are never inferred.
type DailyBody struct {
	Window, Workflow, Development   string
	Added, Resolved, Reopened, Open string
	Acceptance, Evidence            string
}

func (d DailyBody) Summary() string {
	values := []string{d.Window, d.Workflow, d.Development, d.Added, d.Resolved, d.Reopened, d.Open, d.Acceptance, d.Evidence}
	sections := make([]string, len(values))
	for i, body := range values {
		sections[i] = "## " + dailySections[i] + "\n\n" + strings.TrimSpace(body)
	}
	return strings.Join(sections, "\n\n")
}

func validateDaily(s Spec) error {
	if _, err := time.Parse(time.DateOnly, s.Revision); err != nil || s.Target != DailyRule || strings.TrimSpace(s.Source) == "" ||
		strings.TrimSpace(s.Alias) == "" || s.Run < 0 || s.Plan != "" || s.Loop != "" {
		return errors.New("日报需要标题、日期、来源和独立的验收规则，不能修改计划")
	}
	if (s.Stage != "snapshot" && s.Stage != "final") || (s.Outcome != "complete" && s.Outcome != "partial") ||
		(s.Stage == "final" && s.Outcome != "complete") {
		return errors.New("日报需要明确标记快照或终稿，采集不全时只能生成快照")
	}
	if len(s.Evidence) < 2 || !strings.HasPrefix(s.Evidence[0], DailyRule+"@") {
		return errors.New("日报缺少规则版本和来源证据")
	}
	if n, err := strconv.ParseInt(strings.TrimPrefix(s.Evidence[0], DailyRule+"@"), 10, 64); err != nil || n <= 0 {
		return errors.New("日报规则版本无效")
	}
	for _, e := range s.Evidence[1:] {
		if strings.TrimSpace(e) == "" || strings.HasPrefix(e, DailyRule) {
			return errors.New("日报来源证据为空")
		}
	}
	next, body := 0, false
	for _, line := range strings.Split(strings.TrimSpace(s.Summary), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			if next == len(dailySections) || line != "## "+dailySections[next] || next > 0 && !body {
				return errors.New("日报章节缺失、重复、为空或顺序错误")
			}
			next++
			body = false
		} else {
			if next == 0 {
				return errors.New("日报正文须以统计范围开头")
			}
			body = true
		}
	}
	if next != len(dailySections) || !body {
		return errors.New("日报缺少必要章节或正文")
	}
	return nil
}

// A changed or disabled rule must not silently alter the contract of a
// report that was assembled under an earlier revision.
func DailyRuleVersion(ctx context.Context, repo Writer) (string, error) {
	if repo == nil {
		return "", errors.New("日报规则存储不可用")
	}
	obj, err := repo.Get(ctx, schemelib.KindRuleScheme, "global", "workflow-report-v1")
	if err != nil {
		return "", err
	}
	var rule struct {
		Spec struct {
			Type    string   `yaml:"type"`
			Enabled bool     `yaml:"enabled"`
			Inputs  []string `yaml:"requiredInputs"`
			Outputs []string `yaml:"requiredOutputs"`
		}
	}
	if obj == nil || obj.ResourceVersion <= 0 || yaml.Unmarshal(obj.Content, &rule) != nil ||
		rule.Spec.Type != "rule" || !rule.Spec.Enabled ||
		!slices.Equal(rule.Spec.Inputs, dailyInputs) || !slices.Equal(rule.Spec.Outputs, dailySections) {
		return "", errors.New("日报验收规则不可用或与格式不匹配")
	}
	return fmt.Sprintf("%s@%d", DailyRule, obj.ResourceVersion), nil
}

// PublishDaily returns the persisted report. Delivery must use that copy,
// even on retries, without reconstructing text from mutable ticket state.
func PublishDaily(ctx context.Context, repo Writer, spec Spec) (string, Spec, error) {
	if spec.Type != TypeDaily {
		return "", Spec{}, errors.New("需要工作流日报")
	}
	ref, err := Record(ctx, repo, spec)
	if err != nil {
		return "", Spec{}, err
	}
	obj, err := repo.Get(ctx, Kind, "global", strings.TrimPrefix(ref, "Report/global/"))
	if err != nil {
		return "", Spec{}, err
	}
	saved, ok := Object(obj)
	if !ok || ValidateSpec(saved) != nil || "Report/global/"+NameOf(saved) != ref ||
		saved.Alias != spec.Alias || !slices.Equal(saved.Evidence, spec.Evidence) {
		return "", Spec{}, errors.New("日报回读不一致，停止投递")
	}
	return ref, saved, nil
}
