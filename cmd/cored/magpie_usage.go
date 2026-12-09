// magpie_usage.go —— connectops-magpie → devops usage plugin 的运行期接线（issue #255）。
//
// 既有 #202/#214 只落了 usageplugin 的读面与声明镜像，装配层没有把 connectops-magpie
// 注册表接到 OpsInvoker（plugin.invoker 恒 nil=零网络）。本文件在 cored 装配时注入
// 只读 invoker：插件仍缺省关，开启后 session-* 才出网；写面 install 不经过这里。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/magpie"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usageplugin"
)

// magpieUsageInvoker 把 usageplugin 的 map 入参适配到 OpsConnector 的 JSON 入参。
type magpieUsageInvoker struct{}

func (magpieUsageInvoker) Invoke(ctx context.Context, op string, params map[string]string) ([]byte, error) {
	c, ok := connectors.LookupOpsConnector(magpie.TypeName)
	if !ok {
		return nil, fmt.Errorf("connectops-magpie 未装配（驱动未注册）")
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("params 编码失败: %w", err)
	}
	return c.Invoke(ctx, op, raw)
}

// newMagpieUsagePlugin 构造 usage plugin（缺省关；invoker 只读，写面 op 不经此通路）。
func newMagpieUsagePlugin() *usageplugin.Plugin {
	return usageplugin.New(magpieUsageInvoker{})
}

// reconcileUsageSecret usage plugin 凭据单源启动对账（issue #402 律五残留收口）：
// 声明 secret: 的凭据必须能在 secretstore 命中；env 残留 MAGPIE_GATEWAY_KEY 裸键=告警。
// 缺口可见不静默——告警走 stderr 装配锚词形，真机 env 清理由运维面执行
// （docs/secret-ref-migration.md）。secStore 可 nil（nil 库本身即一条告警，不 panic）。
func reconcileUsageSecret(secStore connectors.SecretStore) {
	for _, w := range usageplugin.ReconcileSecret(secStore, os.Getenv) {
		fmt.Fprintf(os.Stderr, "cored: %s\n", w)
	}
}
