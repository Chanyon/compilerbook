// Package sema performs module-aware name resolution and static type checking.
package sema

import (
	"fmt"

	"cub/ast"
)

var builtinNames = map[string]bool{
	"print_int": true, "print_bool": true, "println": true,
	"print_str": true, "alloc": true,
}

type scope struct {
	vars map[string]*ast.VarRef
}

type Checker struct {
	prog          *ast.Program
	modules       map[string]*ast.ModuleInfo
	globalRefs    map[string]map[string]*ast.VarRef
	funcs         map[string]map[string]*ast.FuncDecl
	scopes        []*scope
	current       *ast.FuncDecl
	currentModule *ast.ModuleInfo
	nextSlot      int
	loopDepth     int
}

// Check resolves names, assigns storage locations and verifies types.
func Check(prog *ast.Program) error {
	c := &Checker{
		prog:       prog,
		modules:    map[string]*ast.ModuleInfo{},
		globalRefs: map[string]map[string]*ast.VarRef{},
		funcs:      map[string]map[string]*ast.FuncDecl{},
	}
	if err := c.prepare(); err != nil {
		return err
	}
	if err := c.collect(); err != nil {
		return err
	}
	if err := c.checkGlobals(); err != nil {
		return err
	}
	for _, f := range prog.Funcs {
		if err := c.checkFunc(f); err != nil {
			return err
		}
	}
	return nil
}

// prepare supplies a synthetic module for parser-only programs and builds the
// per-module symbol maps.
func (c *Checker) prepare() error {
	if len(c.prog.Modules) == 0 {
		name := c.prog.ModuleName
		if name == "" {
			name = "__main__"
		}
		m := &ast.ModuleInfo{Name: name}
		for _, g := range c.prog.Globals {
			g.Module = name
			m.Globals = append(m.Globals, g)
		}
		for _, f := range c.prog.Funcs {
			f.Module = name
			m.Funcs = append(m.Funcs, f)
		}
		c.prog.Root = name
		c.prog.Modules = []*ast.ModuleInfo{m}
		c.prog.ModuleByName = map[string]*ast.ModuleInfo{name: m}
	} else if c.prog.ModuleByName == nil {
		c.prog.ModuleByName = map[string]*ast.ModuleInfo{}
		for _, m := range c.prog.Modules {
			c.prog.ModuleByName[m.Name] = m
		}
	}
	if c.prog.FuncByName == nil {
		c.prog.FuncByName = map[string]*ast.FuncDecl{}
	}
	if c.prog.GlobalByName == nil {
		c.prog.GlobalByName = map[string]*ast.VarDecl{}
	}
	for _, m := range c.prog.Modules {
		if m.Name == "" {
			return fmt.Errorf("module has an empty name")
		}
		c.modules[m.Name] = m
		c.globalRefs[m.Name] = map[string]*ast.VarRef{}
		c.funcs[m.Name] = map[string]*ast.FuncDecl{}
	}
	for _, m := range c.prog.Modules {
		seen := map[string]bool{}
		for _, imp := range m.Imports {
			if imp == m.Name {
				return fmt.Errorf("module %q imports itself", m.Name)
			}
			if seen[imp] {
				continue
			}
			seen[imp] = true
			if c.modules[imp] == nil {
				return fmt.Errorf("module %q imports unknown module %q", m.Name, imp)
			}
		}
	}
	if c.prog.Root == "" {
		if len(c.prog.Modules) == 1 {
			c.prog.Root = c.prog.Modules[0].Name
		}
	}
	return nil
}

func (c *Checker) errf(p ast.Pos, format string, args ...interface{}) error {
	return fmt.Errorf("%d:%d: %s", p.Line, p.Col, fmt.Sprintf(format, args...))
}

