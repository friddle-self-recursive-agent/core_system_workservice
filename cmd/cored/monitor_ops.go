package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/monitor"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

type monitorRunKey struct{}
type monitorNodeKey struct{}

const monitorDedupWindow = time.Hour
const monitorEventType = "MetricThreshold"

const monitorScope = "sybran-resources"
const monitorWorkflow = "sybran-upstream-collect"
const monitorService = "WorkService/global/sybran-monitor"

var monitorDrivers = []string{"elk", "grafana", "kubernetes", "clickhouse", "ansible", "tmux"}
var monitorID = regexp.MustCompile(`^[a-z0-9][-a-z0-9.]{0,119}$`)

func registerMonitors(b *nodeExecuteBridge, pub *eventpub.Publisher) {
	for _, name := range monitorDrivers {
		connectors.RegisterOpsConnector(monitor.Connector{Name: name, Binding: b.recoverTestBinding, Route: b.routeTestRecovery, Inspect: func(ctx context.Context, driver string) (monitor.Result, error) {
			return b.inspectMonitor(ctx, pub, driver)
		}})
	}
}

func (b *nodeExecuteBridge) inspectMonitor(ctx context.Context, pub *eventpub.Publisher, driver string) (monitor.Result, error) {
	var empty monitor.Result
	run, ok := ctx.Value(monitorRunKey{}).(workflow.RunRecord)
	if !ok || run.WorkflowScope != monitorScope || run.Workflow != monitorWorkflow || run.Run <= 0 || b.events == nil || b.documentSecrets == nil {
		return empty, errors.New("monitor requires a bound collection run")
	}
	ctx, ok = b.workflowResourceContext(ctx, run)
	if !ok || !repository.DocumentAllowed(ctx, monitorScope, "read") {
		return empty, errors.New("monitor agent requires scoped read and call")
	}
	connector := "connectops-" + driver
	doc, err := b.repo.Get(ctx, "ConnectorOps", monitorScope, connector)
	if err != nil || doc == nil {
		return empty, errors.New("monitor ConnectorOps missing")
	}
	spec := scheme.SpecOfYAMLDoc(doc.Content)
	if spec["workflow"] != monitorWorkflow || spec["workservice"] != "sybran-monitor" {
		return empty, errors.New("monitor ConnectorOps binding invalid")
	}
	cfg, _ := spec["config"].(map[string]any)
	if driver == "ansible" || driver == "tmux" {
		if spec["provider"] != "Provider/global/workflow-executor-machine" {
			return empty, errors.New("monitor worker is not bound")
		}
		ch, err := machineRuntimeChannel(ctx, b.repo, b.secrets, "workflow-executor-machine", "/bin/sh")
		if err != nil || ch.Host != "10.10.32.20" || ch.User != "sybran" {
			return empty, errors.New("monitor worker unavailable")
		}
		value, err := ch.InspectWorker(ctx, driver)
		status := "ok"
		if err != nil {
			status = "unavailable"
		}
		return monitor.Result{Summary: map[string]map[string]any{driver: {"status": status, "check": value}}}, nil
	}
	refs, _ := cfg["providers"].(map[string]any)
	configs := map[string]json.RawMessage{}
	for env, value := range refs {
		ref, _ := value.(string)
		scope, name, ok := qualifiedRuntimeRef(ref, "Provider")
		if !ok || scope != monitorScope || (env != "bi" && env != "test" && env != "pressure") {
			return empty, errors.New("invalid source scope")
		}
		provider, err := b.repo.Get(ctx, "Provider", scope, name)
		if err != nil || provider == nil {
			return empty, errors.New("monitor Provider missing")
		}
		ds := scheme.SpecOfYAMLDoc(provider.Content)
		config, _ := ds["config"].(map[string]any)
		if ds["connector"] != connector || config["environment"] != env || ds["remote"] != nil {
			return empty, errors.New("monitor Provider mismatch")
		}
		auth, _ := ds["auth"].(map[string]any)
		secret, _ := auth["secret"].(map[string]any)
		source, _ := secret["source"].(string)
		if driver == "kubernetes" && config["kubeconfigRef"] != source {
			return empty, errors.New("missing kubeconfig binding")
		}
		raw, err := b.documentSecrets.Resolve(source, scope, true)
		if err != nil || !monitorConfigMatches(driver, raw, config) {
			return empty, errors.New("sealed monitor settings invalid")
		}
		configs[driver+"-"+env] = json.RawMessage(raw)
	}
	r, err := monitor.Collect(ctx, configs)
	if err != nil {
		return empty, err
	}
	node, _ := ctx.Value(monitorNodeKey{}).(string)
	if node == "" {
		node = driver
	}
	for _, item := range r.Items {
		if !monitorID.MatchString(item.Service) || !monitorID.MatchString(item.Namespace) || item.Count < 1 || configs[driver+"-"+item.Environment] == nil {
			return empty, errors.New("unexpected evidence")
		}
		if item.Environment != "bi" && !monitorNonProduction(item.Environment, item.Namespace) {
			return empty, errors.New("out-of-scope evidence")
		}
		id := fmt.Sprintf("%x", sha256.Sum256([]byte(driver+"|"+item.Environment+"|"+item.Namespace+"|"+item.Service+"|"+item.Rule+"|"+item.Frame)))
		key := "sybran.upstream:" + id[:24]
		history, err := b.events.QueryEvents(opslog.EventQuery{DedupKey: key, Since: time.Now().Add(-monitorDedupWindow), Limit: 1, ShowInfra: true})
		if err != nil {
			return empty, errors.New("monitor dedup unavailable")
		}
		if len(history) > 0 {
			r.Suppressed++
			continue
		}
		note, _ := json.Marshal(map[string]any{"connector": connector, "sampleRun": run.Run, "sampleWorkflow": run.Workflow, "sampleNode": node, "finding": item})
		event, err := pub.PublishAs(eventpub.Request{Type: monitorEventType, Involved: monitorService, DedupKey: key, Note: string(note)}, eventpub.SourceConnector)
		if err != nil {
			return empty, errors.New("monitor event publication failed")
		}
		r.Events = append(r.Events, event.ID)
	}
	r.RecordProduction(run.Workflow, node, run.Agent, monitorEventType, monitorDedupWindow)
	return r, nil
}
func monitorNonProduction(env, ns string) bool {
	switch env {
	case "test":
		return ns == "test" || ns == "test-dev" || ns == "dev" || ns == "third-test"
	case "pressure":
		return ns == "pressure" || ns == "dev" || ns == "test" || ns == "test-dev" || ns == "test-a" || ns == "test-b"
	}
	return false
}
func monitorConfigMatches(driver, raw string, cfg map[string]any) bool {
	var v struct {
		URL, Username, Password string
		Clusters                []struct{ Cluster struct{ Server string } }
		Users                   []struct{ User map[string]any }
		Contexts                []struct{ Context struct{ Namespace string } }
	}
	if json.Unmarshal([]byte(raw), &v) != nil {
		return false
	}
	if driver == "kubernetes" {
		return len(v.Clusters) == 1 && v.Clusters[0].Cluster.Server == cfg["apiserver"] && len(v.Contexts) == 1 && v.Contexts[0].Context.Namespace == cfg["namespace"] && len(v.Users) == 1 && len(v.Users[0].User) == 1 && v.Users[0].User["token"] != nil
	}
	return v.URL != "" && v.URL == cfg["endpoint"] && v.Username != "" && v.Password != ""
}

