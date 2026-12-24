package aliyunsystemone

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

const (
	TypeName      = "connectops-aliyun-systemone"
	model         = "decision-model"
	defaultRegion = "cn-beijing"
)

var workspaceID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$`)

type Config = schemelib.AliyunSystemOneConfig

type Request struct {
	State        json.RawMessage   `json:"state"`
	Instructions string            `json:"instructions"`
	Choices      map[string]string `json:"choices"`
}

type Verdict struct {
	Decision      string             `json:"decision"`
	Confidence    float64            `json:"confidence"`
	Probabilities map[string]float64 `json:"probabilities,omitempty"`
	Model         string             `json:"model"`
}

type Connector struct {
	compatibleEndpoint, compatibleKey string
	secrets                           connectors.SecretStore
	client                            *http.Client
	mu                                sync.RWMutex
	config                            Config
}

func New(secrets connectors.SecretStore, transport http.RoundTripper) *Connector {
	return &Connector{
		secrets: secrets,
		client: &http.Client{
			Timeout:   30 * time.Second,
			Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		config: Config{Region: defaultRegion},
	}
}

func (*Connector) Type() string    { return TypeName }
func (*Connector) Version() string { return "0.1.0" }
func (*Connector) Ops() []string   { return []string{"judge"} }

func (c *Connector) ApplyConfig(raw []byte) error {
	cfg := Config{Region: defaultRegion}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return fmt.Errorf("%s: 配置格式错误", TypeName)
	}
	switch cfg.Region {
	case "cn-beijing", "ap-southeast-1", "us-east-1", "eu-central-1", "ap-northeast-1", "cn-hongkong":
	default:
		return fmt.Errorf("%s: region 不在百炼决策模型支持的地域内", TypeName)
	}
	if cfg.WorkspaceID != "" && !workspaceID.MatchString(cfg.WorkspaceID) {
		return fmt.Errorf("%s: workspaceId 格式错误", TypeName)
	}
	if cfg.APIKeyRef != "" {
		kind, name, _ := strings.Cut(cfg.APIKeyRef, ":")
		if (kind != "env" && kind != "secret") || strings.TrimSpace(name) == "" {
			return fmt.Errorf("%s: apiKeyRef 必须引用 env: 或 secret:", TypeName)
		}
	}
	c.mu.Lock()
	c.config = cfg
	c.mu.Unlock()
	return nil
}

// NewCompatible uses an explicit endpoint and a separate key. It never falls back
// to the deployment's Alibaba credentials, including on a redirect.
func NewCompatible(address, key string) (*Connector, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || strings.TrimSpace(key) == "" {
		return nil, fmt.Errorf("请填写 TypeSafe 完整 HTTPS 地址和独立 API Key")
	}
	c := New(nil, nil)
	c.compatibleEndpoint, c.compatibleKey = u.String(), strings.TrimSpace(key)
	return c, nil
}
func (c *Connector) configuredConnection() (string, string, error) {
	if c.compatibleEndpoint != "" {
		return c.compatibleEndpoint, c.compatibleKey, nil
	}
	c.mu.RLock()
	cfg := c.config
	c.mu.RUnlock()
	workspace := cfg.WorkspaceID
	if workspace == "" {
		workspace = strings.TrimSpace(os.Getenv("BAILIAN_WORKSPACE_ID"))
	}
	if workspace == "" {
		value, _ := connectors.ResolveSecret("secret:aliyun-bailian-workspace-id", c.secrets, nil)
		workspace = strings.TrimSpace(value)
	}
	if !workspaceID.MatchString(workspace) {
		return "", "", fmt.Errorf("%s: 百炼业务空间 ID 未配置或格式错误", TypeName)
	}
	var apiKey string
	if cfg.APIKeyRef != "" {
		apiKey, _ = connectors.ResolveSecret(cfg.APIKeyRef, c.secrets, nil)
	} else {
		apiKey, _ = connectors.ResolveSecret("secret:aliyun-bailian-api-key", c.secrets, nil)
		if strings.TrimSpace(apiKey) == "" {
			apiKey = os.Getenv("DASHSCOPE_API_KEY")
		}
	}
	if strings.TrimSpace(apiKey) == "" {
		return "", "", fmt.Errorf("%s: 百炼 API Key 未配置或不可读取", TypeName)
	}
	endpoint := fmt.Sprintf("https://%s.%s.maas.aliyuncs.com/compatible-mode/v1/systemone", workspace, cfg.Region)
	return endpoint, strings.TrimSpace(apiKey), nil
}

func (c *Connector) Probe(context.Context) error {
	_, _, err := c.configuredConnection()
	return err
}

type choiceQuestion struct {
	Type         string            `json:"type"`
	Instructions string            `json:"instructions"`
	Criteria     map[string]string `json:"criteria"`
}

func (c *Connector) Invoke(ctx context.Context, op string, params []byte) ([]byte, error) {
	if op != "judge" {
		return nil, fmt.Errorf("%s: 不支持的操作 %q", TypeName, op)
	}
	var input Request
	if err := json.Unmarshal(params, &input); err != nil || len(input.Choices) == 0 ||
		strings.TrimSpace(input.Instructions) == "" || len(input.State) == 0 || string(input.State) == "null" {
		return nil, fmt.Errorf("%s: judge 需要 state、instructions 和 choices", TypeName)
	}
	endpoint, apiKey, err := c.configuredConnection()
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(struct {
		Model     string                    `json:"model"`
		State     json.RawMessage           `json:"state"`
		Questions map[string]choiceQuestion `json:"questions"`
	}{model, input.State, map[string]choiceQuestion{
		"route": {Type: "choice", Instructions: input.Instructions, Criteria: input.Choices},
	}})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: 百炼决策模型调用失败: %w", TypeName, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: 百炼返回 HTTP %d", TypeName, resp.StatusCode)
	}
	var output struct {
		Answers map[string]struct {
			Type          string             `json:"type"`
			Choice        string             `json:"choice"`
			Confidence    *float64           `json:"confidence"`
			Probabilities map[string]float64 `json:"probabilities"`
		} `json:"answers"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&output); err != nil {
		return nil, fmt.Errorf("%s: 百炼返回无法解析的决策结果", TypeName)
	}
	answer := output.Answers["route"]
	_, allowed := input.Choices[answer.Choice]
	if answer.Type != "choice" || answer.Choice == "" || !allowed ||
		answer.Confidence == nil || *answer.Confidence < 0 || *answer.Confidence > 1 {
		return nil, fmt.Errorf("%s: 百炼未返回有效的分支和置信度", TypeName)
	}
	return json.Marshal(Verdict{
		Decision: answer.Choice, Confidence: *answer.Confidence, Probabilities: answer.Probabilities, Model: model,
	})
}