func (c *Checker) collect() error {
	for i, g := range c.prog.Globals {
		if builtinNames[g.Name] {
			return c.errf(g.P, "%q is a builtin name", g.Name)
		}
		key := ast.Qualified(g.Module, g.Name)
		if _, ok := c.prog.GlobalByName[key]; ok {
			return c.errf(g.P, "duplicate global %q in module %q", g.Name, g.Module)
		}
		if _, ok := c.prog.FuncByName[key]; ok {
			return c.errf(g.P, "%q is already a function in module %q", g.Name, g.Module)
		}
		if g.Typ == ast.Str || g.Typ == ast.Void {
			return c.errf(g.P, "global %q cannot have type %s", g.Name, g.Typ)
		}
		g.Index = i
		g.IsGlobal = true
		c.prog.GlobalByName[key] = g
		ref := &ast.VarRef{
			Name: g.Name, Module: g.Module, Typ: g.Typ,
			IsGlobal: true, GlobalIndex: i, Decl: g,
		}
		c.globalRefs[g.Module][g.Name] = ref
	}

	for i, f := range c.prog.Funcs {
		if builtinNames[f.Name] {
			return c.errf(f.P, "%q is a builtin name", f.Name)
		}
		key := ast.Qualified(f.Module, f.Name)
		if _, ok := c.prog.FuncByName[key]; ok {
			return c.errf(f.P, "duplicate function %q in module %q", f.Name, f.Module)
		}
		if _, ok := c.prog.GlobalByName[key]; ok {
			return c.errf(f.P, "%q is already a global variable in module %q", f.Name, f.Module)
		}
		if f.Ret == ast.Str || f.Ret == ast.Void {
			return c.errf(f.P, "function %q must return int, bool or ptr", f.Name)
		}
		f.Index = i
		if f.QualName == "" {
			f.QualName = key
		}
		c.prog.FuncByName[key] = f
		c.funcs[f.Module][f.Name] = f
		seen := map[string]bool{}
		for _, p := range f.Params {
			if seen[p.Name] {
				return c.errf(p.P, "duplicate parameter %q", p.Name)
			}
			seen[p.Name] = true
			if p.Typ == ast.Str || p.Typ == ast.Void {
				return c.errf(p.P, "parameter %q cannot have type %s", p.Name, p.Typ)
			}
		}
	}

	main := c.prog.MainFunc()
	if main == nil {
		return fmt.Errorf("root module %q has no main function", c.prog.Root)
	}
	if len(main.Params) != 0 {
		return c.errf(main.P, "main must not take parameters")
	}
	if main.Ret != ast.Int {
		return c.errf(main.P, "main must return int")
	}
	return nil
}

func (c *Checker) checkGlobals() error {
	for _, g := range c.prog.Globals {
		c.currentModule = c.modules[g.Module]
		if c.currentModule == nil {
			return c.errf(g.P, "global %q has unknown module %q", g.Name, g.Module)
		}
		c.current = nil
		c.scopes = nil
		c.nextSlot = 0
		if g.Init == nil {
			continue
		}
		t, err := c.checkExpr(g.Init)
		if err != nil {
			return err
		}
		if t != g.Typ {
			return c.errf(g.Init.Pos(), "initializer of %q has type %s, want %s", g.Name, t, g.Typ)
		}
	}
	c.currentModule = nil
	return nil
}

func (c *Checker) checkFunc(f *ast.FuncDecl) error {
	c.current = f
	c.currentModule = c.modules[f.Module]
	if c.currentModule == nil {
		return c.errf(f.P, "function %q has unknown module %q", f.Name, f.Module)
	}
	c.nextSlot = 0
	c.scopes = nil
	c.loopDepth = 0
	c.pushScope()

	for _, p := range f.Params {
		p.Slot = c.nextSlot
		c.nextSlot++
		ref := &ast.VarRef{Name: p.Name, Typ: p.Typ, Slot: p.Slot}
		c.scopes[len(c.scopes)-1].vars[p.Name] = ref
	}

	if err := c.checkBlock(f.Body, false); err != nil {
		return err
	}
	f.NLocals = c.nextSlot
	if !blockAlwaysReturns(f.Body) {
		return c.errf(f.P, "function %q may finish without returning a value", f.Name)
	}
	c.current = nil
	c.currentModule = nil
	return nil
}

