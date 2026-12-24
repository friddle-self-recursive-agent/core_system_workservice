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
)

// Maps are still necessary for open schemas and read/modify/write. The key for
// a known field must come from the generated library, even on those paths.
func TestNoLiteralSpecKeys(t *testing.T) {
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
				if field, ok := n.(*ast.Field); ok && field.Tag != nil {
					tag, err := strconv.Unquote(field.Tag.Value)
					key, _, _ := strings.Cut(reflect.StructTag(tag).Get("yaml"), ",")
					if err == nil && key == "imports" {
						t.Errorf("%s: use the generated imports declaration", files.Position(field.Pos()))
					}
				}
				ix, ok := n.(*ast.IndexExpr)
				if !ok {
					return true
				}
				key, ok := ast.Unparen(ix.Index).(*ast.BasicLit)
				if !ok || key.Kind != token.STRING {
					return true
				}
				switch x := ast.Unparen(ix.X).(type) {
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
				t.Errorf("%s: replace literal spec key %s with a schemelib field or constant", files.Position(ix.Pos()), key.Value)
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
