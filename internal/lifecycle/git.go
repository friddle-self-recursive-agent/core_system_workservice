package lifecycle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type GitPlan struct {
	Head    string   `json:"head"`
	Branch  string   `json:"branch"`
	Path    string   `json:"path"`
	Files   []string `json:"files"`
	Commit  string   `json:"commit,omitempty"`
	dir     string
	data    []byte
	objects []*Object
}

func git(ctx context.Context, dir string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, "git", append([]string{"-c", "core.hooksPath=/dev/null", "-C", dir}, args...)...)
	c.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=/usr/bin/false")
	b, err := c.Output()
	if err != nil {
		return nil, errors.New("Git " + args[0] + " 失败，请核对仓库、分支和权限")
	}
	return b, nil
}

var confidential = regexp.MustCompile(`(?im)(password|passwd|token|secret|auth|private[_-]?key|api[_-]?key|authorization|cookie)\s*["']?\s*[:=]|://[^/\s]+@|-----BEGIN|\b(ghp_|github_pat_|sk-)[A-Za-z0-9_-]{10,}`)

func (g *Graph) PrepareGit(ctx context.Context, name, dir string, publish bool) (*GitPlan, error) {
	branch, err := git(ctx, dir, "symbolic-ref", "--short", "HEAD")
	if err != nil {
		return nil, err
	}
	b := strings.TrimSpace(string(branch))
	if b == "" || strings.HasPrefix(b, "-") {
		return nil, errors.New("必须使用已绑定的分支")
	}
	head, err := git(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return nil, err
	}
	p := &GitPlan{Head: strings.TrimSpace(string(head)), Branch: b, Path: "systems/" + name + "/cored.json", dir: dir}
	if !publish {
		data, e := git(ctx, dir, "show", p.Head+":"+p.Path)
		if e != nil {
			raw, err := git(ctx, dir, "show", p.Head+":system.yaml")
			if err != nil {
				return nil, errors.New("未找到已提交的 system.yaml 或系统清单")
			}
			var v struct {
				Spec     Map
				Metadata struct{ Name string }
			}
			if yaml.Unmarshal(raw, &v) != nil || v.Spec == nil || v.Metadata.Name != "" && v.Metadata.Name != name {
				return nil, errors.New("源仓库系统身份不匹配")
			}
			p.Path = "system.yaml"
			p.objects = []*Object{Body(schemelib.KindServiceDesc, name, name, v.Spec, nil, 0)}
		} else {
			var bundle []Map
			if len(data) > 4<<20 || json.Unmarshal(data, &bundle) != nil || len(bundle) == 0 {
				return nil, errors.New("无效的系统快照")
			}
			for _, v := range bundle {
				m := mapping(v[schemelib.EnvelopeFieldMetadata])
				if m["scope"] != name || v[schemelib.EnvelopeFieldSpec] == nil {
					return nil, errors.New("仓库快照含其他作用域")
				}
				p.objects = append(p.objects, Body(text(v[schemelib.EnvelopeFieldKind]), name, text(m["name"]), v[schemelib.EnvelopeFieldSpec], nil, 0))
			}
		}
		for _, o := range p.objects {
			p.Files = append(p.Files, ID(o))
		}
		return p, nil
	}
	var bundle []Map
	for _, n := range g.Manifest(name) {
		switch n.Kind {
		case schemelib.KindServiceDesc, schemelib.KindServiceInstance, schemelib.KindSystemScheme, schemelib.KindChangeScheme, schemelib.KindCapability:
		default:
			continue
		}
		var v Map
		if yaml.Unmarshal(g.objects[n.ID].Content, &v) != nil || v[schemelib.EnvelopeFieldSpec] == nil {
			return nil, errors.New("声明未通过发布校验")
		}
		delete(v, "status")
		v[schemelib.EnvelopeFieldMetadata] = Map{"name": n.Name, "scope": n.Scope}
		spec := mapping(v[schemelib.EnvelopeFieldSpec])
		delete(spec, schemelib.SystemSchemeFieldEvidence)
		bundle = append(bundle, Map{schemelib.EnvelopeFieldApiVersion: "core/v1", schemelib.EnvelopeFieldKind: n.Kind, schemelib.EnvelopeFieldMetadata: v[schemelib.EnvelopeFieldMetadata], schemelib.EnvelopeFieldSpec: spec})
		p.Files = append(p.Files, n.ID)
	}
	if len(bundle) == 0 {
		return nil, errors.New("未找到可发布的声明")
	}
	p.data, err = json.MarshalIndent(bundle, "", "  ")
	if err != nil || confidential.Match(p.data) || !repository.SanitizeContentClean(p.data) {
		return nil, errors.New("发布内容未通过脱敏检查")
	}
	p.data = append(p.data, '\n')
	if err = p.check(ctx); err != nil {
		return nil, err
	}
	return p, nil
}
func (p *GitPlan) check(ctx context.Context) error {
	ref := "refs/heads/" + p.Branch
	remote, err := git(ctx, p.dir, "ls-remote", "--exit-code", "origin", ref)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(string(remote), p.Head+"\t") {
		return errors.New("远端已变化，请先核对并更新本地分支")
	}
	state, err := git(ctx, p.dir, "status", "--porcelain")
	if err != nil || len(bytes.TrimSpace(state)) != 0 {
		return errors.New("工作区有未提交修改，请先处理")
	}
	return nil
}

