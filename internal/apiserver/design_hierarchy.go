package apiserver

import (
	"fmt"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
)

type designLink struct {
	Repo    string `json:"repo"`
	Path    string `json:"path"`
	Title   string `json:"title"`
	DocType string `json:"docType,omitempty"`
}

func (r *designCatalogRow) link() designLink {
	return designLink{r.Repo, r.Path, r.Title, r.DocType}
}

// Assemble only visible entries before applying search filters and pagination.
// Missing parents are roots. Older repositories with a cycle remain readable.
func designHierarchy(rows []designCatalogRow) []designCatalogRow {
	byKey := make(map[string]*designCatalogRow, len(rows))
	for i := range rows {
		row := &rows[i]
		byKey[docrepo.ObjectKey(row.Repo, row.Path)] = row
	}
	visited := map[*designCatalogRow]bool{}
	for i := range rows {
		active := map[*designCatalogRow]bool{}
		for row := &rows[i]; row != nil; row = byKey[row.parentKey] {
			if active[row] {
				for p := row; p != nil && p.parentKey != ""; {
					next := byKey[p.parentKey]
					p.parentKey = ""
					p = next
				}
			}
			if visited[row] {
				break
			}
			visited[row], active[row] = true, true
		}
	}
	children := map[*designCatalogRow][]*designCatalogRow{}
	for i := range rows {
		r := &rows[i]
		parent := byKey[r.parentKey]
		children[parent] = append(children[parent], r)
		if parent != nil {
			link := parent.link()
			r.Parent = &link
			parent.Children = append(parent.Children, r.link())
		}
	}
	ordered := make([]designCatalogRow, 0, len(rows))
	var walk func(*designCatalogRow, string, int)
	walk = func(parent *designCatalogRow, key string, depth int) {
		siblings := children[parent]
		slices.SortFunc(siblings, func(a, b *designCatalogRow) int {
			if a.Repo != b.Repo {
				return strings.Compare(a.Repo, b.Repo)
			}
			return strings.Compare(a.Path, b.Path)
		})
		for _, r := range siblings {
			if parent == nil {
				key = r.Repo + "\x00" + r.Path
				r.order = key
			} else {
				r.order = key + fmt.Sprintf("\x00%016x", len(ordered))
			}
			r.Depth = depth
			r.ChildCount = len(r.Children)
			ordered = append(ordered, *r)
			walk(r, key, depth+1)
		}
	}
	walk(nil, "", 0)
	return ordered
}
