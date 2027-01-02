package feishu

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProjectNotificationCard(t *testing.T) {
	c := ProjectCard{Repository: "group/app", System: "app"}
	render := func() (string, error) { return c.Render("https://console.example.test", "https://git.example.test") }
	v, e := render()
	if e != nil || !json.Valid([]byte(v)) || !strings.Contains(v, "/#/obj/SystemScheme/app/default") || !strings.Contains(v, "Prompt") || !strings.Contains(v, "appCenter") || strings.Contains(v, "approve") {
		t.Fatal(v, e)
	}
	c.Branch = "main"
	c.Commit = strings.Repeat("a", 40)
	v, e = render()
	if e != nil || !strings.Contains(v, "group/app/~commits/"+c.Commit) || !strings.Contains(v, "enable_forward\":false") {
		t.Fatal(v, e)
	}
	for _, v := range []string{"a/../b", "https://evil.test", "a?token=1", "a#x"} {
		c.Repository = v
		if _, err := render(); err == nil {
			t.Fatal(v)
		}
	}
}
