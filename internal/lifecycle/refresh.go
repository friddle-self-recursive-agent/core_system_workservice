package lifecycle

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// refreshStates are the states whose plan the engine owns. A paused or
// deleted system keeps its state until an administrator moves it.
var refreshStates = []string{"insync", "syncing", "outofsync"}

// planRefresh replaces each target's current plan with one built from the
// committed inputs. One preview and one confirmation cover every system,
// while each replacement keeps its own receipt and loop.
func (g *Graph) planRefresh(p *Plan, q Request) error {
	if q.Group != "" && (q.System != "" && q.System != "*" || !slug.MatchString(q.Group) || q.Group == "global" || q.Group == "builtin") {
		return errors.New("按系统子树重新规划时 system 留空或填 *，并提供有效的系统作用域名")
	}
	p.Systems, p.Event = nil, schemelib.EventTypeSystemChannel
	// Only a named single system holds back on a problem. Group and *
	// previews report per-system notes and refresh the rest.
	single := q.System != "*" && q.Group == ""
	var found bool
	for _, sys := range g.Systems {
		if sys.Source != schemelib.KindServiceDesc {
			continue
		}
		if q.Group != "" {
			if !g.SystemTree.Contains(q.Group, sys.Name) {
				continue
			}
		} else if q.System != "*" && sys.Name != q.System {
			continue
		}
		found = true
		if !slices.Contains(refreshStates, sys.State) {
			if single {
				return fmt.Errorf("系统 %s 当前为 %s，不能重新规划；请先切换状态", sys.Name, sys.State)
			}
			p.Warnings = append(p.Warnings, fmt.Sprintf("%s · %s，跳过", sys.Name, sys.State))
			continue
		}
		if sys.Legacy && !g.HasPolicy(sys) {
			p.Warnings = append(p.Warnings, sys.Name+" · 存量登记且未绑定方案，跳过")
			continue
		}
		next := g.RevisionPlan(sys, sys.Root, "refresh", "")
		p.Changes = append(p.Changes, fmt.Sprintf("%s · %s → syncing · 按当前输入执行新一轮", sys.Name, sys.State))
		if i := slices.IndexFunc(g.Plans, func(e PlanEntry) bool { return e.Receipt == sys.Receipt }); i >= 0 {
			var claimed []string
			for _, s := range g.Plans[i].Stages {
				if s.Claimed() || s.Uncertain {
					claimed = append(claimed, fmt.Sprintf("%s 运行 #%d", s.Kind, s.Run))
				}
			}
			if len(claimed) > 0 {
				note := fmt.Sprintf("%s 的当前计划仍在等待 %s 的回执", sys.Name, strings.Join(claimed, "、"))
				// A worker that may still be running is never abandoned by a
				// plain refresh. force records the administrator's own decision.
				if q.Force {
					p.Warnings = append(p.Warnings, note+"；将放弃这些运行，其后续回执不再采纳")
				} else {
					p.Blockers = append(p.Blockers, note+"；确认执行机已退出后加 force")
				}
			}
		}
		if len(next.Blockers) > 0 {
			note := sys.Name + " · " + strings.Join(next.Blockers, "；")
			// One unbindable system must not hold back the rest of a group.
			// Its replacement is recorded failed, so the reason stays visible.
			if single {
				p.Blockers = append(p.Blockers, note)
			} else {
				p.Warnings = append(p.Warnings, note)
			}
		}
		p.Impact = append(p.Impact, g.Impact(sys.Root)...)
		p.Systems = append(p.Systems, sys.Name)
	}
	if !found {
		return errors.New("未找到目标系统")
	}
	if len(p.Systems) == 0 {
		return errors.New("没有可重新规划的系统")
	}
	p.Impact = unique(p.Impact)
	return nil
}
