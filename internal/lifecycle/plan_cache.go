package lifecycle

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/assistance"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

const planCacheCapacity = 2048

var planCache = struct {
	sync.Mutex
	entries map[string]Plan
}{entries: map[string]Plan{}}

func planCacheKey(o *Object) string {
	sum := sha256.Sum256(o.Content)
	return o.Kind + "\x00" + o.Scope + "\x00" + o.Name + "\x00" + strconv.FormatInt(o.ResourceVersion, 10) + "\x00" + fmt.Sprintf("%x", sum)
}

func cachedReadPlan(o *Object) (Plan, error) {
	if o == nil || o.Content == nil {
		return Plan{}, errors.New("损坏的变更记录")
	}
	key := planCacheKey(o)
	planCache.Lock()
	if p, ok := planCache.entries[key]; ok {
		planCache.Unlock()
		return clonePlan(p), nil
	}
	planCache.Unlock()
	p, err := readPlanUncached(o)
	if err != nil {
		return p, err
	}
	planCache.Lock()
	if len(planCache.entries) >= planCacheCapacity {
		// A bounded cache is sufficient for the graph's active ChangePlans;
		// clearing avoids retaining stale test fixtures indefinitely.
		planCache.entries = map[string]Plan{}
	}
	planCache.entries[key] = clonePlan(p)
	planCache.Unlock()
	return clonePlan(p), nil
}

func readPlanUncached(o *Object) (Plan, error) {
	var env struct {
		Spec   Map
		Status Map
	}
	var p Plan
	if yaml.Unmarshal(o.Content, &env) != nil || env.Spec == nil || env.Status == nil {
		return p, errors.New("损坏的变更记录")
	}
	for k, v := range env.Status {
		env.Spec[k] = v
	}
	schemeRef, ok := env.Spec[schemelib.ChangePlanFieldSchemeRef].(string)
	if !ok && env.Spec[schemelib.ChangePlanFieldSchemeRef] != nil {
		return p, errors.New("无效变更方案引用")
	}
	b, err := json.Marshal(env.Spec)
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal(b, &p); err != nil || len(p.Digest) != 64 || o.Name != "change-"+p.Digest[:24] {
		return p, errors.New("无效变更标识")
	}
	p.Scheme = schemeRef
	p.Receipt = ID(o)
	return p, nil
}

func cloneStrings(in []string) []string {
	if in == nil {
		return nil
	}
	return append([]string(nil), in...)
}

func clonePlan(p Plan) Plan {
	p.Impact = cloneStrings(p.Impact)
	p.Systems = cloneStrings(p.Systems)
	p.Changes = cloneStrings(p.Changes)
	p.Reports = cloneStrings(p.Reports)
	p.Blockers = cloneStrings(p.Blockers)
	p.Warnings = cloneStrings(p.Warnings)
	if p.Environments != nil {
		envs := make([]EnvironmentStatus, len(p.Environments))
		for i, env := range p.Environments {
			envs[i] = env
			envs[i].Docs = cloneStrings(env.Docs)
		}
		p.Environments = envs
	}
	if p.Stages != nil {
		p.Stages = append([]Stage(nil), p.Stages...)
	}
	if p.Documents != nil {
		p.Documents = mapsClone(p.Documents)
	}
	if p.Loop != nil {
		loop := *p.Loop
		loop.PendingDiff = cloneStrings(loop.PendingDiff)
		loop.FailedChecks = cloneStrings(loop.FailedChecks)
		loop.AssistDependsOn = append([]assistance.Dependency(nil), loop.AssistDependsOn...)
		if loop.Pending != nil {
			pending := make(map[string]string, len(loop.Pending))
			for k, v := range loop.Pending {
				pending[k] = v
			}
			loop.Pending = pending
		}
		if loop.Cycle != nil {
			cycle := *loop.Cycle
			cycle.Checks = cloneStrings(loop.Cycle.Checks)
			cycle.Missing = cloneStrings(loop.Cycle.Missing)
			loop.Cycle = &cycle
		}
		p.Loop = &loop
	}
	return p
}

func mapsClone(in Map) Map {
	out := make(Map, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
