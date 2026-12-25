// Package sessiontools —— 会话工具面的机械闸（core_design/concepts/session.md §1/§3）。
//
// 两条铁律的机械承载：
//   - 会话零执行 ≠ 会话零工具：chat 会话注入 global **只读**工具集（查 ServiceDesc/
//     Interface 货架、context.find/pack/expand、读 Status/事件/run）；
//   - 执行类（git clone/构建/改代码/写外部/写权威文档）只在 workflow 的 headless
//     agent 节点——由 profile 权限档**机械强制**（profile 决定可见工具集，不靠提示词自觉）。
//
// 分界是纯函数、零外部依赖：装配层与 API 面共用同一份目录与判定（单一真相源），
// 判据「chat 会话工具面零执行 ops」可直接对 VisibleTools(ProfileChat) 逐条断言。
package sessiontools

// Kind 工具类（只读 / 执行）。chat 档只含 read；exec 档只出现在 headless。
type Kind string

const (
	KindRead Kind = "read" // 只读查询（chat 会话允许）
	KindExec Kind = "exec" // 写/执行（仅 headless agent 节点）
)

// Tool 一条工具目录项（name=op 名，kind=类，desc=人话说明——注入面与闸门同源）。
type Tool struct {
	Name string `json:"name"`
	Kind Kind   `json:"kind"`
	Desc string `json:"desc"`
}

// Profile 权限档（session.md §3「profile 权限档机械强制」）。
type Profile string

const (
	ProfileChat     Profile = "chat"     // 人挂 chat 会话：只读工具集，零执行
	ProfileHeadless Profile = "headless" // workflow agent 节点：只读 + 执行工具集
)

// global 只读工具集（session.md §3 三路注入中的「工具使用」+ builtin RAG 查询面）。
// 名称与 cored 读面端点同形态（/v1/objects/ServiceDesc、/v1/context/find…）——注入即可查。
var globalReadOnly = []Tool{
	{Name: "servicedesc.list", Kind: KindRead, Desc: "查 ServiceDesc 货架：每个系统提供什么能力"},
	{Name: "interface.list", Kind: KindRead, Desc: "查 Interface 货架：系统对外接口"},
	{Name: "context.find", Kind: KindRead, Desc: "builtin RAG 检索相关文档（只读）"},
	{Name: "context.pack", Kind: KindRead, Desc: "上下文打包（只读）"},
	{Name: "context.expand", Kind: KindRead, Desc: "引用展开追上下文（只读）"},
	{Name: "status.read", Kind: KindRead, Desc: "读 Status 状态声明"},
	{Name: "event.read", Kind: KindRead, Desc: "读事件归档"},
	{Name: "log.read", Kind: KindRead, Desc: "读运行节点和服务回执"},
	{Name: "run.read", Kind: KindRead, Desc: "读 workflow run 运行状态"},
}

// 执行类工具集（session.md §1 铁律 1：git clone/构建/改代码/写外部/写权威文档）。
// 仅 headless 档可见；chat 档任何情况下都不注入这些 name。
var execTools = []Tool{
	{Name: "git.clone", Kind: KindExec, Desc: "克隆代码仓（执行）"},
	{Name: "build.run", Kind: KindExec, Desc: "跑构建/测试（执行）"},
	{Name: "code.edit", Kind: KindExec, Desc: "改代码文件（执行）"},
	{Name: "http.write", Kind: KindExec, Desc: "发写请求到外部系统（执行）"},
	{Name: "doc.apply", Kind: KindExec, Desc: "写权威文档 apply（执行）"},
	{Name: "shell.exec", Kind: KindExec, Desc: "本地命令执行（执行）"},
}

func cloneTools(in []Tool) []Tool {
	out := make([]Tool, len(in))
	copy(out, in)
	return out
}

// GlobalReadOnlyTools global 只读工具集（注入面展示用；返回副本防调用方改目录）。
func GlobalReadOnlyTools() []Tool { return cloneTools(globalReadOnly) }

// ExecTools 执行类工具集（仅 headless；返回副本）。
func ExecTools() []Tool { return cloneTools(execTools) }

// ValidProfile 形态合法判定。
func ValidProfile(p Profile) bool { return p == ProfileChat || p == ProfileHeadless }

// VisibleTools 权限档可见工具集（机械闸的单一真相源）：
// chat=只读；headless=只读+执行；未知档=空集（fail-closed，绝不放大权限）。
func VisibleTools(p Profile) []Tool {
	switch p {
	case ProfileChat:
		return cloneTools(globalReadOnly)
	case ProfileHeadless:
		out := cloneTools(globalReadOnly)
		return append(out, cloneTools(execTools)...)
	default:
		return []Tool{}
	}
}

// Allowed 单 op 判定（注入面逐项过闸；未知档/未知 op 一律拒）。
func Allowed(p Profile, name string) bool {
	for _, t := range VisibleTools(p) {
		if t.Name == name {
			return true
		}
	}
	return false
}

// GateResult 批量过闸结果（denied 非空=有被机械拦下的执行 op——可观测不静默）。
type GateResult struct {
	Allowed []string `json:"allowed"`
	Denied  []string `json:"denied"`
	OK      bool     `json:"ok"`
}

// Gate 批量判定（保持输入次序；重复 name 保序去重由调用方负责，本面只做机械允许/拒绝）。
func Gate(p Profile, names []string) GateResult {
	r := GateResult{Allowed: []string{}, Denied: []string{}, OK: true}
	for _, n := range names {
		if Allowed(p, n) {
			r.Allowed = append(r.Allowed, n)
		} else {
			r.Denied = append(r.Denied, n)
			r.OK = false
		}
	}
	return r
}

// ChatExecOps chat 档可见工具中的执行 op 名（判据「chat 工具面零执行 ops」的探针：
// 正常恒空；非空=权限档闸坏了）。
func ChatExecOps() []string {
	out := []string{}
	for _, t := range VisibleTools(ProfileChat) {
		if t.Kind == KindExec {
			out = append(out, t.Name)
		}
	}
	return out
}
