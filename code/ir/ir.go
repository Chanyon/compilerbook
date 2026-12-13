// Package ir defines a small three-address intermediate representation.
//
// Every instruction has at most one destination and at most two source
// operands. Control flow is expressed with labels and jumps. Temps are
// virtual registers numbered per function; they are mapped to extra stack
// slots by the bytecode backend.
package ir

import (
	"fmt"
	"strings"

	"cub/ast"
)

// Op is a three-address operation.
type Op uint8

const (
	Nop Op = iota
	Copy

	Neg
	Not

	Add
	Sub
	Mul
	Div
	Mod

	Eq
	Ne
	Lt
	Le
	Gt
	Ge

	LoadLocal
	StoreLocal
	AddrLocal

	LoadGlobal
	StoreGlobal
	AddrGlobal

	LoadInd
	StoreInd
	PtrAdd

	Label
	Jump
	JumpIfZero
	JumpIfNotZero

	Call
	Return

	PrintInt
	PrintBool
	PrintStr
	Println

	Alloc
)

var opNames = [...]string{
	"NOP", "COPY",
	"NEG", "NOT",
	"ADD", "SUB", "MUL", "DIV", "MOD",
	"EQ", "NE", "LT", "LE", "GT", "GE",
	"LOAD_LOCAL", "STORE_LOCAL", "ADDR_LOCAL",
	"LOAD_GLOBAL", "STORE_GLOBAL", "ADDR_GLOBAL",
	"LOAD_IND", "STORE_IND", "PTR_ADD",
	"LABEL", "JUMP", "JUMP_IF_ZERO", "JUMP_IF_NOT_ZERO",
	"CALL", "RETURN",
	"PRINT_INT", "PRINT_BOOL", "PRINT_STR", "PRINTLN",
	"ALLOC",
}

func (o Op) String() string {
	if int(o) < len(opNames) {
		return opNames[o]
	}
	return fmt.Sprintf("OP(%d)", int(o))
}

// OperandKind distinguishes virtual registers from integer constants.
type OperandKind uint8

const (
	KNone OperandKind = iota
	KTemp
	KConst
)

// Operand is a temp or a constant.
type Operand struct {
	Kind OperandKind
	ID   int
	Imm  int64
}

// T returns a temp operand.
func T(id int) Operand { return Operand{Kind: KTemp, ID: id} }

// C returns a constant operand.
func C(v int64) Operand { return Operand{Kind: KConst, Imm: v} }

func (o Operand) String() string {
	switch o.Kind {
	case KConst:
		return fmt.Sprintf("%d", o.Imm)
	case KTemp:
		return fmt.Sprintf("t%d", o.ID)
	default:
		return "-"
	}
}

// Instr is one three-address instruction.
//
// The meaning of Imm depends on Op:
//
//	LoadLocal/StoreLocal/AddrLocal   local slot
//	LoadGlobal/StoreGlobal/AddrGlobal global index
//	Label/Jump/JumpIfZero/JumpIfNotZero label id
//	Call                              function index
//	PrintStr                          string index
type Instr struct {
	Op   Op
	Dst  int
	A, B Operand
	Args []Operand
	Imm  int64
}

// Func is one IR function. Func 0 is the global initializer.
type Func struct {
	Name      string
	NArgs     int
	NLocals   int
	Instrs    []Instr
	TempCount int
	labelSeq  int
}

// Program is a complete IR program.
type Program struct {
	Funcs   []*Func
	Init    int
	Main    int
	Globals int
	Strings []string
}

type loopCtx struct {
	breakLabel    int
	continueLabel int
}

type lowerer struct {
	p         *Program
	f         *Func
	idx       map[*ast.FuncDecl]int
	loopStack []loopCtx
}

// Compile lowers a checked AST to three-address IR.
func Compile(prog *ast.Program) (*Program, error) {
	p := &Program{Globals: len(prog.Globals), Strings: prog.Strings}
	idx := map[*ast.FuncDecl]int{}
	for i, f := range prog.Funcs {
		idx[f] = i + 1
	}
	l := &lowerer{p: p, idx: idx}

	init := &Func{Name: "__init"}
	l.f = init
	for _, g := range prog.Globals {
		if g.Init == nil {
			continue
		}
		v, err := l.expr(g.Init)
		if err != nil {
			return nil, err
		}
		l.add(Instr{Op: StoreGlobal, A: v, Imm: int64(g.Index)})
	}
	l.add(Instr{Op: Return, A: C(0)})
	p.Funcs = append(p.Funcs, init)
	p.Init = 0

	for _, f := range prog.Funcs {
		name := f.Name
		if f.QualName != "" {
			name = f.QualName
		}
		fn := &Func{Name: name, NArgs: len(f.Params), NLocals: f.NLocals}
		l.f = fn
		if err := l.block(f.Body); err != nil {
			return nil, err
		}
		l.add(Instr{Op: Return, A: C(0)})
		p.Funcs = append(p.Funcs, fn)
	}
	p.Main = idx[prog.MainFunc()]
	return p, nil
}

