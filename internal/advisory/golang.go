package advisory

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"slices"
	"strconv"
)

func parseGo(data []byte, forClones bool) ([]function, error) {
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, "source.go", data, parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("parse Go source: %w", err)
	}
	bindings := &types.Info{Defs: make(map[*ast.Ident]types.Object), Uses: make(map[*ast.Ident]types.Object)}
	checker := types.Config{Error: func(error) {}, DisableUnusedImportCheck: true}
	_, _ = checker.Check(file.Name.Name, files, []*ast.File{file}, bindings)
	var found []function
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		name := fn.Name.Name
		var receiver types.Object
		if fn.Recv != nil {
			field := fn.Recv.List[0]
			name = receiverType(field.Type) + "." + name
			if len(field.Names) != 0 {
				receiver = bindings.Defs[field.Names[0]]
			}
		}
		counter := &cognitive{self: bindings.Defs[fn.Name], method: fn.Name.Name, receiver: receiver,
			bindings: bindings, logical: make(map[*ast.BinaryExpr]bool)}
		ast.Walk(visiting{counter: counter}, fn.Body)
		item := function{Name: name, Start: files.PositionFor(fn.Pos(), false).Line, End: files.PositionFor(fn.End(), false).Line, Score: counter.score}
		if forClones {
			item.Parts = goParts(files.File(fn.Pos()), data, fn, bindings)
		}
		found = append(found, item)
	}
	return found, nil
}

func receiverType(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.StarExpr:
		return receiverType(e.X)
	case *ast.IndexExpr:
		return receiverType(e.X)
	case *ast.IndexListExpr:
		return receiverType(e.X)
	case *ast.ParenExpr:
		return receiverType(e.X)
	}
	return "?"
}

type cognitive struct {
	self     types.Object
	method   string
	receiver types.Object
	bindings *types.Info
	logical  map[*ast.BinaryExpr]bool
	score    int
}

type visiting struct {
	counter *cognitive
	depth   int
}

func (v visiting) Visit(node ast.Node) ast.Visitor {
	switch n := node.(type) {
	case *ast.IfStmt:
		v.countIf(n, false)
		return nil
	case *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
		v.counter.score += 1 + v.depth
		v.depth++
	case *ast.FuncLit:
		v.depth++
	case *ast.BranchStmt:
		if n.Label != nil {
			v.counter.score++
		}
	case *ast.BinaryExpr:
		v.counter.logicalRun(n, token.ILLEGAL)
	case *ast.CallExpr:
		call := n.Fun
		switch e := call.(type) {
		case *ast.IndexExpr:
			call = e.X
		case *ast.IndexListExpr:
			call = e.X
		}
		switch target := call.(type) {
		case *ast.Ident:
			if v.counter.self != nil && v.counter.bindings.Uses[target] == v.counter.self {
				v.counter.score++
			}
		case *ast.SelectorExpr:
			if x, ok := target.X.(*ast.Ident); ok && v.counter.receiver != nil && v.counter.bindings.Uses[x] == v.counter.receiver && target.Sel.Name == v.counter.method {
				v.counter.score++
			}
		}
	}
	return v
}

func (v visiting) countIf(n *ast.IfStmt, continued bool) {
	v.counter.score++
	if !continued {
		v.counter.score += v.depth
	}
	if n.Init != nil {
		ast.Walk(v, n.Init)
	}
	ast.Walk(v, n.Cond)
	nested := visiting{counter: v.counter, depth: v.depth + 1}
	ast.Walk(nested, n.Body)
	switch tail := n.Else.(type) {
	case *ast.IfStmt:
		v.countIf(tail, true)
	case *ast.BlockStmt:
		v.counter.score++
		ast.Walk(nested, tail)
	}
}

func (c *cognitive) logicalRun(expr ast.Expr, prev token.Token) token.Token {
	n, ok := ast.Unparen(expr).(*ast.BinaryExpr)
	if !ok || (n.Op != token.LAND && n.Op != token.LOR) || c.logical[n] {
		return prev
	}
	c.logical[n] = true
	if c.logicalRun(n.X, prev) != n.Op {
		c.score++
	}
	return c.logicalRun(n.Y, n.Op)
}

func goParts(file *token.File, data []byte, fn *ast.FuncDecl, bindings *types.Info) []part {
	start, end := file.Offset(fn.Body.Lbrace)+1, file.Offset(fn.Body.Rbrace)
	var cuts []int
	locals := make(map[int]string)
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Ident:
			if obj := bindings.ObjectOf(n); n.Name != "_" && renameableGoBinding(obj) && obj.Pos() >= fn.Pos() && obj.Pos() < fn.End() {
				locals[file.Offset(n.Pos())] = strconv.Itoa(file.Offset(obj.Pos()))
			}
		case *ast.BlockStmt, *ast.EmptyStmt:
		case ast.Stmt:
			cuts = append(cuts, file.Offset(n.Pos()), file.Offset(n.End()))
		}
		return true
	})
	return tokenParts(data, start, end, cuts, locals)
}

func renameableGoBinding(obj types.Object) bool {
	switch obj := obj.(type) {
	case *types.Var:
		return !obj.IsField()
	case *types.Const, *types.TypeName, *types.Label:
		return true
	default:
		return false
	}
}

func tokenParts(data []byte, start, end int, cuts []int, locals map[int]string) []part {
	slices.Sort(cuts)
	var s scanner.Scanner
	s.Init(token.NewFileSet().AddFile("", -1, end-start), data[start:end], nil, 0)
	var parts []part
	current := newPart()
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			return appendPart(parts, &current)
		}
		if tok == token.SEMICOLON {
			continue
		}
		offset := start + int(pos) - 1
		if len(cuts) != 0 && cuts[0] <= offset {
			parts = appendPart(parts, &current)
			for len(cuts) != 0 && cuts[0] <= offset {
				cuts = cuts[1:]
			}
		}
		if lit == "" {
			lit = tok.String()
		}
		current.add(lit, locals[offset])
	}
}
