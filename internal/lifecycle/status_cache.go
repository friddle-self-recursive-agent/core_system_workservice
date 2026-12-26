package lifecycle

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"sync"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/assistance"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// The system status projection only needs the lifecycle receipt fields. Parsing
// them directly avoids decoding the full ChangePlan map and JSON round trip on
// every status read (plans carry large change/document histories).
type statusSpecSection struct {
	Digest        string              `yaml:"digest"`
	SchemeRef     any                 `yaml:"schemeRef"`
	AssistVersion *int                `yaml:"assistVersion"`
	Environments  []EnvironmentStatus `yaml:"environments"`
}

type statusStatusSection struct {
	Phase         string              `yaml:"phase"`
	SystemLoop    *yamlSystemLoop     `yaml:"systemLoop"`
	Stages        []Stage             `yaml:"stages"`
	AssistVersion *int                `yaml:"assistVersion"`
	Environments  []EnvironmentStatus `yaml:"environments"`
}

type yamlSystemLoop struct {
	Cycle           *DesignCycle            `yaml:"designLoop"`
	System          string                  `yaml:"system"`
	From            string                  `yaml:"from"`
	State           string                  `yaml:"state"`
	Reason          string                  `yaml:"reason"`
	Sequence        int64                   `yaml:"sequence"`
	Mode            string                  `yaml:"mode"`
	Level           int                     `yaml:"authLevel"`
	Risk            string                  `yaml:"maxRiskLevel"`
	Actor           string                  `yaml:"actor"`
	PendingDiff     []string                `yaml:"pendingDiff"`
	Pending         map[string]string       `yaml:"pending"`
	FailedChecks    []string                `yaml:"failedChecks"`
	ReworkOf        int64                   `yaml:"reworkOf"`
	LaunchRetries   int                     `yaml:"launchRetries"`
	RetryAt         string                  `yaml:"retryAt"`
	AssistVersion   int                     `yaml:"assistVersion"`
	AssistDependsOn []assistance.Dependency `yaml:"assistDependsOn"`
	Wave            string                  `yaml:"wave"`
	QueuePosition   int                     `yaml:"queuePosition"`
	QueuedRevisions int                     `yaml:"queuedRevisions"`
	LatestRevision  string                  `yaml:"latestRevision"`
	QueuedAt        string                  `yaml:"queuedAt"`
}

func (y *yamlSystemLoop) systemLoop() *SystemLoop {
	if y == nil {
		return nil
	}
	return &SystemLoop{
		Cycle: y.Cycle, System: y.System, From: y.From, State: y.State, Reason: y.Reason,
		Sequence: y.Sequence, Mode: y.Mode, Level: y.Level, Risk: y.Risk, Actor: y.Actor,
		PendingDiff: y.PendingDiff, Pending: y.Pending, FailedChecks: y.FailedChecks,
		ReworkOf: y.ReworkOf, LaunchRetries: y.LaunchRetries, RetryAt: y.RetryAt,
		AssistVersion: y.AssistVersion, AssistDependsOn: y.AssistDependsOn,
		Wave: y.Wave, QueuePosition: y.QueuePosition, QueuedRevisions: y.QueuedRevisions,
		LatestRevision: y.LatestRevision, QueuedAt: y.QueuedAt,
	}
}