func (c *Checker) pushScope() {
	c.scopes = append(c.scopes, &scope{vars: map[string]*ast.VarRef{}})
}

func (c *Checker) popScope() {
	c.scopes = c.scopes[:len(c.scopes)-1]
}

func (c *Checker) declareLocal(name string, typ ast.Type, p ast.Pos) (*ast.VarRef, error) {
	s := c.scopes[len(c.scopes)-1]
	if _, ok := s.vars[name]; ok {
		return nil, c.errf(p, "duplicate variable %q in this scope", name)
	}
	ref := &ast.VarRef{Name: name, Typ: typ, Slot: c.nextSlot}
	c.nextSlot++
	s.vars[name] = ref
	return ref, nil
}

// lookup resolves only unqualified names: locals first, then globals of the
// current module. Imported modules must be accessed through x.name.
func (c *Checker) lookup(name string) *ast.VarRef {
	for i := len(c.scopes) - 1; i >= 0; i-- {
		if r, ok := c.scopes[i].vars[name]; ok {
			return r
		}
	}
	if c.currentModule != nil {
		if r, ok := c.globalRefs[c.currentModule.Name][name]; ok {
			return r
		}
	}
	return nil
}

func (c *Checker) imports(module string) bool {
	if c.currentModule == nil {
		return false
	}
	if module == c.currentModule.Name {
		return true
	}
	for _, imp := range c.currentModule.Imports {
		if imp == module {
			return true
		}
	}
	return false
}

func (c *Checker) resolveVar(module, name string, p ast.Pos) (*ast.VarRef, error) {
	if !c.imports(module) {
		return nil, c.errf(p, "module %q is not imported", module)
	}
	if c.modules[module] == nil {
		return nil, c.errf(p, "unknown module %q", module)
	}
	ref := c.globalRefs[module][name]
	if ref == nil {
		return nil, c.errf(p, "module %q has no public variable %q", module, name)
	}
	if module != c.currentModule.Name && (ref.Decl == nil || !ref.Decl.Pub) {
		return nil, c.errf(p, "%q is private to module %q", name, module)
	}
	return ref, nil
}

func (c *Checker) resolveFunc(module, name string, p ast.Pos) (*ast.FuncDecl, error) {
	if !c.imports(module) {
		return nil, c.errf(p, "module %q is not imported", module)
	}
	if c.modules[module] == nil {
		return nil, c.errf(p, "unknown module %q", module)
	}
	f := c.funcs[module][name]
	if f == nil {
		return nil, c.errf(p, "module %q has no public function %q", module, name)
	}
	if module != c.currentModule.Name && !f.Pub {
		return nil, c.errf(p, "%q is private to module %q", name, module)
	}
	return f, nil
}

func (c *Checker) checkBlock(b *ast.Block, newScope bool) error {
	if newScope {
		c.pushScope()
		defer c.popScope()
	}
	for _, s := range b.Stmts {
		if err := c.checkStmt(s); err != nil {
			return err
		}
	}
	return nil
}

