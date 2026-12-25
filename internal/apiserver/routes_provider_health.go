package apiserver

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/providerhealth"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// ProviderProbe never accepts a URL, command, model prompt or credential from the caller.
type ProviderProbe func(ctx context.Context, provider string, revision int64, agent, connector, op string) string

func WithProviderProbe(ctx context.Context, probe ProviderProbe) Option {
	return func(o *options) { o.providerProbe = probe; o.probeContext = ctx }
}

type healthRoute struct {
	Agent    string `json:"agent"`
	Proxy    string `json:"proxy,omitempty"`
	Revision int64  `json:"revision"`
}
type probeProgress struct {
	ID    string `json:"id"`
	Agent string `json:"agent"`
	Error string `json:"error,omitempty"`
}
type providerStatus struct {
	Models      *modelOptions              `json:"modelOptions,omitempty"`
	Probe       *probeProgress             `json:"probe,omitempty"`
	Observation providerhealth.Observation `json:"observation"`
	CanManage   bool                       `json:"canManage"`
	Routes      []healthRoute              `json:"routes"`
	Op          string                     `json:"op,omitempty"`
	Revision    int64                      `json:"revision"`
	Connector   string                     `json:"connector,omitempty"`
}

func (d *deps) probeRoutes(ctx context.Context, ref string, spec map[string]any, out *providerStatus) {
	if d.o.providerProbe == nil || d.o.probeContext == nil || !strings.HasPrefix(ref, "Provider/global/") {
		return
	}
	key, _ := spec[schemelib.ProviderFieldConnector].(string)
	key = strings.TrimPrefix(key, "ConnectorOps/global/")
	if key == "" || strings.Contains(key, "/") {
		return
	}
	conn, err := d.objects.Get(ctx, schemelib.KindConnectorOps, "global", key)
	if err != nil || conn == nil {
		return
	}
	cs := scheme.SpecOfYAMLDoc(conn.Content)
	cfg, _ := cs[schemelib.ConnectorOpsFieldConfig].(map[string]any)
	op, _ := cfg["healthProbeOp"].(string)
	if op == "" || cfg["healthProbeProtocol"] != "agent-echo-v1" {
		return
	}
	ops, _ := cs[schemelib.ConnectorOpsFieldOps].([]any)
	for _, declared := range ops {
		if declared == op {
			out.Op = op
			out.Connector = key
			break
		}
	}
	if out.Op == "" {
		return
	}
	agents, err := d.objects.List(ctx, schemelib.KindAgent, "global")
	if err != nil {
		return
	}
	for _, agent := range agents {
		if agent == nil || agent.Scope != "global" {
			continue
		}
		a := scheme.SpecOfYAMLDoc(agent.Content)
		if a[schemelib.AgentFieldDefaultProvider] != ref && !d.modelProbeMember(ctx, a, ref) {
			continue
		}
		proxy, _ := a[schemelib.AgentFieldProxyProvider].(string)
		if !strings.HasPrefix(proxy, "Provider/global/") {
			proxy = ""
		}
		out.Routes = append(out.Routes, healthRoute{"Agent/global/" + agent.Name, proxy, agent.ResourceVersion})
	}
	sort.Slice(out.Routes, func(i, j int) bool { return out.Routes[i].Agent < out.Routes[j].Agent })
}

// Do not offer a probe route merely because an arbitrary Provider is
// mentioned by an Agent. The runtime verifies the binding and revision again.
func (d *deps) modelProbeMember(ctx context.Context, agent map[string]any, ref string) bool {
	allowed, _ := agent[schemelib.AgentFieldProviders].([]any)
	found := false
	for _, v := range allowed {
		if v == ref {
			found = true
			break
		}
	}
	if !found {
		return false
	}
	selections, _ := agent[schemelib.AgentFieldSelections].([]any)
	for _, s := range selections {
		entry, _ := s.(map[string]any)
		pool, _ := entry["pool"].(string)
		name, ok := strings.CutPrefix(pool, "Pool/global/")
		if entry["purpose"] != "model" || !ok || name == "" || strings.ContainsAny(name, "/\\?#") || strings.Contains(name, "..") {
			continue
		}
		obj, err := d.objects.Get(ctx, schemelib.KindPool, "global", name)
		if err != nil || obj == nil {
			continue
		}
		spec := scheme.SpecOfYAMLDoc(obj.Content)
		kind, _ := spec[schemelib.PoolFieldType].(string)
		if !strings.EqualFold(kind, "provider") {
			continue
		}
		members, _ := spec[schemelib.PoolFieldMembers].([]any)
		for _, m := range members {
			v, _ := m.(map[string]any)
			if v["ref"] == ref {
				return true
			}
		}
	}
	return false
}

