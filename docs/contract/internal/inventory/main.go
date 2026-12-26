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
	dir := filepath.Join(root, "cloudsigma")
	entries, err := os.ReadDir(dir)
	if err != nil {
		fail(fmt.Sprintf("read source directory %s: %v", dir, err))
	}
	fset := token.NewFileSet()
	out := map[string]method{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			fail(fmt.Sprintf("stat source %s: %v", entry.Name(), err))
		}
		if !info.Mode().IsRegular() {
			continue
		}
		path := filepath.Join(dir, entry.Name())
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
			for {
				recv = ast.Unparen(recv)
				switch wrapped := recv.(type) {
				case *ast.StarExpr:
					recv = wrapped.X
				case *ast.IndexExpr:
					recv = wrapped.X
				case *ast.IndexListExpr:
					recv = wrapped.X
				default:
					goto unwrapped
				}
			}
		unwrapped:
			recv = ast.Unparen(recv)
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
