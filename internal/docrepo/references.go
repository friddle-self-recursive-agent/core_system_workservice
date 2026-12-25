package docrepo

import (
	"path"
	"regexp"
	"strings"
)

// Reference is one committed document that points at another document.
type Reference struct {
	Path  string `json:"path"`
	Kind  string `json:"kind"`            // ref: DesignDoc address or console link; link: markdown link
	Field string `json:"field,omitempty"` // frontmatter key when the address stands on its own line
}

var (
	referenceLine = regexp.MustCompile(`(?m)^([A-Za-z][A-Za-z0-9_-]*):\s*(.+)$`)
	markdownLink  = regexp.MustCompile(`\]\(([^)\s]+)`)
)

// References lists committed documents in the repository that point at the
// target. Only repository addresses and markdown links count; prose mentions
// without an address do not.
func (s *Set) References(repoName, target string) ([]Reference, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.repo(repoName)
	if !ok {
		return nil, ErrNoRepo
	}
	if err := validatePath(repoName, target); err != nil {
		return nil, err
	}
	return referencesIn(r, repoName, target), nil
}

func referencesIn(r *Repo, repo, target string) []Reference {
	tree, err := r0git(r.Root, "ls-tree", "-r", "-z", "--full-tree", "HEAD")
	if err != nil {
		return nil // empty repository: nothing can reference the target
	}
	full := "DesignDoc/" + repo + "/" + target
	encoded := strings.ToLower("designdoc/" + repo + "/" + strings.ReplaceAll(target, "/", "%2F"))
	var out []Reference
	for _, rec := range strings.Split(tree, "\x00") {
		meta, p, ok := strings.Cut(rec, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) < 3 || !strings.HasSuffix(p, ".md") || p == target {
			continue
		}
		body, err := r0gitBytes(r.Root, "cat-file", "blob", fields[2])
		if err != nil {
			continue
		}
		out = append(out, docReferences(string(body), p, target, full, encoded)...)
	}
	return out
}

func docReferences(text, from, target, full, encoded string) []Reference {
	// One row per referring document: an explicit address wins over a link.
	lower := strings.ToLower(text)
	if strings.Contains(text, full) || strings.Contains(lower, encoded) {
		field := ""
		for _, m := range referenceLine.FindAllStringSubmatch(text, -1) {
			line := strings.ToLower(m[2])
			if strings.Contains(m[2], full) || strings.Contains(line, encoded) {
				field = m[1]
				break
			}
		}
		return []Reference{{Path: from, Kind: "ref", Field: field}}
	}
	dir := path.Dir(from)
	for _, m := range markdownLink.FindAllStringSubmatch(text, -1) {
		link := strings.SplitN(m[1], "#", 2)[0]
		if link == "" || strings.Contains(link, ":") || strings.HasPrefix(link, "DesignDoc/") {
			continue
		}
		link = strings.TrimPrefix(link, "/")
		resolved := path.Clean(path.Join(dir, link))
		if path.Clean(link) == target || resolved == target {
			return []Reference{{Path: from, Kind: "link"}}
		}
	}
	return nil
}
