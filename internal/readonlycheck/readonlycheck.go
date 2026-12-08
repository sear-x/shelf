// Package readonlycheck is a test helper that proves, by reading the source, that a
// package never calls file-changing functions from the os package.
package readonlycheck

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// WriteCalls are os functions that create, change, move or delete files.
var WriteCalls = []string{
	"Remove", "RemoveAll", "Rename", "WriteFile", "Create", "CreateTemp", "OpenFile",
	"Mkdir", "MkdirAll", "MkdirTemp", "Chmod", "Chown", "Chtimes", "Truncate",
	"Symlink", "Link", "Lchown", "CopyFS",
}

// Forbid fails t if any non-test .go file in dir calls os.<name> for a name in banned.
func Forbid(t testing.TB, dir string, banned []string) {
	t.Helper()
	ban := map[string]bool{}
	for _, b := range banned {
		ban[b] = true
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	checked := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		checked++
		osName := ""
		for _, imp := range file.Imports {
			if imp.Path.Value == `"os"` {
				osName = "os"
				if imp.Name != nil {
					osName = imp.Name.Name
				}
			}
		}
		if osName == "" {
			continue
		}
		ast.Inspect(file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == osName && ban[sel.Sel.Name] {
				t.Errorf("%s: os.%s is not allowed in this package", fset.Position(sel.Pos()), sel.Sel.Name)
			}
			return true
		})
	}
	if checked == 0 {
		t.Fatal("no source files checked")
	}
}
