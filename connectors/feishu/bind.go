// bind.go —— user-bind op 的实现面：把飞书账号绑定写回 User 对象（走既有 Apply 管线，
// 零旁路）。本文件只做「读 User 原文 → 改 spec.feishuAccountId/Type → POST /v1/apply」，
// 不直接写库；权限、乐观锁、事件留痕全部由 cored 的既有写面裁决。
package feishu

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// BindParams user-bind 入参（显式 id 优先；否则 email/mobile/name 经通讯录解析）。
// feishu_account_id/feishu_account_type 与 camelCase 形态同义（需求形态兼容）。
type BindParams struct {
	User                   string   `json:"user"`
	FeishuAccountID        string   `json:"feishuAccountId,omitempty"`
	FeishuAccountType      string   `json:"feishuAccountType,omitempty"`
	FeishuAccountIDSnake   string   `json:"feishu_account_id,omitempty"`
	FeishuAccountTypeSnake string   `json:"feishu_account_type,omitempty"`
	Email                  string   `json:"email,omitempty"`
	Mobile                 string   `json:"mobile,omitempty"`
	Name                   string   `json:"name,omitempty"`
	CoredURL               string   `json:"coredUrl,omitempty"`
	SubjectUser            string   `json:"subjectUser,omitempty"`
	SubjectRoles           []string `json:"subjectRoles,omitempty"`
	DryRun                 bool     `json:"dryRun,omitempty"`
	FieldManager           string   `json:"fieldManager,omitempty"` // apply 归因键（任务落地=task:<scope>/<name>）
}

// accountID 显式账号 id（camelCase 优先，snake_case 别名兜底）。
func (p BindParams) AccountID() string {
	return firstNonEmpty(p.FeishuAccountID, p.FeishuAccountIDSnake)
}

// accountType 显式账号类型（与 accountID 同优先级）。
func (p BindParams) AccountType() string {
	return firstNonEmpty(p.FeishuAccountType, p.FeishuAccountTypeSnake)
}

// BindResult user-bind 回执（rv=写面回执版本，审计回指）。
type BindResult struct {
	User              string `json:"user"`
	FeishuAccountID   string `json:"feishuAccountId"`
	FeishuAccountType string `json:"feishuAccountType"`
	ResourceVersion   int64  `json:"resourceVersion"`
	Action            string `json:"action"`
}

