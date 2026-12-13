// Package bytecode compiles a checked syntax tree into stack-machine code.
package bytecode

import (
	"fmt"

	"cub/ast"
)

// Op is a bytecode operation.
type Op uint8

const (
	Push Op = iota
	Pop
	LoadLocal
	StoreLocal
	AddrLocal
	LoadGlobal
	StoreGlobal
	AddrGlobal
	LoadInd
	StoreInd
	Add
	Sub
	Mul
	Div
	Mod
	Neg
	Not
	Eq
	Ne
	Lt
	Le
	Gt
	Ge
	Jmp
	Jz
	Jnz
	Call
	Ret
	PrintInt
	PrintBool
	PrintStr
	Println
	Alloc
	PtrAdd
)

var opNames = [...]string{
	"PUSH", "POP", "LOAD_LOCAL", "STORE_LOCAL", "ADDR_LOCAL",
	"LOAD_GLOBAL", "STORE_GLOBAL", "ADDR_GLOBAL", "LOAD_IND", "STORE_IND",
	"ADD", "SUB", "MUL", "DIV", "MOD", "NEG", "NOT",
	"EQ", "NE", "LT", "LE", "GT", "GE",
	"JMP", "JZ", "JNZ", "CALL", "RET",
	"PRINT_INT", "PRINT_BOOL", "PRINT_STR", "PRINTLN", "ALLOC", "PTR_ADD",
}

func (o Op) String() string {
	if int(o) < len(opNames) {
		return opNames[o]
	}
	return fmt.Sprintf("OP(%d)", int(o))
}

// Instr is one bytecode instruction. The meaning of A and B depends on Op.
type Instr struct {
	Op Op
	A  int64
	B  int64
}

// FuncInfo describes one compiled function.
type FuncInfo struct {
	Name    string
	Start   int
	NArgs   int
	NLocals int
}

// Program is a complete bytecode program.
type Program struct {
	Code    []Instr
	Funcs   []*FuncInfo
	Init    int
	Main    int
	Globals int
	Strings []string
}

type loopCtx struct {
	breakLabel    int
	continueLabel int
}

type compiler struct {
	p         *Program
	labels    map[int]int
	nextLabel int
	loops     []loopCtx
	funcIndex map[*ast.FuncDecl]int
}

// Compile translates a checked AST into bytecode.
func Compile(prog *ast.Program) (*Program, error) {
	p := &Program{Globals: len(prog.Globals), Strings: prog.Strings}
	c := &compiler{
		p:         p,
		labels:    map[int]int{},
		funcIndex: map[*ast.FuncDecl]int{},
	}

	for i, f := range prog.Funcs {
		c.funcIndex[f] = i + 1
	}

	// Function 0 is the global initializer.
	initInfo := &FuncInfo{Name: "__init", Start: len(p.Code)}
	for _, g := range prog.Globals {
		if g.Init == nil {
			continue
		}
		if err := c.expr(g.Init); err != nil {
			return nil, err
		}
		c.emit(StoreGlobal, int64(g.Index), 0)
	}
	c.emit(Push, 0, 0)
	c.emit(Ret, 0, 0)
	p.Funcs = append(p.Funcs, initInfo)
	p.Init = 0

	for _, f := range prog.Funcs {
		name := f.Name
		if f.QualName != "" {
			name = f.QualName
		}
		info := &FuncInfo{
			Name: name, Start: len(p.Code),
			NArgs: len(f.Params), NLocals: f.NLocals,
		}
		if err := c.block(f.Body); err != nil {
			return nil, err
		}
		c.emit(Push, 0, 0)
		c.emit(Ret, 0, 0)
		p.Funcs = append(p.Funcs, info)
	}
	p.Main = c.funcIndex[prog.MainFunc()]

	// Resolve symbolic jump labels to instruction indices.
	for i := range p.Code {
		switch p.Code[i].Op {
		case Jmp, Jz, Jnz:
			pc, ok := c.labels[int(p.Code[i].A)]
			if !ok {
				return nil, fmt.Errorf("internal: unresolved label %d", p.Code[i].A)
			}
			p.Code[i].A = int64(pc)
		}
	}
	return p, nil
}

func (c *compiler) emit(op Op, a, b int64) int {
	c.p.Code = append(c.p.Code, Instr{Op: op, A: a, B: b})
	return len(c.p.Code) - 1
}

func (c *compiler) label() int {
	c.nextLabel++
	return c.nextLabel
}

func (c *compiler) place(l int) { c.labels[l] = len(c.p.Code) }

func (c *compiler) block(b *ast.Block) error {
	for _, s := range b.Stmts {
		if err := c.stmt(s); err != nil {
			return err
		}
	}
	return nil
}