func (c *Checker) checkStmt(s ast.Stmt) error {
	switch n := s.(type) {
	case *ast.VarStmt:
		d := n.Decl
		if d.Typ == ast.Str || d.Typ == ast.Void {
			return c.errf(d.P, "variable %q cannot have type %s", d.Name, d.Typ)
		}
		if d.Typ != ast.Int && d.Typ != ast.Bool && d.Typ != ast.Ptr {
			return c.errf(d.P, "variable %q has unknown type", d.Name)
		}
		if d.Init != nil {
			t, err := c.checkExpr(d.Init)
			if err != nil {
				return err
			}
			if t != d.Typ {
				return c.errf(d.Init.Pos(), "initializer of %q has type %s, want %s", d.Name, t, d.Typ)
			}
		}
		ref, err := c.declareLocal(d.Name, d.Typ, d.P)
		if err != nil {
			return err
		}
		d.Index = ref.Slot
		d.IsGlobal = false

	case *ast.AssignStmt:
		tt, err := c.checkLValue(n.Target)
		if err != nil {
			return err
		}
		vt, err := c.checkExpr(n.Value)
		if err != nil {
			return err
		}
		if tt != vt {
			return c.errf(n.P, "cannot assign %s to %s", vt, tt)
		}

	case *ast.ExprStmt:
		if _, err := c.checkExpr(n.X); err != nil {
			return err
		}

	case *ast.IfStmt:
		t, err := c.checkExpr(n.Cond)
		if err != nil {
			return err
		}
		if t != ast.Bool {
			return c.errf(n.Cond.Pos(), "if condition must be bool, got %s", t)
		}
		if err := c.checkBlock(n.Then, true); err != nil {
			return err
		}
		if n.Else != nil {
			if err := c.checkStmt(n.Else); err != nil {
				return err
			}
		}

	case *ast.WhileStmt:
		t, err := c.checkExpr(n.Cond)
		if err != nil {
			return err
		}
		if t != ast.Bool {
			return c.errf(n.Cond.Pos(), "while condition must be bool, got %s", t)
		}
		c.loopDepth++
		err = c.checkBlock(n.Body, true)
		c.loopDepth--
		if err != nil {
			return err
		}

	case *ast.ReturnStmt:
		if c.current == nil {
			return c.errf(n.P, "return outside a function")
		}
		if n.Value == nil {
			return c.errf(n.P, "function %q must return a value", c.current.Name)
		}
		t, err := c.checkExpr(n.Value)
		if err != nil {
			return err
		}
		if t != c.current.Ret {
			return c.errf(n.P, "return type is %s, want %s", t, c.current.Ret)
		}

	case *ast.BreakStmt:
		if c.loopDepth == 0 {
			return c.errf(n.P, "break outside a loop")
		}
	case *ast.ContinueStmt:
		if c.loopDepth == 0 {
			return c.errf(n.P, "continue outside a loop")
		}
	case *ast.BlockStmt:
		return c.checkBlock(n.Body, true)
	}
	return nil
}

func (c *Checker) checkLValue(e ast.Expr) (ast.Type, error) {
	switch e.(type) {
	case *ast.Ident, *ast.ModuleRef, *ast.Deref, *ast.Index:
		return c.checkExpr(e)
	default:
		return ast.Invalid, c.errf(e.Pos(), "expression is not assignable")
	}
}

