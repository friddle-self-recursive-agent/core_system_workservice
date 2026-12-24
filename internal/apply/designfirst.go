// designfirst.go —— design 先行流程闸（issue #277 三批·②）：apply 面 kind∈{Workflow, Scheme}
// 的对象改动，必须先落设计文档——对象 spec.designRef 在册且指向设计仓现存文档，否则写面
// 409（reason=design-first），形态对齐 #277 一批的 tunable designAck 闸（scheme_tunable.go）：
// 确认后随请求带 designAck=true 重放=原写闭环。
//
// 形态（对齐 apiserver.scheme_design.parseDesignRefWord）：
//
//	core_design/<path>#<锚> 或裸 <path>（首段=在册仓名才按仓拆，缺省 core_design）；
//	判定只看 path 存在性（锚是展示词不参与解析——与读面同口径）。
//
// 装配：engine.DesignDocs 注入（cmd/cored 随 --design-repo 装配的 *docrepo.Set）；
// nil=闸缺席零翻转。
// 程序化调用豁免：Options.Subject==nil（bootstrap/工作流自写等内部写路）不过本闸——
// 闸是 HTTP 写面纪律（请求级主体在册即判），不拦引擎缺省 fallback 的程序化写入。
package apply

import (
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// designFirstKinds design 先行闸覆盖的 kind（issue #277：workflow/scheme 改动 design 先行）。
var designFirstKinds = map[string]bool{schemelib.KindWorkflow: true, schemelib.KindScheme: true}

// DesignLister 设计仓文件清单读面（*docrepo.Set 满足——与 apiserver.DesignDocs 同源同轮）。
type DesignLister interface {
	List() ([]docrepo.File, error)
}

// DesignFirstError design 先行闸拒绝（读面/HTTP 映射 409 reason=design-first——tunable 同形态）。
type DesignFirstError struct {
	Kind string // 触发 kind
	Repo string // 设计文档锚仓
	Path string // 设计文档锚路径（concepts/<kind>.md 缺省锚，或对象 designRef 解析词）
	Why  string // 拒绝细由（缺席 / 指向文档不在册）
}

func (e *DesignFirstError) Error() string {
	return fmt.Sprintf("design 先行：%s 改动默认必须先落设计文档（%s/%s，%s）——确认后随请求带 designAck=true 重放",
		e.Kind, e.Repo, e.Path, e.Why)
}

// designRefWordOfObject 对象正文 spec.designRef 原词（与 apiserver.designRefWord 同一 yaml 投影；
// 解析失败=空词按缺席判——写面严格度不因坏 yaml 放宽）。
func designRefWordOfObject(content []byte) string {
	var doc struct {
		Spec struct {
			DesignRef string `yaml:"designRef"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(content, &doc); err != nil {
		return ""
	}
	return strings.TrimSpace(doc.Spec.DesignRef)
}

// parseDesignRefWord 形态 core_design/<path>#<锚> 或裸 <path> → (repo, path)。
// 首段=注册仓形态（List 在册仓名）才按仓拆，否则整词=core_design 仓内路径（读面同口径）。
func parseDesignRefWord(ref string, files []docrepo.File) (string, string) {
	ref = strings.TrimSpace(strings.SplitN(ref, "#", 2)[0])
	repo, p := "core_design", ref
	if i := strings.Index(p, "/"); i > 0 && !strings.Contains(p[:i], ".") {
		for _, f := range files {
			if f.Repo == p[:i] {
				repo, p = p[:i], p[i+1:]
				break
			}
		}
	}
	return repo, strings.TrimPrefix(p, "/")
}

// designFirstCheck design 先行闸判定。缺席=确认词放行（ack=true）；闸缺席（lister nil）
// 或非目标 kind 或程序化写（Subject nil）=零翻转放行。
func designFirstCheck(kind string, content []byte, lister DesignLister, ack bool, sub *permission.Subject) error {
	if lister == nil || !designFirstKinds[kind] || sub == nil {
		return nil
	}
	word := designRefWordOfObject(content)
	if word == "" && ack {
		return nil // 显式确认重放（tunable designAck 同形态——人已确认先改文档或豁免）
	}
	files, err := lister.List()
	if err != nil {
		return fmt.Errorf("design 先行：设计仓清单读取失败（不改动）: %w", err)
	}
	if word == "" {
		return &DesignFirstError{Kind: kind, Repo: "core_design",
			Path: "concepts/" + strings.ToLower(kind) + ".md", Why: "对象 spec.designRef 缺席"}
	}
	repo, p := parseDesignRefWord(word, files)
	for _, f := range files {
		if f.Repo == repo && f.Path == p {
			return nil // 在册且指向存在的文档——放行
		}
	}
	return &DesignFirstError{Kind: kind, Repo: repo, Path: p,
		Why: fmt.Sprintf("spec.designRef=%q 指向的文档不在设计仓", word)}
}
