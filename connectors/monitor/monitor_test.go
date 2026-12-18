package monitor

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestInspectRejectsInput(t *testing.T) {
	c := Connector{Name: "tmux", Inspect: func(context.Context, string) (Result, error) { t.Fatal("unexpected invocation"); return Result{}, nil }}
	for _, p := range []string{`{"script":"echo unexpected"}`, `{"environment":"prod"}`} {
		if _, err := c.Invoke(context.Background(), "inspect", []byte(p)); err == nil {
			t.Fatal("untrusted input")
		}
	}
}
func TestCollectorFiltering(t *testing.T) {
	code := strings.Split(script, `if __name__ == "__main__":`)[0] + `
assert not finding("pressure", "prod", "app", "panic", 10)
assert not finding("test", "production", "app", "panic", 10)
assert finding("bi", "management", "app", "panic", 10)
assert classify("panic: token=secret")=="panic"
assert frame("panic: secret internal/worker.go:123 token=x")=="internal/worker.go:123"
assert classify('{"level":"DEBUG","error":null}')=="unclassified"
assert classify('{"level":"INFO","msg":"timeout error:"}')=="unclassified"
assert classify('{"level":"ERROR","error":"rabbitmq Exception 403 user not allowed"}')=="rabbitmq-access-refused"
assert classify("RabbitMQ Exception (403) Reason: password not allowed")=="rabbitmq-password-rejected"
assert classify("RabbitMQ Exception (403) Reason: access refused")=="rabbitmq-access-refused"
def request(c,path,body):
    assert 'now-5m' in str(body) and 'test-dev' in str(body)
    bucket={"key":"app-2026.12.18","doc_count":120}
    def hit(ns): return {"_index":bucket["key"],"_source":{"message":"ERROR token=hidden","kubernetes":{"namespace":ns}}}
    return {"hits":{"total":{"value":9},"hits":[hit("test")]*8+[hit("prod")]},"aggregations":{"namespaces":{"buckets":[{"key":"test","services":{"buckets":[bucket]}}]}}}
stats,items=elk("test",{})
assert len(items)==1 and items[0]["service"]=="app"
assert "hidden" not in json.dumps(items)
`
	if out, err := exec.Command("python3", "-I", "-c", code).CombinedOutput(); err != nil {
		t.Fatalf("sample: %v %s", err, out)
	}
}

func TestBindingGuardsAndRevert(t *testing.T) {
	code := strings.Split(bindingScript, `if __name__ == "__main__":`)[0] + `
app = {"name":APP,"image":"registry/example/"+APP+":commit-86412c8",
       "env":[{"name":"PAYMENT_EVENT_QUEUE","value":APP+".payment_event"},{"name":"PAYMENT_EVENT_ENABLED","value":"true"}]}
dep = {"metadata":{"name":APP,"namespace":"dev","uid":"dev-only","resourceVersion":"4"},
       "spec":{"replicas":1,"template":{"spec":{"containers":[app]}}}}
assert not binding_state(dep)
changes=checked_patch(dep,True)
assert len(changes)==8 and changes[0]["op"]=="test"
assert all("secretKeyRef" in v["value"]["valueFrom"] for v in changes[2:])
app["env"]+=refs()
assert binding_state(dep)
back=checked_patch(dep,False)
assert [int(x["path"].split("/")[-1]) for x in back if x["op"]=="remove"]==[7,6,5,4,3,2]
for reason in ["prod","conflict"]:
    if reason=="prod":
        dep["metadata"]["namespace"]="prod"
    else:
        dep["metadata"]["namespace"]="dev"
        app["env"][-1]["valueFrom"]["secretKeyRef"]["name"]="wrong"
    try:
        binding_state(dep)
        raise AssertionError(reason)
    except Blocked:
        pass
`
	if out, err := exec.Command("python3", "-I", "-c", code).CombinedOutput(); err != nil {
		t.Fatalf("guard: %v %s", err, out)
	}
}

func TestBindingRejectsParameters(t *testing.T) {
	c := Connector{Name: "kubernetes", Binding: func(context.Context, bool) ([]byte, error) { t.Fatal("unexpected restore"); return nil, nil }}
	if _, err := c.Invoke(t.Context(), "restore-test-binding", []byte(`{"namespace":"prod"}`)); err == nil {
		t.Fatal("accepted injected parameters")
	}
}

func TestMonitorProductionReceipts(t *testing.T) {
	for _, n := range []int{0, 1, 27} {
		r := Result{Items: make([]Finding, 2*n), Events: make([]string, n), Suppressed: n}
		r.RecordProduction("wf", "inspect-logs", "reader", "MetricThreshold", time.Hour)
		p := r.Production
		if p.Workflow != "wf" || p.Node != "inspect-logs" || p.Agent != "reader" || p.Script != "collect.py" || len(p.Revision) != 12 || p.DedupSeconds != 3600 || p.EventType != "MetricThreshold" || p.Candidates != 2*n || p.Published != n || p.Suppressed != n {
			t.Fatalf("wrong receipt: %+v", p)
		}
		if len(r.Items) != min(25, 2*n) || len(r.Events) != min(25, n) {
			t.Fatal("node result samples must be bounded independently")
		}
	}
}