func (l *lowerer) add(in Instr) { l.f.Instrs = append(l.f.Instrs, in) }

func (l *lowerer) temp() int {
	id := l.f.TempCount
	l.f.TempCount++
	return id
}

func (l *lowerer) newLabel() int {
	l.f.labelSeq++
	return l.f.labelSeq
}

func (l *lowerer) place(id int) {
	l.add(Instr{Op: Label, Imm: int64(id)})
}

func (l *lowerer) block(b *ast.Block) error {
	for _, s := range b.Stmts {
		if err := l.stmt(s); err != nil {
			return err
		}
	}
	return nil
}

func (l *lowerer) stmt(s ast.Stmt) error {
	switch n := s.(type) {
	case *ast.VarStmt:
		var v Operand
		if n.Decl.Init != nil {
			var err error
			v, err = l.expr(n.Decl.Init)
			if err != nil {
				return err
			}
		} else {
			v = C(0)
		}
		if n.Decl.IsGlobal {
			l.add(Instr{Op: StoreGlobal, A: v, Imm: int64(n.Decl.Index)})
		} else {
			l.add(Instr{Op: StoreLocal, A: v, Imm: int64(n.Decl.Index)})
		}

	case *ast.AssignStmt:
		if id, ok := n.Target.(*ast.Ident); ok {
			v, err := l.expr(n.Value)
			if err != nil {
				return err
			}
			if id.Obj.IsGlobal {
				l.add(Instr{Op: StoreGlobal, A: v, Imm: int64(id.Obj.GlobalIndex)})
			} else {
				l.add(Instr{Op: StoreLocal, A: v, Imm: int64(id.Obj.Slot)})
			}
			return nil
		}
		if mr, ok := n.Target.(*ast.ModuleRef); ok {
			v, err := l.expr(n.Value)
			if err != nil {
				return err
			}
			l.add(Instr{Op: StoreGlobal, A: v, Imm: int64(mr.Obj.GlobalIndex)})
			return nil
		}
		a, err := l.addr(n.Target)
		if err != nil {
			return err
		}
		v, err := l.expr(n.Value)
		if err != nil {
			return err
		}
		l.add(Instr{Op: StoreInd, A: a, B: v})

	case *ast.ExprStmt:
		_, err := l.expr(n.X)
		return err

	case *ast.IfStmt:
		lElse := l.newLabel()
		lEnd := l.newLabel()
		c, err := l.expr(n.Cond)
		if err != nil {
			return err
		}
		l.add(Instr{Op: JumpIfZero, A: c, Imm: int64(lElse)})
		if err := l.block(n.Then); err != nil {
			return err
		}
		l.add(Instr{Op: Jump, Imm: int64(lEnd)})
		l.place(lElse)
		if n.Else != nil {
			if err := l.stmt(n.Else); err != nil {
				return err
			}
		}
		l.place(lEnd)

	case *ast.WhileStmt:
		lStart := l.newLabel()
		lEnd := l.newLabel()
		l.place(lStart)
		c, err := l.expr(n.Cond)
		if err != nil {
			return err
		}
		l.add(Instr{Op: JumpIfZero, A: c, Imm: int64(lEnd)})
		l.loopPush(lEnd, lStart)
		err = l.block(n.Body)
		l.loopPop()
		if err != nil {
			return err
		}
		l.add(Instr{Op: Jump, Imm: int64(lStart)})
		l.place(lEnd)

	case *ast.ReturnStmt:
		v := C(0)
		if n.Value != nil {
			var err error
			v, err = l.expr(n.Value)
			if err != nil {
				return err
			}
		}
		l.add(Instr{Op: Return, A: v})

	case *ast.BreakStmt:
		ctxs := l.loops()
		l.add(Instr{Op: Jump, Imm: int64(ctxs[len(ctxs)-1].breakLabel)})
	case *ast.ContinueStmt:
		ctxs := l.loops()
		l.add(Instr{Op: Jump, Imm: int64(ctxs[len(ctxs)-1].continueLabel)})
	case *ast.BlockStmt:
		return l.block(n.Body)
	}
	return nil
}

