// routes_service_health.go —— GET /v1/service/health 服务实例现实面健康读面（issue #392 修法 2）。
//
// deploy 视图健康探针「读面未接入·未验证」的落点：声明×实例对账（ServiceDesc ×
// ServiceInstance 文档库真账）+ 桥活性（WithServiceSpawnHealth 注入的 BridgeHealth 现读）+
// 心跳存活判定（实例 status.lastHeartbeat 在新鲜窗口内=healthy）。零发明：实例缺席/心跳陈旧/
// 桥不可达都如实投影，healthy 与否全部带形态与原因。
package apiserver

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// instanceHealthRow /v1/service/health 单系统行（声明×实例×心跳×桥）。
type instanceHealthRow struct {
	Service   string               `json:"service"`
	Scope     string               `json:"scope"`
	Declared  bool                 `json:"declared"`
	Instances []serviceInstanceRow `json:"instances"`
	Healthy   bool                 `json:"healthy"`
	Why       string               `json:"why"`
}

// serviceInstanceRow 单实例行（心跳新鲜度形态可解释）。
type serviceInstanceRow struct {
	Name          string `json:"name"`
	LastHeartbeat string `json:"lastHeartbeat,omitempty"`
	Fresh         bool   `json:"fresh"`
	Phase         string `json:"phase,omitempty"`
	Why           string `json:"why,omitempty"`
}

// instanceStaleAfter 心跳新鲜窗口（缺省 30min——spawn 会话受理/完成即续轮，超窗=实例
// 现实面沉默，healthy=false 缺口可见）。
const instanceStaleAfter = 30 * time.Minute

// serviceHealthView 声明×实例对账投影（纯函数：objects 缺席=nil 行集；bridgeHealth 可 nil
// ——桥缺席形态如实投影）。每 ServiceDesc 一行：无实例=Healthy=false（#392
// attention 判据同源）；有实例=任一实例心跳新鲜即 Healthy=true。
func serviceHealthView(objects ObjectSource, bridgeHealth func() map[string]any, now time.Time) map[string]any {
	bridge := map[string]any{"reachable": false, "present": false}
	if bridgeHealth != nil {
		if bh := bridgeHealth(); bh != nil {
			bridge = bh
			bridge["present"] = true
		}
	}
	out := map[string]any{"asOf": now.UTC().Format(time.RFC3339), "staleAfter": instanceStaleAfter.String(), "bridge": bridge}
	if objects == nil {
		out["systems"] = []instanceHealthRow{}
		out["degraded"] = true
		out["degradedWhy"] = "objects 读面未接线（文档库缺席——声明×实例对账不可读）"
		return out
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	descs, err := objects.List(ctx, schemelib.KindServiceDesc, "")
	if err != nil {
		out["systems"] = []instanceHealthRow{}
		out["degraded"] = true
		out["degradedWhy"] = "ServiceDesc 清单读失败（" + err.Error() + "）"
		return out
	}
	insts, _ := objects.List(ctx, schemelib.KindServiceInstance, "")
	rows := make([]instanceHealthRow, 0, len(descs))
	for _, d := range descs {
		row := instanceHealthRow{Service: d.Name, Scope: d.Scope, Declared: true}
		byScope := false
		for _, in := range insts {
			if in.Name == d.Name && in.Scope == d.Scope {
				byScope = true
				row.Instances = append(row.Instances, instanceRowOf(in, now))
			}
		}
		if !byScope {
			for _, in := range insts {
				if in.Name == d.Name {
					row.Instances = append(row.Instances, instanceRowOf(in, now))
				}
			}
		}
		if len(row.Instances) == 0 {
			row.Healthy = false
			row.Why = "还没有实例（声明在，现实面无 ServiceInstance——#392 接线前旧账）"
		} else if anyFresh(row.Instances) {
			row.Healthy = true
			row.Why = "实例心跳在新鲜窗口内（" + instanceStaleAfter.String() + "）"
		} else {
			row.Healthy = false
			row.Why = "实例心跳超窗（> " + instanceStaleAfter.String() + "）——现实面沉默，缺口可见"
		}
		rows = append(rows, row)
	}
	out["systems"] = rows
	return out
}

// instanceRowOf 单实例心跳新鲜度判定（status.lastHeartbeat 解析；缺席/不可解析=不新鲜，
// 原因随行——不拿查询时刻谎称心跳）。
func instanceRowOf(in *repository.Object, now time.Time) serviceInstanceRow {
	var doc struct {
		Status struct {
			Phase         string `yaml:"phase"`
			LastHeartbeat string `yaml:"lastHeartbeat"`
		} `yaml:"status"`
	}
	_ = yaml.Unmarshal(in.Content, &doc)
	return heartbeatRow(in.Name, doc.Status.Phase, doc.Status.LastHeartbeat, now)
}

func heartbeatRow(name, phase, stamp string, now time.Time) serviceInstanceRow {
	row := serviceInstanceRow{Name: name, Phase: strings.TrimSpace(phase), LastHeartbeat: strings.TrimSpace(stamp)}
	if row.LastHeartbeat == "" {
		row.Why = "实例无 lastHeartbeat（旧 backfill 行——#392 接线后由 spawn 受理/完成续命）"
		return row
	}
	t, err := time.Parse(time.RFC3339, row.LastHeartbeat)
	if err != nil {
		row.Why = "lastHeartbeat 不可解析（" + row.LastHeartbeat + "）"
		return row
	}
	row.Fresh = now.Sub(t) <= instanceStaleAfter
	if !row.Fresh {
		row.Why = "心跳 " + strconv.FormatInt(int64(now.Sub(t).Minutes()), 10) + " 分钟前（> 窗口）"
	}
	return row
}

// anyFresh 行集内任一实例心跳新鲜。
func anyFresh(rows []serviceInstanceRow) bool {
	for _, r := range rows {
		if r.Fresh {
			return true
		}
	}
	return false
}

// registerServiceHealthRoutes GET /v1/service/health（#392 健康探针读面）。
func registerServiceHealthRoutes(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/service/health", func(w http.ResponseWriter, r *http.Request) {
		var bridge func() map[string]any
		if d.o != nil {
			bridge = d.o.serviceSpawnHealth
		}
		writeJSON(w, http.StatusOK, serviceHealthView(d.objects, bridge, time.Now()))
	})
}
