package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"
)

func TestWorkerContextRelay(t *testing.T) {
	const ref = "DesignDoc/demo/systems/site/docs/public.md"
	text := "## Read\n" + strings.Repeat("已", 24000)
	src := workcontext.Source{RawHash: workcontext.Hash(text), Body: text}
	p := &workcontext.Pack{Sources: map[string]workcontext.Source{ref: src}, Manifest: []workcontext.Entry{{Ref: ref, Hash: src.RawHash}}, References: map[string]string{ref: "## Read"}}
	relay := &workcontext.Relay{}
	var revoked atomic.Bool
	token, finish, err := relay.Issue(p, time.Now().Add(time.Minute), func(_ context.Context, s string) bool { return !revoked.Load() })
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	srv := httptest.NewServer(relay.Wrap(http.NotFoundHandler()))
	defer srv.Close()
	t.Setenv("CORED_CONTEXT_ADDR", srv.URL)
	t.Setenv("CORED_CONTEXT_TOKEN", token)
	call := func(ok bool, args ...string) string {
		var out, err bytes.Buffer
		code := run(append([]string{"context"}, args...), &out, &err)
		if (code == 0) != ok || strings.Contains(out.String()+err.String(), token) {
			t.Fatalf("op=%s exit=%d", args[0], code)
		}
		return out.String()
	}
	call(true, "self")
	call(true, "find", "site")
	var hits []workcontext.Hit
	if json.Unmarshal([]byte(call(true, "find", "已已")), &hits) != nil || len(hits) != 1 || hits[0].Line != 2 || hits[0].Ref != ref || !strings.Contains(hits[0].Snippet, "已已") || len(hits[0].Snippet) > 240 {
		t.Fatalf("body-only match missing: %v", hits)
	}
	if strings.TrimSpace(call(true, "search", ".*")) != "[]" {
		t.Fatal("search must be literal")
	}
	call(false, "find", "   ")
	call(false, "search", strings.Repeat("x", 513))
	if len(p.Trace) != 0 {
		t.Fatal("search is not a full read")
	}
	call(true, "diff")
	call(false, "expand", "DesignDoc/demo/private.md")
	call(false, "get", "DesignDoc/demo/private.md")
	call(false, "get", ref, "", "-1")
	call(false, "expand", ref, "missing")
	var first, second workcontext.Expansion
	if json.Unmarshal([]byte(call(true, "expand", ref)), &first) != nil || first.Next != len(first.Text) || first.Next == 0 || first.Next > 65536 {
		t.Fatal(first.Next)
	}
	if json.Unmarshal([]byte(call(true, "get", ref, "", strconv.Itoa(first.Next))), &second) != nil || first.Text+second.Text != text {
		t.Fatal("bad UTF-8 pagination")
	}
	revoked.Store(true)
	call(false, "find", "已已")
	call(false, "get", ref)
	call(false, "expand", ref)
	revoked.Store(false)
	reads := finish()
	if len(p.Trace) != 2 || p.Trace[0].Bytes+p.Trace[1].Bytes != len(text) || !slices.Equal(reads, []string{ref}) {
		t.Fatal(reads)
	}
	call(false, "self")
	call(false, "search", "site")
	t.Setenv("CORED_CONTEXT_ADDR", "http://example.invalid")
	call(false, "self")
}

