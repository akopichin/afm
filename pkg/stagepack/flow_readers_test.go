package stagepack

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const flowImport = "github.com/akopichin/afm/contracts/flow"

// Every place afm reads a flow file goes through this package: flow.ParseFile and flow.Parse skip an unknown use key, so
// a caller that parses a flow itself would run the stage without its pack.
func TestFlowFilesAreParsedOnlyHere(t *testing.T) {
	for _, root := range []string{"../../cmd", "../../pkg", "../../internal", "../../tools"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			switch {
			case d.IsDir() && (d.Name() == "node_modules" || d.Name() == "testdata" || path == "../../pkg/stagepack"):
				return filepath.SkipDir
			case d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go"):
				return nil
			}
			for _, call := range parseFileCalls(t, path) {
				t.Errorf("%s calls the flow parser: read a flow file with the afm loader that expands stage packs, or with stagepack.ParseWithoutPacks, which refuses them", call)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// parseFileCalls lists the positions in the Go file that use flow.ParseFile or flow.Parse, under whatever name the file
// imports the flow package.
func parseFileCalls(t *testing.T, file string) []string {
	t.Helper()
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, file, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", file, err)
	}
	name := ""
	for _, imp := range parsed.Imports {
		if p, _ := strconv.Unquote(imp.Path.Value); p == flowImport {
			name = path.Base(flowImport)
			if imp.Name != nil {
				name = imp.Name.Name
			}
		}
	}
	if name == "" {
		return nil
	}
	var calls []string
	ast.Inspect(parsed, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok && (sel.Sel.Name == "ParseFile" || sel.Sel.Name == "Parse") {
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == name {
				calls = append(calls, fset.Position(sel.Pos()).String())
			}
		}
		return true
	})
	return calls
}
