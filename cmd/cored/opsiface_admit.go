package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// opsiface_admit.go —— OpsInterface 声明准入（issue #212 R1/R2/R3/R4 写路径挂接；
// concepts/ops-interface.md §3 判据 1-4）。判定核心复用 repository.ConnectorOpsShapeGaps/
// RequiresGaps/ListIfaceSatisfiers 同一单点（Lint 与准入零双实现漂移）；本件只做装配投影：
//
//   - ConnectorOps 准入（R1/R4）：implements 须对上在册 Interface、ops ⊇ interface.ops、
//     接口须声明 protocolDoc——缺=ErrSpecInvalid 同族拒绝（400 直达作者）；
//   - ServiceDesc 准入（R2）：写路径校验本对象 requires level=must 项有满足者
//     （provides∨implements 可达）——缺=ErrSpecInvalid 同族拒绝（400 直达作者）；
//   - Workflow 准入（R3）：service/connectops 节点引用的 ServiceDesc 其 must requires
//     未满足=拒绝（声明期故障前移——调度面不再空运行到运行时才暴露接口缺位）。
//
// 满足者枚举=对象库现读（零缓存——apply 入库即生效，workflowDocLookup 同口径）。
// 库不可达/缺席 kind=零满足者诚实判定。

// opsIfaceConnectorAdmit ConnectorOps implements 闸（R1/R4 声明面）：implements 须对上
// 在册 Interface、ops 覆盖 interface.ops（可多不可少）、接口须声明 protocolDoc。
// 在册 Interface 表为空=设计契约面未并入本部署 docsRoot——诚实缺席口径
// （不把「无契约表」误判成「所有 implements 都不在册」；契约表在册即严格对账）。
func opsIfaceConnectorAdmit(repo repository.Repository) func([]byte) error {
	return func(raw []byte) error {
		od, err := repository.ParseConnectorOpsDecl(raw)
		if err != nil {
			return fmt.Errorf("ConnectorOps 接口标注不可解析（R1 准入——implements/ops 形态须可机读）: %w", err)
		}
		if len(od.Implements) == 0 {
			return nil // 无实现标注=无闸域
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		ifaces := repository.ListIfaceContracts(ctx, repo)
		if len(ifaces) == 0 {
			return nil // 契约表缺席=不可机读对账
		}
		gaps := repository.ConnectorOpsShapeGaps(od, ifaces)
		if len(gaps) == 0 {
			return nil
		}
		msgs := make([]string, 0, len(gaps))
		for _, g := range gaps {
			msgs = append(msgs, g.Detail)
		}
		return fmt.Errorf("OpsInterface 实现声明未过（R1/R4 准入拒绝，%d 项）：%s", len(gaps), strings.Join(msgs, "；"))
	}
}

// opsIfaceServiceAdmit ServiceDesc requires must 满足闸（R2）。
func opsIfaceServiceAdmit(repo repository.Repository) func([]byte) error {
	return func(raw []byte) error {
		sd, err := repository.ParseServiceIfaceDecl(raw)
		if err != nil {
			return fmt.Errorf("ServiceDesc 接口标注不可解析（R2 准入——requires/provides 形态须可机读）: %w", err)
		}
		if len(sd.Requires) == 0 {
			return nil // 无依赖声明=无闸域
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		providers, impls := repository.ListIfaceSatisfiers(ctx, repo)
		gaps := repository.RequiresGaps(sd, nil, providers, impls)
		if len(gaps) == 0 {
			return nil
		}
		msgs := make([]string, 0, len(gaps))
		for _, g := range gaps {
			msgs = append(msgs, g.Detail)
		}
		return fmt.Errorf("OpsInterface 依赖未满足（R2 准入拒绝，%d 项）：%s", len(gaps), strings.Join(msgs, "；"))
	}
}

// opsIfaceWorkflowAdmit Workflow service 节点依赖闸（R3）：节点引用的 service 锚解析其
// requires，must 项无满足者=拒绝。service 锚缺席由 ValidateDecl 既有闸承担（本闸不双报）。
func opsIfaceWorkflowAdmit(repo repository.Repository) func([]byte) error {
	return func(raw []byte) error {
		services := workflowServiceRefs(raw)
		if len(services) == 0 {
			return nil // 无 service 节点=无闸域
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		providers, impls := repository.ListIfaceSatisfiers(ctx, repo)
		get := func(name string) (repository.ServiceIfaceDecl, bool) {
			objs, err := repo.List(ctx, schemelib.KindServiceDesc, "")
			if err != nil {
				return repository.ServiceIfaceDecl{}, false
			}
			for _, o := range objs {
				if o.Name != name {
					continue
				}
				sd, perr := repository.ParseServiceIfaceDecl(o.Content)
				if perr != nil {
					return repository.ServiceIfaceDecl{}, false
				}
				return sd, true
			}
			return repository.ServiceIfaceDecl{}, false
		}
		var errs []string
		for _, svc := range services {
			sd, ok := get(svc)
			if !ok {
				continue // service 不在册=声明闸（ValidateDecl/调度面）既有域
			}
			sd.Path = "service:" + svc
			for _, g := range repository.RequiresGaps(sd, nil, providers, impls) {
				errs = append(errs, fmt.Sprintf("节点 service=%q：%s", svc, g.Detail))
			}
		}
		if len(errs) == 0 {
			return nil
		}
		return fmt.Errorf("OpsInterface 调用依赖未满足（R3 声明期拒绝，%d 项）：%s", len(errs), strings.Join(errs, "；"))
	}
}