// The loop stack lives on the lowerer. It is kept in a separate field so the
// instruction switch above stays readable.

func (l *lowerer) expr(e ast.Expr) (Operand, error) {
	switch n := e.(type) {
	case *ast.IntLit:
		return C(n.Val), nil
	case *ast.BoolLit:
		if n.Val {
			return C(1), nil
		}
		return C(0), nil
	case *ast.NullLit:
		return C(0), nil
	case *ast.StringLit:
		return C(0), nil // strings only make sense as print_str arguments
	case *ast.Ident:
		d := l.temp()
		if n.Obj.IsGlobal {
			l.add(Instr{Op: LoadGlobal, Dst: d, Imm: int64(n.Obj.GlobalIndex)})
		} else {
			l.add(Instr{Op: LoadLocal, Dst: d, Imm: int64(n.Obj.Slot)})
		}
		return T(d), nil
	case *ast.ModuleRef:
		d := l.temp()
		l.add(Instr{Op: LoadGlobal, Dst: d, Imm: int64(n.Obj.GlobalIndex)})
		return T(d), nil
	case *ast.Unary:
		x, err := l.expr(n.X)
		if err != nil {
			return Operand{}, err
		}
		d := l.temp()
		switch n.Op {
		case "-":
			l.add(Instr{Op: Neg, Dst: d, A: x})
		case "!":
			l.add(Instr{Op: Not, Dst: d, A: x})
		}
		return T(d), nil
	case *ast.Binary:
		return l.binary(n)
	case *ast.Call:
		return l.call(n)
	case *ast.Deref:
		a, err := l.expr(n.X)
		if err != nil {
			return Operand{}, err
		}
		d := l.temp()
		l.add(Instr{Op: LoadInd, Dst: d, A: a})
		return T(d), nil
	case *ast.Index:
		a, err := l.addr(n)
		if err != nil {
			return Operand{}, err
		}
		d := l.temp()
		l.add(Instr{Op: LoadInd, Dst: d, A: a})
		return T(d), nil
	case *ast.Addr:
		return l.addr(n.X)
	default:
		return Operand{}, fmt.Errorf("%s: cannot lower expression", e.Pos())
	}
}

func (l *lowerer) binary(n *ast.Binary) (Operand, error) {
	switch n.Op {
	case "&&", "||":
		lEnd := l.newLabel()
		d := l.temp()
		a, err := l.expr(n.X)
		if err != nil {
			return Operand{}, err
		}
		if n.Op == "&&" {
			lFalse := l.newLabel()
			l.add(Instr{Op: JumpIfZero, A: a, Imm: int64(lFalse)})
			b, err := l.expr(n.Y)
			if err != nil {
				return Operand{}, err
			}
			l.add(Instr{Op: Copy, Dst: d, A: b})
			l.add(Instr{Op: Jump, Imm: int64(lEnd)})
			l.place(lFalse)
			l.add(Instr{Op: Copy, Dst: d, A: C(0)})
			l.place(lEnd)
			return T(d), nil
		}
		lTrue := l.newLabel()
		l.add(Instr{Op: JumpIfNotZero, A: a, Imm: int64(lTrue)})
		b, err := l.expr(n.Y)
		if err != nil {
			return Operand{}, err
		}
		l.add(Instr{Op: Copy, Dst: d, A: b})
		l.add(Instr{Op: Jump, Imm: int64(lEnd)})
		l.place(lTrue)
		l.add(Instr{Op: Copy, Dst: d, A: C(1)})
		l.place(lEnd)
		return T(d), nil
	}

	if n.Op == "+" && (n.X.GetType() == ast.Ptr || n.Y.GetType() == ast.Ptr) {
		var p, i Operand
		var err error
		if n.X.GetType() == ast.Ptr {
			p, err = l.expr(n.X)
			if err != nil {
				return Operand{}, err
			}
			i, err = l.expr(n.Y)
		} else {
			i, err = l.expr(n.X)
			if err != nil {
				return Operand{}, err
			}
			p, err = l.expr(n.Y)
		}
		if err != nil {
			return Operand{}, err
		}
		d := l.temp()
		l.add(Instr{Op: PtrAdd, Dst: d, A: p, B: i})
		return T(d), nil
	}
	if n.Op == "-" && n.X.GetType() == ast.Ptr {
		p, err := l.expr(n.X)
		if err != nil {
			return Operand{}, err
		}
		i, err := l.expr(n.Y)
		if err != nil {
			return Operand{}, err
		}
		d := l.temp()
		l.add(Instr{Op: Neg, Dst: d, A: i})
		out := l.temp()
		l.add(Instr{Op: PtrAdd, Dst: out, A: p, B: T(d)})
		return T(out), nil
	}

	a, err := l.expr(n.X)
	if err != nil {
		return Operand{}, err
	}
	b, err := l.expr(n.Y)
	if err != nil {
		return Operand{}, err
	}
	d := l.temp()
	op, ok := binOp(n.Op)
	if !ok {
		return Operand{}, fmt.Errorf("%s: unknown operator %s", n.P, n.Op)
	}
	l.add(Instr{Op: op, Dst: d, A: a, B: b})
	return T(d), nil
}

