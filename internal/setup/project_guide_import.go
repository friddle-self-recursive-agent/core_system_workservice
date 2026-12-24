package setup

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type guideImport struct {
	Path string `json:"path"`
	Body string `json:"body"`
}

var guideCredential = regexp.MustCompile(`(?im)(-----BEGIN [A-Z ]*PRIVATE KEY-----|\b(?:gh[pousr]_|github_pat_|AKIA|LTAI|sk-(?:proj-)?|AIza)[A-Za-z0-9_-]{12,}\b|https?://[^/\s]+:[^/@\s]+@|\bbearer\s+[A-Za-z0-9_./+=-]{12,}|\b(?:token|access[_-]?key(?:[_-]id)?|api[_-]?key|secret(?:[_-]?key)?|password|passwd|client[_-]?secret|authorization|client-key-data|client-certificate-data|certificate-authority-data|private[_-]?key)\b["']?\s*[:=]\s*["']?[A-Za-z0-9_.+/=-]{10,})`)

func guideSensitive(s string) bool { return guideCredential.MatchString(s) }

var guideDocumentPath = regexp.MustCompile(`(?i)^[^\x00-\x1f<>]+\.(md|markdown|rst)$`)

func checkGuideImports(docs []guideImport) error {
	for _, d := range docs {
		if len(d.Path) > 220 || !fs.ValidPath(d.Path) || strings.Contains(d.Path, "\\") ||
			!guideDocumentPath.MatchString(d.Path) || len(d.Body) > 60<<10 || !utf8.ValidString(d.Body) ||
			strings.ContainsRune(d.Body, 0) || guideSensitive(d.Body) {
			return errors.New("文档只接受无凭据的 Markdown/RST，每份至多 60 KiB")
		}
	}
	return nil
}

func (g *ProjectGuide) gitURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 300 || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		u.Port() != "" || !guideRepoPath.MatchString(u.Path) || u.RawPath != "" {
		return "", errors.New("请使用无凭据的 HTTPS Git 仓库地址")
	}
	host := strings.ToLower(u.Hostname())
	if host != "github.com" && !containsGuide(g.GitHosts, host) {
		return "", fmt.Errorf("Git 主机 %s 未在此实例配置，可在 Ask 上传本地仓库文档", host)
	}
	return u.String(), nil
}

var guideRepoPath = regexp.MustCompile(`^(/[a-zA-Z0-9][a-zA-Z0-9_.-]*){2,6}/?$`)

