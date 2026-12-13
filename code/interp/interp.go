// Package interp is the Part I tree-walking interpreter.
package interp

import (
	"fmt"
	"os"

	"cub/ast"
)

type Kind uint8

const (
	KInt Kind = iota
	KBool
	KPtr
	KStr
)

// Value is a dynamically typed runtime value.
type Value struct {
	K Kind
	I int64
	B bool
	P *Pointer
	S string
}

// Pointer points at one cell of a contiguous array of values.
// ID identifies the allocation, so two pointers can be compared without
// using Go pointer identity.
type Pointer struct {
	Mem   []Value
	Index int
	ID    *int
}

// Cell is a variable's storage. A one-element slice gives &x something
// concrete to point at.
type Cell struct {
	mem []Value
	idx int
	id  *int
}

func newCell(v Value) *Cell {
	id := new(int)
	return &Cell{mem: []Value{v}, id: id}
}

func (c *Cell) get() Value  { return c.mem[c.idx] }
func (c *Cell) set(v Value) { c.mem[c.idx] = v }

type signal int

const (
	sigNone signal = iota
	sigReturn
	sigBreak
	sigContinue
)

// Interp executes a checked program.
type Interp struct {
	prog    *ast.Program
	globals []*Cell
	frames  [][]*Cell
	depth   int
}

const maxCallDepth = 10000

// Run executes main and returns its integer result.
func Run(prog *ast.Program) (int, error) {
	in := &Interp{prog: prog}
	in.globals = make([]*Cell, len(prog.Globals))
	for _, g := range prog.Globals {
		in.globals[g.Index] = newCell(zero(g.Typ))
	}
	for _, g := range prog.Globals {
		if g.Init == nil {
			continue
		}
		v, err := in.evalExpr(g.Init)
		if err != nil {
			return 0, err
		}
		in.globals[g.Index].set(v)
	}
	main := prog.MainFunc()
	v, err := in.call(main, nil)
	if err != nil {
		return 0, err
	}
	return int(v.I), nil
}

func zero(t ast.Type) Value {
	switch t {
	case ast.Bool:
		return Value{K: KBool}
	case ast.Ptr:
		return Value{K: KPtr}
	default:
		return Value{K: KInt}
	}
}

func (in *Interp) errf(p ast.Pos, format string, args ...interface{}) error {
	return fmt.Errorf("%d:%d: %s", p.Line, p.Col, fmt.Sprintf(format, args...))
}

func (in *Interp) call(f *ast.FuncDecl, args []Value) (Value, error) {
	if in.depth >= maxCallDepth {
		return Value{}, in.errf(f.P, "call stack too deep")
	}
	frame := make([]*Cell, f.NLocals)
	for i, p := range f.Params {
		frame[p.Slot] = newCell(args[i])
	}
	in.frames = append(in.frames, frame)
	in.depth++
	sig, ret, err := in.evalBlock(f.Body)
	in.depth--
	in.frames = in.frames[:len(in.frames)-1]
	if err != nil {
		return Value{}, err
	}
	if sig != sigReturn {
		return Value{}, in.errf(f.P, "function %q returned without a value", f.Name)
	}
	return ret, nil
}

func (in *Interp) frame() []*Cell { return in.frames[len(in.frames)-1] }

func (in *Interp) evalBlock(b *ast.Block) (signal, Value, error) {
	for _, s := range b.Stmts {
		sig, v, err := in.evalStmt(s)
		if err != nil {
			return sigNone, Value{}, err
		}
		if sig != sigNone {
			return sig, v, nil
		}
	}
	return sigNone, Value{}, nil
}

