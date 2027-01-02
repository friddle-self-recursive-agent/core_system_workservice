package feishu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// Card fields originate from a persisted request. No link or markdown is
// accepted from the model, message body, or job output.
type StatusCard struct {
	Phase, Request, Session, Action, Applicant, Reason, Task, Text string
	Run, Expires                                                   int64
	Approval, Rehearsal                                            bool
}

func ValidateConsoleURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(raw, "#\\") {
		return errors.New("ChatBridge consoleUrl must be a trusted HTTPS base URL")
	}
	return nil
}

var bridgeSessionID = regexp.MustCompile(`^sc-cb-[0-9a-f]{24}$`)
var bridgeRequestID = regexp.MustCompile(`^cb-[0-9a-f]{24}$`)

func (c StatusCard) Render(base string) (string, error) {
	if err := ValidateConsoleURL(base); err != nil {
		return "", err
	}
	if !bridgeRequestID.MatchString(c.Request) || c.Session != "" && !bridgeSessionID.MatchString(c.Session) {
		return "", errors.New("invalid card reference")
	}
	type obj = map[string]any
	plain := func(text string) obj { return obj{"tag": "plain_text", "content": text} }
	block := func(text string) obj { return obj{"tag": "div", "text": plain(text)} }
	heading, color := "Agent 回复", "blue"
	switch c.Phase {
	case "waiting":
		heading, color = "等待负责人审批", "orange"
	case "tracking":
		heading, color = "任务已提交", "blue"
	case "done":
		if c.Action == "task" || c.Action == "bug" {
			heading, color = "任务已完成", "green"
			if strings.Contains(strings.SplitN(c.Text, "\n", 2)[0], "执行失败") {
				heading, color = "任务执行失败", "red"
			}
			if strings.Contains(strings.SplitN(c.Text, "\n", 2)[0], "已取消") {
				heading, color = "任务已取消", "grey"
			}
		}
	case "unknown":
		heading, color = "正在核对运行结果", "orange"
	case "stopped":
		heading, color = "未执行", "red"
	}
	if c.Approval {
		heading, color = "请审批任务", "orange"
		if c.Action == "bug" {
			heading = "请审批缺陷报告"
		}
	}
	if c.Rehearsal {
		heading = "演练 · " + heading
	}
	if c.Run > 0 {
		heading += fmt.Sprintf("  #%d", c.Run)
	}
	elements := []obj{}
	if c.Approval {
		expires := time.Unix(c.Expires, 0).In(time.FixedZone("UTC+8", 8*60*60)).Format("01-02 15:04")
		elements = append(elements, obj{"tag": "div", "fields": []obj{
			{"is_short": true, "text": plain("发起人\n" + c.Applicant)},
			{"is_short": true, "text": plain("有效至（北京时间）\n" + expires)},
		}}, obj{"tag": "hr"})
		if c.Rehearsal {
			elements = append(elements, block("此请求为模拟发起。批准后会真实执行，结果仅发给负责人。"))
		}
		decision := func(title, style, choice string) obj {
			return obj{"tag": "button", "type": style, "text": plain(title), "value": schemelib.ChatBridgeDecisionSpec{Request: c.Request, Decision: choice}}
		}
		elements = append(elements, block("任务原文\n"+c.Task), block("审批原因\n"+c.Reason), obj{"tag": "hr"},
			obj{"tag": "action", "actions": []obj{decision("批准", "primary", "approve"), decision("拒绝", "danger", "reject")}})
	} else {
		txt := strings.TrimSpace(strings.TrimSuffix(c.Text, " · "+c.Request))
		if txt == "" {
			txt = heading
		}
		elements = append(elements, block(txt))
	}
	base = strings.TrimRight(base, "/")
	session, run := "", ""
	if c.Session != "" {
		session = base + "/#/session/" + c.Session
	}
	if c.Run > 0 {
		run = fmt.Sprintf("%s/#/run/%d", base, c.Run)
	}
	target, label := session, "打开会话"
	if run != "" {
		target, label = run, "查看运行"
	}
	if target != "" {
		button := func(title, kind, link string) obj {
			return obj{"tag": "button", "type": kind, "text": plain(title), "url": link}
		}
		appLink := "https://applink.feishu.cn/client/web_url/open?mode=appCenter&url=" + url.QueryEscape(target)
		actions := []obj{button(label, "primary", appLink), button("网页版", "default", target)}
		if c.Approval {
			actions = []obj{button(label, "default", appLink)}
		}
		if session != "" && run != "" {
			actions = append(actions, button("回到会话", "default", session))
		}
		elements = append(elements, obj{"tag": "action", "actions": actions})
	}
	elements = append(elements, obj{"tag": "note", "elements": []obj{plain("ChatBridge  ·  " + c.Request)}})
	raw, err := json.Marshal(obj{"config": obj{"wide_screen_mode": true, "enable_forward": false}, "header": obj{"template": color, "title": plain(heading)}, "elements": elements})
	if len(raw) > 28000 {
		return "", errors.New("card payload exceeds limit")
	}
	return string(raw), err
}

func (t *Talk) SendCard(ctx context.Context, openID, key, base string, card StatusCard) error {
	body, err := card.Render(base)
	if err != nil {
		return t.Send(ctx, openID, "", card.Text, key)
	}
	return t.sendContent(ctx, openID, "", "interactive", body, key)
}