// Only a scoped, argument-free manual or verified test child workflow can use these two sealed
// bindings. Never send administrative credentials to agent sessions or scripts.
func (b *nodeExecuteBridge) recoverTestBinding(ctx context.Context, apply bool) ([]byte, error) {
	run, ok := ctx.Value(monitorRunKey{}).(workflow.RunRecord)
	if !ok || !b.recoveryEntry(run) || b.documentSecrets == nil {
		return nil, errors.New("verified test operations workflow required")
	}
	ctx, ok = b.workflowResourceContext(ctx, run)
	if !ok || !repository.DocumentAllowed(ctx, monitorScope, "read") {
		return nil, errors.New("missing test operations role")
	}
	get := func(name string) (json.RawMessage, error) {
		obj, err := b.repo.Get(ctx, "Provider", monitorScope, name)
		if err != nil || obj == nil {
			return nil, errors.New("operations provider missing")
		}
		s := scheme.SpecOfYAMLDoc(obj.Content)
		cfg, _ := s["config"].(map[string]any)
		auth, _ := s["auth"].(map[string]any)
		sec, _ := auth["secret"].(map[string]any)
		ref, _ := sec["source"].(string)
		if cfg["environment"] != "test" || cfg["namespace"] != "dev" || cfg["mode"] != "operations" || s["connector"] != "connectops-kubernetes" || s["remote"] != nil {
			return nil, errors.New("operations binding outside test/dev")
		}
		if name == "kubernetes-test-operations" && cfg["kubeconfigRef"] != ref || name == "rabbitmq-test-coin" && cfg["workflow"] != run.Workflow {
			return nil, errors.New("operations binding mismatch")
		}
		v, err := b.documentSecrets.Resolve(ref, monitorScope, true)
		if err != nil || v == "" {
			return nil, errors.New("operations secret missing")
		}
		return json.RawMessage(v), nil
	}
	cluster, err := get("kubernetes-test-operations")
	if err != nil {
		return nil, err
	}
	broker, err := get("rabbitmq-test-coin")
	if err != nil {
		return nil, err
	}
	if apply {
		var checked struct {
			Status   string
			Workload string
		}
		if json.Unmarshal(nodeExecutionOutput(run, "result"), &checked) != nil || checked.Workload != "dev/codie-coin-service" || checked.Status != "validated" && checked.Status != "already-bound" {
			return nil, errors.New("missing preflight")
		}
	}
	return monitor.RunBinding(ctx, cluster, broker, apply)
}

// Only fixed, parameter-free probes run inside this process. Other ConnectOps
// operations may still be executing remotely after the process is replaced.
func monitorRestartAllowed(run workflow.RunRecord, n workflow.NodeView) bool {
	if run.WorkflowScope != monitorScope || run.Workflow != monitorWorkflow || run.Type != "TimerTick" ||
		run.Agent != "Agent/global/sybran-monitor-reader" || run.ParentRun != 0 ||
		n.Op != "inspect" || n.Unit != "connectops" || len(n.Params) != 0 ||
		(n.Dispatch != "" && n.Dispatch != "interface") {
		return false
	}
	for _, driver := range monitorDrivers {
		if n.Name == driver && n.Connector == "connectops-"+driver {
			return true
		}
	}
	return false
}
