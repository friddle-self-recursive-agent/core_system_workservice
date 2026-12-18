package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/refresolve"
	"io"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

type innerDevOpsState struct {
	StateDir string `json:"stateDir"`
	Worker   string `json:"worker"`
	Monitor  struct {
		Enabled       bool   `json:"enabled"`
		PollInterval  string `json:"pollInterval"`
		Involved      string `json:"involved"`
		KubeconfigRef string `json:"kubeconfigRef"`
		Workflow      string `json:"workflow"`
		Payload       struct {
			Namespace string `json:"namespace"`
		} `json:"payload"`
	} `json:"monitor"`
}

type innerDevOpsCase struct {
	Blocked    string `json:"blocked,omitempty"`
	Repository struct {
		Ref    string `json:"ref,omitempty"`
		URL    string `json:"url,omitempty"`
		Source string `json:"source,omitempty"`
	} `json:"repository"`
	ID        string          `json:"id"`
	Category  string          `json:"category"`
	Workflow  string          `json:"workflow"`
	EventType string          `json:"eventType"`
	Group     json.RawMessage `json:"group"`
}

type innerDevOpsCheckpoint struct {
	Latest  json.RawMessage   `json:"latest"`
	Pending []innerDevOpsCase `json:"pending"`
}

type innerDevOpsGroup struct {
	Fields map[string]string `json:"fields"`
}

func readInnerDevOpsState(sch *scheme.Scheme) (innerDevOpsState, map[string]any, error) {
	raw := sch.InnerDevOpsRuntime()
	var state innerDevOpsState
	data, err := json.Marshal(raw)
	if err == nil {
		err = json.Unmarshal(data, &state)
	}
	if err == nil && raw != nil && !filepath.IsAbs(state.StateDir) {
		err = fmt.Errorf("innerDevOps.stateDir needs an absolute path")
	}
	return state, raw, err
}

type innerDevOpsEventLog interface {
	QueryEvents(opslog.EventQuery) ([]opslog.EventLog, error)
}