func (c *compiler) stmt(s ast.Stmt) error {
	switch n := s.(type) {
	case *ast.VarStmt:
		if n.Decl.Init != nil {
			if err := c.expr(n.Decl.Init); err != nil {
				return err
			}
		} else {
			c.emit(Push, 0, 0)
		}
		if n.Decl.IsGlobal {
			c.emit(StoreGlobal, int64(n.Decl.Index), 0)
		} else {
			c.emit(StoreLocal, int64(n.Decl.Index), 0)
		}

	case *ast.AssignStmt:
		if id, ok := n.Target.(*ast.Ident); ok {
			if err := c.expr(n.Value); err != nil {
				return err
			}
			if id.Obj.IsGlobal {
				c.emit(StoreGlobal, int64(id.Obj.GlobalIndex), 0)
			} else {
				c.emit(StoreLocal, int64(id.Obj.Slot), 0)
			}
			return nil
		}
		if mr, ok := n.Target.(*ast.ModuleRef); ok {
			if err := c.expr(n.Value); err != nil {
				return err
			}
			c.emit(StoreGlobal, int64(mr.Obj.GlobalIndex), 0)
			return nil
		}
		if err := c.addr(n.Target); err != nil {
			return err
		}
		if err := c.expr(n.Value); err != nil {
			return err
		}
		c.emit(StoreInd, 0, 0)

	case *ast.ExprStmt:
		if err := c.expr(n.X); err != nil {
			return err
		}
		c.emit(Pop, 0, 0)

	case *ast.IfStmt:
		lElse := c.label()
		lEnd := c.label()
		if err := c.expr(n.Cond); err != nil {
			return err
		}
		c.emit(Jz, int64(lElse), 0)
		if err := c.block(n.Then); err != nil {
			return err
		}
		c.emit(Jmp, int64(lEnd), 0)
		c.place(lElse)
		if n.Else != nil {
			if err := c.stmt(n.Else); err != nil {
				return err
			}
		}
		c.place(lEnd)

	case *ast.WhileStmt:
		lStart := c.label()
		lEnd := c.label()
		c.place(lStart)
		if err := c.expr(n.Cond); err != nil {
			return err
		}
		c.emit(Jz, int64(lEnd), 0)
		c.loops = append(c.loops, loopCtx{breakLabel: lEnd, continueLabel: lStart})
		err := c.block(n.Body)
		c.loops = c.loops[:len(c.loops)-1]
		if err != nil {
			return err
		}
		c.emit(Jmp, int64(lStart), 0)
		c.place(lEnd)

	case *ast.ReturnStmt:
		if err := c.expr(n.Value); err != nil {
			return err
		}
		c.emit(Ret, 0, 0)

	case *ast.BreakStmt:
		if len(c.loops) == 0 {
			return fmt.Errorf("%s: break outside loop", n.P)
		}
		c.emit(Jmp, int64(c.loops[len(c.loops)-1].breakLabel), 0)

	case *ast.ContinueStmt:
		if len(c.loops) == 0 {
			return fmt.Errorf("%s: continue outside loop", n.P)
		}
		c.emit(Jmp, int64(c.loops[len(c.loops)-1].continueLabel), 0)

	case *ast.BlockStmt:
		return c.block(n.Body)
	}
	return nil
}

func (c *compiler) expr(e ast.Expr) error {
	switch n := e.(type) {
	case *ast.IntLit:
		c.emit(Push, n.Val, 0)
	case *ast.BoolLit:
		v := int64(0)
		if n.Val {
			v = 1
		}
		c.emit(Push, v, 0)
	case *ast.NullLit:
		c.emit(Push, 0, 0)
	case *ast.StringLit:
		c.emit(Push, 0, 0) // strings are only used by print_str
	case *ast.Ident:
		if n.Obj.IsGlobal {
			c.emit(LoadGlobal, int64(n.Obj.GlobalIndex), 0)
		} else {
			c.emit(LoadLocal, int64(n.Obj.Slot), 0)
		}
	case *ast.ModuleRef:
		c.emit(LoadGlobal, int64(n.Obj.GlobalIndex), 0)
	case *ast.Unary:
		if err := c.expr(n.X); err != nil {
			return err
		}
		switch n.Op {
		case "-":
			c.emit(Neg, 0, 0)
		case "!":
			c.emit(Not, 0, 0)
		}
	case *ast.Binary:
		return c.binary(n)
	case *ast.Call:
		return c.call(n)
	case *ast.Deref:
		if err := c.expr(n.X); err != nil {
			return err
		}
		c.emit(LoadInd, 0, 0)
	case *ast.Index:
		if err := c.addr(n); err != nil {
			return err
		}
		c.emit(LoadInd, 0, 0)
	case *ast.Addr:
		return c.addr(n.X)
	default:
		return fmt.Errorf("%s: cannot compile expression", e.Pos())
	}
	return nil
}

