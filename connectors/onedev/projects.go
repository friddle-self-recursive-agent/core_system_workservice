// Package onedev implements read-only project notification operations.
// The base is pinned by the deployment, never derived from document content.
package onedev

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Projects struct {
	base, secret string
	client       *http.Client
}

func NewProjects(base, secret string) (*Projects, error) {
	u, e := url.Parse(base)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || base != "https://"+u.Host || strings.ContainsAny(secret, "\r\n") || secret == "" {
		return nil, errors.New("invalid OneDev connection")
	}
	return &Projects{base, secret, &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (p *Projects) get(ctx context.Context, path string, out any) error {
	r, e := http.NewRequestWithContext(ctx, http.MethodGet, p.base+"/~api/"+path, nil)
	if e != nil {
		return errors.New("invalid read")
	}
	r.SetBasicAuth("onedev", p.secret)
	res, e := p.client.Do(r)
	if e != nil {
		return errors.New("OneDev transport")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("OneDev HTTP %d", res.StatusCode)
	}
	raw, e := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
	if e != nil || len(raw) > 1<<20 {
		return errors.New("OneDev read")
	}
	if text, ok := out.(*string); ok && !json.Valid(raw) {
		*text = strings.TrimSpace(string(raw))
		return nil
	}
	if json.Unmarshal(raw, out) != nil {
		return errors.New("invalid OneDev response")
	}
	return nil
}

var pathPattern = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_./-]{0,255}$")
var hashPattern = regexp.MustCompile("^[a-f0-9]{40}$")

func ValidPath(path string) bool { return fs.ValidPath(path) && pathPattern.MatchString(path) }
func (p *Projects) Verify(ctx context.Context, id int, repo string) error {
	if id <= 0 || !ValidPath(repo) {
		return errors.New("invalid project")
	}
	var v struct {
		ID   int
		Path string
	}
	if err := p.get(ctx, "projects/"+strconv.Itoa(id), &v); err != nil {
		return err
	}
	if v.ID != id || v.Path != repo {
		return errors.New("project path mismatch")
	}
	return nil
}
func (p *Projects) Head(ctx context.Context, id int) (branch, commit string, err error) {
	path := "repositories/" + strconv.Itoa(id)
	if err = p.get(ctx, path+"/default-branch", &branch); err != nil {
		return
	}
	if !ValidPath(branch) {
		return "", "", errors.New("missing default branch")
	}
	var ref struct{ CommitHash, RefName string }
	if err = p.get(ctx, path+"/branches/"+branch, &ref); err != nil {
		return
	}
	if ref.RefName != "refs/heads/"+branch || !hashPattern.MatchString(ref.CommitHash) {
		return "", "", errors.New("branch mismatch")
	}
	return branch, ref.CommitHash, nil
}
func (p *Projects) VerifyRole(ctx context.Context, id int, name string) error {
	if id <= 0 || name != "Project Owner" && name != "Owner" {
		return errors.New("invalid owner role")
	}
	var r struct {
		ID            int
		Name          string
		ManageProject bool
	}
	if err := p.get(ctx, "roles/"+strconv.Itoa(id), &r); err != nil {
		return err
	}
	if r.ID != id || r.Name != name || !r.ManageProject {
		return errors.New("owner role mismatch")
	}
	return nil
}

// DirectOwners deliberately never queries parent, group, or base grants.
func (p *Projects) DirectOwners(ctx context.Context, id, role int) ([]int, error) {
	var list []struct{ ProjectID, RoleID, UserID int }
	if err := p.get(ctx, fmt.Sprintf("projects/%d/user-authorizations", id), &list); err != nil {
		return nil, err
	}
	if list == nil || id <= 0 || role <= 0 {
		return nil, errors.New("invalid grant list")
	}
	var result []int
	for _, g := range list {
		if g.ProjectID != id || g.UserID <= 0 || g.RoleID <= 0 {
			return nil, errors.New("invalid grant")
		}
		if g.RoleID == role {
			result = append(result, g.UserID)
		}
	}
	slices.Sort(result)
	return slices.Compact(result), nil
}
func (p *Projects) Login(ctx context.Context, uid int) (string, error) {
	var u struct {
		ID         int
		Type, Name string
		Disabled   *bool
	}
	if err := p.get(ctx, "users/"+strconv.Itoa(uid), &u); err != nil {
		return "", err
	}
	if uid <= 0 || u.ID != uid || u.Disabled == nil || *u.Disabled || u.Type != "ORDINARY" || !ValidPath(u.Name) || strings.Contains(u.Name, "/") {
		return "", errors.New("inactive or invalid owner")
	}
	return u.Name, nil
}