func TestContextThroughDeliveryWorker(t *testing.T) {
	if testing.Short() {
		t.Skip("subprocess integration")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 unavailable")
	}
	root := t.TempDir()
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		if msg, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(string(msg), err)
		}
	}
	git("init", "-q")
	git("-c", "user.name=fixture", "-c", "user.email=test@example.invalid", "-c", "commit.gpgSign=false", "commit", "-q", "--allow-empty", "-m", "init")
	bin := t.TempDir()
	ctl := filepath.Join(bin, "corectl")
	build := exec.Command("go", "build", "-o", ctl, ".")
	if msg, err := build.CombinedOutput(); err != nil {
		t.Fatal(string(msg), err)
	}
	const ref = "DesignDoc/demo/systems/site/docs/public.md"
	src := workcontext.Source{RawHash: workcontext.Hash("pinned"), Body: "pinned"}
	p := &workcontext.Pack{Sources: map[string]workcontext.Source{ref: src}, Manifest: []workcontext.Entry{{Ref: ref, Hash: src.RawHash}}}
	relay := &workcontext.Relay{}
	token, finish, err := relay.Issue(p, time.Now().Add(time.Minute), func(context.Context, string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	srv := httptest.NewServer(relay.Wrap(http.NotFoundHandler()))
	defer srv.Close()
	write := func(name string, data []byte) string {
		path := filepath.Join(bin, name)
		if err := os.WriteFile(path, data, 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	op := write("child", []byte(`#!/usr/bin/env python3
import sys,os,json,subprocess
payload=json.load(sys.stdin)['payload']
assert 'contextToken' not in payload
assert 'contextDirectory' not in payload
folder=os.environ['CORED_CONTEXT_DIR']
assert json.load(open(folder+'/INDEX.json'))[0]['ref']=='DesignDoc/demo/systems/site/docs/public.md'
assert subprocess.check_output(['grep','-rlF','pinned',folder]).decode().strip()==folder+'/DesignDoc/demo/systems/site/docs/public.md'

data=json.loads(subprocess.check_output([os.environ['TEST_CORECTL'],'context','expand','DesignDoc/demo/systems/site/docs/public.md']))
assert data['text']=='pinned'
hits=json.loads(subprocess.check_output([os.environ['TEST_CORECTL'],'context','search','PINNED']))
assert len(hits)==1 and hits[0]['line']==1 and hits[0]['snippet']=='pinned'
doc=json.loads(subprocess.check_output([os.environ['TEST_CORECTL'],'context','get',hits[0]['ref']]))
assert doc==data
print(json.dumps({'ok':True,'result':{'sessionId':'s','decision':'advance','status':'completed'}}))
`))
	config, _ := json.Marshal(map[string]any{"repos": map[string]string{"test": root}, "operations": map[string]string{"read": op}, "lockDirectory": bin})
	t.Setenv("CORED_DELIVERY_CONFIG", write("config", config))
	t.Setenv("CORED_CONTEXT_ADDR", srv.URL)
	t.Setenv("CORED_WORKER_REPORT_TOKEN", "")
	t.Setenv("TEST_CORECTL", ctl)
	cmd := exec.Command("python3", "../../connectors/agentcli/delivery-worker.py", "read", "--payload-file", "-")
	p.Selected = map[string]string{ref: src.RawHash}
	directory, err := p.Directory()
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(directory)
	cmd.Stdin = strings.NewReader(`{"op":"read","payload":{"contextDirectory":` + string(encoded) + `,"execution":{"plan":"ChangePlan/demo/test","node":"dev","run":1,"attempt":"test"},"delivery":{"unit":{"repo":"test","writePaths":["."]},"digest":"demo"},"contextToken":"` + token + `"}}`)
	out, err := cmd.CombinedOutput()
	if err != nil || !bytes.Contains(out, []byte("completed")) || !bytes.Contains(out, []byte(directory.SHA256)) || bytes.Contains(out, []byte(token)) || !slices.Equal(finish(), []string{ref}) {
		t.Fatalf("worker did not return valid receipt: %v", err)
	}
	t.Log("delivery-worker.py → child → compiled corectl → loopback relay → pinned document → worker receipt; lease removed")
}

func TestContextSearchAndFetchRestrictedSelection(t *testing.T) {
	const ref = "DesignDoc/demo/systems/site/docs/public.md"
	const body = "## Approved\n遗漏的关键字 [SDK]\n## Other\nexcluded"
	selected, _ := workcontext.Select(body, "## Approved")
	hash := workcontext.Hash(body)
	p := &workcontext.Pack{Manifest: []workcontext.Entry{{Ref: ref, Hash: hash, Selector: "## Approved", View: "index"}}, Sources: map[string]workcontext.Source{ref: {RawHash: hash, Body: body}, "extra": {RawHash: hash, Body: body}}, Selected: map[string]string{ref: workcontext.Hash(selected)}}
	relay := &workcontext.Relay{}
	token, finish, err := relay.Issue(p, time.Now().Add(time.Minute), func(context.Context, string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	srv := httptest.NewServer(relay.Wrap(http.NotFoundHandler()))
	defer srv.Close()
	t.Setenv("CORED_CONTEXT_ADDR", srv.URL)
	t.Setenv("CORED_CONTEXT_TOKEN", token)
	for _, c := range []struct {
		args []string
		want string
		code int
	}{
		{[]string{"find", "[sdk]"}, "遗漏的关键字", 0},
		{[]string{"search", "excluded"}, "[]", 0},
		{[]string{"get", ref}, "遗漏的关键字", 0},
		{[]string{"get", ref, "## Other"}, "", 1},
		{[]string{"expand", ref, "## Other"}, "", 1},
		{[]string{"get", "extra"}, "", 1},
	} {
		var out, stderr bytes.Buffer
		code := run(append([]string{"context"}, c.args...), &out, &stderr)
		if code != c.code || !strings.Contains(out.String(), c.want) || strings.Contains(out.String(), "excluded") {
			t.Fatalf("op %s code %d", c.args[0], code)
		}
	}
}
