// dev_gate_lint.go —— developer-system 作业闸声明 lint（issue #70/#72 对账面，2026-11-29）。
//
// 背景（#70/#72 活体教训 run239）：developer-system 的 develop 作业（ServiceDesc
// spec.ops[].job 声明面——service_bridge.go serviceJobLookup 同源）必须携带三道闸，
// 缺任何一道=声明漂移：
//
//	① build 闸在会话内强制（#70）：job 文本须显式要求 build/vet（有测试再 test）全绿
//	   才算完成——不是只靠 workflow Verifying 相位事后审计；
//	② push 失败=不 converged（#72）：job 文本须显式要求 push 失败时不得 [decision:done]、
//	   如实报 [decision:blocked]——分支不推 origin，repo-push 分诊器看不见，main 漏并；
//	③ 交付闸词形（#72）：job 文本须声明 [decision:done]/[decision:blocked] 词形，
//	   且 push 回执缺失禁止 done——引擎侧 decision 词（inneragent.go/serviceexec.go 分叉
//	   口径）消费的判断边全靠会话结尾这个词形。
//
// 边界：纯声明面 lint（只读 job 文本，不执行任何命令）；命中=LintDeveloperJob 返回缺口
// 列表，不翻转任何运行行为——装配层（serviceJobLookup 出口 / apiserver ServiceDesc 写入面）
// 可挂接做「写入即验」，本文件不改动任何既有文件（dev_ 前缀新文件约定）。
//
// 调用点（本文件提供——装配层零改动挂接，函数签名即现成入参）：
//   - LintDeveloperJob(service, op, job)：作业文本级（serviceJobLookup 出口 job 字符串）；
//   - LintDeveloperServiceDesc(raw)：ServiceDesc 文档级（apiserver 写入面原始文档字节）；
//   - LintDeveloperServiceDescFile(path)：文件路径级（静态检查/交付前自检入口）；
//   - decodeDeveloperServiceDesc(raw)：逐文档解析投影（serviceJobLookup 与 lint 同源，
//     杜绝「lint 读得到、运行时读不到」的两套解析漂移）。
//
// 以上均只读、纯函数、不翻转运行行为（「声明漂移可见」是唯一职责）。
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// devGateRequire 三道闸的判定词料（会话语料人写不机器生成——按关键词族匹配，允许等价词形）。
type devGateRequire struct {
	ID    string     // 闸锚名（审计表/报告用）
	Title string     // 人读标题
	Any   [][]string // 关键词族：每族任一命中即算该族在场；全部族命中=闸在场
}

// developerGateReqs #70/#72 三道闸的词料表（op=develop 专用；acceptance 作业只要求③词形）。
var developerGateReqs = []devGateRequire{
	{
		ID:    "build-gate",
		Title: "build 闸在会话内强制（#70）",
		Any: [][]string{
			{"go build", "go vet", "build 验证", "构建", "全绿才算完成"},
		},
	},
	{
		ID:    "push-gate",
		Title: "push 失败=不 converged（#72）",
		Any: [][]string{
			{"push 失败", "push回执", "push 回执", "git push", "回执缺失"},
		},
	},
	{
		ID:    "delivery-gate",
		Title: "交付闸词形 [decision:done]/[decision:blocked]（#72）",
		Any: [][]string{
			{"[decision:done]", "[decision:blocked]", "decision:done", "decision:blocked"},
		},
	},
}

// LintDeveloperJob developer-system ServiceDesc spec.ops[].job 闸声明 lint：
// op=develop 逐道核对三闸；其余 op（acceptance 等）只核对③交付闸词形。
// 返回缺口列表（空=三闸齐备）；service 名非 developer 系=不适用（返回 nil）。
func LintDeveloperJob(service, op, job string) []string {
	if !isDeveloperService(service) || strings.TrimSpace(job) == "" {
		return nil // 非 developer 系或作业缺席=不适用（诚实不越权）
	}
	lower := strings.ToLower(job)
	var gaps []string
	for _, g := range developerGateReqs {
		if op == "develop" || g.ID == "delivery-gate" {
			if !gateHit(lower, g.Any) {
				gaps = append(gaps, fmt.Sprintf("%s: %s 缺声明载体", g.ID, g.Title))
			}
		}
	}
	return gaps
}

// isDeveloperService ServiceDesc 名判族（I examples 的 developer-system 与 D builtin 的
// builtin-developer-system 同账——两处 job 声明都受同一套闸约束）。
func isDeveloperService(service string) bool {
	switch strings.TrimSpace(service) {
	case "developer-system", "builtin-developer-system":
		return true
	}
	return false
}

// devServiceDescDoc ServiceDesc 声明面最小投影（只读 name/spec.ops[].op|job——
// 与 serviceJobLookup 的同名字段同源，不引入新词形）。
type devServiceDescDoc struct {
	Name string `yaml:"name"`
	Spec struct {
		Ops []struct {
			Op  string `yaml:"op"`
			Job string `yaml:"job"`
		} `yaml:"ops"`
	} `yaml:"spec"`
}

// devJobDecl 降级抽取的 op/job 投影（仅用于声明审计，不参与运行时）。
type devJobDecl struct {
	Op  string
	Job string
}

