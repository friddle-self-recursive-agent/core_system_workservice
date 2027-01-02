package feishu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"regexp"
	"strings"
)

// ProjectCard has no decision payload. Neither Git nor prompt text supplies a URL.
type ProjectCard struct{ Repository, System, Branch, Commit string }

var projectPath = regexp.MustCompile("^[A-Za-z0-9_][A-Za-z0-9_./-]{0,255}$")
var commitID = regexp.MustCompile("^[a-f0-9]{40}$")

func (c ProjectCard) Render(console, git string) (string, error) {
	if ValidateConsoleURL(console) != nil || ValidateConsoleURL(git) != nil || !projectPath.MatchString(c.Repository) || !fs.ValidPath(c.Repository) || !projectPath.MatchString(c.System) || strings.Contains(c.System, "/") {
		return "", errors.New("invalid project destination")
	}
	type obj = map[string]any
	text := func(s string) obj { return obj{"tag": "plain_text", "content": s} }
	field := func(s string) obj { return obj{"is_short": true, "text": text(s)} }
	button := func(label, style, target string) obj {
		return obj{"tag": "button", "type": style, "text": text(label), "url": target}
	}
	title, color, label := "项目 Prompt 已更新", "purple", "查看项目"
	link := strings.TrimRight(console, "/") + "/#/obj/SystemScheme/" + c.System + "/default"
	fields := []obj{field("系统\n" + c.System), field("变更内容\n提示词配置")}
	if c.Commit != "" || c.Branch != "" {
		if !commitID.MatchString(c.Commit) || !projectPath.MatchString(c.Branch) || !fs.ValidPath(c.Branch) {
			return "", errors.New("invalid commit")
		}
		title, color, label = "Git 提交更新", "blue", "查看提交"
		fields = []obj{field("默认分支\n" + c.Branch), field("最新提交\n" + c.Commit[:10])}
		link = strings.TrimRight(git, "/") + "/" + c.Repository + "/~commits/" + c.Commit
	}
	app := "https://applink.feishu.cn/client/web_url/open?mode=appCenter&url=" + url.QueryEscape(link)
	elements := []obj{{"tag": "div", "text": text(c.Repository)}, {"tag": "hr"}, {"tag": "div", "fields": fields},
		{"tag": "action", "actions": []obj{button(label, "primary", app), button("网页版", "default", link)}},
		{"tag": "note", "elements": []obj{text("OneDev  ·  项目负责人通知")}}}
	body, err := json.Marshal(obj{"header": obj{"template": color, "title": text(title)}, "config": obj{"wide_screen_mode": true, "enable_forward": false}, "elements": elements})
	return string(body), err
}
func (t *Talk) SendProject(ctx context.Context, id, key, console, git string, card ProjectCard) error {
	if !strings.HasPrefix(id, "ou_") || !strings.HasPrefix(key, "pn-") {
		return fmt.Errorf("invalid project recipient")
	}
	body, err := card.Render(console, git)
	if err != nil {
		return err
	}
	return t.sendContent(ctx, id, "", "interactive", body, key)
}