// bindUser 解析账号并写回 User（cored URL 缺席=显式失败，不猜地址）。
func BindUser(ctx context.Context, client *Client, cfg Config, p BindParams) ([]byte, error) {
	p.User = strings.TrimSpace(p.User)
	if p.User == "" {
		return nil, fmt.Errorf("connectops-feishu: user-bind 缺 user（绑定目标必填）")
	}
	id := strings.TrimSpace(p.AccountID())
	typ := strings.TrimSpace(p.AccountType())
	if id == "" {
		acc, err := client.ContactResolve(ctx, ContactQuery{Email: p.Email, Mobile: p.Mobile, Name: p.Name})
		if err != nil {
			return nil, fmt.Errorf("connectops-feishu: user-bind 账号解析失败: %w", err)
		}
		id = acc.OpenID
		if typ == "" {
			typ = "open_id"
		}
	}
	if typ == "" {
		typ = "open_id"
	}
	switch typ {
	case "open_id", "user_id", "union_id", "email":
	default:
		return nil, fmt.Errorf("connectops-feishu: feishuAccountType=%q 不合法（open_id|user_id|union_id|email）", typ)
	}
	cored := firstNonEmpty(p.CoredURL, cfg.CoredURL, os.Getenv("CORE_SYSTEM_CORED"), os.Getenv("CORED_ADDR"))
	if cored == "" {
		return nil, fmt.Errorf("connectops-feishu: user-bind 缺 cored 地址（payload.coredUrl / config.coredUrl / CORE_SYSTEM_CORED）")
	}
	cored = strings.TrimRight(strings.TrimSpace(cored), "/")
	if !strings.HasPrefix(cored, "http://") && !strings.HasPrefix(cored, "https://") {
		cored = "http://" + cored
	}
	obj, err := getObject(ctx, cored, schemelib.KindUser, "global", p.User)
	if err != nil {
		return nil, err
	}
	content, err := setFeishuAccount(obj.Content, id, typ)
	if err != nil {
		return nil, err
	}
	subjectUser := firstNonEmpty(p.SubjectUser, cfg.SubjectUser, "connectops-feishu")
	roles := p.SubjectRoles
	if len(roles) == 0 {
		roles = cfg.SubjectRoles
	}
	if len(roles) == 0 {
		roles = []string{"role/global/admin"}
	}
	fm := strings.TrimSpace(p.FieldManager)
	if fm == "" {
		fm = "connectops-feishu:user-bind"
	}
	body := map[string]any{
		schemelib.EnvelopeFieldKind: schemelib.KindUser, "scope": "global", "name": p.User,
		"content": string(content), "resourceVersion": obj.ResourceVersion,
		"fieldManager": fm, "reasonRef": "feishu-account-bind",
		"dryRun":  p.DryRun,
		"subject": map[string]any{"user": subjectUser, "roles": roles},
	}
	var out struct {
		RV     int64  `json:"rv"`
		Action string `json:"action"`
		Error  string `json:"error"`
	}
	if err := httpJSON(ctx, http.MethodPost, cored+"/v1/apply", body, &out); err != nil {
		return nil, err
	}
	res := BindResult{User: p.User, FeishuAccountID: id, FeishuAccountType: typ,
		ResourceVersion: out.RV, Action: out.Action}
	return json.Marshal(res)
}

// objectDoc cored 读面回执（content=YAML 原文，resourceVersion=乐观锁期望值）。
type objectDoc struct {
	Content         string `json:"content"`
	ResourceVersion int64  `json:"resourceVersion"`
}

// getObject 读一个对象原文（读面匿名恒开；只读不写）。
func getObject(ctx context.Context, cored, kind, scope, name string) (objectDoc, error) {
	url := fmt.Sprintf("%s/v1/objects/%s/%s?scope=%s", cored, kind, name, scope)
	var doc objectDoc
	if err := httpJSON(ctx, http.MethodGet, url, nil, &doc); err != nil {
		return objectDoc{}, fmt.Errorf("connectops-feishu: 读 %s/%s/%s 失败: %w", kind, scope, name, err)
	}
	if strings.TrimSpace(doc.Content) == "" {
		return objectDoc{}, fmt.Errorf("connectops-feishu: 对象 %s/%s/%s 原文为空（不盲写）", kind, scope, name)
	}
	return doc, nil
}

// setFeishuAccount 在 User 原文里设置 spec.feishuAccountId/feishuAccountType（保留其余字段）。
func setFeishuAccount(content, id, typ string) ([]byte, error) {
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return nil, fmt.Errorf("connectops-feishu: User 原文不可解析: %w", err)
	}
	spec, _ := doc[schemelib.EnvelopeFieldSpec].(map[string]any)
	if spec == nil {
		spec = map[string]any{}
		doc[schemelib.EnvelopeFieldSpec] = spec
	}
	spec[schemelib.UserFieldFeishuAccountId] = id
	spec[schemelib.UserFieldFeishuAccountType] = typ
	out, err := yaml.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("connectops-feishu: User 原文编码失败: %w", err)
	}
	return out, nil
}

// httpJSON 有界 JSON HTTP（cored API；错误体有界回显）。
func httpJSON(ctx context.Context, method, url string, body, out any) error {
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, rdr)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("cored %s %s: http=%d: %s", method, url, resp.StatusCode, tail(string(raw), 240))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// firstNonEmpty 首个非空串（声明面覆盖顺序的单点）。
func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