func binOp(s string) (Op, bool) {
	switch s {
	case "+":
		return Add, true
	case "-":
		return Sub, true
	case "*":
		return Mul, true
	case "/":
		return Div, true
	case "%":
		return Mod, true
	case "==":
		return Eq, true
	case "!=":
		return Ne, true
	case "<":
		return Lt, true
	case "<=":
		return Le, true
	case ">":
		return Gt, true
	case ">=":
		return Ge, true
	}
	return Nop, false
}

func (l *lowerer) call(n *ast.Call) (Operand, error) {
	switch n.Builtin {
	case "print_int", "print_bool":
		a, err := l.expr(n.Args[0])
		if err != nil {
			return Operand{}, err
		}
		d := l.temp()
		op := PrintInt
		if n.Builtin == "print_bool" {
			op = PrintBool
		}
		l.add(Instr{Op: op, Dst: d, A: a})
		return T(d), nil
	case "println":
		d := l.temp()
		l.add(Instr{Op: Println, Dst: d})
		return T(d), nil
	case "print_str":
		lit := n.Args[0].(*ast.StringLit)
		d := l.temp()
		l.add(Instr{Op: PrintStr, Dst: d, Imm: int64(lit.Index)})
		return T(d), nil
	case "alloc":
		a, err := l.expr(n.Args[0])
		if err != nil {
			return Operand{}, err
		}
		d := l.temp()
		l.add(Instr{Op: Alloc, Dst: d, A: a})
		return T(d), nil
	}
	args := make([]Operand, len(n.Args))
	for i, a := range n.Args {
		v, err := l.expr(a)
		if err != nil {
			return Operand{}, err
		}
		args[i] = v
	}
	d := l.temp()
	l.add(Instr{Op: Call, Dst: d, Args: args, Imm: int64(l.idx[n.Func])})
	return T(d), nil
}

func (l *lowerer) addr(e ast.Expr) (Operand, error) {
	switch n := e.(type) {
	case *ast.Ident:
		d := l.temp()
		if n.Obj.IsGlobal {
			l.add(Instr{Op: AddrGlobal, Dst: d, Imm: int64(n.Obj.GlobalIndex)})
		} else {
			l.add(Instr{Op: AddrLocal, Dst: d, Imm: int64(n.Obj.Slot)})
		}
		return T(d), nil
	case *ast.ModuleRef:
		d := l.temp()
		l.add(Instr{Op: AddrGlobal, Dst: d, Imm: int64(n.Obj.GlobalIndex)})
		return T(d), nil
	case *ast.Deref:
		return l.expr(n.X)
	case *ast.Index:
		base, err := l.expr(n.X)
		if err != nil {
			return Operand{}, err
		}
		idx, err := l.expr(n.Idx)
		if err != nil {
			return Operand{}, err
		}
		d := l.temp()
		l.add(Instr{Op: PtrAdd, Dst: d, A: base, B: idx})
		return T(d), nil
	}
	return Operand{}, fmt.Errorf("%s: expression has no address", e.Pos())
}

// loop stack helpers

func (l *lowerer) loopPush(b, c int) { l.loopStack = append(l.loopStack, loopCtx{b, c}) }
func (l *lowerer) loopPop()          { l.loopStack = l.loopStack[:len(l.loopStack)-1] }
func (l *lowerer) loops() []loopCtx  { return l.loopStack }

