package refresolve

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type Reader interface {
	Get(context.Context, string, string, string) (*repository.Object, error)
}

// CodeRefs lives for one request / polling round. Never carry a provider
// resolution across principals or past the next configuration refresh.
type CodeRefs struct {
	source Reader
	engine Engine
	bases  map[string]*url.URL
}

func NewCodeRefs(source Reader) *CodeRefs {
	c := &CodeRefs{source: source, bases: map[string]*url.URL{}}
	c.engine.Resolvers = []Resolver{c}
	return c
}

var segment = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)
var invalidRef = errors.New("invalid or unavailable code reference")

func (c *CodeRefs) read(ctx context.Context, ref, kind string, out any) error {
	parts := strings.Split(ref, "/")
	// The monitor is global. Never follow an untrusted cross-tenant pointer.
	if c.source == nil || len(parts) != 3 || parts[0] != kind || parts[1] != "global" || !segment.MatchString(parts[2]) {
		return invalidRef
	}
	o, err := c.source.Get(ctx, kind, parts[1], parts[2])
	if err != nil || o == nil || yaml.Unmarshal(o.Content, out) != nil {
		return invalidRef
	}
	return nil
}

func (c *CodeRefs) URL(ctx context.Context, ref string) (string, error) {
	var doc schemelib.SpecDocument[schemelib.RefSpec]
	if err := c.read(ctx, ref, schemelib.KindRef, &doc); err != nil {
		return "", err
	}
	decl := doc.Spec.Resolve
	if decl == nil {
		return "", invalidRef
	}
	params := make(map[string]string, len(decl.Params))
	for key, value := range decl.Params {
		s, ok := value.(string)
		if !ok {
			return "", invalidRef
		}
		params[key] = s
	}
	result, err := c.engine.Resolve(ctx, Spec{System: decl.System, Type: string(decl.Type), Params: params})
	if err != nil {
		return "", err
	}
	return result.Value, nil
}

func (c *CodeRefs) CanResolve(system, typ string) bool {
	return (system == "stand-developer-system" || system == "developer-system") && typ == "code"
}

func (c *CodeRefs) Resolve(ctx context.Context, s Spec, depth int) (*Resolution, error) {
	if !c.CanResolve(s.System, s.Type) || depth > 2 {
		return nil, invalidRef
	}
	ref, project := s.Params[schemelib.CodeRefParamsFieldProviderRef], s.Params[schemelib.CodeRefParamsFieldProject]
	parts := strings.Split(project, "/")
	if len(parts) < 2 {
		return nil, invalidRef
	}
	for _, part := range parts {
		if !segment.MatchString(part) {
			return nil, invalidRef
		}
	}
	base := c.bases[ref]
	if base == nil {
		var p schemelib.SpecDocument[schemelib.ProviderSpec]
		if err := c.read(ctx, ref, schemelib.KindProvider, &p); err != nil {
			return nil, err
		}
		if p.Spec.Connector != "connectops-onedev" && p.Spec.Connector != "ConnectorOps/global/connectops-onedev" {
			return nil, invalidRef
		}
		raw, _ := p.Spec.Config[schemelib.CodeProviderConfigFieldWebBaseUrl].(string)
		if raw == "" {
			raw, _ = p.Spec.Config[schemelib.CodeProviderConfigFieldBaseUrl].(string)
		}
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
			return nil, invalidRef
		}
		base = u
		c.bases[ref] = u
	}
	return &Resolution{Value: base.JoinPath(parts...).String(), By: ref, At: time.Now()}, nil
}
