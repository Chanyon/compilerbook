// Package parser implements a recursive-descent parser for Cub.
package parser

import (
	"fmt"

	"cub/ast"
	"cub/lexer"
	"cub/token"
)

type parser struct {
	lx  *lexer.Lexer
	cur token.Token
}

// Parse parses a complete Cub source file.
func Parse(src string) (*ast.Program, error) {
	p := &parser{lx: lexer.New(src)}
	if err := p.advance(); err != nil {
		return nil, err
	}
	prog := &ast.Program{
		FuncByName:   map[string]*ast.FuncDecl{},
		GlobalByName: map[string]*ast.VarDecl{},
	}

	if p.cur.Kind == token.Module {
		if _, err := p.expect(token.Module); err != nil {
			return nil, err
		}
		name, err := p.expect(token.Ident)
		if err != nil {
			return nil, err
		}
		prog.ModuleName = name.Text
		if _, err := p.expect(token.Semi); err != nil {
			return nil, err
		}
	}
	for p.cur.Kind == token.Import {
		if prog.ModuleName == "" {
			return nil, p.errf("import requires a module declaration")
		}
		if _, err := p.expect(token.Import); err != nil {
			return nil, err
		}
		name, err := p.expect(token.Ident)
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(token.Semi); err != nil {
			return nil, err
		}
		prog.Imports = append(prog.Imports, name.Text)
	}

	for p.cur.Kind != token.EOF {
		pub := false
		if p.cur.Kind == token.Pub {
			pub = true
			if err := p.advance(); err != nil {
				return nil, err
			}
		}
		switch p.cur.Kind {
		case token.Func:
			f, err := p.parseFunc(pub)
			if err != nil {
				return nil, err
			}
			prog.Funcs = append(prog.Funcs, f)
		case token.Var:
			v, err := p.parseVar(true, pub)
			if err != nil {
				return nil, err
			}
			prog.Globals = append(prog.Globals, v)
		case token.Module, token.Import:
			return nil, p.errf("module/import must appear before declarations")
		default:
			return nil, p.errf("expected 'pub', 'func' or 'var', got %s", p.cur.Kind)
		}
	}
	return prog, nil
}

func (p *parser) advance() error {
	t, err := p.lx.Next()
	if err != nil {
		return err
	}
	p.cur = t
	return nil
}

func (p *parser) errf(format string, args ...interface{}) error {
	return fmt.Errorf("%d:%d: %s", p.cur.Line, p.cur.Col, fmt.Sprintf(format, args...))
}

func (p *parser) expect(k token.Kind) (token.Token, error) {
	if p.cur.Kind != k {
		return token.Token{}, p.errf("expected %s, got %s", k, p.cur.Kind)
	}
	t := p.cur
	if err := p.advance(); err != nil {
		return token.Token{}, err
	}
	return t, nil
}

func (p *parser) parseType() (ast.Type, error) {
	t, err := p.expect(token.Ident)
	if err != nil {
		return ast.Invalid, err
	}
	switch t.Text {
	case "int":
		return ast.Int, nil
	case "bool":
		return ast.Bool, nil
	case "ptr":
		return ast.Ptr, nil
	case "str":
		return ast.Str, nil
	case "void":
		return ast.Void, nil
	default:
		return ast.Invalid, fmt.Errorf("%d:%d: unknown type %q", t.Line, t.Col, t.Text)
	}
}

func (p *parser) parseFunc(pub bool) (*ast.FuncDecl, error) {
	start := ast.Pos{Line: p.cur.Line, Col: p.cur.Col}
	if _, err := p.expect(token.Func); err != nil {
		return nil, err
	}
	name, err := p.expect(token.Ident)
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(token.LParen); err != nil {
		return nil, err
	}
	var params []*ast.Param
	if p.cur.Kind != token.RParen {
		for {
			pn, err := p.expect(token.Ident)
			if err != nil {
				return nil, err
			}
			if _, err := p.expect(token.Colon); err != nil {
				return nil, err
			}
			pt, err := p.parseType()
			if err != nil {
				return nil, err
			}
			params = append(params, &ast.Param{P: ast.Pos{Line: pn.Line, Col: pn.Col}, Name: pn.Text, Typ: pt})
			if p.cur.Kind == token.Comma {
				if err := p.advance(); err != nil {
					return nil, err
				}
				continue
			}
			break
		}
	}
	if _, err := p.expect(token.RParen); err != nil {
		return nil, err
	}
	if _, err := p.expect(token.Colon); err != nil {
		return nil, err
	}
	ret, err := p.parseType()
	if err != nil {
		return nil, err
	}
	body, err := p.parseBlock()
	if err != nil {
		return nil, err
	}
	return &ast.FuncDecl{P: start, Name: name.Text, Pub: pub, Params: params, Ret: ret, Body: body}, nil
}