func (in *Interp) evalStmt(s ast.Stmt) (signal, Value, error) {
	switch n := s.(type) {
	case *ast.VarStmt:
		v := zero(n.Decl.Typ)
		if n.Decl.Init != nil {
			var err error
			v, err = in.evalExpr(n.Decl.Init)
			if err != nil {
				return sigNone, Value{}, err
			}
		}
		slot := n.Decl.Index
		if n.Decl.IsGlobal {
			in.globals[slot].set(v)
		} else {
			in.frame()[slot] = newCell(v)
		}
		return sigNone, Value{}, nil

	case *ast.AssignStmt:
		v, err := in.evalExpr(n.Value)
		if err != nil {
			return sigNone, Value{}, err
		}
		if err := in.assign(n.Target, v); err != nil {
			return sigNone, Value{}, err
		}
		return sigNone, Value{}, nil

	case *ast.ExprStmt:
		_, err := in.evalExpr(n.X)
		return sigNone, Value{}, err

	case *ast.IfStmt:
		c, err := in.evalExpr(n.Cond)
		if err != nil {
			return sigNone, Value{}, err
		}
		if c.K != KBool {
			return sigNone, Value{}, in.errf(n.Cond.Pos(), "condition is not a bool")
		}
		if c.B {
			return in.evalBlock(n.Then)
		}
		if n.Else != nil {
			return in.evalStmt(n.Else)
		}
		return sigNone, Value{}, nil

	case *ast.WhileStmt:
		for {
			c, err := in.evalExpr(n.Cond)
			if err != nil {
				return sigNone, Value{}, err
			}
			if c.K != KBool {
				return sigNone, Value{}, in.errf(n.Cond.Pos(), "condition is not a bool")
			}
			if !c.B {
				return sigNone, Value{}, nil
			}
			sig, v, err := in.evalBlock(n.Body)
			if err != nil {
				return sigNone, Value{}, err
			}
			switch sig {
			case sigBreak:
				return sigNone, Value{}, nil
			case sigReturn:
				return sigReturn, v, nil
			}
		}

	case *ast.ReturnStmt:
		v, err := in.evalExpr(n.Value)
		if err != nil {
			return sigNone, Value{}, err
		}
		return sigReturn, v, nil

	case *ast.BreakStmt:
		return sigBreak, Value{}, nil
	case *ast.ContinueStmt:
		return sigContinue, Value{}, nil
	case *ast.BlockStmt:
		return in.evalBlock(n.Body)
	}
	return sigNone, Value{}, in.errf(s.Pos(), "unknown statement")
}

func (in *Interp) evalExpr(e ast.Expr) (Value, error) {
	switch n := e.(type) {
	case *ast.IntLit:
		return Value{K: KInt, I: n.Val}, nil
	case *ast.BoolLit:
		return Value{K: KBool, B: n.Val}, nil
	case *ast.NullLit:
		return Value{K: KPtr}, nil
	case *ast.StringLit:
		return Value{K: KStr, S: n.Val}, nil
	case *ast.Ident:
		c, err := in.cellOf(n)
		if err != nil {
			return Value{}, err
		}
		return c.get(), nil
	case *ast.ModuleRef:
		c, err := in.cellOfRef(n.Obj, n.Module+"."+n.Name, n.P)
		if err != nil {
			return Value{}, err
		}
		return c.get(), nil
	case *ast.Unary:
		v, err := in.evalExpr(n.X)
		if err != nil {
			return Value{}, err
		}
		switch n.Op {
		case "-":
			if v.K != KInt {
				return Value{}, in.errf(n.P, "unary - needs int")
			}
			return Value{K: KInt, I: -v.I}, nil
		case "!":
			if v.K != KBool {
				return Value{}, in.errf(n.P, "! needs bool")
			}
			return Value{K: KBool, B: !v.B}, nil
		}
		return Value{}, in.errf(n.P, "bad unary operator")
	case *ast.Binary:
		return in.evalBinary(n)
	case *ast.Call:
		return in.evalCall(n)
	case *ast.Deref:
		p, err := in.evalExpr(n.X)
		if err != nil {
			return Value{}, err
		}
		return in.readPtr(p, n.P)
	case *ast.Index:
		p, err := in.evalExpr(n.X)
		if err != nil {
			return Value{}, err
		}
		i, err := in.evalExpr(n.Idx)
		if err != nil {
			return Value{}, err
		}
		if i.K != KInt {
			return Value{}, in.errf(n.Idx.Pos(), "index is not int")
		}
		q, err := ptrAdd(p, i.I, n.P)
		if err != nil {
			return Value{}, err
		}
		return in.readPtr(Value{K: KPtr, P: q}, n.P)
	case *ast.Addr:
		return in.addrOf(n.X)
	}
	return Value{}, in.errf(e.Pos(), "unknown expression")
}

