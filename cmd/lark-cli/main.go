// lark-cli —— 飞书工具调用域的本地命令行入口（ConnectorOps cli 通道 + cored 出站桥）。
//
// 两种信封模式（同一凭据解析/发送实现）：
//
//	① ops 信封（connectops-feishu 的 cli 通道，connectors.OpsEnvelope）：
//	     lark-cli <op> --payload-file -        # stdin {op,scheme,payload}；stdout {ok,result,error}
//	   op ∈ contact-resolve | notify-send | user-bind | probe
//
//	② 出站信封（cored --outbound-exec 的 notification 出站桥，connectors.OutboundEnvelope）：
//	     lark-cli outbound --envelope          # stdin 送达信封；exit 0=成功
//
// 凭据口径（provider.md 规则 2/6）：只认引用式来源——secret:feishu/app-id|app-secret
// （部署侧秘密库，--secrets-db 或 env:CORE_SECRETS_DB）、env:FEISHU_APP_ID|APP_SECRET；
// 值只在进程内解析，永不回显/入日志/入信封。
//
// 接收方解析（显式优先、缺省不猜）：payload.to → --to → config.defaultTo（引用式）→
// env:FEISHU_NOTIFY_TO → 指定 user 的 User.spec.feishuAccountId → email 通讯录解析。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/feishu"
	"github.com/friddle-self-recursive-agent/core_system_workservice/secretstore"
	"gopkg.in/yaml.v3"
)

