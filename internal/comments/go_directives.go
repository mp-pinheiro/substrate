package comments

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
)

type goCommentKind uint8

const (
	goDocComment goCommentKind = iota + 1
	goCgoPreamble
)

func goCommentKinds(source string, lineCount int) []goCommentKind {
	dep := strings.Contains(source, "Deprecated:")
	cgo := strings.Contains(source, `"C"`)
	if !dep && !cgo {
		return nil
	}
	mode := parser.ParseComments | parser.SkipObjectResolution
	if !dep {
		mode |= parser.ImportsOnly
	}
	positions := token.NewFileSet()
	file, _ := parser.ParseFile(positions, "", source, mode)
	if file == nil {
		return nil
	}
	var kinds []goCommentKind
	mark := func(doc *ast.CommentGroup, kind goCommentKind) {
		if doc == nil {
			return
		}
		if kinds == nil {
			kinds = make([]goCommentKind, lineCount)
		}
		first := positions.PositionFor(doc.Pos(), false).Line
		last := positions.PositionFor(doc.End(), false).Line
		for n := first; n <= last; n++ {
			kinds[n-1] = kind
		}
	}
	if dep {
		ast.Inspect(file, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.File:
				mark(node.Doc, goDocComment)
			case *ast.FuncDecl:
				mark(node.Doc, goDocComment)
				return false
			case *ast.GenDecl:
				if node.Tok != token.IMPORT {
					mark(node.Doc, goDocComment)
				}
			case *ast.TypeSpec:
				mark(node.Doc, goDocComment)
			case *ast.ValueSpec:
				mark(node.Doc, goDocComment)
			case *ast.Field:
				mark(node.Doc, goDocComment)
			}
			return true
		})
	}
	if cgo {
		for _, node := range file.Decls {
			decl, ok := node.(*ast.GenDecl)
			if !ok || decl.Tok != token.IMPORT {
				continue
			}
			for _, spec := range decl.Specs {
				imp := spec.(*ast.ImportSpec)
				if imp.Name != nil || imp.Path == nil || imp.Path.Value != `"C"` {
					continue
				}
				doc := imp.Doc
				if doc == nil && len(decl.Specs) == 1 {
					doc = decl.Doc
				}
				mark(doc, goCgoPreamble)
			}
		}
	}
	return kinds
}

func (d directiveScan) goKind(line int) goCommentKind {
	if d.goKinds == nil {
		return 0
	}
	return d.goKinds[line-1]
}
