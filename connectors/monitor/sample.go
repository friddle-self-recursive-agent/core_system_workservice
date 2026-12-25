package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
)

// Sampler is an opt-in, read-only capability. A connector that only accepts
// ordinary workflow calls cannot inherit the scheduled reader's credentials.
type Sampler interface {
	InspectSample(context.Context, Sample) (Result, error)
}

// Sample comes from trusted documents. Never log or archive it.
type Sample struct {
	Key, Environment string
	Namespaces       []string
	LogTable         any
	Checks           []map[string]string
	Config           json.RawMessage
	Settings         map[string]any
}

func (c Connector) InspectSample(ctx context.Context, s Sample) (Result, error) {
	var conf map[string]any
	endpoint, _ := s.Settings["endpoint"].(string)
	u, e := url.Parse(endpoint)
	if e != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(s.Namespaces) == 0 || json.Unmarshal(s.Config, &conf) != nil || conf["url"] != endpoint || conf["username"] == nil || conf["password"] == nil {
		return Result{}, errors.New("unsupported monitor provider binding")
	}
	conf["collectorNamespaces"] = s.Namespaces
	conf["collectorChecks"] = s.Checks
	conf["collectorLogTable"] = s.LogTable
	if cluster, ok := s.Settings["cluster"].(string); ok {
		conf["collectorCluster"] = cluster
	}
	raw, e := json.Marshal(conf)
	if e != nil {
		return Result{}, errors.New("invalid sample configuration")
	}
	key := c.Name + "-" + s.Environment
	result, e := Collect(ctx, map[string]json.RawMessage{key: raw})
	if e != nil {
		return Result{}, e
	}
	if result.Summary[key] == nil {
		return Result{}, errors.New("missing source summary")
	}
	result.Summary = map[string]map[string]any{s.Key: result.Summary[key]}
	return result, nil
}