func (c *Checker) checkExpr(e ast.Expr) (ast.Type, error) {
	switch n := e.(type) {
	case *ast.IntLit:
		n.SetType(ast.Int)
		return ast.Int, nil
	case *ast.BoolLit:
		n.SetType(ast.Bool)
		return ast.Bool, nil
	case *ast.NullLit:
		n.SetType(ast.Ptr)
		return ast.Ptr, nil
	case *ast.StringLit:
		n.Index = c.intern(n.Val)
		n.SetType(ast.Str)
		return ast.Str, nil
	case *ast.Ident:
		ref := c.lookup(n.Name)
		if ref == nil {
			return ast.Invalid, c.errf(n.P, "undefined variable %q", n.Name)
		}
		n.Obj = ref
		n.SetType(ref.Typ)
		return ref.Typ, nil
	case *ast.ModuleRef:
		ref, err := c.resolveVar(n.Module, n.Name, n.P)
		if err != nil {
			return ast.Invalid, err
		}
		n.Obj = ref
		n.SetType(ref.Typ)
		return ref.Typ, nil
	case *ast.Unary:
		t, err := c.checkExpr(n.X)
		if err != nil {
			return ast.Invalid, err
		}
		switch n.Op {
		case "-":
			if t != ast.Int {
				return ast.Invalid, c.errf(n.P, "unary - needs int, got %s", t)
			}
			n.SetType(ast.Int)
			return ast.Int, nil
		case "!":
			if t != ast.Bool {
				return ast.Invalid, c.errf(n.P, "! needs bool, got %s", t)
			}
			n.SetType(ast.Bool)
			return ast.Bool, nil
		}
		return ast.Invalid, c.errf(n.P, "unknown unary operator %s", n.Op)
	case *ast.Binary:
		lt, err := c.checkExpr(n.X)
		if err != nil {
			return ast.Invalid, err
		}
		rt, err := c.checkExpr(n.Y)
		if err != nil {
			return ast.Invalid, err
		}
		var typ ast.Type
		switch n.Op {
		case "&&", "||":
			if lt != ast.Bool || rt != ast.Bool {
				return ast.Invalid, c.errf(n.P, "%s needs bool operands, got %s and %s", n.Op, lt, rt)
			}
			typ = ast.Bool
		case "==", "!=":
			if lt != rt {
				return ast.Invalid, c.errf(n.P, "cannot compare %s with %s", lt, rt)
			}
			if lt != ast.Int && lt != ast.Bool && lt != ast.Ptr {
				return ast.Invalid, c.errf(n.P, "cannot compare values of type %s", lt)
			}
			typ = ast.Bool
		case "<", "<=", ">", ">=":
			if lt != ast.Int || rt != ast.Int {
				return ast.Invalid, c.errf(n.P, "%s needs int operands, got %s and %s", n.Op, lt, rt)
			}
			typ = ast.Bool
		case "+":
			switch {
			case lt == ast.Int && rt == ast.Int:
				typ = ast.Int
			case lt == ast.Ptr && rt == ast.Int:
				typ = ast.Ptr
			case lt == ast.Int && rt == ast.Ptr:
				typ = ast.Ptr
			default:
				return ast.Invalid, c.errf(n.P, "cannot add %s and %s", lt, rt)
			}
		case "-":
			switch {
			case lt == ast.Int && rt == ast.Int:
				typ = ast.Int
			case lt == ast.Ptr && rt == ast.Int:
				typ = ast.Ptr
			default:
				return ast.Invalid, c.errf(n.P, "cannot subtract %s and %s", lt, rt)
			}
		case "*", "/", "%":
			if lt != ast.Int || rt != ast.Int {
				return ast.Invalid, c.errf(n.P, "%s needs int operands, got %s and %s", n.Op, lt, rt)
			}
			typ = ast.Int
		default:
			return ast.Invalid, c.errf(n.P, "unknown binary operator %s", n.Op)
		}
		n.SetType(typ)
		return typ, nil
	case *ast.Call:
		return c.checkCall(n)
	case *ast.Deref:
		t, err := c.checkExpr(n.X)
		if err != nil {
			return ast.Invalid, err
		}
		if t != ast.Ptr {
			return ast.Invalid, c.errf(n.P, "cannot dereference %s", t)
		}
		n.SetType(ast.Int)
		return ast.Int, nil
	case *ast.Index:
		bt, err := c.checkExpr(n.X)
		if err != nil {
			return ast.Invalid, err
		}
		it, err := c.checkExpr(n.Idx)
		if err != nil {
			return ast.Invalid, err
		}
		if bt != ast.Ptr || it != ast.Int {
			return ast.Invalid, c.errf(n.P, "indexing needs ptr[int], got %s[%s]", bt, it)
		}
		n.SetType(ast.Int)
		return ast.Int, nil
	case *ast.Addr:
		if _, err := c.checkLValue(n.X); err != nil {
			return ast.Invalid, err
		}
		n.SetType(ast.Ptr)
		return ast.Ptr, nil
	}
	return ast.Invalid, c.errf(e.Pos(), "unknown expression")
}