func (c *compiler) binary(n *ast.Binary) error {
	switch n.Op {
	case "&&":
		lFalse := c.label()
		lEnd := c.label()
		if err := c.expr(n.X); err != nil {
			return err
		}
		c.emit(Jz, int64(lFalse), 0)
		if err := c.expr(n.Y); err != nil {
			return err
		}
		c.emit(Jmp, int64(lEnd), 0)
		c.place(lFalse)
		c.emit(Push, 0, 0)
		c.place(lEnd)
		return nil
	case "||":
		lTrue := c.label()
		lEnd := c.label()
		if err := c.expr(n.X); err != nil {
			return err
		}
		c.emit(Jnz, int64(lTrue), 0)
		if err := c.expr(n.Y); err != nil {
			return err
		}
		c.emit(Jmp, int64(lEnd), 0)
		c.place(lTrue)
		c.emit(Push, 1, 0)
		c.place(lEnd)
		return nil
	}

	// Pointer arithmetic is expressed in elements in the bytecode. The
	// native backend turns elements into bytes.
	if n.Op == "+" && (n.X.GetType() == ast.Ptr || n.Y.GetType() == ast.Ptr) {
		if n.X.GetType() == ast.Ptr {
			if err := c.expr(n.X); err != nil {
				return err
			}
			if err := c.expr(n.Y); err != nil {
				return err
			}
		} else {
			if err := c.expr(n.Y); err != nil {
				return err
			}
			if err := c.expr(n.X); err != nil {
				return err
			}
		}
		c.emit(PtrAdd, 0, 0)
		return nil
	}
	if n.Op == "-" && n.X.GetType() == ast.Ptr {
		if err := c.expr(n.X); err != nil {
			return err
		}
		if err := c.expr(n.Y); err != nil {
			return err
		}
		c.emit(Neg, 0, 0)
		c.emit(PtrAdd, 0, 0)
		return nil
	}

	if err := c.expr(n.X); err != nil {
		return err
	}
	if err := c.expr(n.Y); err != nil {
		return err
	}
	switch n.Op {
	case "+":
		c.emit(Add, 0, 0)
	case "-":
		c.emit(Sub, 0, 0)
	case "*":
		c.emit(Mul, 0, 0)
	case "/":
		c.emit(Div, 0, 0)
	case "%":
		c.emit(Mod, 0, 0)
	case "==":
		c.emit(Eq, 0, 0)
	case "!=":
		c.emit(Ne, 0, 0)
	case "<":
		c.emit(Lt, 0, 0)
	case "<=":
		c.emit(Le, 0, 0)
	case ">":
		c.emit(Gt, 0, 0)
	case ">=":
		c.emit(Ge, 0, 0)
	default:
		return fmt.Errorf("%s: unknown operator %s", n.P, n.Op)
	}
	return nil
}

func (c *compiler) call(n *ast.Call) error {
	switch n.Builtin {
	case "print_int":
		if err := c.expr(n.Args[0]); err != nil {
			return err
		}
		c.emit(PrintInt, 0, 0)
		return nil
	case "print_bool":
		if err := c.expr(n.Args[0]); err != nil {
			return err
		}
		c.emit(PrintBool, 0, 0)
		return nil
	case "println":
		c.emit(Println, 0, 0)
		return nil
	case "print_str":
		lit := n.Args[0].(*ast.StringLit)
		c.emit(PrintStr, int64(lit.Index), 0)
		return nil
	case "alloc":
		if err := c.expr(n.Args[0]); err != nil {
			return err
		}
		c.emit(Alloc, 0, 0)
		return nil
	}
	for _, a := range n.Args {
		if err := c.expr(a); err != nil {
			return err
		}
	}
	idx, ok := c.funcIndex[n.Func]
	if !ok {
		return fmt.Errorf("%s: internal: unknown function %q", n.P, n.Name)
	}
	c.emit(Call, int64(idx), int64(len(n.Args)))
	return nil
}

func (c *compiler) addr(e ast.Expr) error {
	switch n := e.(type) {
	case *ast.Ident:
		if n.Obj.IsGlobal {
			c.emit(AddrGlobal, int64(n.Obj.GlobalIndex), 0)
		} else {
			c.emit(AddrLocal, int64(n.Obj.Slot), 0)
		}
	case *ast.ModuleRef:
		c.emit(AddrGlobal, int64(n.Obj.GlobalIndex), 0)
	case *ast.Deref:
		return c.expr(n.X)
	case *ast.Index:
		if err := c.expr(n.X); err != nil {
			return err
		}
		if err := c.expr(n.Idx); err != nil {
			return err
		}
		c.emit(PtrAdd, 0, 0)
	default:
		return fmt.Errorf("%s: expression has no address", e.Pos())
	}
	return nil
}