// readPlanStatus extracts the lifecycle receipt fields with the same validity
// checks as ReadPlan (spec/status present, digest/name verified, schemeRef
// type). Status keys override spec keys, matching the merged Plan shape.
func readPlanStatus(o *Object) (Plan, error) {
	var env struct {
		Spec   *statusSpecSection   `yaml:"spec"`
		Status *statusStatusSection `yaml:"status"`
	}
	var p Plan
	if yaml.Unmarshal(o.Content, &env) != nil || env.Spec == nil || env.Status == nil {
		return p, errors.New("损坏的变更记录")
	}
	if env.Spec.SchemeRef != nil {
		if _, ok := env.Spec.SchemeRef.(string); !ok {
			return p, errors.New("无效变更方案引用")
		}
	}
	if len(env.Spec.Digest) != 64 || o.Name != "change-"+env.Spec.Digest[:24] {
		return p, errors.New("无效变更标识")
	}
	p.Digest = env.Spec.Digest
	p.Receipt = ID(o)
	p.Phase = env.Status.Phase
	p.Stages = env.Status.Stages
	p.Loop = env.Status.SystemLoop.systemLoop()
	if env.Spec.AssistVersion != nil {
		p.AssistVersion = *env.Spec.AssistVersion
	}
	if env.Status.AssistVersion != nil {
		p.AssistVersion = *env.Status.AssistVersion
	}
	if len(env.Spec.Environments) > 0 {
		p.Environments = env.Spec.Environments
	}
	if len(env.Status.Environments) > 0 {
		p.Environments = env.Status.Environments
	}
	return p, nil
}

type statusCacheEntry struct {
	signature string
	statuses  map[string]SystemStatus
}

var systemStatusCache = struct {
	sync.Mutex
	entries map[uintptr]statusCacheEntry
}{entries: map[uintptr]statusCacheEntry{}}

// statusReaderID returns a stable source identity for repositories whose
// derived status snapshot can be cached across requests.
func statusReaderID(r Reader) uintptr {
	if r == nil {
		return 0
	}
	v := reflect.ValueOf(r)
	switch v.Kind() {
	case reflect.Ptr, reflect.Map, reflect.Slice:
		if v.IsNil() {
			return 0
		}
		return v.Pointer()
	}
	return 0
}

func planMetaSignature(rows []*Object) string {
	parts := make([]string, 0, len(rows))
	for _, o := range rows {
		if o == nil {
			continue
		}
		parts = append(parts, o.Scope+"/"+o.Name+"/"+strconv.FormatInt(o.ResourceVersion, 10))
	}
	sort.Strings(parts)
	h := sha256.New()
	for _, part := range parts {
		h.Write([]byte(part))
		h.Write([]byte{'\n'})
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func cloneStatuses(in map[string]SystemStatus) map[string]SystemStatus {
	out := make(map[string]SystemStatus, len(in))
	for name, status := range in {
		status.AssistDependsOn = append([]assistance.Dependency(nil), status.AssistDependsOn...)
		status.Environments = append([]EnvironmentStatus(nil), status.Environments...)
		out[name] = status
	}
	return out
}

// statusesCached derives per-system lifecycle status from committed ChangePlans.
// When the reader exposes metadata rows, unchanged plan key/revision sets reuse
// the cached projection without reading or parsing plan bodies.
func statusesCached(ctx context.Context, r Reader) (map[string]SystemStatus, error) {
	source := statusReaderID(r)
	signature := ""
	if source != 0 {
		if meta, ok := r.(interface {
			ListMeta(context.Context, string, string) ([]*Object, error)
		}); ok {
			if rows, err := meta.ListMeta(ctx, schemelib.KindChangePlan, ""); err == nil {
				signature = planMetaSignature(rows)
				systemStatusCache.Lock()
				if entry, ok := systemStatusCache.entries[source]; ok && entry.signature == signature {
					out := cloneStatuses(entry.statuses)
					systemStatusCache.Unlock()
					return out, nil
				}
				systemStatusCache.Unlock()
			}
		}
	}
	rows, err := r.List(ctx, schemelib.KindChangePlan, "")
	if err != nil {
		return nil, err
	}
	m := map[string]SystemStatus{}
	for _, o := range rows {
		if o == nil {
			continue
		}
		p, e := readPlanStatus(o)
		if e != nil || p.Loop == nil {
			continue
		}
		name := p.Loop.System
		s := m[name]
		s.Observe(name, p)
		m[name] = s
	}
	if source != 0 && signature != "" {
		systemStatusCache.Lock()
		if len(systemStatusCache.entries) > 64 {
			systemStatusCache.entries = map[uintptr]statusCacheEntry{}
		}
		systemStatusCache.entries[source] = statusCacheEntry{signature: signature, statuses: cloneStatuses(m)}
		systemStatusCache.Unlock()
	}
	return m, nil
}
