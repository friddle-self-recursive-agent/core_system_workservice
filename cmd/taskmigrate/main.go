// Command taskmigrate prepares a separate SQLite snapshot and optional startup
// Scheme. It never modifies the source installation or its operational ledger.
package main

import (
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
	_ "modernc.org/sqlite"
)

const (
	oldInstall = "default-task"
	oldSimple  = "simple-shot"
	install    = "install-task"
	simple     = "simple-task"
	global     = "Workflow/global/"
)

func main() {
	src := flag.String("docs", "", "source SQLite docs.db snapshot")
	root := flag.String("scheme", "", "optional external startup Scheme")
	out := flag.String("out", "", "new empty output directory (omit to preview)")
	enable := flag.Bool("enable-simple-task", false, "enable the migrated built-in single task executor")
	flag.Parse()
	if err := prepare(*src, *root, *out, *enable); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func prepare(src, root, out string, enable bool) error {
	if src == "" {
		return errors.New("-docs is required")
	}
	abs, err := filepath.Abs(src)
	if err != nil {
		return err
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(abs), RawQuery: "mode=ro"}
	in, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	defer in.Close()
	parent := ""
	if out != "" {
		parent = filepath.Dir(out)
		if _, err := os.Lstat(out); !os.IsNotExist(err) {
			return errors.New("output must not exist")
		}
	}
	dir, err := os.MkdirTemp(parent, "task-migration-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	dest := filepath.Join(dir, "docs.db")
	if _, err = in.Exec("VACUUM INTO ?", dest); err != nil {
		return err
	}
	if err = os.Chmod(dest, 0600); err != nil {
		return err
	}
	if root != "" {
		data, err := os.ReadFile(root)
		if err != nil {
			return err
		}
		data, err = rewrite(schemelib.KindScheme, data, nil, enable)
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(dir, "scheme.yaml"), data, 0600); err != nil {
			return err
		}
	}
	if err = migrate(dest, enable); err != nil {
		return err
	}
	if out == "" {
		fmt.Println("preview only")
		return nil
	}
	return os.Rename(dir, out)
}

type object struct {
	kind, scope, name, body string
	rv                      int64
}

func migrate(file string, enable bool) error {
	db, err := sql.Open("sqlite", file)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT kind,scope,name,content,resource_version FROM doc
 WHERE kind IN ('Workflow','ChatMode','Scheme','RuleScheme','ConnectorOps','WorkScheme','SystemScheme') AND
 (content LIKE '%simple-shot%' OR content LIKE '%default-task%' OR (kind='Workflow' AND name IN ('simple-task','install-task')))
 ORDER BY kind,scope,name`)
	if err != nil {
		return err
	}
	var edits []object
	revs := map[string]int64{}
	for rows.Next() {
		var obj object
		if err := rows.Scan(&obj.kind, &obj.scope, &obj.name, &obj.body, &obj.rv); err != nil {
			return err
		}
		if obj.kind == schemelib.KindWorkflow && obj.scope == "global" {
			switch obj.name {
			case install, simple:
				return fmt.Errorf("target already exists: %s", obj.name)
			case oldInstall, oldSimple:
				revs[obj.name] = obj.rv
			}
		}
		edits = append(edits, obj)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	rows.Close()
	if len(revs) != 2 {
		return errors.New("expected both original global workflows")
	}
	for name := range revs {
		var n int
		if err = tx.QueryRow("SELECT count(*) FROM builtin_revision WHERE ref=? AND rev=1", global+name).Scan(&n); err != nil {
			return err
		}
		if n != 1 {
			return fmt.Errorf("source is not built in: %s", name)
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, obj := range edits {
		next := obj.name
		if obj.kind == schemelib.KindWorkflow && obj.scope == "global" {
			next = renamed(next)
		}
		// Only rewrite a binding if its source revision was current before migration.
		raw, err := rewrite(obj.kind, []byte(obj.body), revs, enable)
		if err != nil {
			return fmt.Errorf("%s/%s/%s: %w", obj.kind, obj.scope, obj.name, err)
		}
		if string(raw) == obj.body {
			if next != obj.name {
				return fmt.Errorf("missing workflow metadata for %s", obj.name)
			}
			continue
		}
		var header struct {
			Metadata struct {
				Name, Scope string
				RV          int64 `yaml:"resourceVersion"`
			}
		}
		if yaml.Unmarshal(raw, &header) != nil || header.Metadata.Name != next || header.Metadata.Scope != obj.scope || header.Metadata.RV != obj.rv+1 {
			return fmt.Errorf("conflicting metadata for %s/%s", obj.scope, obj.name)
		}
		if obj.kind == schemelib.KindWorkflow && next == obj.name {
			return fmt.Errorf("review workflow reference in %s/%s first", obj.scope, obj.name)
		}
		fmt.Printf("%s/%s/%s v%d -> %s v%d\n", obj.kind, obj.scope, obj.name, obj.rv, next, obj.rv+1)
		if _, err = tx.Exec(`UPDATE doc SET name=?,content=?,resource_version=?,updated_at=? WHERE kind=? AND scope=? AND name=? AND resource_version=?`, next, string(raw), obj.rv+1, now, obj.kind, obj.scope, obj.name, obj.rv); err != nil {
			return err
		}
		if _, err = tx.Exec(`INSERT INTO doc_history(kind,scope,name,rev,content,applied_at,field_manager) VALUES(?,?,?,?,?,?,?)`, obj.kind, obj.scope, next, obj.rv+1, string(raw), now, "cored:task-migration"); err != nil {
			return err
		}
	}
	// Retire old catalogue keys only in the output. Preserve the original baseline
	// alongside history. On first boot the new binary seeds its two new keys.
	if _, err = tx.Exec("CREATE TABLE retired_task_baselines AS SELECT * FROM builtin_revision WHERE 0"); err != nil {
		return err
	}
	for old, newName := range map[string]string{oldSimple: simple, oldInstall: install} {
		for _, pair := range [][2]string{{global + old, global + newName}, {"DesignDoc/cored-builtin/workflows/" + old + "-design.md", "DesignDoc/cored-builtin/workflows/" + newName + "-design.md"}} {
			var n int
			if err = tx.QueryRow("SELECT count(*) FROM builtin_revision WHERE ref=? OR (ref=? AND rev>1)", pair[1], pair[0]).Scan(&n); err != nil {
				return err
			}
			if n != 0 {
				return fmt.Errorf("review existing target or edited baseline: %s", pair[0])
			}
			if _, err = tx.Exec("INSERT INTO retired_task_baselines SELECT * FROM builtin_revision WHERE ref=?", pair[0]); err != nil {
				return err
			}
			if _, err = tx.Exec("DELETE FROM builtin_revision WHERE ref=?", pair[0]); err != nil {
				return err
			}
		}
	}
	// On first boot seed the current instructions when only the old factory
	// revision was stored. Never overwrite an operator's edited document.
	for _, path := range []string{"chat-modes/task.md", "concepts/workflow.md", "concepts/rulescheme.md"} {
		ref := "DesignDoc/cored-builtin/" + path
		var count int
		if err = tx.QueryRow("SELECT count(*) FROM builtin_revision WHERE ref=?", ref).Scan(&count); err != nil {
			return err
		}
		if count != 1 {
			continue
		}
		filter := " WHERE ref=? AND rev=1 AND field_manager='cored:initialize' AND (body LIKE '%default-task%' OR body LIKE '%simple-shot%')"
		if _, err = tx.Exec("INSERT INTO retired_task_baselines SELECT * FROM builtin_revision"+filter, ref); err != nil {
			return err
		}
		if _, err = tx.Exec("DELETE FROM builtin_revision"+filter, ref); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func renamed(s string) string {
	switch s {
	case oldInstall:
		return install
	case oldSimple:
		return simple
	}
	return s
}

func field(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// Rewrite structured references only. Descriptions, prompts and arbitrary strings
// mentioning the old names are historical text and must remain intact.
func rewrite(kind string, body []byte, revs map[string]int64, enable bool) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) != 1 {
		return nil, errors.New("missing document")
	}
	obj := doc.Content[0]
	meta, spec := field(obj, "metadata"), field(obj, "spec")
	if meta == nil || spec == nil || field(meta, "name") == nil {
		return nil, errors.New("missing metadata or spec")
	}
	changed := false
	set := func(n *yaml.Node, s string) {
		if n != nil && n.Value != s {
			n.Value = s
			changed = true
		}
	}
	name := field(meta, "name")
	if kind == schemelib.KindWorkflow && renamed(name.Value) != name.Value {
		if field(meta, "scope") == nil || field(meta, "scope").Value != "global" {
			return body, nil
		}
		old := name.Value
		set(name, renamed(old))
		if d := field(spec, "designRef"); d != nil && d.Value == "cored-builtin/workflows/"+old+"-design.md" {
			set(d, "cored-builtin/workflows/"+name.Value+"-design.md")
		}
		if old == oldSimple && enable {
			n := field(spec, "enabled")
			if n == nil || n.Tag != "!!bool" {
				return nil, errors.New("missing explicit enabled switch")
			}
			set(n, "true")
		}
	}
	var visit func(*yaml.Node, string) error
	visit = func(n *yaml.Node, parent string) error {
		switch n.Kind {
		case yaml.SequenceNode:
			hasInstall, hasSimple := false, false
			for _, v := range n.Content {
				if v.Kind == yaml.ScalarNode {
					switch parent {
					case "builtinSet", "builtin", "installed", "internal":
						if kind != schemelib.KindScheme {
							continue
						}
						set(v, renamed(v.Value))
						hasInstall = hasInstall || v.Value == install
						hasSimple = hasSimple || v.Value == simple
					case "workflows":
						if kind == schemelib.KindChatMode && (v.Value == global+oldInstall || v.Value == global+oldSimple) {
							set(v, global+simple)
						}
					}
				}
				if err := visit(v, parent); err != nil {
					return err
				}
			}
			if hasInstall && !hasSimple && (parent == "builtinSet" || parent == "builtin") {
				n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: simple})
				changed = true
			}
		case yaml.MappingNode:
			for i := 0; i < len(n.Content); i += 2 {
				k, v := n.Content[i], n.Content[i+1]
				if kind == schemelib.KindScheme && parent == "aliases" && k.Value == oldSimple {
					if v.Value != oldInstall {
						return errors.New("custom alias requires review")
					}
					n.Content = append(n.Content[:i], n.Content[i+2:]...)
					i -= 2
					changed = true
					continue
				}
				if kind == schemelib.KindScheme && parent == "taskMapping" && k.Value == oldInstall {
					if field(n, install) != nil {
						return errors.New("conflicting install task mapping")
					}
					set(k, install)
					if field(n, simple) == nil {
						nv := *v
						n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: simple}, &nv)
					}
				}
				switch k.Value {
				case "route", "dispatch":
					if kind == schemelib.KindScheme && v.Kind == yaml.ScalarNode {
						event := field(n, "type")
						if k.Value == "dispatch" {
							event = field(n, "on")
						}
						if event != nil && event.Value == "ChatTaskSubmitted" {
							switch v.Value {
							case "workflows/" + oldSimple, "workflows/" + oldInstall, "workflows/" + simple:
								set(v, "workflows/"+simple)
							default:
								return errors.New("custom chat route requires review")
							}
						}
					}
				case "workflow":
					if kind == schemelib.KindConnectorOps && v.Value == oldInstall {
						set(v, simple)
					} else {
						set(v, renamed(v.Value))
					}
				case "oneShotRef":
					if v.Value == global+oldSimple || v.Value == global+oldInstall {
						set(v, global+simple)
					}
				case "family":
					if v.Value == oldSimple {
						set(v, simple)
					}
				case "sourceRef":
					if parent == "legacyBindings" && (v.Value == global+oldSimple || v.Value == global+oldInstall) {
						old := strings.TrimPrefix(v.Value, global)
						rv := field(n, "sourceRevision")
						if rv == nil || rv.Value != fmt.Sprint(revs[old]) {
							return errors.New("stale source revision requires review")
						}
						set(v, global+renamed(old))
						set(rv, fmt.Sprint(revs[old]+1))
					}
				default:
					if parent == "aliases" && kind == schemelib.KindScheme {
						set(v, renamed(v.Value))
					}
				}
				if err := visit(v, k.Value); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := visit(spec, "spec"); err != nil {
		return nil, err
	}
	if !changed {
		return body, nil
	}
	if revs != nil {
		rv := field(meta, "resourceVersion")
		var old int64
		if rv == nil || rv.Decode(&old) != nil || old < 1 {
			return nil, errors.New("invalid resource version")
		}
		set(rv, fmt.Sprint(old+1))
	}
	raw, err := yaml.Marshal(&doc)
	if err != nil {
		return nil, err
	}
	if kind == schemelib.KindScheme && name.Value == "default" {
		sch, err := scheme.Load(raw)
		if err != nil {
			return nil, err
		}
		event, err := sch.LookupEventType("ChatTaskSubmitted")
		if err != nil || event.Route != "workflows/"+simple || !sch.WorkflowInstalled(simple, false) || !sch.WorkflowInstalled(install, false) {
			return nil, errors.New("review event or workflow installation")
		}
		matches := 0
		for _, r := range sch.DispatchRules() {
			if r.On == "ChatTaskSubmitted" && r.For == "any" && r.Dispatch == "workflows/"+simple {
				matches++
			}
		}
		if matches != 1 {
			return nil, errors.New("expected a single chat dispatch rule")
		}
	}
	return raw, nil
}