func registerProviderHealth(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/model-providers", d.modelProfiles)
	var busy, progress sync.Map
	mux.HandleFunc("GET /v1/connector-providers/{name}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		sub := subjectFrom(r, nil)
		if sub == nil || !authenticatedSubject(r) {
			writeJSON(w, 401, map[string]string{"error": "需要登录"})
			return
		}
		ctx := r.Context()
		if (&systemLifecycle{deps: d}).admin(r) {
			ctx = repository.WithDocumentAccess(r.Context(), sub.ID(), func(_, action string) bool { return action == "read" })
		} else if d.o.perm == nil || d.o.perm.Check(*sub, "global", "read", permission.ByRole) != nil {
			writeJSON(w, 403, map[string]string{"error": "无读取权限"})
			return
		}
		key := r.PathValue("name")
		if d.objects == nil || key == "" || strings.Contains(key, "/") {
			writeJSON(w, 400, map[string]string{"error": "无效连接器"})
			return
		}
		providers, err := d.objects.List(ctx, schemelib.KindProvider, "global")
		if err != nil {
			writeJSON(w, 503, map[string]string{"error": "无法读取 Provider 绑定"})
			return
		}
		names := []string{}
		for _, p := range providers {
			if p == nil || p.Scope != "global" {
				continue
			}
			conn, _ := scheme.SpecOfYAMLDoc(p.Content)[schemelib.ProviderFieldConnector].(string)
			if conn == key || conn == "ConnectorOps/global/"+key {
				names = append(names, p.Name)
			}
		}
		sort.Strings(names)
		writeJSON(w, 200, map[string]any{"providers": names})
	})
	handle := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		fail := func(code int, msg string) { writeJSON(w, code, map[string]string{"error": msg}) }
		if d.o.health == nil || d.objects == nil {
			fail(503, "Provider 状态服务不可用")
			return
		}
		sub := subjectFrom(r, nil)
		if sub == nil || !authenticatedSubject(r) {
			fail(401, "需要登录")
			return
		}
		scope, name := r.PathValue("scope"), r.PathValue("name")
		if scope == "" || name == "" || strings.ContainsAny(scope+name, "/\\\r\n") {
			fail(400, "对象引用无效")
			return
		}
		manage := d.applier != nil && (&systemLifecycle{deps: d}).admin(r)
		if !manage && (d.o.perm == nil || d.o.perm.Check(*sub, scope, "read", permission.ByRole) != nil) {
			fail(403, "无读取权限")
			return
		}
		ref := "Provider/" + scope + "/" + name
		handedOff := false
		if r.Method == http.MethodPost {
			if !manage {
				fail(403, "需要全局管理权限")
				return
			}
			if _, loaded := busy.LoadOrStore(ref, true); loaded {
				fail(409, "正在测试，请勿重复提交")
				return
			}
			// The worker takes ownership of this lock after validation.
			defer func() {
				if !handedOff {
					busy.Delete(ref)
				}
			}()
		}
		ctx := r.Context()
		if manage {
			ctx = repository.WithDocumentAccess(r.Context(), sub.ID(), func(_, action string) bool { return action == "read" })
		}
		obj, err := d.objects.Get(ctx, schemelib.KindProvider, scope, name)
		if err != nil || obj == nil {
			fail(404, "Provider 不可用")
			return
		}
		rv := obj.ResourceVersion
		out := providerStatus{Revision: rv, CanManage: manage, Observation: d.o.health.Read(ref, rv)}
		if manage {
			out.Models = d.modelOptions(ctx, obj)
			d.probeRoutes(ctx, ref, scheme.SpecOfYAMLDoc(obj.Content), &out)
			if state, ok := progress.Load(ref); ok {
				out.Probe = state.(*probeProgress)
			}
		} else {
			out.Observation.Actor = ""
			out.Observation.Agent = ""
		}
		if r.Method == http.MethodGet {
			writeJSON(w, 200, out)
			return
		}
		var req struct {
			Action        string `json:"action"`
			Revision      int64  `json:"revision"`
			Agent         string `json:"agent"`
			AgentRevision int64  `json:"agentRevision"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
		dec.DisallowUnknownFields()
		if strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0]) != "application/json" || dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF {
			fail(400, "请提交合法的操作和版本")
			return
		}
		if req.Revision != rv {
			fail(409, "Provider 已变更，请刷新")
			return
		}
		var reason string
		switch req.Action {
		case "models":
			if req.Agent != "" || req.AgentRevision != 0 {
				fail(400, "模型发现不接收执行参数")
				return
			}
			d.serveModelList(w, ctx, obj, out)
			return
		case "ok", "broken":
			if req.Agent != "" || req.AgentRevision != 0 {
				fail(400, "手动标记不接收调用参数")
				return
			}
			reason = "manual-" + req.Action
		case "test":
			if out.Op == "" || len(out.Routes) == 0 {
				fail(422, "不支持此 Provider 的连接测试，未声明可用测试接口或缺少绑定")
				return
			}
			valid := false
			for _, route := range out.Routes {
				if route.Agent == req.Agent && route.Revision == req.AgentRevision {
					valid = true
					break
				}
			}
			if !valid {
				fail(409, "Agent 绑定已变更，请刷新")
				return
			}
			// A model request outlives the ingress response deadline. Only poll with GET.
			job := &probeProgress{ID: rand.Text(), Agent: req.Agent}
			progress.Store(ref, job)
			out.Probe = job
			handedOff = true
			go func(actor string) {
				defer busy.Delete(ref)
				var failure string
				defer func() {
					if recover() != nil {
						failure = "测试中断，请重试"
					}
					if failure == "" {
						progress.Delete(ref)
						return
					}
					last := &probeProgress{ID: job.ID, Agent: job.Agent, Error: failure}
					progress.Store(ref, last)
					time.AfterFunc(5*time.Minute, func() { progress.CompareAndDelete(ref, last) })
				}()
				base := repository.WithDocumentAccess(d.o.probeContext, actor, func(scope, action string) bool { return scope == "global" && action == "read" })
				failure = d.finishProviderProbe(base, ref, name, actor, out, req.AgentRevision)
			}(sub.ID())
			writeJSON(w, http.StatusAccepted, out)
			return
		default:
			fail(400, "不支持的操作")
			return
		}
		latest, err := d.objects.Get(ctx, schemelib.KindProvider, scope, name)
		if err != nil || latest == nil || latest.ResourceVersion != rv {
			fail(409, "测试期间 Provider 已变更")
			return
		}
		err = d.o.health.RecordIfCurrent(ref, rv, reason, sub.ID(), "", "", &out.Observation.CheckedAt)
		if errors.Is(err, providerhealth.ErrObservationChanged) {
			fail(409, "已有更新回执，请刷新")
			return
		}
		if err != nil {
			fail(503, "状态持久化失败")
			return
		}
		progress.Delete(ref)
		out.Probe = nil
		out.Observation = d.o.health.Read(ref, rv)
		writeJSON(w, 200, out)
	}
	for _, method := range []string{"GET", "POST"} {
		mux.HandleFunc(method+" /v1/provider-health/{scope}/{name}", handle)
	}
}

func (d *deps) finishProviderProbe(base context.Context, ref, name, actor string, out providerStatus, agentRevision int64) string {
	ctx, cancel := context.WithTimeout(base, 135*time.Second)
	defer cancel()
	job := out.Probe
	reason := d.o.providerProbe(ctx, ref, out.Revision, job.Agent, out.Connector, out.Op)
	if reason == "context-limit" {
		return "上下文超限，未改变账户状态"
	}
	if reason == "output-limit" {
		return "单次输出超限，未改变账户状态"
	}
	if reason == "unsupported" {
		return "不支持此连接器的测试协议"
	}
	if base.Err() != nil {
		return "服务停止，测试中断"
	}
	if ctx.Err() != nil {
		reason = "model-timeout"
	}
	verify, done := context.WithTimeout(base, 5*time.Second)
	defer done()
	a, err := d.objects.Get(verify, schemelib.KindAgent, "global", strings.TrimPrefix(job.Agent, "Agent/global/"))
	if reason == "changed" || err != nil || a == nil || a.ResourceVersion != agentRevision {
		return "测试期间 Agent 绑定已变更或不可读，请刷新"
	}
	p, err := d.objects.Get(verify, schemelib.KindProvider, "global", name)
	if err != nil || p == nil || p.ResourceVersion != out.Revision {
		return "测试期间 Provider 已变更或不可读，请刷新"
	}
	err = d.o.health.RecordIfCurrent(ref, out.Revision, reason, actor, job.Agent, job.ID, &out.Observation.CheckedAt)
	if errors.Is(err, providerhealth.ErrObservationChanged) {
		return "已有更新回执，请刷新"
	}
	if err != nil {
		return "状态持久化失败"
	}
	return ""
}