// Publish only the reviewed declaration manifest. No local working files,
// credentials, runtime rows or deployment commands enter this commit.
func (p *GitPlan) Publish(ctx context.Context) error {
	if len(p.data) == 0 {
		return errors.New("没有待发布的清单")
	}
	if err := p.check(ctx); err != nil {
		return err
	}
	if old, e := git(ctx, p.dir, "show", p.Head+":"+p.Path); e == nil && bytes.Equal(old, p.data) {
		p.Commit = p.Head
		return nil
	}
	temp, err := os.MkdirTemp("", "cored-publish-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	// Use a private index and plumbing. Never follow symlinks from an imported checkout.
	idx := filepath.Join(temp, "index")
	run := func(data []byte, args ...string) (string, error) {
		c := exec.CommandContext(ctx, "git", append([]string{"-c", "core.hooksPath=/dev/null", "-C", p.dir}, args...)...)
		c.Env = append(os.Environ(), "GIT_INDEX_FILE="+idx, "GIT_AUTHOR_NAME=cored", "GIT_AUTHOR_EMAIL=cored@localhost", "GIT_COMMITTER_NAME=cored", "GIT_COMMITTER_EMAIL=cored@localhost")
		c.Stdin = bytes.NewReader(data)
		out, e := c.Output()
		if e != nil {
			return "", errors.New("无法生成系统提交")
		}
		return strings.TrimSpace(string(out)), nil
	}
	if _, err = run(nil, "read-tree", p.Head); err != nil {
		return err
	}
	blob, err := run(p.data, "hash-object", "-w", "--stdin")
	if err != nil {
		return err
	}
	if _, err = run(nil, "update-index", "--add", "--cacheinfo", "100644,"+blob+","+p.Path); err != nil {
		return err
	}
	tree, err := run(nil, "write-tree")
	if err != nil {
		return err
	}
	hash, err := run(nil, "commit-tree", tree, "-p", p.Head, "-m", "Publish "+p.Path)
	if err != nil {
		return err
	}
	if _, err = git(ctx, p.dir, "push", "origin", hash+":refs/heads/"+p.Branch); err != nil {
		return err
	}
	p.Commit = hash
	current, e := git(ctx, p.dir, "rev-parse", "HEAD")
	if e != nil || strings.TrimSpace(string(current)) != p.Head {
		return errors.New("已推送，本地分支发生变化，请核对")
	}
	_, err = git(ctx, p.dir, "merge", "--ff-only", hash)
	return err
}
