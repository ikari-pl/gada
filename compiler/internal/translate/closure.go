package translate

// Function literals (roadmap/09-language-completeness.md, closures item;
// ADR-0013 decisions 1, 2 and 7).
//
// A literal is non-escaping exactly when it is
//
//	(a) the operand of a defer:           defer func() { … }()
//	(b) called immediately:               func() { … }()
//	(c) bound once to a local that is only ever called:
//	                                      inc := func() { n++ }; inc()
//
// and the local of (c) is not referenced from an escaping literal. The
// test reads go/types uses only and never looks at a callee. Every other
// literal escapes (returned, stored, passed as an argument, the operand
// of `go`, …) and needs a closure object, which a later sub-item brings;
// it is rejected here. Because any escaping literal rejects the whole
// file, the "not referenced from an escaping literal" clause of (c)
// cannot change the outcome yet and is not computed separately.
//
// A non-escaping literal becomes an *ir.FuncLit, which the emitter
// lowers to a nested Ada subprogram reading and writing the enclosing
// variables in place (Ada up-level access is capture by reference).

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// litKind is how a function literal is used (see the file comment).
type litKind int

const (
	litEscaping litKind = iota
	litDeferred
	litImmediate
	litBound
)

// litInfo is the classification of one function literal.
type litInfo struct {
	kind   litKind
	reason string       // litEscaping: why it escapes ("is returned")
	bound  types.Object // litBound: the local the literal is bound to
	// unsupported, when set, rejects a non-escaping literal for a
	// reason of its own (not an escape).
	unsupported string
}

// fnCtx is a function being translated (a declaration or a literal):
// its body and the variables the body's top-level statements declare.
type fnCtx struct {
	body *ast.BlockStmt
	top  map[types.Object]bool
}

// newFnCtx builds the context of a function whose body is body.
func (tr *translator) newFnCtx(body *ast.BlockStmt) fnCtx {
	ctx := fnCtx{body: body, top: map[types.Object]bool{}}
	def := func(id *ast.Ident) {
		if o := tr.info.Defs[id]; o != nil {
			ctx.top[o] = true
		}
	}
	for _, st := range body.List {
		switch st := st.(type) {
		case *ast.AssignStmt:
			if st.Tok == token.DEFINE {
				for _, l := range st.Lhs {
					if id, ok := l.(*ast.Ident); ok {
						def(id)
					}
				}
			}
		case *ast.DeclStmt:
			if gd, ok := st.Decl.(*ast.GenDecl); ok {
				for _, sp := range gd.Specs {
					if vs, ok := sp.(*ast.ValueSpec); ok {
						for _, n := range vs.Names {
							def(n)
						}
					}
				}
			}
		}
	}
	return ctx
}

// escapingItem points a rejected literal at the roadmap sub-item that
// lifts the restriction.
const escapingItem = `roadmap/09-language-completeness.md, closures item, sub-item "Escaping closures as GC-allocated closure objects"`

// classifyLits classifies every function literal under root (a
// function declaration's body), nested literals included.
func (tr *translator) classifyLits(root ast.Node) {
	if tr.info == nil {
		return
	}
	if tr.lits == nil {
		tr.lits = map[*ast.FuncLit]*litInfo{}
	}
	parents := map[ast.Node]ast.Node{}
	uses := map[types.Object][]*ast.Ident{}
	var lits []*ast.FuncLit
	var stack []ast.Node
	ast.Inspect(root, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		if len(stack) > 0 {
			parents[n] = stack[len(stack)-1]
		}
		stack = append(stack, n)
		switch n := n.(type) {
		case *ast.FuncLit:
			lits = append(lits, n)
		case *ast.Ident:
			if o := tr.info.Uses[n]; o != nil {
				uses[o] = append(uses[o], n)
			}
		}
		return true
	})
	for _, fl := range lits {
		tr.lits[fl] = classifyLit(tr.info, fl, parents, uses)
	}
}

// upParen returns n's parent, skipping parentheses, and the child of
// that parent on the path to n.
func upParen(n ast.Node, parents map[ast.Node]ast.Node) (ast.Node, ast.Node) {
	p := parents[n]
	for {
		pe, ok := p.(*ast.ParenExpr)
		if !ok {
			return p, n
		}
		n, p = pe, parents[pe]
	}
}

