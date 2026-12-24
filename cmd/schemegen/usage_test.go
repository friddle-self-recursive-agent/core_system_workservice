package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// Maps are still necessary for open schemas and read/modify/write. The key for
// a known field must come from the generated library, even on those paths.
func TestNoLiteralSpecKeys(t *testing.T) {
	kinds := map[string]bool{}
	for _, list := range [][]string{schemelib.BuiltinKinds(), schemelib.SessionKinds(), schemelib.GuideKinds(), schemelib.LifecycleKinds(), schemelib.StrictKinds()} {
		for _, kind := range list {
			kinds[kind] = true
		}
	}
	files := token.NewFileSet()
	for _, dir := range []string{"cmd", "internal", "connectors"} {
		err := filepath.WalkDir(filepath.Join("../..", dir), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() && (entry.Name() == "testdata" || entry.Name() == ".git" || entry.Name() == "vendor") {
				return filepath.SkipDir
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(n ast.Node) bool {
				if !strings.Contains(filepath.ToSlash(path), "/cmd/schemegen/") {
					checkContractLiterals(t, files, path, kinds, n)
				}
				if field, ok := n.(*ast.Field); ok && field.Tag != nil {
					tag, err := strconv.Unquote(field.Tag.Value)
					key, _, _ := strings.Cut(reflect.StructTag(tag).Get("yaml"), ",")
					if err == nil && key == "imports" {
						t.Errorf("%s: use the generated imports declaration", files.Position(field.Pos()))
					}
				}
				obj, index := keyAccess(n)
				if obj == nil {
					return true
				}
				key, ok := ast.Unparen(index).(*ast.BasicLit)
				if !ok || key.Kind != token.STRING {
					return true
				}
				switch x := ast.Unparen(obj).(type) {
				case *ast.Ident:
					if x.Name != "spec" {
						return true
					}
				case *ast.SelectorExpr:
					if x.Sel.Name != "Spec" {
						return true
					}
				default:
					return true
				}
				t.Errorf("%s: replace literal spec key %s with a schemelib field or constant", files.Position(n.Pos()), key.Value)
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// Include the YAML mapping helpers and delete, which bypass map indexing.
func keyAccess(n ast.Node) (ast.Expr, ast.Expr) {
	switch x := n.(type) {
	case *ast.IndexExpr:
		return x.X, x.Index
	case *ast.CallExpr:
		f, ok := x.Fun.(*ast.Ident)
		if !ok || len(x.Args) < 2 {
			return nil, nil
		}
		switch f.Name {
		case "delete", "mapGet", "mapValue", "scalarOf", "tunableEnsureMapping", "tunableMappingChild", "setAuthoringField", "updateDirectoryString":
			return x.Args[0], x.Args[1]
		}
	}
	return nil, nil
}

// Check discriminators by domain. External APIs may use the same keys and
// arbitrary values. Avoid treating a string in a prompt or a wire tag as code.
func checkContractLiterals(t *testing.T, files *token.FileSet, path string, kinds map[string]bool, n ast.Node) {
	literal := func(e ast.Expr) string {
		l, ok := ast.Unparen(e).(*ast.BasicLit)
		if !ok || l.Kind != token.STRING {
			return ""
		}
		s, _ := strconv.Unquote(l.Value)
		return s
	}
	field := func(e ast.Expr) string {
		switch v := ast.Unparen(e).(type) {
		case *ast.Ident:
			return v.Name
		case *ast.SelectorExpr:
			return v.Sel.Name
		case *ast.IndexExpr:
			return literal(v.Index)
		}
		return ""
	}
	check := func(key string, e ast.Expr) {
		value := literal(e)
		if value == "" {
			return
		}
		bad := false
		switch key {
		case "kind", "Kind":
			bad = kinds[value]
		case "Unit", "unit":
			bad = schemelib.NodeUnit(value).Valid()
		case "Type", "type":
			bad = schemelib.EventType(value).Valid() || schemelib.ChatEventType(value).Valid()
		case "Dispatch", "dispatch":
			bad = schemelib.NodeDispatch(value).Valid()
		case "ApprovalMode", "approvalMode":
			bad = schemelib.ApprovalMode(value).Valid()
		}
		if bad {
			t.Errorf("%s: use a generated %s constant for %q", files.Position(e.Pos()), key, value)
		}
	}
	switch x := n.(type) {
	case *ast.BinaryExpr:
		if x.Op == token.EQL || x.Op == token.NEQ {
			check(field(x.X), x.Y)
			check(field(x.Y), x.X)
		}
	case *ast.SwitchStmt:
		if x.Tag != nil {
			for _, b := range x.Body.List {
				for _, v := range b.(*ast.CaseClause).List {
					check(field(x.Tag), v)
				}
			}
		}
	case *ast.KeyValueExpr:
		key := field(x.Key)
		if key == "" {
			key = literal(x.Key)
		}
		check(key, x.Value)
	case *ast.AssignStmt:
		if len(x.Lhs) == len(x.Rhs) {
			for i, k := range x.Lhs {
				check(field(k), x.Rhs[i])
			}
		}
	case *ast.CallExpr:
		if len(x.Args) == 0 {
			return
		}
		switch field(x.Fun) {
		case "Get", "List", "Apply", "Delete", "ListMeta":
			if len(x.Args) > 1 {
				check("Kind", x.Args[1])
			}
		case "Lookup", "SetSpecSemantics", "Body", "IsBuiltin":
			check("Kind", x.Args[0])
		}
	}
	obj, index := keyAccess(n)
	if obj == nil {
		return
	}
	key := literal(index)
	if key == "" {
		return
	}
	if key == "type" || key == "spec" {
		if _, ok := n.(*ast.IndexExpr); ok {
			t.Errorf("%s: use a generated key for %q", files.Position(index.Pos()), key)
		}
	}
	// Raw map edits on these paths must keep arbitrary user extensions.
	// Known keys still belong to the declaration, including nested maps.
	switch filepath.Base(path) {
	case "bootstrap.go", "node_ref.go", "workflow_authoring.go", "h5_lint.go", "trust.go":
		switch key {
		case "type", "unit", "agentRef", "agentWorkRef", "phases", "enabled", "nodeRef", "nodeRevision", "rollback", "refDocs", "trustGate", "onReject", "verifierRef", "skipFor":
			t.Errorf("%s: use a generated key for %q", files.Position(index.Pos()), key)
		}
	}
}