func (p *parser) parseBlock() (*ast.Block, error) {
	start, err := p.expect(token.LBrace)
	if err != nil {
		return nil, err
	}
	b := &ast.Block{P: ast.Pos{Line: start.Line, Col: start.Col}}
	for p.cur.Kind != token.RBrace {
		if p.cur.Kind == token.EOF {
			return nil, p.errf("unexpected end of file in block")
		}
		s, err := p.parseStmt()
		if err != nil {
			return nil, err
		}
		b.Stmts = append(b.Stmts, s)
	}
	if _, err := p.expect(token.RBrace); err != nil {
		return nil, err
	}
	return b, nil
}

func (p *parser) parseStmt() (ast.Stmt, error) {
	switch p.cur.Kind {
	case token.Var:
		v, err := p.parseVar(false, false)
		if err != nil {
			return nil, err
		}
		return &ast.VarStmt{P: v.P, Decl: v}, nil
	case token.If:
		return p.parseIf()
	case token.While:
		return p.parseWhile()
	case token.Return:
		return p.parseReturn()
	case token.Break:
		pos := ast.Pos{Line: p.cur.Line, Col: p.cur.Col}
		if err := p.advance(); err != nil {
			return nil, err
		}
		if _, err := p.expect(token.Semi); err != nil {
			return nil, err
		}
		return &ast.BreakStmt{P: pos}, nil
	case token.Continue:
		pos := ast.Pos{Line: p.cur.Line, Col: p.cur.Col}
		if err := p.advance(); err != nil {
			return nil, err
		}
		if _, err := p.expect(token.Semi); err != nil {
			return nil, err
		}
		return &ast.ContinueStmt{P: pos}, nil
	case token.LBrace:
		b, err := p.parseBlock()
		if err != nil {
			return nil, err
		}
		return &ast.BlockStmt{P: b.P, Body: b}, nil
	}

	x, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if p.cur.Kind == token.Assign {
		pos := ast.Pos{Line: p.cur.Line, Col: p.cur.Col}
		if err := p.advance(); err != nil {
			return nil, err
		}
		v, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(token.Semi); err != nil {
			return nil, err
		}
		return &ast.AssignStmt{P: pos, Target: x, Value: v}, nil
	}
	if _, err := p.expect(token.Semi); err != nil {
		return nil, err
	}
	return &ast.ExprStmt{P: x.Pos(), X: x}, nil
}

func (p *parser) parseVar(global, pub bool) (*ast.VarDecl, error) {
	start, err := p.expect(token.Var)
	if err != nil {
		return nil, err
	}
	name, err := p.expect(token.Ident)
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(token.Colon); err != nil {
		return nil, err
	}
	typ, err := p.parseType()
	if err != nil {
		return nil, err
	}
	var init ast.Expr
	if p.cur.Kind == token.Assign {
		if err := p.advance(); err != nil {
			return nil, err
		}
		init, err = p.parseExpr()
		if err != nil {
			return nil, err
		}
	}
	if _, err := p.expect(token.Semi); err != nil {
		return nil, err
	}
	return &ast.VarDecl{
		P:    ast.Pos{Line: start.Line, Col: start.Col},
		Name: name.Text, Pub: pub, Typ: typ, Init: init, IsGlobal: global,
	}, nil
}

func (p *parser) parseIf() (ast.Stmt, error) {
	start := ast.Pos{Line: p.cur.Line, Col: p.cur.Col}
	if _, err := p.expect(token.If); err != nil {
		return nil, err
	}
	cond, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	then, err := p.parseBlock()
	if err != nil {
		return nil, err
	}
	s := &ast.IfStmt{P: start, Cond: cond, Then: then}
	if p.cur.Kind == token.Else {
		if err := p.advance(); err != nil {
			return nil, err
		}
		if p.cur.Kind == token.If {
			els, err := p.parseIf()
			if err != nil {
				return nil, err
			}
			s.Else = els
		} else {
			els, err := p.parseBlock()
			if err != nil {
				return nil, err
			}
			s.Else = &ast.BlockStmt{P: els.P, Body: els}
		}
	}
	return s, nil
}