func (in *Interp) evalBinary(n *ast.Binary) (Value, error) {
	if n.Op == "&&" || n.Op == "||" {
		l, err := in.evalExpr(n.X)
		if err != nil {
			return Value{}, err
		}
		if l.K != KBool {
			return Value{}, in.errf(n.P, "logical operator needs bool")
		}
		if n.Op == "&&" && !l.B {
			return Value{K: KBool, B: false}, nil
		}
		if n.Op == "||" && l.B {
			return Value{K: KBool, B: true}, nil
		}
		r, err := in.evalExpr(n.Y)
		if err != nil {
			return Value{}, err
		}
		if r.K != KBool {
			return Value{}, in.errf(n.P, "logical operator needs bool")
		}
		return r, nil
	}

	l, err := in.evalExpr(n.X)
	if err != nil {
		return Value{}, err
	}
	r, err := in.evalExpr(n.Y)
	if err != nil {
		return Value{}, err
	}

	switch n.Op {
	case "+":
		if l.K == KPtr || r.K == KPtr {
			if l.K == KPtr && r.K == KInt {
				p, err := ptrAdd(l, r.I, n.P)
				return Value{K: KPtr, P: p}, err
			}
			if l.K == KInt && r.K == KPtr {
				p, err := ptrAdd(r, l.I, n.P)
				return Value{K: KPtr, P: p}, err
			}
			return Value{}, in.errf(n.P, "bad pointer addition")
		}
		return Value{K: KInt, I: l.I + r.I}, nil
	case "-":
		if l.K == KPtr && r.K == KInt {
			p, err := ptrAdd(l, -r.I, n.P)
			return Value{K: KPtr, P: p}, err
		}
		return Value{K: KInt, I: l.I - r.I}, nil
	case "*":
		return Value{K: KInt, I: l.I * r.I}, nil
	case "/":
		if r.I == 0 {
			return Value{}, in.errf(n.P, "division by zero")
		}
		return Value{K: KInt, I: l.I / r.I}, nil
	case "%":
		if r.I == 0 {
			return Value{}, in.errf(n.P, "division by zero")
		}
		return Value{K: KInt, I: l.I % r.I}, nil
	case "==", "!=":
		eq := false
		switch l.K {
		case KInt:
			eq = l.I == r.I
		case KBool:
			eq = l.B == r.B
		case KPtr:
			eq = samePtr(l.P, r.P)
		}
		if n.Op == "!=" {
			eq = !eq
		}
		return Value{K: KBool, B: eq}, nil
	case "<":
		return Value{K: KBool, B: l.I < r.I}, nil
	case "<=":
		return Value{K: KBool, B: l.I <= r.I}, nil
	case ">":
		return Value{K: KBool, B: l.I > r.I}, nil
	case ">=":
		return Value{K: KBool, B: l.I >= r.I}, nil
	}
	return Value{}, in.errf(n.P, "unknown binary operator")
}

func (in *Interp) evalCall(n *ast.Call) (Value, error) {
	switch n.Builtin {
	case "print_int":
		v, err := in.evalExpr(n.Args[0])
		if err != nil {
			return Value{}, err
		}
		fmt.Fprintf(os.Stdout, "%d", v.I)
		return Value{K: KInt}, nil
	case "print_bool":
		v, err := in.evalExpr(n.Args[0])
		if err != nil {
			return Value{}, err
		}
		if v.B {
			fmt.Fprint(os.Stdout, "1")
		} else {
			fmt.Fprint(os.Stdout, "0")
		}
		return Value{K: KInt}, nil
	case "println":
		fmt.Fprint(os.Stdout, "\n")
		return Value{K: KInt}, nil
	case "print_str":
		v, err := in.evalExpr(n.Args[0])
		if err != nil {
			return Value{}, err
		}
		fmt.Fprint(os.Stdout, v.S)
		return Value{K: KInt}, nil
	case "alloc":
		v, err := in.evalExpr(n.Args[0])
		if err != nil {
			return Value{}, err
		}
		if v.I < 0 || v.I > (1<<24) {
			return Value{}, in.errf(n.P, "bad allocation size")
		}
		mem := make([]Value, int(v.I))
		id := new(int)
		for i := range mem {
			mem[i] = Value{K: KInt}
		}
		return Value{K: KPtr, P: &Pointer{Mem: mem, ID: id}}, nil
	}

	args := make([]Value, len(n.Args))
	for i, a := range n.Args {
		v, err := in.evalExpr(a)
		if err != nil {
			return Value{}, err
		}
		args[i] = v
	}
	return in.call(n.Func, args)
}

func (in *Interp) cellOf(n *ast.Ident) (*Cell, error) {
	return in.cellOfRef(n.Obj, n.Name, n.P)
}