func main() {
	op, args := splitOp(os.Args[1:])
	fs := flag.NewFlagSet("lark-cli", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var (
		payloadFile  = fs.String("payload-file", "-", "ops 信封文件（'-'=stdin）")
		envelope     = fs.Bool("envelope", false, "出站信封模式（stdin=connectors.OutboundEnvelope）")
		secretsDB    = fs.String("secrets-db", "", "部署侧秘密库路径（缺省 env:CORE_SECRETS_DB）")
		appIDRef     = fs.String("app-id-ref", "", "app_id 引用（缺省 secret:feishu/app-id）")
		appSecretRef = fs.String("app-secret-ref", "", "app_secret 引用（缺省 secret:feishu/app-secret）")
		baseURL      = fs.String("base-url", "", "飞书 OpenAPI 入口（缺省 https://open.feishu.cn）")
		to           = fs.String("to", "", "接收方（open_id/user_id/union_id/email/chat_id 字面值）")
		toType       = fs.String("to-type", "", "接收方类型（缺省 open_id）")
		defaultTo    = fs.String("default-to", "", "缺省接收方（可写 env:FEISHU_NOTIFY_TO 引用）")
		user         = fs.String("user", "", "按 User 对象解析接收方（spec.feishuAccountId）")
		email        = fs.String("email", "", "按邮箱解析接收方（通讯录）")
		cored        = fs.String("cored", "", "cored 地址（user-bind/按 User 解析时用；缺省 env:CORE_SYSTEM_CORED）")
		subjectUser  = fs.String("subject-user", "", "user-bind 写面主体（缺省 connectops-feishu）")
		timeout      = fs.Duration("timeout", 30*time.Second, "单次调用超时")
		dryRun       = fs.Bool("dry-run", false, "user-bind 只预检不落库")
	)
	var subjectRoles multiFlag
	fs.Var(&subjectRoles, "subject-role", "user-bind 写面角色（可重复；缺省 role/global/admin）")
	// approve/reject 子命令旗标（issue #287）。
	fromOpenID := fs.String("from-open-id", "", "飞书回复人 open_id（判定主体反查锚；裁决子命令必填）")
	owner := fs.String("owner", "", "owner 兜底主体 User 名（审批未绑定人时的裁决人；缺省无兜底）")
	subjectRole := fs.String("subject-role-apply", "", "裁决主体角色断言（缺省 role/global/admin）")
	if err := fs.Parse(args); err != nil {
		fail(2, "参数错误: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	// approve/reject 子命令（issue #287：飞书回复直接裁决 CLI 入口——经 larkapproval
	// 编排 + cored POST /v1/apply fromDraft=true，审批屏同管线）。
	if op == "approve" || op == "reject" {
		runApprove(ctx, op, fs.Args(), approveOpts{
			fromOpenID: *fromOpenID, owner: *owner, subjectRol: *subjectRole,
		}, *cored)
		return
	}

	if op == "outbound" || *envelope {
		runOutbound(ctx, outboundOpts{
			secretsDB: *secretsDB, appIDRef: *appIDRef, appSecretRef: *appSecretRef,
			baseURL: *baseURL, to: *to, toType: *toType, defaultTo: *defaultTo,
			user: *user, email: *email, cored: *cored,
		})
		return
	}
	runOps(ctx, op, opsOpts{
		payloadFile: *payloadFile, secretsDB: *secretsDB,
		appIDRef: *appIDRef, appSecretRef: *appSecretRef, baseURL: *baseURL,
		to: *to, toType: *toType, defaultTo: *defaultTo,
		cored: *cored, subjectUser: *subjectUser, subjectRoles: subjectRoles,
		dryRun: *dryRun,
	})
}

// splitOp 取首个非旗标参数为 op（Go flag 默认在首个非旗标处停止）。
func splitOp(args []string) (string, []string) {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		return args[0], args[1:]
	}
	return "", args
}

type opsOpts struct {
	payloadFile, secretsDB, appIDRef, appSecretRef, baseURL string
	to, toType, defaultTo, cored, subjectUser               string
	subjectRoles                                            []string
	dryRun                                                  bool
}

type outboundOpts struct {
	secretsDB, appIDRef, appSecretRef, baseURL string
	to, toType, defaultTo, user, email, cored  string
}

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

// runOps ops 信封模式（exit 0 恒成立；业务失败以 ok=false 表达——契约口径）。
func runOps(ctx context.Context, op string, o opsOpts) {
	if op == "" {
		emitErr(fmt.Errorf("缺 op（contact-resolve|notify-send|user-bind|probe|outbound）"))
		return
	}
	raw, err := readPayload(o.payloadFile)
	if err != nil {
		emitErr(err)
		return
	}
	var env connectors.OpsEnvelope
	payload := map[string]any{}
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &env); err != nil {
			emitErr(fmt.Errorf("ops 信封不可解析（stdin 须为 {op,payload} JSON）: %w", err))
			return
		}
		if env.Op != "" && op != "" && env.Op != op {
			emitErr(fmt.Errorf("op 不一致（argv=%q 信封=%q）", op, env.Op))
			return
		}
		if env.Op != "" {
			op = env.Op
		}
		if len(env.Payload) > 0 {
			if err := json.Unmarshal(env.Payload, &payload); err != nil {
				emitErr(fmt.Errorf("payload 不可解析: %w", err))
				return
			}
		}
	}
	// 声明值（ConnectorOps config 随 payload 透传）→ 旗标覆盖。
	mergeDefaults(payload, o)
	store, closeStore, err := openStore(firstNonEmpty(o.secretsDB, str(payload["secretsDb"]), os.Getenv("CORE_SECRETS_DB")))
	if err != nil {
		emitErr(err)
		return
	}
	defer closeStore()
	appIDRef := firstNonEmpty(o.appIDRef, str(payload["appIdRef"]), os.Getenv("FEISHU_APP_ID_REF"), feishu.DefaultAppIDRef)
	appSecretRef := firstNonEmpty(o.appSecretRef, str(payload["appSecretRef"]), os.Getenv("FEISHU_APP_SECRET_REF"), feishu.DefaultAppSecretRef)
	appID, err := resolveCred(appIDRef, "FEISHU_APP_ID", store)
	if err != nil {
		emitErr(err)
		return
	}
	appSecret, err := resolveCred(appSecretRef, "FEISHU_APP_SECRET", store)
	if err != nil {
		emitErr(err)
		return
	}
	client := feishu.NewClient(appID, appSecret)
	client.BaseURL = firstNonEmpty(o.baseURL, str(payload["baseUrl"]), os.Getenv("FEISHU_BASE_URL"), feishu.DefaultBaseURL)

	switch op {
	case feishu.OpProbe:
		if _, err := client.TenantToken(ctx); err != nil {
			emitErr(err)
			return
		}
		emitOK(map[string]any{"probe": "ok", "app": client.AppID[:min(6, len(client.AppID))] + "…"})
	case feishu.OpContactResolve:
		var q feishu.ContactQuery
		if err := remarshal(payload, &q); err != nil {
			emitErr(err)
			return
		}
		acc, err := client.ContactResolve(ctx, q)
		if err != nil {
			emitErr(err)
			return
		}
		emitOK(acc)
	case feishu.OpNotifySend:
		var p feishu.NotifyParams
		if err := remarshal(payload, &p); err != nil {
			emitErr(err)
			return
		}
		target, err := resolveTarget(ctx, client, p, o, payload)
		if err != nil {
			emitErr(err)
			return
		}
		res, err := client.SendText(ctx, target, p.RenderText())
		if err != nil {
			emitErr(err)
			return
		}
		emitOK(res)
	case feishu.OpUserBind:
		var p feishu.BindParams
		if err := remarshal(payload, &p); err != nil {
			emitErr(err)
			return
		}
		if p.CoredURL == "" {
			p.CoredURL = firstNonEmpty(o.cored, str(payload["coredUrl"]), os.Getenv("CORE_SYSTEM_CORED"), os.Getenv("CORED_ADDR"))
		}
		if p.SubjectUser == "" {
			p.SubjectUser = firstNonEmpty(o.subjectUser, str(payload["subjectUser"]))
		}
		if len(p.SubjectRoles) == 0 {
			p.SubjectRoles = o.subjectRoles
		}
		if o.dryRun {
			p.DryRun = true
		}
		cfg := feishu.Config{CoredURL: p.CoredURL, SubjectUser: p.SubjectUser, SubjectRoles: p.SubjectRoles}
		out, err := feishu.BindUser(ctx, client, cfg, p)
		if err != nil {
			emitErr(err)
			return
		}
		var v any
		_ = json.Unmarshal(out, &v)
		emitOK(v)
	default:
		emitErr(fmt.Errorf("未知 op %q（contact-resolve|notify-send|user-bind|probe|outbound）", op))
	}
}

