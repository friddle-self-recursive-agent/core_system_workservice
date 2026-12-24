package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	mi "github.com/friddle-self-recursive-agent/core_system_workservice/internal/proxyconnector"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// Projection deliberately omits auth, paths, query strings, and provider config.
type providerView struct {
	Name      string   `json:"name"`
	Type      string   `json:"type"`
	Parents   []string `json:"parents"`
	Consumers []string `json:"consumers,omitempty"`
	Endpoint  string   `json:"endpoint,omitempty"`
	Managed   bool     `json:"managed,omitempty"`
	Count     int      `json:"nodeCount,omitempty"`
}

func providerEdges(spec map[string]any) []string {
	links := map[string]bool{}
	var walk func(any)
	walk = func(x any) {
		switch v := x.(type) {
		case string:
			if n, ok := strings.CutPrefix(v, "Provider/global/"); ok && n != "" && !strings.ContainsAny(n, "/?# \n") {
				links[n] = true
			}
		case []any:
			for _, w := range v {
				walk(w)
			}
		case map[string]any:
			for k, w := range v {
				if k != "auth" && k != "secret" {
					walk(w)
				}
			}
		}
	}
	walk(spec)
	out := make([]string, 0, len(links))
	for k := range links {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
func providerViews(objs, agents []*repository.Object) []providerView {
	users := map[string][]string{}
	for _, a := range agents {
		if a.Scope != "global" {
			continue
		}
		for _, p := range providerEdges(scheme.SpecOfYAMLDoc(a.Content)) {
			users[p] = append(users[p], a.Name)
		}
	}
	rows := make([]providerView, 0, len(objs))
	for _, o := range objs {
		if o.Scope != "global" {
			continue
		}
		spec := scheme.SpecOfYAMLDoc(o.Content)
		typ, _ := scheme.ProviderSubtypeOf(spec)
		if typ == "" {
			typ = "generic"
		}
		row := providerView{Name: o.Name, Type: typ, Parents: providerEdges(spec), Consumers: users[o.Name], Managed: spec[schemelib.ProviderFieldConnector] == mi.Connector && (typ == schemelib.ProviderSpecKindCli || typ == schemelib.ProviderSpecKindDocker)}
		if typ == scheme.ProviderSubtypeProxy {
			endpoint, _ := spec[schemelib.ProviderFieldEndpoint].(string)
			if scheme.ValidateProxyEndpoint(endpoint) == nil {
				row.Endpoint = endpoint
			}
			if cfg, ok := spec[schemelib.ProviderFieldConfig].(map[string]any); ok {
				row.Count, _ = cfg["nodeCount"].(int)
			}
		}
		sort.Strings(row.Consumers)
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	return rows
}

func registerProviderRoutes(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/provider-tree", func(w http.ResponseWriter, r *http.Request) {
		if d.objects == nil {
			writeJSON(w, 503, map[string]string{"error": "对象存储不可用"})
			return
		}
		src, err := d.objects.List(r.Context(), schemelib.KindProvider, "global")
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": "Provider 列表读取失败"})
			return
		}
		agents, err := d.objects.List(r.Context(), schemelib.KindAgent, "global")
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": "Agent 列表读取失败"})
			return
		}
		writeJSON(w, 200, map[string]any{"providers": providerViews(src, agents), "canManage": d.applier != nil && restartAdminAllowed(d, subjectFrom(r, nil)) == nil})
	})
	mux.HandleFunc("POST /v1/connectops-mihomo/ensure", func(w http.ResponseWriter, r *http.Request) {
		fail := func(code int, msg string) { writeJSON(w, code, map[string]string{"error": msg}) }
		if d.applier == nil || d.objects == nil {
			fail(405, "当前部署未开启写入")
			return
		}
		sub := subjectFrom(r, nil)
		if restartAdminAllowed(d, sub) != nil {
			fail(403, "需要全局写入权限")
			return
		}
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			fail(415, "请提交 JSON")
			return
		}
		var req mi.Source
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		dec.DisallowUnknownFields()
		if dec.Decode(&req) != nil || !mi.Name.MatchString(req.Name) {
			fail(400, "Provider 名称或参数无效")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 210*time.Second)
		defer cancel()
		sec, ok := d.o.secrets.(interface{ Resolve(string) (string, error) })
		if !ok {
			fail(503, "缺少 Secret 存储")
			return
		}
		src := req
		if src.Bind == "" {
			src.Bind = "127.0.0.1"
		}
		if src.Port == 0 {
			src.Port = 17890
		}
		parent, err := d.objects.Get(ctx, schemelib.KindProvider, "global", src.Name)
		if err == nil {
			found, err := readSource(parent)
			if err != nil {
				fail(409, err.Error())
				return
			}
			if req.Mode != "" || req.SecretRef != "" || req.Bind != "" || req.Port != 0 || len(req.Clients) > 0 {
				fail(409, "名称已存在，请从树中刷新已有 Provider")
				return
			}
			src = found
		} else if !errors.Is(err, repository.ErrNotFound) {
			fail(503, "读取上游失败")
			return
		}
		if err := src.Validate(); err != nil {
			fail(400, err.Error())
			return
		}
		// Resolve neither credentials nor an executable from caller-supplied configuration.
		conn, err := d.objects.Get(ctx, schemelib.KindConnectorOps, "global", mi.Command)
		if err != nil || conn == nil || !mi.Registered(conn.Content) {
			fail(503, "请先安装并启用独立 ConnectorOps connectops-mihomo（cli / ensure-v1）")
			return
		}
		start, err := mi.Runner()
		if err != nil {
			fail(503, err.Error())
			return
		}
		raw, err := sec.Resolve(src.SecretRef)
		if err != nil || raw == "" {
			fail(400, "请先在秘密管理中保存订阅地址")
			return
		}
		opt := apply.Options{FieldManager: mi.Command, ReasonRef: mi.Command + "/ensure/" + src.Name, Subject: sub, DesignAck: true}
		result, err := ensureProvider(ctx, d, src, raw, parent, opt, start)
		if err != nil {
			fail(422, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"source": "Provider/global/" + src.Name, "provider": "Provider/global/" + src.Name + "-http", "result": result})
	})
}