func (p *parser) parseWhile() (ast.Stmt, error) {
	start := ast.Pos{Line: p.cur.Line, Col: p.cur.Col}
	if _, err := p.expect(token.While); err != nil {
		return nil, err
	}
	cond, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	body, err := p.parseBlock()
	if err != nil {
		return nil, err
	}
	return &ast.WhileStmt{P: start, Cond: cond, Body: body}, nil
}

func (p *parser) parseReturn() (ast.Stmt, error) {
	start := ast.Pos{Line: p.cur.Line, Col: p.cur.Col}
	if _, err := p.expect(token.Return); err != nil {
		return nil, err
	}
	var val ast.Expr
	if p.cur.Kind != token.Semi {
		var err error
		val, err = p.parseExpr()
		if err != nil {
			return nil, err
		}
	}
	if _, err := p.expect(token.Semi); err != nil {
		return nil, err
	}
	return &ast.ReturnStmt{P: start, Value: val}, nil
}

func (p *parser) parseExpr() (ast.Expr, error) { return p.parseOr() }

func (p *parser) parseOr() (ast.Expr, error) {
	x, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.cur.Kind == token.OrOr {
		pos := ast.Pos{Line: p.cur.Line, Col: p.cur.Col}
		if err := p.advance(); err != nil {
			return nil, err
		}
		y, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		x = &ast.Binary{P: pos, Op: "||", X: x, Y: y}
	}
	return x, nil
}

func (p *parser) parseAnd() (ast.Expr, error) {
	x, err := p.parseEquality()
	if err != nil {
		return nil, err
	}
	for p.cur.Kind == token.AndAnd {
		pos := ast.Pos{Line: p.cur.Line, Col: p.cur.Col}
		if err := p.advance(); err != nil {
			return nil, err
		}
		y, err := p.parseEquality()
		if err != nil {
			return nil, err
		}
		x = &ast.Binary{P: pos, Op: "&&", X: x, Y: y}
	}
	return x, nil
}

func (p *parser) parseEquality() (ast.Expr, error) {
	x, err := p.parseRelational()
	if err != nil {
		return nil, err
	}
	for p.cur.Kind == token.Eq || p.cur.Kind == token.Ne {
		op := p.cur.Text
		pos := ast.Pos{Line: p.cur.Line, Col: p.cur.Col}
		if err := p.advance(); err != nil {
			return nil, err
		}
		y, err := p.parseRelational()
		if err != nil {
			return nil, err
		}
		x = &ast.Binary{P: pos, Op: op, X: x, Y: y}
	}
	return x, nil
}

func (p *parser) parseRelational() (ast.Expr, error) {
	x, err := p.parseAdditive()
	if err != nil {
		return nil, err
	}
	for p.cur.Kind == token.Lt || p.cur.Kind == token.Le || p.cur.Kind == token.Gt || p.cur.Kind == token.Ge {
		op := p.cur.Text
		pos := ast.Pos{Line: p.cur.Line, Col: p.cur.Col}
		if err := p.advance(); err != nil {
			return nil, err
		}
		y, err := p.parseAdditive()
		if err != nil {
			return nil, err
		}
		x = &ast.Binary{P: pos, Op: op, X: x, Y: y}
	}
	return x, nil
}

func (p *parser) parseAdditive() (ast.Expr, error) {
	x, err := p.parseMultiplicative()
	if err != nil {
		return nil, err
	}
	for p.cur.Kind == token.Plus || p.cur.Kind == token.Minus {
		op := p.cur.Text
		pos := ast.Pos{Line: p.cur.Line, Col: p.cur.Col}
		if err := p.advance(); err != nil {
			return nil, err
		}
		y, err := p.parseMultiplicative()
		if err != nil {
			return nil, err
		}
		x = &ast.Binary{P: pos, Op: op, X: x, Y: y}
	}
	return x, nil
}

