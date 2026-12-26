package docrepo

import (
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/yamldoc"
)

// ParentKey resolves a single parent against the declaring repository.
// It is a document address, never a heading, URL or filesystem path.
func ParentKey(repo, value string) (string, error) {
	if value == "" {
		return "", nil
	}
	path := value
	if rest, full := strings.CutPrefix(value, "DesignDoc/"); full {
		repo, path, _ = strings.Cut(rest, "/")
	}
	if repo == "" || strings.ContainsAny(value, "#\\:?\r\n\x00%") || ValidateDocPath(path) != nil ||
		ValidateDocPath(ObjectKey(repo, path)) != nil {
		return "", fmt.Errorf("%w: parentRef 需要有效的 Markdown 文档地址", ErrInvalid)
	}
	return ObjectKey(repo, path), nil
}

// Called with s.mu held, including during dry runs. Missing links can be
// resolved by a later upload. No reference may close a cycle.
func (s *Set) documentClass(req ApplyRequest) (string, error) {
	if path, sidecar := strings.CutSuffix(req.Path, ".metadatainfo"); sidecar {
		r, ok := s.repo(req.Repo)
		if !ok {
			return "", ErrForbidden
		}
		_, body, err := s.headFile(r, path)
		if err != nil {
			return "", ErrGit
		}
		typ, _, _ := yamldoc.DocumentClass(body)
		return typ, nil
	}
	typ, parent, err := yamldoc.DocumentClass(req.Content)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	repo := req.Repo
	seen := map[string]bool{ObjectKey(repo, req.Path): true}
	depthLimit := s.maxHierarchyDepth()
	depth := 1
	for parent != "" {
		depth++
		if depth > depthLimit {
			return "", fmt.Errorf("%w: 文档 parentRef 层级超过上限 %d（可经 spec.runtime.docHierarchy.maxDepth 调整）", ErrInvalid, depthLimit)
		}
		key, err := ParentKey(repo, parent)
		if err != nil {
			return "", err
		}
		if seen[key] {
			return "", fmt.Errorf("%w: 文档上下级关系不能成环", ErrInvalid)
		}
		seen[key] = true
		parts := strings.SplitN(key, "/", 3)
		repo = parts[1]
		path := parts[2]
		var body []byte
		if repo == BuiltinRepo && s.HasBuiltin(path) {
			doc, e := s.builtinDoc(path, "")
			if e != nil {
				return "", e
			}
			body = doc.Content
		} else if r, ok := s.repo(repo); ok {
			_, body, err = s.headFile(r, path)
			if err != nil {
				return "", ErrGit
			}
		} else {
			break
		}
		_, parent, _ = yamldoc.DocumentClass(body)
	}
	return typ, nil
}
