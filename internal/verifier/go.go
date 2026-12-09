package verifier

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
)

func scanGo(path string, data []byte) ([]Location, map[int]bool, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, data, parser.ParseComments)
	if err != nil {
		return nil, nil, fmt.Errorf("parse Go test: %w", err)
	}
	var pkg string
	for _, imp := range file.Imports {
		if imp.Path.Value != strconv.Quote("testing") {
			continue
		}
		pkg = "testing"
		if imp.Name != nil {
			pkg = imp.Name.Name
		}
		break
	}
	allowed := make(map[int]bool)
	for _, group := range file.Comments {
		for _, comment := range group.List {
			markAllowed(allowed, fset.PositionFor(comment.Pos(), false).Line, comment.Text)
		}
	}
	if pkg == "" || pkg == "_" {
		return nil, allowed, nil
	}
	var out []Location
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || (sel.Sel.Name != "Skip" && sel.Sel.Name != "Skipf" && sel.Sel.Name != "SkipNow") {
			return true
		}
		receiver, ok := sel.X.(*ast.Ident)
		if !ok || receiver.Obj == nil {
			return true
		}
		var typ ast.Expr
		switch decl := receiver.Obj.Decl.(type) {
		case *ast.Field:
			typ = decl.Type
		case *ast.ValueSpec:
			typ = decl.Type
		}
		if testingType(typ, pkg) {
			line := fset.PositionFor(sel.Sel.Pos(), false).Line
			out = append(out, Location{path, line, receiver.Name + "." + sel.Sel.Name, allowed[line]})
		}
		return true
	})
	return out, allowed, nil
}

func testingType(typ ast.Expr, pkg string) bool {
	ptr, pointer := typ.(*ast.StarExpr)
	if pointer {
		typ = ptr.X
	}
	var name string
	switch exp := typ.(type) {
	case *ast.SelectorExpr:
		qual, ok := exp.X.(*ast.Ident)
		if !ok || qual.Name != pkg {
			return false
		}
		name = exp.Sel.Name
	case *ast.Ident:
		if pkg != "." {
			return false
		}
		name = exp.Name
	}
	if pointer {
		return name == "T" || name == "B" || name == "F"
	}
	return name == "TB"
}
