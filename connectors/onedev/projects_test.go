package onedev

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestReadOnlyOwnerLookup(t *testing.T) {
	ctx := t.Context()
	hash := strings.Repeat("f", 40)
	res := map[string]string{
		"roles/6":                        `{"id":6,"name":"Project Owner","manageProject":true}`,
		"projects/4":                     `{"id":4,"path":"example/demo"}`,
		"repositories/4/default-branch":  "main",
		"repositories/4/branches/main":   fmt.Sprintf(`{"refName":"refs/heads/main","commitHash":"%s"}`, hash),
		"projects/4/user-authorizations": `[{"projectId":4,"userId":5,"roleId":6},{"projectId":4,"userId":3,"roleId":2},{"projectId":4,"userId":5,"roleId":6}]`,
		"users/5":                        `{"id":5,"name":"staff","disabled":false,"type":"ORDINARY"}`,
		"users/3":                        `{"id":3,"name":"admin","disabled":true,"type":"ORDINARY"}`,
		"projects/7/user-authorizations": `[{"projectId":4,"userId":5,"roleId":6}]`,
	}
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v, ok := res[strings.TrimPrefix(r.URL.Path, "/~api/")]
		if !ok || r.Method != "GET" {
			t.Errorf("unexpected call %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, v)
	}))
	defer s.Close()
	c, e := NewProjects(s.URL, "fixture")
	if e != nil {
		t.Fatal(e)
	}
	c.client.Transport = s.Client().Transport
	if c.VerifyRole(ctx, 6, "Project Owner") != nil || c.VerifyRole(ctx, 6, "Owner") == nil || c.Verify(ctx, 4, "example/demo") != nil || c.Verify(ctx, 4, "wrong") == nil {
		t.Fatal("binding check")
	}
	if b, h, e := c.Head(ctx, 4); e != nil || b != "main" || h != hash {
		t.Fatal(b, h, e)
	}
	if v, e := c.DirectOwners(ctx, 4, 6); e != nil || !slices.Equal(v, []int{5}) {
		t.Fatal(v, e)
	}
	if _, e := c.DirectOwners(ctx, 7, 6); e == nil {
		t.Fatal("cross-project grant")
	}
	if u, e := c.Login(ctx, 5); e != nil || u != "staff" {
		t.Fatal(u, e)
	}
	if _, e := c.Login(ctx, 3); e == nil {
		t.Fatal("disabled")
	}
}
