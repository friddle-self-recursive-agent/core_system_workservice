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

// VersionAt follows the first-parent history of the registered path, including
// deletions. The time is the committer's clock on this branch, never the author
// date or the time a new index happened to be built.
func (s *Set) VersionAt(ctx context.Context, repo, path string, cut time.Time) (*Doc, time.Time, error) {
	var zero time.Time
	if cut.IsZero() || repo == BuiltinRepo {
		return nil, zero, ErrInvalid
	}
	r, ok := s.repo(repo)
	if !ok {
		return nil, zero, ErrNoRepo
	}
	if err := validatePath(repo, path); err != nil {
		return nil, zero, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := headBlob(r.Root, path); err != nil {
		return nil, zero, ErrNotFound
	}
	line, err := r0gitCtx(ctx, r.Root, "--literal-pathspecs", "log", "--first-parent", "-1", "--format=%H%x00%cI", "--until="+cut.UTC().Format(time.RFC3339), "HEAD", "--", path)
	if err != nil {
		return nil, zero, ErrGit
	}
	if line == "" {
		shallow, err := r0gitCtx(ctx, r.Root, "rev-parse", "--is-shallow-repository")
		if err != nil || shallow != "false" {
			return nil, zero, ErrGit
		}
		return nil, zero, nil
	}
	commit, raw, ok := strings.Cut(line, "\x00")
	at, err := time.Parse(time.RFC3339, raw)
	if !ok || err != nil || at.After(cut) {
		return nil, zero, ErrGit
	}
	entry, err := r0gitCtx(ctx, r.Root, "--literal-pathspecs", "ls-tree", "-l", commit, "--", path)
	if err != nil {
		return nil, zero, ErrGit
	}
	if entry == "" {
		return nil, zero, nil
	}
	fields := strings.Fields(entry)
	if len(fields) < 5 || fields[1] != "blob" || !strings.HasPrefix(fields[0], "100") {
		return nil, zero, ErrGit
	}
	size, err := strconv.Atoi(fields[3])
	if err != nil || size < 1 || size > 4<<20 {
		return nil, zero, ErrInvalid
	}
	blob := fields[2]
	content, err := r0gitBytes(r.Root, "cat-file", "blob", blob)
	if err != nil || len(content) != size {
		return nil, zero, ErrGit
	}
	return &Doc{Repo: repo, Path: path, Sha: blob, Content: content, ContentStr: string(content), Bytes: size, LastCommit: &Commit{Sha: commit, At: at}}, at, nil
}

// DesignVersionAt exposes just the data required for a temporal projection.
func (s *Set) DesignVersionAt(ctx context.Context, repo, path string, cut time.Time) ([]byte, string, time.Time, error) {
	doc, at, err := s.VersionAt(ctx, repo, path, cut)
	if err != nil || doc == nil {
		return nil, "", time.Time{}, err
	}
	return doc.Content, doc.Sha, at, nil
}
