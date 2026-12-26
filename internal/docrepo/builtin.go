package docrepo

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docstatus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

const BuiltinRepo = "cored-builtin"

// MountBuiltins only permits editing paths shipped with this release.
func (s *Set) MountBuiltins(db *repository.SQLiteRepo, files map[string][]byte) error {
	if _, exists := s.repo(BuiltinRepo); exists {
		return fmt.Errorf("%s is reserved", BuiltinRepo)
	}
	for path, body := range files {
		if err := ValidateDocPath(path); err != nil {
			return err
		}
		if err := db.SeedBuiltin(ObjectKey(BuiltinRepo, path), body); err != nil {
			return err
		}
	}
	s.builtins = db
	s.bundle = files
	return nil
}

func (s *Set) HasBuiltin(path string) bool {
	return s != nil && s.bundle[path] != nil
}

func (s *Set) builtinDoc(path, prefix string) (*Doc, error) {
	if !s.HasBuiltin(path) {
		return nil, ErrNotFound
	}
	ref := ObjectKey(BuiltinRepo, path)
	v, err := s.builtins.Builtin(ref, 0)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(v.Sha, prefix) {
		history, err := s.builtins.BuiltinHistory(ref)
		if err != nil {
			return nil, err
		}
		var rev int64
		for _, row := range history {
			if strings.HasPrefix(row.Sha, prefix) {
				if rev != 0 {
					return nil, ErrNotFound
				}
				rev = row.Rev
			}
		}
		if rev == 0 {
			return nil, ErrNotFound
		}
		v, err = s.builtins.Builtin(ref, rev)
		if err != nil {
			return nil, err
		}
	}
	at, _ := time.Parse(time.RFC3339Nano, v.At)
	return &Doc{Repo: BuiltinRepo, Path: path, Sha: v.Sha, Bytes: len(v.Content), Content: []byte(v.Content), ContentStr: v.Content,
		LastCommit: &Commit{Sha: v.Sha, At: at, Subject: v.FieldManager}}, nil
}

func (s *Set) applyBuiltin(req ApplyRequest, docType string) (*Result, error) {
	if !s.HasBuiltin(req.Path) {
		return nil, ErrForbidden
	}
	if strings.TrimSpace(string(req.Content)) == "" {
		return nil, ErrInvalid
	}
	if strings.HasPrefix(req.Path, "chat-modes/") && len(req.Content) > 48<<10 {
		return nil, fmt.Errorf("%w: ChatMode 文档不能超过 48 KiB", ErrInvalid)
	}
	v, err := s.builtins.Builtin(ObjectKey(req.Repo, req.Path), 0)
	if err != nil {
		return nil, err
	}
	conflict := func(sha string) error {
		return &ConflictError{Repo: req.Repo, Path: req.Path, Expected: req.BaseSha, Current: sha}
	}
	if v.Sha != req.BaseSha {
		return nil, conflict(v.Sha)
	}
	if req.DryRun {
		return &Result{Action: "dry-run", Sha: v.Sha}, nil
	}
	if v.Content == string(req.Content) {
		s.audit(s.deps, req, v.Rev, "noop", "", req.Subject)
		return &Result{Action: "noop", Sha: v.Sha}, nil
	}
	next, err := s.builtins.AppendBuiltin(v, req.Content, req.FieldManager)
	if errors.Is(err, repository.ErrAlreadyExists) {
		return nil, conflict(next.Sha)
	}
	if err != nil {
		return nil, err
	}
	at, _ := time.Parse(time.RFC3339Nano, next.At)
	fm := docstatus.ParseFrontmatter(req.Content)
	if strings.TrimSpace(docType) == "" {
		docType = fm.DocType
	}
	res, err := s.committed(req, "update", next.Sha, &Commit{Sha: next.Sha, Subject: req.FieldManager, At: at}, next.Rev, docType, docstatus.Effective(docType, ""), fm.DocScope, fm.Environments)
	if err == nil && res != nil {
		res.PreviousSha = v.Sha
		res.PreviousContent = []byte(v.Content)
		res.NewContent = req.Content
		if w := SelfStatusWarning(req.Content); w != "" {
			res.Warnings = append(res.Warnings, w)
		}
	}
	return res, err
}