func (c *Checker) checkCall(n *ast.Call) (ast.Type, error) {
	if n.Module != "" {
		f, err := c.resolveFunc(n.Module, n.Name, n.P)
		if err != nil {
			return ast.Invalid, err
		}
		return c.checkFuncCall(n, f)
	}

	// A local variable or global variable may shadow a function name.
	if ref := c.lookup(n.Name); ref != nil {
		return ast.Invalid, c.errf(n.P, "%q is a variable, not a function", n.Name)
	}

	switch n.Name {
	case "print_int":
		if err := c.checkArgs(n, []ast.Type{ast.Int}); err != nil {
			return ast.Invalid, err
		}
		n.Builtin = n.Name
		n.SetType(ast.Int)
		return ast.Int, nil
	case "print_bool":
		if err := c.checkArgs(n, []ast.Type{ast.Bool}); err != nil {
			return ast.Invalid, err
		}
		n.Builtin = n.Name
		n.SetType(ast.Int)
		return ast.Int, nil
	case "println":
		if err := c.checkArgs(n, nil); err != nil {
			return ast.Invalid, err
		}
		n.Builtin = n.Name
		n.SetType(ast.Int)
		return ast.Int, nil
	case "print_str":
		if len(n.Args) != 1 {
			return ast.Invalid, c.errf(n.P, "print_str takes one string literal")
		}
		t, err := c.checkExpr(n.Args[0])
		if err != nil {
			return ast.Invalid, err
		}
		if t != ast.Str {
			return ast.Invalid, c.errf(n.Args[0].Pos(), "print_str needs a string literal")
		}
		if _, ok := n.Args[0].(*ast.StringLit); !ok {
			return ast.Invalid, c.errf(n.Args[0].Pos(), "print_str needs a string literal")
		}
		n.Builtin = n.Name
		n.SetType(ast.Int)
		return ast.Int, nil
	case "alloc":
		if err := c.checkArgs(n, []ast.Type{ast.Int}); err != nil {
			return ast.Invalid, err
		}
		n.Builtin = n.Name
		n.SetType(ast.Ptr)
		return ast.Ptr, nil
	}

	if c.currentModule == nil {
		return ast.Invalid, c.errf(n.P, "call outside a module")
	}
	f := c.funcs[c.currentModule.Name][n.Name]
	if f == nil {
		return ast.Invalid, c.errf(n.P, "undefined function %q", n.Name)
	}
	return c.checkFuncCall(n, f)
}

func (c *Checker) checkFuncCall(n *ast.Call, f *ast.FuncDecl) (ast.Type, error) {
	if len(n.Args) != len(f.Params) {
		return ast.Invalid, c.errf(n.P, "%s expects %d arguments, got %d", n.Name, len(f.Params), len(n.Args))
	}
	for i, a := range n.Args {
		t, err := c.checkExpr(a)
		if err != nil {
			return ast.Invalid, err
		}
		if t != f.Params[i].Typ {
			return ast.Invalid, c.errf(a.Pos(), "argument %d of %s has type %s, want %s", i+1, n.Name, t, f.Params[i].Typ)
		}
	}
	n.Func = f
	n.SetType(f.Ret)
	return f.Ret, nil
}

func (c *Checker) checkArgs(n *ast.Call, want []ast.Type) error {
	if len(n.Args) != len(want) {
		return c.errf(n.P, "%s expects %d arguments, got %d", n.Name, len(want), len(n.Args))
	}
	for i, a := range n.Args {
		t, err := c.checkExpr(a)
		if err != nil {
			return err
		}
		if t != want[i] {
			return c.errf(a.Pos(), "argument %d of %s has type %s, want %s", i+1, n.Name, t, want[i])
		}
	}
	return nil
}

func (c *Checker) intern(s string) int {
	for i, v := range c.prog.Strings {
		if v == s {
			return i
		}
	}
	c.prog.Strings = append(c.prog.Strings, s)
	return len(c.prog.Strings) - 1
}

func blockAlwaysReturns(b *ast.Block) bool {
	if len(b.Stmts) == 0 {
		return false
	}
	return stmtAlwaysReturns(b.Stmts[len(b.Stmts)-1])
}

func stmtAlwaysReturns(s ast.Stmt) bool {
	switch n := s.(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.BlockStmt:
		return blockAlwaysReturns(n.Body)
	case *ast.IfStmt:
		return n.Else != nil && blockAlwaysReturns(n.Then) && stmtAlwaysReturns(n.Else)
	}
	return false
}
