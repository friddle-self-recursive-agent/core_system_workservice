package docrepo

import (
	"errors"
	"os/exec"
	"path"
	"regexp"
	"sort"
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

// referencesIn narrows candidates with git grep and then verifies each one's
// committed text, so a repository of hundreds of documents costs a few greps
// and a read of only the matching files.
func referencesIn(r *Repo, repo, target string) []Reference {
	full := "DesignDoc/" + repo + "/" + target
	encoded := "designdoc/" + repo + "/" + strings.ReplaceAll(target, "/", "%2F")
	base := path.Base(target)
	candidates := map[string]bool{}
	for _, args := range [][]string{
		{"-F", "-e", full},
		{"-i", "-F", "-e", encoded},
		{"-F", "-e", "](" + base},
	} {
		for _, p := range gitGrepPaths(r.Root, args...) {
			candidates[p] = true
		}
	}
	delete(candidates, target)
	paths := make([]string, 0, len(candidates))
	for p := range candidates {
		if strings.HasSuffix(p, ".md") {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	lowerEncoded := strings.ToLower(encoded)
	var out []Reference
	for _, p := range paths {
		sha, err := r0git(r.Root, "rev-parse", "--verify", "-q", "HEAD:"+p)
		if err != nil {
			continue
		}
		body, err := r0gitBytes(r.Root, "cat-file", "blob", sha)
		if err != nil {
			continue
		}
		out = append(out, docReferences(string(body), p, target, full, lowerEncoded)...)
	}
	return out
}

// gitGrepPaths lists committed markdown files whose text contains a pattern.
// git grep exits 1 when nothing matches; that is an empty result, not an error.
func gitGrepPaths(root string, args ...string) []string {
	argv := append([]string{"grep", "-l", "-z", "--full-name"}, args...)
	argv = append(argv, "HEAD", "--", "*.md")
	out, err := r0gitBytes(root, argv...)
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			return nil
		}
		return nil
	}
	var paths []string
	for _, rec := range strings.Split(string(out), "\x00") {
		if p, ok := strings.CutPrefix(rec, "HEAD:"); ok && p != "" {
			paths = append(paths, p)
		}
	}
	return paths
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
