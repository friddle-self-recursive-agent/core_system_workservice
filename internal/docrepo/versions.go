package docrepo

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// DocumentVersion keeps the blob ID used by ReadVersion separate from the
// commit ID. Reverting a change can produce the same blob in several commits.
type DocumentVersion struct {
	previousSha string
	Commit      string    `json:"commit"`
	Sha         string    `json:"sha"`
	At          time.Time `json:"at"`
	Subject     string    `json:"subject"`
}

// Versions returns metadata only, newest first, for this exact path. A single
// Git invocation gets the new blob ID as well as the commit for each revision.
func (s *Set) Versions(ctx context.Context, repo, path string, offset, limit int) ([]DocumentVersion, error) {
	r, ok := s.repo(repo)
	if !ok {
		return nil, ErrNoRepo
	}
	if err := validatePath(repo, path); err != nil {
		return nil, err
	}
	if offset < 0 || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	log, err := r0gitCtx(ctx, r.Root, "--literal-pathspecs", "log", "--no-color", "--no-renames",
		"--raw", "--no-abbrev", "--diff-filter=AMT", "--format=%H%x00%cI%x00%s",
		"--skip="+strconv.Itoa(offset), "--max-count="+strconv.Itoa(limit), "HEAD", "--", path)
	if err != nil {
		return nil, fmt.Errorf("%w: 读取设计文档历史失败 %s/%s", ErrGit, repo, path)
	}
	rows := make([]DocumentVersion, 0, limit)
	var row DocumentVersion
	for _, line := range strings.Split(log, "\n") {
		if line == "" {
			continue
		}
		if fields := strings.SplitN(line, "\x00", 3); len(fields) == 3 {
			at, err := time.Parse(time.RFC3339, fields[1])
			if err != nil {
				return nil, ErrGit
			}
			row = DocumentVersion{Commit: fields[0], At: at, Subject: fields[2]}
			continue
		}
		// --raw: :old-mode new-mode old-blob new-blob status TAB path
		fields := strings.Fields(line)
		if len(fields) < 5 || !strings.HasPrefix(line, ":") || row.Commit == "" {
			return nil, ErrGit
		}
		row.previousSha = fields[2]
		row.Sha = fields[3]
		rows = append(rows, row)
		row = DocumentVersion{}
	}
	return rows, nil
}

// Previous finds the predecessor of this exact document snapshot. A nil
// predecessor means creation, including recreation after a deletion.
func (s *Set) Previous(ctx context.Context, doc *Doc) (*Doc, error) {
	if doc.Repo == BuiltinRepo && s.builtins != nil {
		if !s.HasBuiltin(doc.Path) {
			return nil, ErrNotFound
		}
		ref := ObjectKey(doc.Repo, doc.Path)
		current, err := s.builtins.Builtin(ref, 0)
		if err != nil {
			return nil, err
		}
		if current.Sha != doc.Sha {
			return nil, ErrNotFound
		}
		if current.Rev == 1 {
			return nil, nil
		}
		old, err := s.builtins.Builtin(ref, current.Rev-1)
		if err != nil {
			return nil, err
		}
		return &Doc{Repo: doc.Repo, Path: doc.Path, Sha: old.Sha, ContentStr: old.Content}, nil
	}
	rows, err := s.Versions(ctx, doc.Repo, doc.Path, 0, 1)
	if err != nil {
		return nil, err
	}
	if len(rows) != 1 || rows[0].Sha != doc.Sha || (doc.LastCommit != nil && rows[0].Commit != doc.LastCommit.Sha) {
		return nil, ErrNotFound
	}
	prev := rows[0].previousSha
	if strings.Trim(prev, "0") == "" {
		return nil, nil
	}
	return s.ReadVersion(doc.Repo, doc.Path, prev)
}
