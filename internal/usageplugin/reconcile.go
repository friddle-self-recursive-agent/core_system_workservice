// reconcile.go —— usageplugin 凭据单源对账（issue #402 律五残留收口的运行期面）。
//
// 口径（issue 原文）：「声明 secret: 的对象其值必须能在 secretstore 命中，env 残留
// 同名键=告警」。声明面（declaration.go）已收口为 secret:llm/magpie-key 引用式；
// 本文件做启动对账：
//  1. TokenRef 引用必须能在部署侧秘密库（connectors.SecretStore 口面——secretstore.Store
//     满足）解析出非空真值；miss=显式告警（usage plugin 开启后 session-* 只读 op 将取不到凭据）；
//  2. env 残留 LegacyTokenEnv（MAGPIE_GATEWAY_KEY）同名裸键=告警，提示运维按
//     docs/secret-ref-migration.md 从 cored.env 清理（真机 env 清理由运维面做）。
//
// 对账只读：零写库、零出网、零明文——告警词形只含键名/引用名，绝不含取到的值。
package usageplugin

import (
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
)

// ReconcileSecret 启动对账（装配层在秘密库就绪后调用；getenv 缺省 os.Getenv，测试可注入）。
// 返回告警词形清单（空=对账全绿）；秘密库缺席（store=nil）本身即一条告警——secret: 引用
// 无部署侧查询口=缺口可见，不静默不冒充绿。
func ReconcileSecret(store connectors.SecretStore, getenv func(string) string) []string {
	if getenv == nil {
		getenv = nilGetenv
	}
	var warns []string
	if store == nil {
		warns = append(warns, fmt.Sprintf(
			"usageplugin: 部署侧秘密库未挂（--secrets-db）——%s 引用无查询口，usage 开启后 session-* 取不到凭据", TokenRef))
	} else if v, err := store.Secret(strings.TrimPrefix(TokenRef, "secret:")); err != nil || strings.TrimSpace(v) == "" {
		warns = append(warns, fmt.Sprintf(
			"usageplugin: 声明 secret: 的凭据在 secretstore 未命中（%s：err=%v）——补账见 docs/secret-ref-migration.md", TokenRef, err))
	}
	if legacy := getenv(LegacyTokenEnv); strings.TrimSpace(legacy) != "" {
		warns = append(warns, fmt.Sprintf(
			"usageplugin: env 残留裸键 %s=双轨告警（声明面已单源 %s）——从 cored.env 清理，见 docs/secret-ref-migration.md", LegacyTokenEnv, TokenRef))
	}
	return warns
}

// ResolveToken TokenRef 运行时还原（connectors.ResolveSecret 统一前缀集合——secret:/env:
// 引用式、vault:/keychain: declared-deferred；明文形态=错误，与写面闸同前缀语义）。
// 值只经返回值交调用方，不落本包任何账本/日志。
func ResolveToken(store connectors.SecretStore, getenv func(string) string) (string, error) {
	return connectors.ResolveSecret(TokenRef, store, getenv)
}

func nilGetenv(string) string { return "" }
