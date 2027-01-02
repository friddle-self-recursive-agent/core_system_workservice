package sessionchat

import (
	"fmt"
	"strings"
	"testing"
)

func TestChatRepositoryCitations(t *testing.T) {
	a, b := "012abc89"+strings.Repeat("d", 32), "bcbcb012"+strings.Repeat("e", 32)
	raw := fmt.Sprintf(`{"head":"%s","commits":[{"hash":"%s","subject":"sample"},{"hash":"%s"}]}`, a, a, b)
	var refs commitReferences
	for range 2 {
		view := refs.modelView(raw)
		if len(refs) != 2 || strings.Contains(view, a) || strings.Contains(view, b) || !strings.Contains(view, "sample") || !strings.Contains(view, "[[git:2]]") {
			t.Fatal(view)
		}
	}
	got, e := refs.render("变更 [[git:2]] 和 [[git:1]]，完整 [[git-full:1]]，日期 20260101", nil)
	if e != nil || got != "变更 bcbcb012 和 012abc89，完整 "+a+"，日期 20260101" {
		t.Fatal(got, e)
	}
	got, _ = refs.render("012abc7、[[git:8]]", nil)
	if strings.Contains(got, "012abc7") || strings.Contains(got, "[[git:") || !strings.Contains(got, "012abc89、bcbcb012") {
		t.Fatal(got)
	}
	if refs.modelView(`{"error":"no history"}`) != `{"error":"no history"}` || len(refs) != 2 {
		t.Fatal("failed lookup added evidence")
	}
	var empty commitReferences
	if v, _ := empty.render("deadbee", nil); v != "deadbee" {
		t.Fatal(v)
	}
}