// runOutbound 出站信封模式（cored --outbound-exec：stdin=OutboundEnvelope，exit 0=成功）。
func runOutbound(ctx context.Context, o outboundOpts) {
	raw, err := io.ReadAll(os.Stdin)
	if err != nil {
		fail(1, "读信封: %v", err)
	}
	var env connectors.OutboundEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		fail(1, "出站信封不可解析: %v", err)
	}
	store, closeStore, err := openStore(firstNonEmpty(o.secretsDB, os.Getenv("CORE_SECRETS_DB")))
	if err != nil {
		fail(1, "%v", err)
	}
	defer closeStore()
	appID, err := resolveCred(firstNonEmpty(o.appIDRef, os.Getenv("FEISHU_APP_ID_REF"), feishu.DefaultAppIDRef), "FEISHU_APP_ID", store)
	if err != nil {
		fail(1, "%v", err)
	}
	appSecret, err := resolveCred(firstNonEmpty(o.appSecretRef, os.Getenv("FEISHU_APP_SECRET_REF"), feishu.DefaultAppSecretRef), "FEISHU_APP_SECRET", store)
	if err != nil {
		fail(1, "%v", err)
	}
	client := feishu.NewClient(appID, appSecret)
	client.BaseURL = firstNonEmpty(o.baseURL, os.Getenv("FEISHU_BASE_URL"), feishu.DefaultBaseURL)

	text := strings.TrimSpace(env.Subject)
	if b := strings.TrimSpace(env.Body); b != "" {
		if text != "" {
			text += "\n\n"
		}
		text += b
	}
	if text == "" {
		text = fmt.Sprintf("[cored] %s %s", env.Type, env.Level)
	}
	target, err := outboundTarget(ctx, client, o, env.Assignee)
	if err != nil {
		fail(1, "%v", err)
	}
	res, err := client.SendText(ctx, target, text)
	if err != nil {
		fail(1, "%v", err)
	}
	emitOK(res)
}

