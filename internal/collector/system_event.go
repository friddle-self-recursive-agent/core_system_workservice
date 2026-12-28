package collector

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// VerifyEvent rederives the decision against the active source and filter.
// An operator replay uses the archived connector event, never the replay note.
func (p Policy) VerifyEvent(body, involved, typ, key, workflow string, now time.Time) (Observation, string, string, error) {
	var v struct {
		Kind, Source, Connector, Ticket, Route string
		Finding                                struct {
			ObservedAt, Environment, Namespace, Service, Rule, Frame string
			Count                                                    int
		}
	}
	var zero Observation
	if !p.SystemRouting || !p.Enabled || p.Involved == "" || involved != p.Involved || json.Unmarshal([]byte(body), &v) != nil || v.Kind != "Collector" {
		return zero, "", "", errors.New("没有启用系统路由或采集证据无效")
	}
	f := v.Finding
	lane := p.Environments[f.Environment]
	at, e := time.Parse(time.RFC3339Nano, f.ObservedAt)
	if e != nil || lane.Event == "" || lane.Event != typ || workflow != lane.Workflow || (lane.Class != "production" && lane.Class != "test") {
		return zero, "", "", errors.New("事件类型、时间或工作流与环境绑定不符")
	}
	o := Observation{Environment: f.Environment, Namespace: f.Namespace, Service: f.Service, Rule: f.Rule, Count: f.Count, Frame: f.Frame, At: at}
	for _, s := range p.Sources {
		if s.Name != v.Source || s.Connector() == "" || s.Connector() != v.Connector || s.Mode == "stream" {
			continue
		}
		d := p.Decide(s, o, Incident{}, now)
		if d.Route == "" || d.Route != v.Route || d.Incident.Ticket != v.Ticket || fmt.Sprintf("collector:%s:%d", d.Key, at.UnixNano()) != key {
			break
		}
		return o, d.Route, v.Ticket, nil
	}
	return zero, "", "", errors.New("采集来源、时效、工单指纹或分流规则未通过校验")
}