func (in *Interp) cellOfRef(obj *ast.VarRef, name string, p ast.Pos) (*Cell, error) {
	if obj == nil {
		return nil, in.errf(p, "unresolved variable %q", name)
	}
	if obj.IsGlobal {
		return in.globals[obj.GlobalIndex], nil
	}
	c := in.frame()[obj.Slot]
	if c == nil {
		return nil, in.errf(p, "variable %q used before declaration", name)
	}
	return c, nil
}

func (in *Interp) addrOf(e ast.Expr) (Value, error) {
	switch n := e.(type) {
	case *ast.Ident:
		c, err := in.cellOf(n)
		if err != nil {
			return Value{}, err
		}
		return Value{K: KPtr, P: &Pointer{Mem: c.mem, Index: c.idx, ID: c.id}}, nil
	case *ast.ModuleRef:
		c, err := in.cellOfRef(n.Obj, n.Module+"."+n.Name, n.P)
		if err != nil {
			return Value{}, err
		}
		return Value{K: KPtr, P: &Pointer{Mem: c.mem, Index: c.idx, ID: c.id}}, nil
	case *ast.Deref:
		v, err := in.evalExpr(n.X)
		if err != nil {
			return Value{}, err
		}
		if v.P == nil {
			return Value{}, in.errf(n.P, "dereference of null")
		}
		return v, nil
	case *ast.Index:
		p, err := in.evalExpr(n.X)
		if err != nil {
			return Value{}, err
		}
		i, err := in.evalExpr(n.Idx)
		if err != nil {
			return Value{}, err
		}
		q, err := ptrAdd(p, i.I, n.P)
		if err != nil {
			return Value{}, err
		}
		return Value{K: KPtr, P: q}, nil
	}
	return Value{}, in.errf(e.Pos(), "expression has no address")
}

func (in *Interp) assign(target ast.Expr, v Value) error {
	switch n := target.(type) {
	case *ast.Ident:
		c, err := in.cellOf(n)
		if err != nil {
			return err
		}
		c.set(v)
		return nil
	case *ast.ModuleRef:
		c, err := in.cellOfRef(n.Obj, n.Module+"."+n.Name, n.P)
		if err != nil {
			return err
		}
		c.set(v)
		return nil
	case *ast.Deref:
		p, err := in.evalExpr(n.X)
		if err != nil {
			return err
		}
		return in.writePtr(p, v, n.P)
	case *ast.Index:
		p, err := in.evalExpr(n.X)
		if err != nil {
			return err
		}
		i, err := in.evalExpr(n.Idx)
		if err != nil {
			return err
		}
		q, err := ptrAdd(p, i.I, n.P)
		if err != nil {
			return err
		}
		return in.writePtr(Value{K: KPtr, P: q}, v, n.P)
	}
	return in.errf(target.Pos(), "expression is not assignable")
}

func ptrAdd(v Value, n int64, p ast.Pos) (*Pointer, error) {
	if v.K != KPtr || v.P == nil {
		return nil, fmt.Errorf("%d:%d: pointer arithmetic on null", p.Line, p.Col)
	}
	idx := int64(v.P.Index) + n
	if idx < 0 || idx >= int64(len(v.P.Mem)) {
		return nil, fmt.Errorf("%d:%d: pointer out of bounds", p.Line, p.Col)
	}
	return &Pointer{Mem: v.P.Mem, Index: int(idx), ID: v.P.ID}, nil
}

func (in *Interp) readPtr(v Value, p ast.Pos) (Value, error) {
	if v.K != KPtr || v.P == nil {
		return Value{}, in.errf(p, "dereference of null")
	}
	if v.P.Index < 0 || v.P.Index >= len(v.P.Mem) {
		return Value{}, in.errf(p, "pointer out of bounds")
	}
	return v.P.Mem[v.P.Index], nil
}

func (in *Interp) writePtr(v Value, x Value, p ast.Pos) error {
	if v.K != KPtr || v.P == nil {
		return in.errf(p, "dereference of null")
	}
	if v.P.Index < 0 || v.P.Index >= len(v.P.Mem) {
		return in.errf(p, "pointer out of bounds")
	}
	v.P.Mem[v.P.Index] = x
	return nil
}

func samePtr(a, b *Pointer) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.ID == b.ID && a.Index == b.Index
}
