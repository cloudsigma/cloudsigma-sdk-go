// Command inventory extracts exported Client and *Service method declarations.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
)

type method struct {
	Source    string `json:"source"`
	Signature string `json:"signature"`
}

func main() {
	if len(os.Args) != 2 {
		fail("usage: inventory ROOT")
	}
	root := os.Args[1]
	matches, err := filepath.Glob(filepath.Join(root, "cloudsigma", "*.go"))
	if err != nil {
		fail(err.Error())
	}
	fset := token.NewFileSet()
	out := map[string]method{}
	for _, path := range matches {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, path, nil, parser.AllErrors|parser.ParseComments)
		if err != nil {
			fail(fmt.Sprintf("parse %s: %v", path, err))
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || !fn.Name.IsExported() {
				continue
			}
			if len(fn.Recv.List) != 1 {
				fail(fmt.Sprintf("invalid receiver in %s", path))
			}
			recv := fn.Recv.List[0].Type
			if p, ok := recv.(*ast.StarExpr); ok {
				recv = p.X
			}
			switch generic := recv.(type) {
			case *ast.IndexExpr:
				recv = generic.X
			case *ast.IndexListExpr:
				recv = generic.X
			}
			id, ok := recv.(*ast.Ident)
			if !ok || !id.IsExported() {
				continue
			}
			typeName := id.Name
			if typeName != "Client" && !strings.HasSuffix(typeName, "Service") {
				continue
			}
			name := strings.TrimSuffix(typeName, "Service") + "." + fn.Name.Name
			var b bytes.Buffer
			if err := format.Node(&b, fset, fn.Type); err != nil {
				fail(fmt.Sprintf("format %s: %v", path, err))
			}
			pos := fset.PositionFor(fn.Pos(), false)
			if _, exists := out[name]; exists {
				fail("duplicate method " + name)
			}
			out[name] = method{Source: filepath.ToSlash(filepath.Join("cloudsigma", filepath.Base(path))) + fmt.Sprintf(":%d", pos.Line), Signature: strings.TrimPrefix(b.String(), "func")}
		}
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		fail(err.Error())
	}
}
func fail(s string) { fmt.Fprintln(os.Stderr, s); os.Exit(1) }
