// w7rv_admission.go —— issue #104：出厂 rv=0 对象的 Apply 准入包装。
//
// 背景：SQLite 后端 applyWrite 对「库内已存在且请求 rv=0」一律 ErrAlreadyExists，
// 而 Scheme/builtin/default 等出厂对象从未经历 create 流程、库内 rv 恒 0：
//   - 请求 rv=0 → 400「对象已存在（需携带读到的 resourceVersion）」；
//   - 请求 rv=1 → 409（读到 1，库内 0）。
//     Apply 通路对出厂对象完全关闭，与「scheme 中改配置」口径矛盾。
//
// 本文件只在既有写路径之外**加一层准入判定包装**：
//   - 请求 rv>0：原样委派后端，乐观锁语义（含冲突/noop）一字不改；
//   - 请求 rv=0 且库内 rv>0：原样委派，盲写保护不变；
//   - 请求 rv=0 且库内 rv=0（出厂未版本化对象）：视为「未携带 rv」，允许一次
//     0→1 首次写入（走后端可选能力 WriteUnversioned；git 后端原生支持则直接委派）。
//
// 装配点（不在本 agent 文件互斥范围，交主 agent 接线）：
//
//	engine := &apply.Engine{Sch: sch, Repo: repository.NewRVAdmissionRepo(repo), ...}
//
// 不改 sqlite.go / git.go / apply.go / main.go 中任何既有写路径函数。
package repository

import (
	"context"
	"errors"
	"fmt"
)

// UnversionedWriter 可选写能力：库内 rv=0 的未版本化对象首次写入（0→1）。
// 由 SQLite 后端在 w7rv_unversioned.go 实现；git 后端不需要（其 applyWrite 原生允许）。
type UnversionedWriter interface {
	WriteUnversioned(ctx context.Context, o *Object, fieldManager, reasonRef string) (int64, string, error)
}

// rvReader 可选读能力：从权威列直读 resourceVersion（而非从正文 metadata 解析）。
// Scheme 对象正文为保护注释/镜像逐字节而不写 rv 反写行，Get().ResourceVersion 恒 0，
// 故准入判定优先走此口面取库内真值。
type rvReader interface {
	GetRV(ctx context.Context, kind, scope, name string) (int64, error)
}

// RVAdmissionRepo 文档库写面的 rv 准入装饰器：Repository 其余能力原样透传，
// 仅 Write 在「rv=0 + 库内 rv=0」这一空隙追加首次写入许可。
type RVAdmissionRepo struct {
	Repository
}

var _ Repository = (*RVAdmissionRepo)(nil)

// NewRVAdmissionRepo 用 rv 准入包装包裹任一文档库后端（幂等：已包装则原样返回）。
// base 为 nil 时不发明后端：Write 返回 ErrClosed，其余读面沿用带类型 nil 的既有行为。
func NewRVAdmissionRepo(base Repository) *RVAdmissionRepo {
	if wrapped, ok := base.(*RVAdmissionRepo); ok {
		return wrapped
	}
	return &RVAdmissionRepo{Repository: base}
}

// Write 实现 Repository.Write：rv>0 与「库内 rv>0」两路严格保持既有语义，
// 只有「rv=0 + 库内 rv=0」的出厂对象空隙改判为允许的首次写入。
func (r *RVAdmissionRepo) Write(ctx context.Context, o *Object, fieldManager, reasonRef string) (int64, string, error) {
	if r == nil || r.Repository == nil {
		return 0, "", ErrClosed
	}
	if fieldManager == "" {
		return 0, "", ErrNoFieldManager
	}
	if o == nil || o.Content == nil {
		return 0, "", fmt.Errorf("%w: 空内容", ErrContent)
	}
	// ① rv>0：乐观锁原路径，零干预（冲突/幂等/未知 kind 守卫全在后端既有函数内）。
	if o.CreateOnly || o.ResourceVersion > 0 {
		return r.Repository.Write(ctx, o, fieldManager, reasonRef)
	}
	// ② rv=0：先问库内现值，再决定是创建、盲写拒绝、还是首次写入放行。
	// Get/GetRV 同时承担 scheme 注册闸门：未知 kind 在此原样拒绝，不进写队列。
	storedRV, err := r.storedRV(ctx, o)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return r.Repository.Write(ctx, o, fieldManager, reasonRef) // 缺席=创建
		}
		return 0, "", err
	}
	// ③ 决策表（与单测共用同一纯函数）：仅「rv=0 + 库内 rv=0」判为首次写入放行，
	// 其余（含已版本化盲写）原样委派后端，错误形态/审计口径不变。
	allow, firstWrite := w7rvAdmit(o.ResourceVersion, storedRV)
	if !allow || !firstWrite {
		return r.Repository.Write(ctx, o, fieldManager, reasonRef)
	}
	if uw, ok := r.Repository.(UnversionedWriter); ok {
		return uw.WriteUnversioned(ctx, o, fieldManager, reasonRef)
	}
	return r.Repository.Write(ctx, o, fieldManager, reasonRef) // 无该能力=原语义（git 后端原生支持）
}

// storedRV 取库内权威 rv：可选 GetRV 口面优先（Scheme 正文无 rv 反写行），
// 否则回退 Repository.Get 的正文投影（git 后端）。
func (r *RVAdmissionRepo) storedRV(ctx context.Context, o *Object) (int64, error) {
	if rr, ok := r.Repository.(rvReader); ok {
		return rr.GetRV(ctx, o.Kind, o.Scope, o.Name)
	}
	cur, err := r.Repository.Get(ctx, o.Kind, o.Scope, o.Name)
	if err != nil {
		return 0, err
	}
	return cur.ResourceVersion, nil
}

// w7rvAdmit 准入决策纯函数（rv<0 视同「携带了版本」交后端按冲突口径拒绝）。
// allow=false 仅出现在「对象已版本化(rv>0)却盲写(rv=0)」——既有盲写保护不撤销。
func w7rvAdmit(requestRV, storedRV int64) (allow bool, firstWrite bool) {
	if requestRV != 0 {
		return true, false
	}
	if storedRV > 0 {
		return false, false
	}
	return true, true
}
