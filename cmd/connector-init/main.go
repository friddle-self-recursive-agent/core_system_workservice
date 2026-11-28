// connector-init —— ConnectorOps 接入初始化命令（core_design/concepts/node-execute.md v2 §1③）。
//
// http 方式启动时默认带上签名 key（init 命令生成并写入双方配置）：
//
//	connector-init --http --scheme gh-ops [--key <hex>] [--out <path>]
//
// 缺省（--key 缺席）=crypto/rand 生成 256bit key（hex）；--out 缺席=写 stdout（人读可重定向
// 到私有配置面）；--out 指定=0600 落盘（声明面永不落明文到对象库）。输出清单只含协议元数据
// 和 key 本身，调用方负责写到出站/入站两侧部署配置；命令不连 cored、不发网络请求。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
)

type initManifest struct {
	Channel       string `json:"channel"`
	Auth          string `json:"auth"`
	Scheme        string `json:"scheme"`
	Key           string `json:"key"`
	Endpoint      string `json:"endpoint,omitempty"`
	TimestampSkew string `json:"timestampSkew"`
	Note          string `json:"note"`
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("connector-init", flag.ContinueOnError)
	fs.SetOutput(errOut)
	httpMode := fs.Bool("http", false, "初始化 HTTP 通道（Sybran 系默认；docker/k8s pod）")
	cliMode := fs.Bool("cli", false, "初始化 CLI 通道（core 与一般第三方默认——无需签名 key）")
	scheme := fs.String("scheme", "", "ConnectorScheme 名（ops_scheme_name——签名绑定）")
	key := fs.String("key", "", "HMAC key（hex；缺席=自动生成）")
	outPath := fs.String("out", "", "输出路径（0600；缺席=stdout）")
	endpoint := fs.String("endpoint", "", "HTTP 基址（可选，写入 manifest 供双方配置）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *httpMode && *cliMode {
		fmt.Fprintln(errOut, "--http 与 --cli 互斥")
		return 2
	}
	channel := "cli"
	if *httpMode {
		channel = "http"
	}
	m := initManifest{
		Channel:       channel,
		Scheme:        strings.TrimSpace(*scheme),
		Key:           strings.TrimSpace(*key),
		TimestampSkew: "±5min",
		Note:          "key 仅写双方部署配置；声明面/env 引用式取值，绝不入库或入日志",
	}
	if channel == "http" {
		m.Auth = "sig v1=<HMAC-SHA256(key, token+\".\"+unix_ts+\".\"+ops_scheme_name)>"
		m.Endpoint = strings.TrimSpace(*endpoint)
		if m.Key == "" {
			generated, err := connectors.NewSigningKey()
			if err != nil {
				fmt.Fprintln(errOut, "生成 key 失败:", err)
				return 1
			}
			m.Key = generated
		}
	} else {
		m.Auth = "direct（本机进程信任——<binary> <op> --payload-file -）"
		m.Note = "CLI 通道无需签名 key；binary 路径在 Ops spec 声明"
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		fmt.Fprintln(errOut, "manifest 编码失败:", err)
		return 1
	}
	data = append(data, '\n')
	if *outPath != "" {
		if err := os.WriteFile(*outPath, data, 0o600); err != nil {
			fmt.Fprintln(errOut, "写 manifest 失败:", err)
			return 1
		}
		fmt.Fprintf(errOut, "connector-init: 已写 %s（0600）\n", *outPath)
		return 0
	}
	if _, err := out.Write(data); err != nil {
		fmt.Fprintln(errOut, "输出 manifest 失败:", err)
		return 1
	}
	return 0
}