func runInnerDevOpsMonitor(ctx context.Context, sch *scheme.Scheme, bus *eventbus.Bus, eventLog innerDevOpsEventLog, secrets secretResolver, objects refresolve.Reader) {
	pub := &eventpub.Publisher{Sch: sch, Bus: bus}
	for {
		wait := 30 * time.Second
		state, raw, err := readInnerDevOpsState(sch)
		if err == nil && state.Monitor.Enabled {
			interval, parseErr := time.ParseDuration(state.Monitor.PollInterval)
			if parseErr != nil || interval <= 0 || !filepath.IsAbs(state.Worker) || state.Monitor.Involved == "" {
				err = fmt.Errorf("innerDevOps.monitor requires pollInterval, involved and worker")
			} else {
				wait = interval
				err = sampleInnerDevOps(ctx, pub, state, innerDevOpsWorkerRuntime(ctx, raw, secrets, objects), eventLog)
			}
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "cored: inner devops monitor: %v\n", err)
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// Repository URLs arrive over the worker's private stdin. Keep the runtime
// Scheme's references intact so the deployment declaration contains no URLs.
func innerDevOpsWorkerRuntime(ctx context.Context, runtime map[string]any, secrets secretResolver, objects refresolve.Reader) map[string]any {
	monitor, _ := runtime["monitor"].(map[string]any)
	refs, _ := monitor["repositoryRefs"].(map[string]any)
	if len(refs) == 0 {
		return runtime
	}
	codes := refresolve.NewCodeRefs(objects)
	privateRefs := maps.Clone(refs)
	for key, value := range refs {
		decl, _ := value.(map[string]any)
		ref, _ := decl["urlRef"].(string)
		var raw string
		var err error
		switch {
		case strings.HasPrefix(ref, "Ref/"):
			raw, err = codes.URL(ctx, ref)
		case strings.HasPrefix(ref, "secret:") && secrets != nil: // compatibility during migration
			raw, err = secrets.Resolve(ref)
		default:
			continue
		}
		endpoint, parseErr := url.Parse(strings.TrimSpace(raw))
		if err != nil || parseErr != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" || endpoint.Hostname() == "" || endpoint.User != nil ||
			(endpoint.Scheme != "https" && endpoint.Scheme != "http") {
			continue
		}
		privateRef := maps.Clone(decl)
		privateRef["url"] = endpoint.String()
		delete(privateRef, "urlRef")
		privateRefs[key] = privateRef
	}
	privateMonitor := maps.Clone(monitor)
	privateMonitor["repositoryRefs"] = privateRefs
	privateRuntime := maps.Clone(runtime)
	privateRuntime["monitor"] = privateMonitor
	return privateRuntime
}

func sampleInnerDevOps(ctx context.Context, pub *eventpub.Publisher, state innerDevOpsState, runtime map[string]any, eventLog innerDevOpsEventLog) error {
	input, err := json.Marshal(map[string]any{
		"apiVersion": "core/v1", "kind": "Scheme",
		"spec": map[string]any{"runtime": map[string]any{"innerDevOps": runtime}},
	})
	if err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	cmd := exec.CommandContext(callCtx, state.Worker, "internal-monitor", "--scheme", "-", "--once")
	cmd.Stdin = bytes.NewReader(input)
	sampleErr := cmd.Run()
	var checkpoint innerDevOpsCheckpoint
	if err := readInnerDevOpsJSON(filepath.Join(state.StateDir, "monitor", "checkpoint.json"), &checkpoint); err != nil {
		return fmt.Errorf("read monitor checkpoint: %w", err)
	}
	dir := filepath.Join(state.StateDir, "monitor")
	path := filepath.Join(dir, "published.json")
	published := map[string]bool{}
	if err := readInnerDevOpsJSON(path, &published); err != nil && !os.IsNotExist(err) {
		return err
	}
	retained := map[string]bool{}
	var dispatchErr error
	for _, item := range checkpoint.Pending {
		if item.Blocked != "" && (state.Monitor.Workflow == "" || state.Monitor.Workflow == item.Workflow) {
			continue
		}
		dedup := "inner-devops:" + item.ID
		if eventLog != nil && !published[item.ID] {
			rows, err := eventLog.QueryEvents(opslog.EventQuery{DedupKey: dedup, Limit: 1, ShowInfra: true})
			if err != nil {
				dispatchErr = err
				continue
			}
			published[item.ID] = len(rows) > 0
		}
		if published[item.ID] {
			retained[item.ID] = true
			continue
		}
		target := item.Workflow
		if state.Monitor.Workflow != "" {
			target = state.Monitor.Workflow
		}
		registered, err := pub.Sch.LookupEventType(item.EventType)
		if err != nil || registered.Route != target {
			dispatchErr = fmt.Errorf("event %s does not route to %s in Scheme", item.EventType, target)
			continue
		}
		var group innerDevOpsGroup
		if err := json.Unmarshal(item.Group, &group); err != nil {
			dispatchErr = err
			continue
		}
		involved := state.Monitor.Involved
		namespace := group.Fields["namespace"]
		if namespace == "" {
			namespace = state.Monitor.Payload.Namespace
		}
		if kind, name, ok := strings.Cut(group.Fields["workload"], "/"); ok && namespace != "" {
			involved = kind + "/" + namespace + "/" + name
		}
		note, err := json.Marshal(item)
		if err != nil {
			dispatchErr = err
			continue
		}
		_, err = pub.PublishAs(eventpub.Request{
			Type: item.EventType, Involved: involved, DedupKey: dedup, Note: string(note),
		}, eventpub.SourceConnector)
		if err != nil {
			dispatchErr = err
			continue
		}
		retained[item.ID] = true
	}
	if err := writeInnerDevOpsPublished(dir, path, retained); err != nil {
		return err
	}
	if dispatchErr != nil {
		return dispatchErr
	}
	return sampleErr
}

// The console can read the incident excerpt from its archive. Execution only
// consumes the case metadata, including on paths that call external connectors.
func innerDevOpsExecutionNote(event opslog.EventLog) string {
	if event.Source != eventpub.SourceConnector || !strings.HasPrefix(event.DedupKey, "inner-devops:") {
		return event.Note
	}
	var note map[string]json.RawMessage
	if json.Unmarshal([]byte(event.Note), &note) != nil {
		return ""
	}
	var group map[string]json.RawMessage
	if json.Unmarshal(note["group"], &group) != nil {
		return ""
	}
	evidence, ok := group["evidence"]
	if !ok {
		return event.Note
	}
	var observation struct {
		Type      string `json:"type,omitempty"`
		Object    string `json:"object,omitempty"`
		Container string `json:"container,omitempty"`
		At        string `json:"at,omitempty"`
	}
	if json.Unmarshal(evidence, &observation) == nil && observation.Type != "" {
		group["observation"], _ = json.Marshal(observation)
	}
	delete(group, "evidence")
	note["group"], _ = json.Marshal(group)
	encoded, _ := json.Marshal(note)
	return string(encoded)
}

func judgeInnerDevOps(_ context.Context, _ string, input json.RawMessage) (json.RawMessage, error) {
	var args struct {
		Trigger struct {
			Type, Source, DedupKey, Note string
		}
		Policy struct {
			OperationsReasons  []string `json:"operationsReasons"`
			DevelopmentReasons []string `json:"developmentReasons"`
		} `json:"judgePolicy"`
	}
	var item innerDevOpsCase
	if err := json.Unmarshal(input, &args); err != nil {
		return nil, fmt.Errorf("监控判定缺少触发事件")
	}
	tr := args.Trigger
	var group innerDevOpsGroup
	if json.Unmarshal([]byte(tr.Note), &item) != nil || tr.Source != eventpub.SourceConnector ||
		item.ID == "" || tr.DedupKey != "inner-devops:"+item.ID || tr.Type != item.EventType ||
		json.Unmarshal(item.Group, &group) != nil || group.Fields["reason"] == "" {
		return nil, fmt.Errorf("监控事件缺少可验证的采集证据")
	}
	reason := group.Fields["reason"]
	operations := args.Policy.OperationsReasons
	if operations == nil {
		operations = []string{"BackOff", "Failed", "FailedScheduling", "FailedMount", "FailedAttachVolume",
			"FailedCreate", "Unhealthy", "OOMKilling", "Evicted", "PresentError", "WorkloadUnavailable",
			"dependency-timeout", "dependency-unavailable", "http-5xx"}
	}
	development := args.Policy.DevelopmentReasons
	if development == nil {
		development = []string{"uncaught-exception", "http-handler-panic"}
	}

	decision, basis := "observe-only", "采样未命中需要处置的影响规则"
	switch {
	case item.Blocked != "":
		basis = "事件待人工确认：" + item.Blocked
	case item.Category == "bug" && tr.Type == "BugRepairRequested" && slices.Contains(development, reason) && item.Repository.Ref != "":
		decision, basis = "development", "缺陷信号已匹配且具有仓库绑定"
	case item.Category == "ops" && tr.Type == "DevOpsIncidentRequested" && slices.Contains(operations, reason):
		decision, basis = "operations", "影响信号已匹配运维规则"
	}
	return json.Marshal(map[string]any{"decision": decision, "result": map[string]string{
		"route": decision, "reason": reason, "basis": basis,
	}})
}

func readInnerDevOpsJSON(path string, result any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return json.NewDecoder(io.LimitReader(f, 8<<20)).Decode(result)
}

func writeInnerDevOpsPublished(dir, path string, published map[string]bool) error {
	f, err := os.CreateTemp(dir, ".published-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(published)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func innerDevOpsOverview(sch *scheme.Scheme) func(context.Context) (map[string]any, error) {
	return func(ctx context.Context) (map[string]any, error) {
		state, raw, err := readInnerDevOpsState(sch)
		if err != nil || raw == nil {
			return map[string]any{"configured": false}, err
		}
		var checkpoint innerDevOpsCheckpoint
		err = readInnerDevOpsJSON(filepath.Join(state.StateDir, "monitor", "checkpoint.json"), &checkpoint)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		dir := filepath.Join(state.StateDir, "delivery")
		entries, err := os.ReadDir(dir)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		var reports []map[string]any
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !entry.IsDir() {
				continue
			}
			var report map[string]any
			err := readInnerDevOpsJSON(filepath.Join(dir, entry.Name(), "receipt.json"), &report)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			// The workbench uses the stage as failure context. Connector errors and
			// addresses in diagnostic strings are local to the worker.
			delete(report, "error")
			reports = append(reports, report)
		}
		sort.Slice(reports, func(i, j int) bool {
			first, _ := reports[i]["runId"].(string)
			second, _ := reports[j]["runId"].(string)
			return first > second
		})
		if len(reports) > 25 {
			reports = reports[:25]
		}
		monitor, _ := raw["monitor"].(map[string]any)
		payload, _ := monitor["payload"].(map[string]any)
		sampleConfig := map[string]any{}
		for _, key := range []string{"namespace", "name", "pods", "podSelector", "observeNamespace", "observedKinds",
			"logPhases", "logSince", "logTail", "logPrevious", "logBytes", "filter"} {
			if value, ok := payload[key]; ok {
				sampleConfig[key] = value
			}
		}
		config := map[string]any{"payload": sampleConfig}
		for _, key := range []string{"connector", "op", "pollInterval", "watches", "groupBy", "judge", "routes"} {
			if value, ok := monitor[key]; ok {
				config[key] = value
			}
		}
		return map[string]any{
			"configured": true, "monitor": checkpoint.Latest, "cases": checkpoint.Pending, "deliveries": reports,
			"monitorScheme": config,
		}, nil
	}
}