func classifyLit(info *types.Info, fl *ast.FuncLit, parents map[ast.Node]ast.Node, uses map[types.Object][]*ast.Ident) *litInfo {
	escapes := func(reason string) *litInfo { return &litInfo{kind: litEscaping, reason: reason} }
	p, child := upParen(fl, parents)
	var bind *ast.Ident
	switch p := p.(type) {
	case *ast.CallExpr:
		if p.Fun != child {
			return escapes("is passed as an argument")
		}
		switch parents[p].(type) {
		case *ast.DeferStmt:
			return &litInfo{kind: litDeferred}
		case *ast.GoStmt:
			return escapes("is the operand of a go statement")
		}
		return &litInfo{kind: litImmediate}
	case *ast.AssignStmt:
		if p.Tok != token.DEFINE || len(p.Lhs) != 1 || len(p.Rhs) != 1 {
			return escapes("is assigned to a variable")
		}
		bind, _ = p.Lhs[0].(*ast.Ident)
	case *ast.ValueSpec:
		if len(p.Names) != 1 || len(p.Values) != 1 {
			return escapes("is assigned to a variable")
		}
		bind = p.Names[0]
	case *ast.ReturnStmt:
		return escapes("is returned")
	case *ast.SendStmt:
		return escapes("is sent on a channel")
	case *ast.CompositeLit, *ast.KeyValueExpr:
		return escapes("is stored in a composite literal")
	default:
		return escapes("is used as a value")
	}
	if bind == nil || bind.Name == "_" {
		return escapes("is assigned to the blank identifier")
	}
	obj, ok := info.Defs[bind].(*types.Var)
	if !ok {
		return escapes("is assigned to a variable")
	}
	for _, u := range uses[obj] {
		up, c := upParen(u, parents)
		if call, ok := up.(*ast.CallExpr); ok && call.Fun == c {
			if _, isGo := parents[call].(*ast.GoStmt); isGo {
				return escapes(fmt.Sprintf("is bound to `%s`, which is the operand of a go statement", bind.Name))
			}
			continue
		}
		if as, ok := up.(*ast.AssignStmt); ok {
			for _, l := range as.Lhs {
				if l == c {
					return escapes(fmt.Sprintf("is bound to `%s`, which is reassigned", bind.Name))
				}
			}
		}
		return escapes(fmt.Sprintf("is bound to `%s`, which is used as a value, not only called", bind.Name))
	}
	li := &litInfo{kind: litBound, bound: obj}
	// The nested subprogram is named after the local, so inside its
	// body that name (Ada folds case) denotes the subprogram itself. A
	// body that means some outer variable or function of the same name
	// would call itself instead. A struct field (`q.step`, a selector
	// Ada resolves in the record) and a local of the literal's own
	// (which hides the subprogram in Ada as it hides the binding in Go)
	// are not affected.
	ast.Inspect(fl.Body, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if !ok || li.unsupported != "" || !strings.EqualFold(id.Name, bind.Name) {
			return true
		}
		used := info.Uses[id]
		if used == nil {
			return true
		}
		if v, isVar := used.(*types.Var); isVar && v.IsField() {
			return true
		}
		if used.Pos() >= fl.Pos() && used.Pos() < fl.End() {
			return true
		}
		li.unsupported = fmt.Sprintf("its body refers to an outer `%s`, which the nested subprogram named `%s` would hide; rename the local", id.Name, bind.Name)
		return true
	})
	return li
}

// describeLit names a literal in a diagnostic by its signature.
func describeLit(fl *ast.FuncLit) string {
	if fl.Type == nil || fl.Type.Params == nil {
		// A hand-built AST may leave the signature out.
		return "`func`"
	}
	return "`" + types.ExprString(fl.Type) + "`"
}