// extractDeveloperJobs 严格 YAML 解析失败时的行扫描兜底：历史漂移形态把 `job: |-` 写在
// flow-map `{...}` 内（yaml.v3 Decoder 判非法），且带 frontmatter 多文档（Unmarshal
// 只读首文档→ops=0，serviceJobLookup 因此读不到作业文本）。I 仓在册载体已改为块序列
// +块标量规范形态；兜底保留用于未来漂移——只做**文本审计**让闸词料仍可核对，解析
// 缺陷本身照报缺口，绝不因兜底成功就抹去载体不可机读的事实。
func extractDeveloperJobs(raw string) (string, []devJobDecl) {
	var name string
	var ops []devJobDecl
	lines := strings.Split(raw, "\n")
	for i, line := range lines {
		if name == "" && strings.HasPrefix(strings.TrimSpace(line), "name:") {
			name = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "name:"))
			name = strings.Trim(name, `"'`)
		}
		if !strings.Contains(line, "op:") || !strings.Contains(line, "job:") {
			continue
		}
		op := strings.TrimSpace(strings.Split(strings.SplitN(line, "op:", 2)[1], ",")[0])
		op = strings.Trim(op, `"'`)
		d := devJobDecl{Op: op}
		if strings.Contains(line, "|-") || strings.Contains(line, "|") {
			for j := i + 1; j < len(lines); j++ {
				next := lines[j]
				t := strings.TrimSpace(next)
				if t == "" || t == "}" || strings.HasPrefix(t, "- {") || strings.HasPrefix(t, "---") || strings.HasPrefix(t, "instances:") {
					break
				}
				if strings.HasPrefix(next, " ") || strings.HasPrefix(next, "\t") {
					d.Job += strings.TrimLeft(next, " \t") + "\n"
					continue
				}
				break
			}
		}
		ops = append(ops, d)
	}
	return name, ops
}

// decodeDeveloperServiceDesc ServiceDesc 多文档解析（frontmatter `--- name/docType ---`
// + 正文 spec 两段——yaml.Unmarshal 只读首文档会漏掉 spec.ops）。serviceJobLookup
// 与 LintDeveloperServiceDesc 共用本投影，保证「机读可达」的判据只有一套。
func decodeDeveloperServiceDesc(raw []byte) (devServiceDescDoc, error) {
	var doc devServiceDescDoc
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	for {
		var part devServiceDescDoc
		err := dec.Decode(&part)
		if errors.Is(err, io.EOF) {
			return doc, nil
		}
		if err != nil {
			return doc, err
		}
		if part.Name != "" {
			doc.Name = part.Name
		}
		if len(part.Spec.Ops) > 0 {
			doc.Spec.Ops = append(doc.Spec.Ops, part.Spec.Ops...)
		}
	}
}

// LintDeveloperServiceDesc ServiceDesc 文档级闸声明 lint（apiserver 写入面现成入参）：
// 解析 YAML 声明面 → 逐 op 调 LintDeveloperJob → 汇总缺口（带 op 锚）。
// 解析失败=返回显式缺口（声明面不可读≠合规，诚实不静默）；非 developer 系=空缺口；
// 文档未声明 ops=空缺口（builtin 零 ops 形态合法——无作业即无闸可验）。
func LintDeveloperServiceDesc(raw []byte) []string {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	doc, err := decodeDeveloperServiceDesc(raw)
	if err != nil {
		// 柔性兜底：核对该非法载体里三闸文本是否在场，但解析缺陷照报（fail-closed）。
		name, ops := extractDeveloperJobs(string(raw))
		gaps := []string{"service-desc-parse: ServiceDesc 解析失败（声明面不可机读=不冒充合规）: " + err.Error()}
		if isDeveloperService(name) {
			for _, o := range ops {
				for _, gap := range LintDeveloperJob(name, o.Op, o.Job) {
					gaps = append(gaps, "op="+o.Op+": "+gap)
				}
			}
		}
		return gaps
	}
	if !isDeveloperService(doc.Name) {
		return nil
	}
	var gaps []string
	for _, o := range doc.Spec.Ops {
		for _, gap := range LintDeveloperJob(doc.Name, o.Op, o.Job) {
			gaps = append(gaps, "op="+o.Op+": "+gap)
		}
	}
	return gaps
}

// LintDeveloperServiceDescFile 文件路径级入口（交付前静态自检；读取失败=显式缺口）。
// 装配层若要「写入即验」，直接用 LintDeveloperServiceDesc(raw) 即可——本函数只服务
// 离线/CLI 场景，不参与运行时。
func LintDeveloperServiceDescFile(path string) []string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return []string{"service-desc-read: " + path + " 读取失败: " + err.Error()}
	}
	return LintDeveloperServiceDesc(raw)
}

// gateHit 词料族匹配：族内任一命中即该族在场；**全部族命中**才算该闸在场
// （AND across families / OR within family——与 devGateRequire.Any 注释同义；未来
// 「必须同时出现两个词形」的闸可直接加族，不会退化成「任一命中即过」）。
func gateHit(lower string, fams [][]string) bool {
	if len(fams) == 0 {
		return false
	}
	lower = strings.ToLower(lower) // 入参幂等小写（调用方已转一次，此处兜住直接调用）
	for _, fam := range fams {
		hit := false
		for _, kw := range fam {
			if strings.Contains(lower, strings.ToLower(kw)) {
				hit = true
				break
			}
		}
		if !hit {
			return false
		}
	}
	return true
}