// Dump renders the IR in a compact readable form.
func Dump(p *Program) string {
	var b strings.Builder
	for i, f := range p.Funcs {
		fmt.Fprintf(&b, "func %d %s (args=%d locals=%d temps=%d)\n",
			i, f.Name, f.NArgs, f.NLocals, f.TempCount)
		for _, in := range f.Instrs {
			fmt.Fprintf(&b, "  %s\n", formatInstr(in))
		}
	}
	return b.String()
}

func formatInstr(in Instr) string {
	switch in.Op {
	case Nop:
		return "nop"
	case Copy:
		return fmt.Sprintf("t%d = %s", in.Dst, in.A)
	case Neg:
		return fmt.Sprintf("t%d = -%s", in.Dst, in.A)
	case Not:
		return fmt.Sprintf("t%d = !%s", in.Dst, in.A)
	case Add, Sub, Mul, Div, Mod, Eq, Ne, Lt, Le, Gt, Ge:
		return fmt.Sprintf("t%d = %s %s %s", in.Dst, in.A, binSymbol(in.Op), in.B)
	case LoadLocal:
		return fmt.Sprintf("t%d = local[%d]", in.Dst, in.Imm)
	case StoreLocal:
		return fmt.Sprintf("local[%d] = %s", in.Imm, in.A)
	case AddrLocal:
		return fmt.Sprintf("t%d = &local[%d]", in.Dst, in.Imm)
	case LoadGlobal:
		return fmt.Sprintf("t%d = global[%d]", in.Dst, in.Imm)
	case StoreGlobal:
		return fmt.Sprintf("global[%d] = %s", in.Imm, in.A)
	case AddrGlobal:
		return fmt.Sprintf("t%d = &global[%d]", in.Dst, in.Imm)
	case LoadInd:
		return fmt.Sprintf("t%d = *%s", in.Dst, in.A)
	case StoreInd:
		return fmt.Sprintf("*%s = %s", in.A, in.B)
	case PtrAdd:
		return fmt.Sprintf("t%d = ptr_add %s, %s", in.Dst, in.A, in.B)
	case Label:
		return fmt.Sprintf("L%d:", in.Imm)
	case Jump:
		return fmt.Sprintf("goto L%d", in.Imm)
	case JumpIfZero:
		return fmt.Sprintf("if %s == 0 goto L%d", in.A, in.Imm)
	case JumpIfNotZero:
		return fmt.Sprintf("if %s != 0 goto L%d", in.A, in.Imm)
	case Call:
		args := make([]string, len(in.Args))
		for i, a := range in.Args {
			args[i] = a.String()
		}
		return fmt.Sprintf("t%d = call f%d(%s)", in.Dst, in.Imm, strings.Join(args, ", "))
	case Return:
		return fmt.Sprintf("return %s", in.A)
	case PrintInt:
		return fmt.Sprintf("t%d = print_int %s", in.Dst, in.A)
	case PrintBool:
		return fmt.Sprintf("t%d = print_bool %s", in.Dst, in.A)
	case PrintStr:
		return fmt.Sprintf("t%d = print_str #%d", in.Dst, in.Imm)
	case Println:
		return fmt.Sprintf("t%d = println", in.Dst)
	case Alloc:
		return fmt.Sprintf("t%d = alloc %s", in.Dst, in.A)
	}
	return in.Op.String()
}

func binSymbol(op Op) string {
	switch op {
	case Add:
		return "+"
	case Sub:
		return "-"
	case Mul:
		return "*"
	case Div:
		return "/"
	case Mod:
		return "%"
	case Eq:
		return "=="
	case Ne:
		return "!="
	case Lt:
		return "<"
	case Le:
		return "<="
	case Gt:
		return ">"
	case Ge:
		return ">="
	}
	return op.String()
}

// Defines reports whether the instruction writes a temp.
func Defines(op Op) bool {
	switch op {
	case Copy, Neg, Not, Add, Sub, Mul, Div, Mod, Eq, Ne, Lt, Le, Gt, Ge,
		LoadLocal, LoadGlobal, AddrLocal, AddrGlobal, LoadInd, PtrAdd,
		Call, PrintInt, PrintBool, PrintStr, Println, Alloc:
		return true
	}
	return false
}

// Uses returns the temp operands read by an instruction.
func Uses(in Instr) []int {
	var out []int
	add := func(o Operand) {
		if o.Kind == KTemp {
			out = append(out, o.ID)
		}
	}
	add(in.A)
	add(in.B)
	for _, a := range in.Args {
		add(a)
	}
	return out
}