func cloneGuideDocs(ctx context.Context, repo, token string) ([]guideImport, error) {
	dir, err := os.MkdirTemp("", "project-guide-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	target := filepath.Join(dir, "repo")
	cmd := exec.CommandContext(ctx, "git", "-c", "http.followRedirects=false", "-c", "credential.helper=",
		"-c", "core.hooksPath=/dev/null", "clone", "--quiet", "--depth=1", "--no-tags", "--", repo, target)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0")
	if token != "" {
		cmd.Env = append(cmd.Env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http."+repo+".extraHeader",
			"GIT_CONFIG_VALUE_0=Authorization: Basic "+base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token)))
	}
	if err := cmd.Run(); err != nil {
		return nil, errors.New("Git 仓库读取失败，请检查访问权限，或在 Ask 上传本地文档")
	}
	var paths []string
	err = filepath.WalkDir(target, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		if d.Type().IsRegular() && guideDocumentPath.MatchString(d.Name()) {
			paths = append(paths, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(paths, func(i, j int) bool {
		return strings.Count(paths[i], string(os.PathSeparator)) < strings.Count(paths[j], string(os.PathSeparator))
	})
	var docs []guideImport
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil || info.Size() > 60<<10 {
			continue
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		rel, _ := filepath.Rel(target, p)
		doc := guideImport{filepath.ToSlash(rel), string(raw)}
		if checkGuideImports([]guideImport{doc}) != nil {
			continue
		}
		docs = append(docs, doc)
		if len(docs) == 12 {
			break
		}
	}
	if len(docs) == 0 {
		return nil, errors.New("仓库没有可导入的文档，请上传经过整理的项目资料")
	}
	return docs, nil
}

func (g *ProjectGuide) importProject(s guideState, docs []guideImport) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	refs, err := g.storeProject(ctx, s, docs)
	if err == nil {
		s.Refs, s.Stage, s.Error = refs, "done", ""
		g.record(s.Run, "guide-import", "导入项目和系统，已写入 "+fmt.Sprint(len(refs))+" 个对象")
		if g.FinishRun != nil {
			g.FinishRun(s.Run)
		}
	} else {
		s.Stage, s.Error = "import-error", err.Error()
		g.record(s.Run, "guide-import-error", "导入失败，可重试")
	}
	g.completeAction(s)
}

func (g *ProjectGuide) storeProject(ctx context.Context, s guideState, docs []guideImport) ([]string, error) {
	var refs []string
	if s.Repository != "" && len(docs) == 0 {
		var token string
		for _, q := range s.Asks {
			if q.ID == "git-token" && q.Value != "" {
				if reader, ok := g.Setup.Secrets.(guideSecretReader); ok {
					token, _ = reader.Secret(strings.TrimPrefix(q.Value, "secret:"))
				}
			}
		}
		var err error
		docs, err = cloneGuideDocs(ctx, s.Repository, token)
		if err != nil {
			return nil, err
		}
	}
	for _, d := range docs {
		id := fmt.Sprintf("%s-doc-%x", s.Name, sha256.Sum256([]byte(d.Path)))[:len(s.Name)+17]
		ref, err := g.writeDoc(ctx, id, d.Body, d.Path)
		if err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	goal, err := g.writeDoc(ctx, s.Name+"-goal", "# 维护目标\n\n"+s.Goal+"\n", "")
	if err != nil {
		return nil, err
	}
	refs = append(refs, goal)
	var b strings.Builder
	fmt.Fprintf(&b, "# %s 维护交接\n\n%s\n\n## 资源\n\n%s\n", s.Name, s.Plan, s.Resources)
	if s.Repository != "" {
		fmt.Fprintf(&b, "\nGit 仓库 %s\n", s.Repository)
	}
	for _, q := range s.Asks {
		if q.Value == "" {
			fmt.Fprintf(&b, "\n- %s：待配置", q.Title)
			continue
		}
		if q.Secret {
			fmt.Fprintf(&b, "\n- %s：已录入秘密库", q.Title)
			continue
		}
		fmt.Fprintf(&b, "\n- %s：%s", q.Title, q.Value)
	}
	desc, err := g.writeDoc(ctx, s.Name+"-maintenance", b.String(), "")
	if err != nil {
		return nil, err
	}
	refs = append(refs, desc)
	secretRefs := map[string]any{}
	for _, q := range s.Asks {
		if q.Secret && q.Value != "" {
			secretRefs[q.ID] = q.Value
		}
	}
	spec := schemelib.ServiceDescSpec{GoalRef: goal, DescRef: desc, Docs: refs, GuideRef: schemelib.KindScheme + "/builtin/project-guide", CredentialRefs: secretRefs}
	if err := g.applySpec(ctx, schemelib.KindServiceDesc, s.Name, spec); err != nil {
		return nil, err
	}
	return append(refs, schemelib.KindServiceDesc+"/global/"+s.Name, schemelib.KindScheme+"/builtin/project-guide"), nil
}

func (g *ProjectGuide) writeDoc(ctx context.Context, name, body, path string) (string, error) {
	spec := schemelib.GuideDocumentSpec{Markdown: body, SourcePath: path}
	err := g.applySpec(ctx, guideDocumentKind, name, spec)
	return guideDocumentKind + "/global/" + name, err
}

func (g *ProjectGuide) applySpec(ctx context.Context, kind, name string, spec any) error {
	raw, err := yaml.Marshal(map[string]any{schemelib.EnvelopeFieldApiVersion: "core/v1", schemelib.EnvelopeFieldKind: kind,
		schemelib.EnvelopeFieldMetadata: map[string]string{"name": name, "scope": "global"}, schemelib.EnvelopeFieldSpec: spec})
	if err != nil {
		return err
	}
	if err := g.applyObject(ctx, kind, name, raw); err != nil {
		return fmt.Errorf("%s/%s 写入失败：%w", kind, name, err)
	}
	return nil
}