// outboundTarget 出站接收方解析（信封责任人 → 旗标/部署 env → User 绑定 → 邮箱解析）。
//
// req-approval-bind-user-feishu：信封携带 assignee（审批/通知落到具体用户）时优先按该
// User 的飞书绑定解析；该用户未绑定=显式失败（不静默回落到部署默认收件人——那会把
// 「本人没收到」伪装成已送达）。assignee 缺席=既有部署默认面（env:FEISHU_NOTIFY_TO）。
func outboundTarget(ctx context.Context, client *feishu.Client, o outboundOpts, assignee string) (feishu.Target, error) {
	if user := strings.TrimSpace(assignee); user != "" {
		return userTarget(ctx, client, o.cored, user)
	}
	if id := firstNonEmpty(o.to, os.Getenv("FEISHU_NOTIFY_TO")); id != "" {
		typ := firstNonEmpty(o.toType, os.Getenv("FEISHU_NOTIFY_TO_TYPE"), "open_id")
		return feishu.Target{Type: typ, ID: id}, nil
	}
	if user := firstNonEmpty(o.user, os.Getenv("FEISHU_NOTIFY_USER")); user != "" {
		return userTarget(ctx, client, o.cored, user)
	}
	if mail := firstNonEmpty(o.email, os.Getenv("FEISHU_NOTIFY_EMAIL")); mail != "" {
		acc, err := client.ContactResolve(ctx, feishu.ContactQuery{Email: mail})
		if err != nil {
			return feishu.Target{}, err
		}
		return feishu.Target{Type: "open_id", ID: acc.OpenID}, nil
	}
	return feishu.Target{}, fmt.Errorf("出站接收方缺席（--to / FEISHU_NOTIFY_TO / --user / --email 皆未给——显式失败不猜）")
}

// userTarget 按 User 对象的飞书绑定解析接收方（显式 feishuAccountId → contact.email 换
// open_id → 都无=显式失败）。不猜、不回落默认收件人。
func userTarget(ctx context.Context, client *feishu.Client, cored, user string) (feishu.Target, error) {
	cored = firstNonEmpty(cored, os.Getenv("CORE_SYSTEM_CORED"), os.Getenv("CORED_ADDR"))
	if cored == "" {
		return feishu.Target{}, fmt.Errorf("按 User %q 解析接收方需 cored 地址（--cored / CORE_SYSTEM_CORED）", user)
	}
	id, typ, email, err := userBinding(ctx, cored, user)
	if err != nil {
		return feishu.Target{}, err
	}
	if id != "" {
		if typ == "" {
			typ = "open_id"
		}
		if typ == "email" {
			acc, err := client.ContactResolve(ctx, feishu.ContactQuery{Email: id})
			if err != nil {
				return feishu.Target{}, fmt.Errorf("User %q 的邮箱换 open_id 失败: %w", user, err)
			}
			return feishu.Target{Type: "open_id", ID: acc.OpenID}, nil
		}
		return feishu.Target{Type: typ, ID: id}, nil
	}
	if email != "" {
		acc, err := client.ContactResolve(ctx, feishu.ContactQuery{Email: email})
		if err != nil {
			return feishu.Target{}, fmt.Errorf("User %q 的 contact.email 换 open_id 失败: %w", user, err)
		}
		return feishu.Target{Type: "open_id", ID: acc.OpenID}, nil
	}
	return feishu.Target{}, fmt.Errorf("User %q 未绑定飞书账号（feishuAccountId 与 contact.email 皆空——不猜，也不回落默认收件人）", user)
}

