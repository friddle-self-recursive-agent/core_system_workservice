package apiserver

import (
	"context"
	"crypto/sha256"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
)

const builtinDesignRepo = docrepo.BuiltinRepo
const builtinSchemeDesignPath = "configuration/default-scheme.md"

//go:embed builtin_docs
var builtinDesignFiles embed.FS

type bundledDesignDocs struct {
	DesignDocs
}

// WithBundledDesignDocs makes the files served by the console visible to Apply's design gate.
func WithBundledDesignDocs(d DesignDocs) DesignDocs {
	return bundledDesignDocs{DesignDocs: d}
}

// Revision forwards the underlying design-repository cache key when present.
// Builtin embedded files change only with the binary; SQLite builtin edits
// bump the repository document version, which Set.Revision includes.
func (b bundledDesignDocs) Revision() string {
	if r, ok := b.DesignDocs.(interface{ Revision() string }); ok {
		if rev := r.Revision(); rev != "" {
			return "bundled:" + rev
		}
	}
	return ""
}

func (b bundledDesignDocs) CatalogContents(ctx context.Context, files []docrepo.File) map[docrepo.File]docrepo.CatalogContent {
	content := readDesignCatalogContents(ctx, b.DesignDocs, files)
	for _, file := range files {
		if file.Repo == builtinDesignRepo {
			if doc, err := b.Read(file.Repo, file.Path); err == nil {
				content[file] = docrepo.CatalogContent{Body: doc.Content}
			}
		}
	}
	return content
}

func builtinWorkflowDesignPath(name string) string {
	return "workflows/" + name + "-design.md"
}

func (b bundledDesignDocs) List() ([]docrepo.File, error) {
	var out []docrepo.File
	if b.DesignDocs != nil {
		files, err := b.DesignDocs.List()
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			if file.Repo != builtinDesignRepo {
				out = append(out, file)
			}
		}
	}
	err := fs.WalkDir(builtinDesignFiles, "builtin_docs", func(filePath string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		path := strings.TrimPrefix(filePath, "builtin_docs/")
		doc, err := b.Read(builtinDesignRepo, path)
		if err != nil {
			return err
		}
		out = append(out, docrepo.File{Repo: doc.Repo, Path: doc.Path, Sha: doc.Sha, Bytes: doc.Bytes, BuiltinEditable: doc.BuiltinEditable})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Repo != out[j].Repo {
			return out[i].Repo < out[j].Repo
		}
		return out[i].Path < out[j].Path
	})
	return out, nil
}

func (b bundledDesignDocs) Read(repo, path string) (*docrepo.Doc, error) {
	if repo != builtinDesignRepo {
		err := docrepo.ErrNoRepo
		if b.DesignDocs != nil {
			var doc *docrepo.Doc
			doc, err = b.DesignDocs.Read(repo, path)
			if err == nil {
				return doc, nil
			}
		}
		if repo != "core_design" || !strings.HasPrefix(path, "concepts/") ||
			!(errors.Is(err, docrepo.ErrNoRepo) || errors.Is(err, docrepo.ErrNotFound)) {
			return nil, err
		}
		if doc, fallbackErr := b.Read(builtinDesignRepo, path); fallbackErr == nil {
			return doc, nil
		}
		return nil, err
	}
	if err := docrepo.ValidateDocPath(path); err != nil {
		return nil, err
	}
	if b.HasBuiltin(path) {
		doc, err := b.DesignDocs.Read(repo, path)
		if err == nil {
			doc.BuiltinEditable = b.WriteEnabled()
		}
		return doc, err
	}
	content, err := builtinDesignFiles.ReadFile("builtin_docs/" + path)
	if err != nil {
		return nil, docrepo.ErrNotFound
	}
	if path == builtinSchemeDesignPath {
		content = []byte(string(content) + "\n````yaml\n" + strings.TrimSuffix(string(setup.DefaultScheme()), "\n") + "\n````\n")
	}
	return &docrepo.Doc{Repo: repo, Path: path, Sha: fmt.Sprintf("%x", sha256.Sum256(content)),
		Bytes: len(content), Content: content, ContentStr: string(content)}, nil
}

func (b bundledDesignDocs) ReadSidecar(repo, path string) (*docrepo.Doc, error) {
	if repo == builtinDesignRepo {
		return nil, docrepo.ErrNotFound
	}
	if b.DesignDocs == nil {
		return nil, docrepo.ErrNoRepo
	}
	return b.DesignDocs.ReadSidecar(repo, path)
}

func (b bundledDesignDocs) Apply(ctx context.Context, req docrepo.ApplyRequest) (*docrepo.Result, error) {
	if strings.TrimSpace(req.Repo) == builtinDesignRepo && !b.HasBuiltin(req.Path) {
		return nil, docrepo.ErrForbidden
	}
	if b.DesignDocs == nil {
		return nil, docrepo.ErrNoRepo
	}
	return b.DesignDocs.Apply(ctx, req)
}

func (b bundledDesignDocs) WriteEnabled() bool {
	return b.DesignDocs != nil && b.DesignDocs.WriteEnabled()
}

func (b bundledDesignDocs) ApplySidecar(ctx context.Context, req docrepo.ApplyRequest) (*docrepo.Result, error) {
	if strings.TrimSpace(req.Repo) == builtinDesignRepo {
		return nil, docrepo.ErrForbidden
	}
	if writer, ok := b.DesignDocs.(sidecarApplier); ok {
		return writer.ApplySidecar(ctx, req)
	}
	return nil, docrepo.ErrNoRepo
}

func (b bundledDesignDocs) HasBuiltin(path string) bool {
	store, ok := b.DesignDocs.(*docrepo.Set)
	return ok && store.HasBuiltin(path)
}

// Lifecycle 生命周期口面转发：内置文档随版本发布，不提供停用/恢复/删除（要下线=改发布内容）。
func (b bundledDesignDocs) Lifecycle(ctx context.Context, action string, req docrepo.LifecycleRequest) (*docrepo.Result, error) {
	if strings.TrimSpace(req.Repo) == builtinDesignRepo {
		return nil, docrepo.ErrForbidden
	}
	writer, ok := b.DesignDocs.(designLifecycle)
	if !ok {
		return nil, docrepo.ErrNoRepo
	}
	return writer.Lifecycle(ctx, action, req)
}

// References 引用查询转发：内置文档不来自可写仓，没有可扫描的同仓文档。
func (b bundledDesignDocs) References(repo, target string) ([]docrepo.Reference, error) {
	if strings.TrimSpace(repo) == builtinDesignRepo {
		return nil, nil
	}
	reader, ok := b.DesignDocs.(interface {
		References(string, string) ([]docrepo.Reference, error)
	})
	if !ok {
		return nil, nil
	}
	return reader.References(repo, target)
}

func BuiltinFiles() (map[string][]byte, error) {
	files := map[string][]byte{}
	b := bundledDesignDocs{}
	rows, err := b.List()
	if err != nil {
		return nil, err
	}
	for _, f := range rows {
		doc, err := b.Read(f.Repo, f.Path)
		if err != nil {
			return nil, err
		}
		files[f.Path] = doc.Content
	}
	return files, nil
}

func managedBuiltin(d DesignDocs, path string) bool {
	b, ok := d.(interface{ HasBuiltin(string) bool })
	return ok && b.HasBuiltin(path)
}