// transFuncLit lowers a non-escaping function literal, or rejects an
// escaping one.
func (tr *translator) transFuncLit(fl *ast.FuncLit) (*ir.FuncLit, error) {
	li := tr.lits[fl]
	switch {
	case tr.info == nil:
		return nil, fmt.Errorf("translate: function literal %s: telling a non-escaping literal from an escaping one needs type information (%s)", describeLit(fl), escapingItem)
	case li == nil:
		return nil, fmt.Errorf("translate: function literal %s outside a function body escapes: it initialises a package-level variable; escaping closures are not supported yet (%s)", describeLit(fl), escapingItem)
	case li.kind == litEscaping:
		return nil, fmt.Errorf("translate: function literal %s escapes: it %s; only literals that are deferred, called immediately, or bound once to a local that is only called are supported yet (%s)", describeLit(fl), li.reason, escapingItem)
	case li.unsupported != "":
		return nil, fmt.Errorf("translate: function literal %s: %s", describeLit(fl), li.unsupported)
	}
	out := &ir.FuncLit{}
	if li.kind == litBound {
		out.Name = li.bound.Name()
	} else {
		tr.litSeq++
		out.Name = ir.FuncLitName(tr.litSeq)
	}
	params, err := tr.transFieldList(fl.Type.Params)
	if err != nil {
		return nil, err
	}
	results, err := tr.transFieldList(fl.Type.Results)
	if err != nil {
		return nil, err
	}
	out.Params, out.Results = params, results
	tr.fnStack = append(tr.fnStack, tr.newFnCtx(fl.Body))
	body, err := tr.transStmtList(fl.Body.List)
	tr.fnStack = tr.fnStack[:len(tr.fnStack)-1]
	if err != nil {
		return nil, err
	}
	out.Body = body
	if li.kind == litBound {
		if tr.boundLits == nil {
			tr.boundLits = map[types.Object]*ir.FuncLit{}
		}
		tr.boundLits[li.bound] = out
	}
	return out, nil
}

// boundLitCallee returns the literal a call's callee is bound to, when
// fun is a local bound once to a non-escaping function literal.
func (tr *translator) boundLitCallee(fun ast.Expr) *ir.FuncLit {
	if tr.info == nil {
		return nil
	}
	for {
		pe, ok := fun.(*ast.ParenExpr)
		if !ok {
			break
		}
		fun = pe.X
	}
	id, ok := fun.(*ast.Ident)
	if !ok {
		return nil
	}
	return tr.boundLits[tr.info.Uses[id]]
}

// deferLocals returns the variables of the enclosing function's body
// that the deferred call c reaches when it runs at function exit: the
// captures of a deferred literal, or the local a deferred callee is
// bound to. The emitter hoists a deferred call to the function's
// declarative region, so each must be declared there; one declared in
// a nested block is rejected here.
func (tr *translator) deferLocals(c *ast.CallExpr) ([]string, error) {
	if tr.info == nil || len(tr.fnStack) == 0 {
		return nil, nil
	}
	ctx := tr.fnStack[len(tr.fnStack)-1]
	fun := c.Fun
	for {
		pe, ok := fun.(*ast.ParenExpr)
		if !ok {
			break
		}
		fun = pe.X
	}
	var idents []*ast.Ident
	var inner ast.Node // the deferred literal: its own variables are not captures
	switch f := fun.(type) {
	case *ast.FuncLit:
		inner = f
		ast.Inspect(f.Body, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				idents = append(idents, id)
			}
			return true
		})
	case *ast.Ident:
		idents = []*ast.Ident{f}
	default:
		return nil, nil
	}
	var out []string
	seen := map[types.Object]bool{}
	for _, id := range idents {
		v, ok := tr.info.Uses[id].(*types.Var)
		if !ok || v.IsField() || seen[v] {
			continue
		}
		pos := v.Pos()
		if pos < ctx.body.Lbrace || pos > ctx.body.Rbrace {
			continue // a parameter, a result, or a variable of an outer function
		}
		if inner != nil && pos >= inner.Pos() && pos < inner.End() {
			continue
		}
		seen[v] = true
		if !ctx.top[v] {
			return nil, fmt.Errorf("translate: a deferred call reads `%s`, which is declared in a nested block; a deferred call can reach only variables declared at the top level of the function body yet (docs/imperfections.md)", v.Name())
		}
		out = append(out, v.Name())
	}
	return out, nil
}