// resolveTarget ops 模式接收方解析。
func resolveTarget(ctx context.Context, client *feishu.Client, p feishu.NotifyParams, o opsOpts, payload map[string]any) (feishu.Target, error) {
	if strings.TrimSpace(p.To.ID) != "" {
		if strings.TrimSpace(p.To.Type) == "" {
			p.To.Type = firstNonEmpty(o.toType, str(payload["defaultToType"]), "open_id")
		}
		return p.To, nil
	}
	if id := firstNonEmpty(o.to, str(payload["toId"])); id != "" {
		typ := firstNonEmpty(o.toType, str(payload["defaultToType"]), os.Getenv("FEISHU_NOTIFY_TO_TYPE"), "open_id")
		return feishu.Target{Type: typ, ID: id}, nil
	}
	// req-approval-bind-user-feishu：显式目标 User 优先于部署默认收件人——该用户未绑定
	// 飞书时显式失败，绝不静默回落到 FEISHU_NOTIFY_TO（把「本人没收到」伪装成已送达）。
	if user := firstNonEmpty(str(payload["user"]), os.Getenv("FEISHU_NOTIFY_USER")); user != "" {
		return userTarget(ctx, client, firstNonEmpty(o.cored, str(payload["coredUrl"])), user)
	}
	if id := firstNonEmpty(os.Getenv("FEISHU_NOTIFY_TO")); id != "" {
		typ := firstNonEmpty(o.toType, str(payload["defaultToType"]), os.Getenv("FEISHU_NOTIFY_TO_TYPE"), "open_id")
		return feishu.Target{Type: typ, ID: id}, nil
	}
	if d := firstNonEmpty(o.defaultTo, str(payload["defaultTo"]), os.Getenv("FEISHU_NOTIFY_TO_REF")); d != "" {
		id, err := resolveMaybeRef(d, nil)
		if err != nil {
			return feishu.Target{}, fmt.Errorf("defaultTo 取值失败: %w", err)
		}
		typ := firstNonEmpty(o.toType, str(payload["defaultToType"]), os.Getenv("FEISHU_NOTIFY_TO_TYPE"), "open_id")
		return feishu.Target{Type: typ, ID: id}, nil
	}
	if mail := firstNonEmpty(str(payload["email"]), os.Getenv("FEISHU_NOTIFY_EMAIL")); mail != "" {
		acc, err := client.ContactResolve(ctx, feishu.ContactQuery{Email: mail})
		if err != nil {
			return feishu.Target{}, err
		}
		return feishu.Target{Type: "open_id", ID: acc.OpenID}, nil
	}
	return feishu.Target{}, fmt.Errorf("notify-send 缺接收方（to/defaultTo/user/email 皆空——显式失败不猜）")
}

