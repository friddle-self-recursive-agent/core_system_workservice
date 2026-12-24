package apiserver

import (
	"net/url"
	"sort"
	"strings"
)

type snapshotSelection struct {
	visibility *consoleVisibility
	fields     map[string]bool
	kinds      map[string]bool
	key        string
}

func selectionFromQuery(query url.Values) snapshotSelection {
	if len(query.Get("fields")) > 1024 || len(query.Get("objectKinds")) > 1024 {
		return snapshotSelection{fields: map[string]bool{}, key: "-"}
	}
	fields := selectionSet(query.Get("fields"))
	kinds := selectionSet(query.Get("objectKinds"))
	return snapshotSelection{fields: fields, kinds: kinds, key: selectionKey(fields) + ";" + selectionKey(kinds)}
}

func selectionSet(raw string) map[string]bool {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	out := map[string]bool{}
	for _, value := range strings.Split(raw, ",") {
		if key := strings.TrimSpace(value); key != "" && strings.IndexFunc(key, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
		}) < 0 {
			out[key] = true
		}
	}
	return out
}

func selectionKey(values map[string]bool) string {
	if values == nil {
		return "*"
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return "+" + strings.Join(keys, ",")
}

func (s snapshotSelection) project(full map[string]any) map[string]any {
	if s.fields == nil && s.kinds == nil && s.visibility == nil {
		return full
	}
	out := make(map[string]any, len(s.fields)+1)
	for key, value := range full {
		if !s.fields[key] && s.fields != nil && key != snapshotKeyGeneratedAt {
			continue
		}
		if s.visibility != nil {
			switch key {
			case "dispatches", "wakes", "sessions", "drafts", "deliveries":
				continue
			case "inbox", "events", "runs", "tasks", "proposals":
				if !s.visibility.scopes["core"] && !s.visibility.read("global") {
					continue
				}
			}
		}
		if key == "objects" && (s.kinds != nil || s.visibility != nil) {
			objects, ok := value.(map[string][]map[string]any)
			if ok && objects != nil {
				filtered := make(map[string][]map[string]any, len(s.kinds))
				for kind, rows := range objects {
					if s.kinds != nil && !s.kinds[kind] {
						continue
					}
					if s.visibility == nil {
						filtered[kind] = rows
						continue
					}
					for _, row := range rows {
						name, _ := row["name"].(string)
						scope, _ := row["scope"].(string)
						if s.visibility.visible(kind, scope, name) {
							filtered[kind] = append(filtered[kind], row)
						}
					}
				}
				value = filtered
			}
		}
		out[key] = value
	}
	return out
}
