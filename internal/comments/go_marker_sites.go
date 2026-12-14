package comments

import (
	"go/ast"
	"go/token"
	"sort"
	"strings"
)

func possibleKubeMarkers(spans []sourceComment) bool {
	for _, span := range spans {
		if span.block {
			continue
		}
		for _, line := range span.lines {
			if line.full && strings.HasPrefix(line.body, "+") && strings.HasPrefix(line.raw, "//") && !strings.HasPrefix(line.body, "+build ") {
				return true
			}
		}
	}
	return false
}

func goKubeMarkerGroups(file *ast.File, mark func(*ast.CommentGroup, goCommentKind)) {
	decl := 0
	for _, group := range file.Comments {
		for decl < len(file.Decls) && file.Decls[decl].End() <= group.Pos() {
			decl++
		}
		if decl == len(file.Decls) || group.End() <= file.Decls[decl].Pos() {
			mark(group, goKubeSite)
		}
	}
	before := func(lower, pos token.Pos, doc *ast.CommentGroup, kind goCommentKind) {
		n := sort.Search(len(file.Comments), func(i int) bool { return file.Comments[i].End() > pos })
		if n == 0 || file.Comments[n-1].Pos() < lower {
			return
		}
		mark(file.Comments[n-1], kind)
		if n > 1 && file.Comments[n-1] == doc && file.Comments[n-2].Pos() >= lower {
			mark(file.Comments[n-2], kind)
		}
	}
	for _, decl := range file.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		if gd.Tok == token.CONST {
			lower := gd.Pos()
			for _, spec := range gd.Specs {
				if value, ok := spec.(*ast.ValueSpec); ok {
					before(lower, value.Pos(), value.Doc, goKubeEnumSite)
					lower = value.End()
				}
			}
			continue
		}
		if gd.Tok != token.TYPE {
			continue
		}
		lower := gd.Pos()
		for _, spec := range gd.Specs {
			typ, ok := spec.(*ast.TypeSpec)
			if !ok {
				continue
			}
			before(lower, typ.Pos(), typ.Doc, goKubeSite)
			lower = typ.End()
			ast.Inspect(typ.Type, func(node ast.Node) bool {
				var fields *ast.FieldList
				kind := goKubeSite
				switch node := node.(type) {
				case *ast.FuncLit:
					return false
				case *ast.StructType:
					fields = node.Fields
					kind |= goKubeDeprecatedSite
				case *ast.InterfaceType:
					fields = node.Methods
				}
				if fields != nil {
					lower := fields.Opening
					for _, field := range fields.List {
						before(lower, field.Pos(), field.Doc, kind)
						lower = field.End()
					}
					if kind&goKubeDeprecatedSite != 0 {
						before(lower, fields.Closing, nil, goKubeDeprecatedSite)
					}
				}
				return true
			})
		}
	}
}