// userBinding 读 User 对象投影（feishuAccountId/Type + contact.email）。
func userBinding(ctx context.Context, cored, user string) (id, typ, email string, err error) {
	cored = strings.TrimRight(strings.TrimSpace(cored), "/")
	if !strings.HasPrefix(cored, "http://") && !strings.HasPrefix(cored, "https://") {
		cored = "http://" + cored
	}
	url := fmt.Sprintf("%s/v1/objects/User/%s?scope=global", cored, user)
	req, err := httpNewRequest(ctx, url)
	if err != nil {
		return "", "", "", err
	}
	resp, err := httpDo(req)
	if err != nil {
		return "", "", "", fmt.Errorf("读 User %q 失败: %w", user, err)
	}
	var doc struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(resp, &doc); err != nil {
		return "", "", "", fmt.Errorf("User %q 回执不可解析: %w", user, err)
	}
	var obj struct {
		Spec struct {
			FeishuAccountID   string `yaml:"feishuAccountId"`
			FeishuAccountType string `yaml:"feishuAccountType"`
			Contact           struct {
				Email string `yaml:"email"`
			} `yaml:"contact"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal([]byte(doc.Content), &obj); err != nil {
		return "", "", "", fmt.Errorf("User %q 原文不可解析: %w", user, err)
	}
	return strings.TrimSpace(obj.Spec.FeishuAccountID), strings.TrimSpace(obj.Spec.FeishuAccountType),
		strings.TrimSpace(obj.Spec.Contact.Email), nil
}

// mergeDefaults 旗标/声明默认值填进 payload（payload 显式值优先，旗标其次）。
func mergeDefaults(payload map[string]any, o opsOpts) {
	set := func(k, v string) {
		if v == "" {
			return
		}
		if _, has := payload[k]; !has {
			payload[k] = v
		}
	}
	set("secretsDb", o.secretsDB)
	set("appIdRef", o.appIDRef)
	set("appSecretRef", o.appSecretRef)
	set("baseUrl", o.baseURL)
	set("defaultTo", o.defaultTo)
	set("defaultToType", o.toType)
	set("coredUrl", o.cored)
	set("subjectUser", o.subjectUser)
	if len(o.subjectRoles) > 0 {
		payload["subjectRoles"] = o.subjectRoles
	}
}

// openStore 打开部署侧秘密库（路径可为 env: 引用；空=不挂库，env: 引用仍可用）。
//
// 返回接口而非具体类型：`*secretstore.Store(nil)` 装进 connectors.SecretStore 后是
// 非 nil 接口（typed-nil 陷阱），ResolveSecret 的 nil 闸门会失效并在 Secret 方法上
// panic。空路径必须回传真正的 nil 接口（缺库=显式缺口，不崩）。
func openStore(path string) (connectors.SecretStore, func(), error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, func() {}, nil
	}
	if v, ok := strings.CutPrefix(path, "env:"); ok {
		path = strings.TrimSpace(os.Getenv(v))
	}
	if path == "" {
		return nil, func() {}, nil
	}
	if st, err := os.Stat(path); err != nil || st.IsDir() {
		return nil, func() {}, fmt.Errorf("秘密库路径不可用（%s）: %v", path, err)
	}
	s, err := secretstore.OpenSQLite(path)
	if err != nil {
		return nil, func() {}, fmt.Errorf("打开秘密库失败（%s）: %w", path, err)
	}
	return s, func() { _ = s.Close() }, nil
}

// resolveCred 凭据引用解析：引用词优先；解析失败回落同名部署侧 env（两者皆缺=显式报错）。
func resolveCred(ref, envName string, store connectors.SecretStore) (string, error) {
	if strings.TrimSpace(ref) != "" {
		v, err := connectors.ResolveSecret(ref, store, os.Getenv)
		if err == nil && strings.TrimSpace(v) != "" {
			return v, nil
		}
		if envName != "" && strings.TrimSpace(os.Getenv(envName)) != "" {
			return os.Getenv(envName), nil
		}
		return "", fmt.Errorf("凭据取值失败（%s）: %w", ref, err)
	}
	if v := strings.TrimSpace(os.Getenv(envName)); v != "" {
		return v, nil
	}
	return "", fmt.Errorf("凭据缺席（未给引用与 %s）", envName)
}

// resolveMaybeRef 值引用解析（secret:/env: 前缀走统一口径）。
func resolveMaybeRef(v string, store connectors.SecretStore) (string, error) {
	v = strings.TrimSpace(v)
	for _, p := range []string{"secret:", "env:", "vault:", "keychain:"} {
		if strings.HasPrefix(v, p) {
			return connectors.ResolveSecret(v, store, os.Getenv)
		}
	}
	return v, nil
}

// readPayload 读 ops 信封（'-'=stdin）。
func readPayload(path string) ([]byte, error) {
	if path == "" || path == "-" {
		return io.ReadAll(os.Stdin)
	}
	return os.ReadFile(path)
}

// remarshal map → 具体结构（同一 JSON 词形）。
func remarshal(in map[string]any, out any) error {
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("params 词形不符: %w", err)
	}
	return nil
}

// emitOK 成功信封（ops 模式 stdout；exit 0）。
func emitOK(result any) {
	raw, _ := json.Marshal(result)
	_ = json.NewEncoder(os.Stdout).Encode(connectors.OpsResultEnvelope{OK: true, Result: raw})
}

// emitErr 业务失败信封（ok=false；ops 模式 exit 0——契约口径，缺口可见不静默）。
func emitErr(err error) {
	_ = json.NewEncoder(os.Stdout).Encode(connectors.OpsResultEnvelope{OK: false, Error: err.Error()})
}

// fail 进程级失败（出站桥/参数错误；exit 非 0）。
func fail(code int, format string, args ...any) {
	fmt.Fprintf(os.Stderr, "lark-cli: "+format+"\n", args...)
	os.Exit(code)
}

// str map 字符串取值。
func str(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

// firstNonEmpty 首个非空串。
func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// httpNewRequest 只读 GET 请求（User 对象读面）。
func httpNewRequest(ctx context.Context, url string) (*http.Request, error) {
	return http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
}

// httpDo 有界 GET（1MiB；非 2xx=显式错误）。
func httpDo(req *http.Request) ([]byte, error) {
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("http=%d: %s", resp.StatusCode, string(raw))
	}
	return raw, nil
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