func readSource(o *repository.Object) (mi.Source, error) {
	var d schemelib.SpecDocument[schemelib.ProxySourceSpec]
	if yaml.Unmarshal(o.Content, &d) != nil || d.Spec.Connector != mi.Connector {
		return mi.Source{}, errors.New("同名对象不是 Mihomo 上游")
	}
	s := d.Spec
	return mi.Source{Name: o.Name, Mode: s.Type, SecretRef: s.Auth.Secret.Source, Bind: s.Config.Bind, Clients: s.Config.Clients, Port: s.Config.Port}, nil
}
func providerObject(name string, rv int64, spec schemelib.ProviderSpec) *repository.Object {
	b, _ := yaml.Marshal(map[string]any{schemelib.EnvelopeFieldApiVersion: "core/v1", schemelib.EnvelopeFieldKind: schemelib.KindProvider, schemelib.EnvelopeFieldMetadata: map[string]string{"scope": "global", "name": name}, schemelib.EnvelopeFieldSpec: spec})
	return &repository.Object{Kind: schemelib.KindProvider, Scope: "global", Name: name, Content: b, ResourceVersion: rv}
}

type proxyRunner = mi.Start

func ensureProvider(ctx context.Context, d *deps, s mi.Source, secret string, parent *repository.Object, opt apply.Options, start proxyRunner) (mi.Result, error) {
	var zero mi.Result
	name := s.Name + "-http"
	ref := "Provider/global/" + s.Name
	var rv int64
	child, err := d.objects.Get(ctx, schemelib.KindProvider, "global", name)
	if err == nil {
		spec := scheme.SpecOfYAMLDoc(child.Content)
		if spec[schemelib.ProviderFieldType] != scheme.ProviderSubtypeProxy || spec[schemelib.ProviderFieldUpstreamRef] != ref || spec[schemelib.ProviderFieldConnector] != mi.Connector {
			return zero, errors.New("拒绝覆盖其他来源的下游 Provider")
		}
		rv = child.ResourceVersion
	} else if !errors.Is(err, repository.ErrNotFound) {
		return zero, errors.New("读取下游失败")
	}
	if parent == nil {
		parent = providerObject(s.Name, 0, schemelib.ProviderSpec{
			Type: s.Mode, Connector: mi.Connector,
			Auth:   &schemelib.ProviderSpecAuth{Secret: &schemelib.ProviderSpecAuthSecret{Source: s.SecretRef}},
			Config: map[string]any{"port": s.Port, "bind": s.Bind, "clients": s.Clients},
		})
		res, err := d.applier.Apply(ctx, parent, opt)
		if err != nil {
			return zero, fmt.Errorf("上游 Provider 注册失败: %w", err)
		}
		parent.ResourceVersion = res.RV
	}
	return start(ctx, s, secret, func(result mi.Result) error {
		live, e := d.objects.Get(ctx, schemelib.KindProvider, "global", s.Name)
		if e != nil || live.ResourceVersion != parent.ResourceVersion {
			return errors.New("初始化期间上游配置已变更，请刷新重试")
		}
		proxy := providerObject(name, rv, schemelib.ProviderSpec{
			Type: scheme.ProviderSubtypeProxy, Connector: mi.Connector, Endpoint: result.Endpoint, UpstreamRef: ref,
			Config: map[string]any{"nodeCount": result.Count},
		})
		if _, e = d.applier.Apply(ctx, proxy, opt); e != nil {
			return fmt.Errorf("下游 Provider 注册失败: %w", e)
		}
		return nil
	})
}