func (p *parser) parseMultiplicative() (ast.Expr, error) {
	x, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for p.cur.Kind == token.Star || p.cur.Kind == token.Slash || p.cur.Kind == token.Percent {
		op := p.cur.Text
		pos := ast.Pos{Line: p.cur.Line, Col: p.cur.Col}
		if err := p.advance(); err != nil {
			return nil, err
		}
		y, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		x = &ast.Binary{P: pos, Op: op, X: x, Y: y}
	}
	return x, nil
}

func (p *parser) parseUnary() (ast.Expr, error) {
	switch p.cur.Kind {
	case token.Minus, token.Bang, token.Amp, token.Star:
		op := p.cur.Text
		pos := ast.Pos{Line: p.cur.Line, Col: p.cur.Col}
		if err := p.advance(); err != nil {
			return nil, err
		}
		x, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		switch op {
		case "*":
			return &ast.Deref{P: pos, X: x}, nil
		case "&":
			return &ast.Addr{P: pos, X: x}, nil
		default:
			return &ast.Unary{P: pos, Op: op, X: x}, nil
		}
	}
	return p.parsePostfix()
}

func (p *parser) parsePostfix() (ast.Expr, error) {
	x, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}
	for {
		switch p.cur.Kind {
		case token.LBracket:
			pos := ast.Pos{Line: p.cur.Line, Col: p.cur.Col}
			if err := p.advance(); err != nil {
				return nil, err
			}
			idx, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			if _, err := p.expect(token.RBracket); err != nil {
				return nil, err
			}
			x = &ast.Index{P: pos, X: x, Idx: idx}
		default:
			return x, nil
		}
	}
}

func (p *parser) parsePrimary() (ast.Expr, error) {
	t := p.cur
	switch t.Kind {
	case token.IntLit:
		if err := p.advance(); err != nil {
			return nil, err
		}
		return &ast.IntLit{P: ast.Pos{Line: t.Line, Col: t.Col}, Val: t.Val}, nil
	case token.StringLit:
		if err := p.advance(); err != nil {
			return nil, err
		}
		return &ast.StringLit{P: ast.Pos{Line: t.Line, Col: t.Col}, Val: t.Str}, nil
	case token.True, token.False:
		if err := p.advance(); err != nil {
			return nil, err
		}
		return &ast.BoolLit{P: ast.Pos{Line: t.Line, Col: t.Col}, Val: t.Kind == token.True}, nil
	case token.Null:
		if err := p.advance(); err != nil {
			return nil, err
		}
		return &ast.NullLit{P: ast.Pos{Line: t.Line, Col: t.Col}}, nil
	case token.Ident:
		if err := p.advance(); err != nil {
			return nil, err
		}
		if p.cur.Kind == token.Dot {
			if err := p.advance(); err != nil {
				return nil, err
			}
			name, err := p.expect(token.Ident)
			if err != nil {
				return nil, err
			}
			if p.cur.Kind == token.Dot {
				return nil, p.errf("only one module qualifier is allowed")
			}
			if p.cur.Kind == token.LParen {
				return p.parseCall(t.Text, name)
			}
			return &ast.ModuleRef{
				P:      ast.Pos{Line: t.Line, Col: t.Col},
				Module: t.Text, Name: name.Text,
			}, nil
		}
		if p.cur.Kind == token.LParen {
			return p.parseCall("", t)
		}
		return &ast.Ident{P: ast.Pos{Line: t.Line, Col: t.Col}, Name: t.Text}, nil
	case token.LParen:
		if err := p.advance(); err != nil {
			return nil, err
		}
		x, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(token.RParen); err != nil {
			return nil, err
		}
		return x, nil
	default:
		return nil, p.errf("expected expression, got %s", t.Kind)
	}
}

func (p *parser) parseCall(module string, name token.Token) (ast.Expr, error) {
	pos := ast.Pos{Line: name.Line, Col: name.Col}
	if _, err := p.expect(token.LParen); err != nil {
		return nil, err
	}
	var args []ast.Expr
	if p.cur.Kind != token.RParen {
		for {
			a, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			args = append(args, a)
			if p.cur.Kind == token.Comma {
				if err := p.advance(); err != nil {
					return nil, err
				}
				continue
			}
			break
		}
	}
	if _, err := p.expect(token.RParen); err != nil {
		return nil, err
	}
	return &ast.Call{P: pos, Module: module, Name: name.Text, Args: args}, nil
}
