package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/modelprovider"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// Git blob IDs, not floating branches or user-supplied URLs. Install only data.
// These pins are checked against the optional declarations by the package tests.
var modelBlobs = map[string]string{
	"codex":    "c6667f58d37122f50c6b8261ac1c7ff42c192fba",
	"opencode": "2d4cd525cfc8aaa42ee6f2279e27557da178ac21",
	"cursor":   "9d5233d90f78d565c4440ad9b141832e27fd57c2",
	"glm":      "4b3a794de052aef0ee67c285cf891a321aae7b20",
	"magpie":   "3421c8df8c98cf505ffdae91184717ec3720db0a",
}

func fetchModelManifest(ctx context.Context, id string) ([]byte, error) {
	if b, ok := modelprovider.Builtin(id); ok {
		return b, nil
	}
	blob, ok := modelBlobs[id]
	if !ok {
		return nil, errors.New("未知模型连接器")
	}
	repo := "core_system_workservice"
	if id == "magpie" {
		repo = "connectops-magpie"
	}
	path := "repos/friddle-self-recursive-agent/" + repo + "/git/blobs/" + blob
	cmd := exec.CommandContext(ctx, "gh", "api", "--hostname", "github.com", "-H", "Accept: application/vnd.github.raw+json", path)
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "CORED_TOKEN=") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	raw, err := cmd.Output()
	if err != nil || len(raw) > 256<<10 {
		return nil, fmt.Errorf("gh 读取 %s 固定版本失败，请检查仓库权限和 gh 登录状态", repo)
	}
	return raw, nil
}

func (a *app) modelBootstrap(args []string) int {
	if len(args) < 1 || len(args) > 2 || len(args) == 2 && args[1] != "--execute" {
		return fail(a, errors.New("用法: corectl model-bootstrap <id> [--execute]"))
	}
	p, ok := modelprovider.Find(args[0])
	if !ok || p.ID != args[0] {
		return fail(a, errors.New("未知模型连接器"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	raw, err := fetchModelManifest(ctx, p.ID)
	if err != nil {
		return fail(a, err)
	}
	return a.installModels(p, raw, len(args) == 2)
}

func (a *app) installModels(p modelprovider.Profile, raw []byte, execute bool) int {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var objects []applyBody
	for {
		var obj map[string]any
		err := dec.Decode(&obj)
		if err == io.EOF {
			break
		}
		kind := schemelib.KindConnectorOps
		if len(objects) > 0 {
			kind = schemelib.KindConnectorScheme
		}
		meta, _ := obj[schemelib.EnvelopeFieldMetadata].(map[string]any)
		if err != nil || len(objects) >= 2 || obj[schemelib.EnvelopeFieldKind] != kind || meta["name"] != p.Connector || meta["scope"] != "global" {
			return fail(a, errors.New("模型连接器声明与安装目标不匹配"))
		}
		// Keep the existing Magpie connector and its gateway settings. The original
		// upstream document predates the read-only model-list operation.
		if kind == schemelib.KindConnectorOps && p.ID == "magpie" {
			spec, _ := obj[schemelib.EnvelopeFieldSpec].(map[string]any)
			ops, _ := spec[schemelib.ConnectorOpsFieldOps].([]any)
			if len(ops) == 0 {
				return fail(a, errors.New("缺少 Magpie 操作声明"))
			}
			spec[schemelib.ConnectorOpsFieldOps] = append(ops, "model-list")
		}
		b, err := yaml.Marshal(obj)
		if err != nil {
			return fail(a, errors.New("无法生成安装声明"))
		}
		objects = append(objects, applyBody{Kind: kind, Scope: "global", Name: p.Connector, Content: string(b), Subject: &a.subject, FieldManager: "corectl:model-bootstrap", ReasonRef: "model-bootstrap:" + p.ID})
	}
	if len(objects) == 0 {
		return fail(a, errors.New("连接器声明为空"))
	}
	var results []string
	for _, o := range objects {
		ref := o.Kind + "/global/" + o.Name
		if !execute {
			results = append(results, "plan "+ref)
			continue
		}
		// Never replace a deployed connector, even on repeated/partial installs.
		data, err := a.request(http.MethodGet, "/v1/objects/"+o.Kind+"?scope=global", nil)
		var list objectList
		if err != nil || json.Unmarshal(data, &list) != nil || !bytes.Contains(data, []byte(`"objects"`)) || list.Count > len(list.Objects) {
			return fail(a, errors.New("无法检查现有连接器"))
		}
		present := false
		for _, item := range list.Objects {
			if item.Name == o.Name && item.Scope == "global" {
				present = true
				break
			}
		}
		if present {
			results = append(results, "preserved "+ref)
			continue
		}
		if _, err := a.request(http.MethodPost, "/v1/apply", o); err != nil {
			return fail(a, fmt.Errorf("注册 %s 失败，请检查准入和版本", ref))
		}
		results = append(results, "applied "+ref)
	}
	b, _ := json.Marshal(map[string]any{"provider": p.ID, "builtin": p.Builtin, "execute": execute, "objects": results})
	return a.emit(b)
}
