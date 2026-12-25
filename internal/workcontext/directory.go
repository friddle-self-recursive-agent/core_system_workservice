package workcontext

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"strings"
	"unicode"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// Directory travels only in the private worker envelope. Never marshal its
// contents into a prompt, snapshot, environment variable or CLI argument.
type Directory struct {
	Version int    `json:"version"`
	SHA256  string `json:"sha256"`
	Files   []File `json:"files"`
}

type File struct {
	Ref      string `json:"ref"`
	Revision string `json:"revision,omitempty"`
	Selector string `json:"selector,omitempty"`
	SHA256   string `json:"sha256"`
	Content  string `json:"content"`
}

// Directory materializes the authorized selectors before view compression.
// In particular, an index is not the source, and selecting a section never
// grants access to neighboring sections via a filesystem path.
func (p *Pack) Directory() (*Directory, error) {
	if len(p.Manifest) == 0 {
		return nil, fmt.Errorf("empty context directory")
	}
	d := &Directory{Version: 1}
	h := sha256.New()
	seen := map[string]bool{}
	for _, e := range p.Manifest {
		ref := e.Ref
		src, ok := p.Sources[ref]
		kind, _, _ := strings.Cut(ref, "/")
		if !ok || src.RawHash != e.Hash || seen[ref] || !fs.ValidPath(ref) || strings.Contains(ref, "\\") ||
			strings.IndexFunc(ref, unicode.IsControl) >= 0 || strings.Count(ref, "/") < 2 ||
			(kind != "DesignDoc" && kind != schemelib.KindDoc && kind != "Rule") {
			return nil, fmt.Errorf("invalid context directory entry")
		}
		seen[ref] = true
		body, err := Select(src.Body, e.Selector)
		if err != nil || body == "" || Hash(body) != p.Selected[ref] {
			return nil, fmt.Errorf("stale context selection %s", ref)
		}
		f := File{Ref: ref, Revision: e.Revision, Selector: e.Selector, SHA256: p.Selected[ref], Content: body}
		d.Files = append(d.Files, f)
		fmt.Fprintf(h, "%s\x00%s\n", ref, f.SHA256)
	}
	d.SHA256 = fmt.Sprintf("%x", h.Sum(nil))
	return d, nil
}
