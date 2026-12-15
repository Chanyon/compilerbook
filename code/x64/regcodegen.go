package x64

import (
	"encoding/binary"
	"fmt"
	"strings"

	"cub/ir"
	"cub/regalloc"
)

// allocRegs are the five callee-saved registers available to the allocator.
// RAX/RCX/RDX/RSI/RDI/R8-R11 are scratch registers used by instruction
// selection, the runtime and calls.
var allocRegs = []Reg{RBX, R12, R13, R14, R15}

// regEmitter is the instruction-selection target. textRegEmitter renders
// assembly text; directRegEmitter writes straight into an in-memory
// x64.Assembler without parsing text back.
type regEmitter interface {
	Data()
	Text()
	Label(name string)
	DataLabel(name string)
	Align(n int)
	Quad(v int64)
	Bytes(bs []byte)

	MovRI(dst Reg, imm int64)
	MovRR(dst, src Reg)
	MovRM(dst, base Reg, disp int32)
	MovMR(base Reg, disp int32, src Reg)
	MovRAbs(dst Reg, label string)
	MovAbsR(label string, src Reg)
	LeaRM(dst, base Reg, disp int32)
	LeaAbs(dst Reg, label string)
	AddRR(dst, src Reg)
	SubRR(dst, src Reg)
	ImulRR(dst, src Reg)
	Idiv(r Reg)
	Div(r Reg)
	Neg(r Reg)
	CmpRR(a, b Reg)
	TestRR(a, b Reg)
	XorRR(dst, src Reg)
	Setcc(c Cond)
	MovzxRAX_AL()
	Push(r Reg)
	Pop(r Reg)
	Call(label string)
	Jmp(label string)
	Jcc(c Cond, label string)
	Ret()
	Syscall()
	Cqo()
	Nop()
	UD2()
	SubRI(r Reg, imm int32)
	AddRI(r Reg, imm int32)
	CmpRI(r Reg, imm int32)
	ShlRI(r Reg, imm byte)
	Inc(r Reg)
	Dec(r Reg)
	MovByteMR(base Reg, disp int32, src Reg)
	MovByteMRI(base Reg, disp int32, imm byte)
	AddRI8(r Reg, imm byte)
}

// directRegEmitter writes instructions directly into an in-memory Assembler.
// The embedded *Assembler supplies every instruction method; only data
// helpers and section markers need small adapters.
type directRegEmitter struct {
	*Assembler
}

func (d *directRegEmitter) Data()       {}
func (d *directRegEmitter) Text()       {}
func (d *directRegEmitter) Align(n int) { d.AlignData(n) }
func (d *directRegEmitter) Quad(v int64) {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], uint64(v))
	d.AddData(b[:])
}
func (d *directRegEmitter) Bytes(bs []byte) { d.AddData(bs) }

// textRegEmitter renders the small assembly dialect consumed by asmtext.
type textRegEmitter struct {
	b strings.Builder
}

func (t *textRegEmitter) raw(format string, args ...interface{}) {
	fmt.Fprintf(&t.b, format, args...)
}
func (t *textRegEmitter) line(format string, args ...interface{}) {
	fmt.Fprintf(&t.b, "\t"+format+"\n", args...)
}
func (t *textRegEmitter) String() string { return t.b.String() }
func (t *textRegEmitter) Data()          { t.raw(".data\n") }
func (t *textRegEmitter) Text()          { t.raw(".text\n") }
func (t *textRegEmitter) Label(name string) {
	fmt.Fprintf(&t.b, "%s:\n", name)
}
func (t *textRegEmitter) DataLabel(name string) { t.Label(name) }
func (t *textRegEmitter) Align(n int)           { t.line(".align %d", n) }
func (t *textRegEmitter) Quad(v int64)          { t.line(".quad %d", v) }
func (t *textRegEmitter) Bytes(bs []byte) {
	if len(bs) == 0 {
		return
	}
	t.line(".bytes %s", byteList(bs))
}

func (t *textRegEmitter) MovRI(dst Reg, imm int64) { t.line("mov %s, %d", dst, imm) }
func (t *textRegEmitter) MovRR(dst, src Reg)       { t.line("mov %s, %s", dst, src) }
func (t *textRegEmitter) MovRM(dst, base Reg, disp int32) {
	t.line("mov %s, %s", dst, memOperand(base, disp))
}
func (t *textRegEmitter) MovMR(base Reg, disp int32, src Reg) {
	t.line("mov %s, %s", memOperand(base, disp), src)
}
func (t *textRegEmitter) MovRAbs(dst Reg, label string) { t.line("mov %s, [%s]", dst, label) }
func (t *textRegEmitter) MovAbsR(label string, src Reg) { t.line("mov [%s], %s", label, src) }
func (t *textRegEmitter) LeaRM(dst, base Reg, disp int32) {
	t.line("lea %s, %s", dst, memOperand(base, disp))
}
func (t *textRegEmitter) LeaAbs(dst Reg, label string) { t.line("lea %s, [%s]", dst, label) }
func (t *textRegEmitter) AddRR(dst, src Reg)           { t.line("add %s, %s", dst, src) }
func (t *textRegEmitter) SubRR(dst, src Reg)           { t.line("sub %s, %s", dst, src) }
func (t *textRegEmitter) ImulRR(dst, src Reg)          { t.line("imul %s, %s", dst, src) }
func (t *textRegEmitter) Idiv(r Reg)                   { t.line("idiv %s", r) }
func (t *textRegEmitter) Div(r Reg)                    { t.line("div %s", r) }
func (t *textRegEmitter) Neg(r Reg)                    { t.line("neg %s", r) }
func (t *textRegEmitter) CmpRR(a, b Reg)               { t.line("cmp %s, %s", a, b) }
func (t *textRegEmitter) TestRR(a, b Reg)              { t.line("test %s, %s", a, b) }
func (t *textRegEmitter) XorRR(dst, src Reg)           { t.line("xor %s, %s", dst, src) }
func (t *textRegEmitter) Setcc(c Cond)                 { t.line("%s al", setccName(c)) }
func (t *textRegEmitter) MovzxRAX_AL()                 { t.line("movzx rax, al") }
func (t *textRegEmitter) Push(r Reg)                   { t.line("push %s", r) }
func (t *textRegEmitter) Pop(r Reg)                    { t.line("pop %s", r) }
func (t *textRegEmitter) Call(label string)            { t.line("call %s", label) }
func (t *textRegEmitter) Jmp(label string)             { t.line("jmp %s", label) }
func (t *textRegEmitter) Jcc(c Cond, label string)     { t.line("%s %s", jccName(c), label) }
func (t *textRegEmitter) Ret()                         { t.line("ret") }
func (t *textRegEmitter) Syscall()                     { t.line("syscall") }
func (t *textRegEmitter) Cqo()                         { t.line("cqo") }
func (t *textRegEmitter) Nop()                         { t.line("nop") }
func (t *textRegEmitter) UD2()                         { t.line("ud2") }
func (t *textRegEmitter) SubRI(r Reg, imm int32)       { t.line("sub %s, %d", r, imm) }
func (t *textRegEmitter) AddRI(r Reg, imm int32)       { t.line("add %s, %d", r, imm) }
func (t *textRegEmitter) CmpRI(r Reg, imm int32)       { t.line("cmp %s, %d", r, imm) }
func (t *textRegEmitter) ShlRI(r Reg, imm byte)        { t.line("shl %s, %d", r, imm) }
func (t *textRegEmitter) Inc(r Reg)                    { t.line("inc %s", r) }
func (t *textRegEmitter) Dec(r Reg)                    { t.line("dec %s", r) }
func (t *textRegEmitter) MovByteMR(base Reg, disp int32, src Reg) {
	t.line("mov %s, %s", memOperand(base, disp), byteRegName(src))
}
func (t *textRegEmitter) MovByteMRI(base Reg, disp int32, imm byte) {
	t.line("movb %s, %d", memOperand(base, disp), imm)
}
func (t *textRegEmitter) AddRI8(r Reg, imm byte) {
	t.line("addb %s, %d", byteRegName(r), imm)
}

func memOperand(base Reg, disp int32) string {
	if disp == 0 {
		return fmt.Sprintf("[%s]", base)
	}
	return fmt.Sprintf("[%s%+d]", base, disp)
}

func byteRegName(r Reg) string {
	switch r {
	case RAX:
		return "al"
	case RDX:
		return "dl"
	case RCX:
		return "cl"
	case RBX:
		return "bl"
	case RSI:
		return "sil"
	case RDI:
		return "dil"
	}
	return fmt.Sprintf("%s?", r)
}

var condSuffix = map[Cond]string{
	E: "e", NE: "ne", L: "l", LE: "le", G: "g", GE: "ge",
	B: "b", BE: "be", A: "a", AE: "ae", S: "s", NS: "ns",
}

func jccName(c Cond) string   { return "j" + condSuffix[c] }
func setccName(c Cond) string { return "set" + condSuffix[c] }

func byteList(bs []byte) string {
	parts := make([]string, len(bs))
	for i, b := range bs {
		parts[i] = fmt.Sprintf("%d", b)
	}
	return strings.Join(parts, ", ")
}

// GenerateRegAsm emits a complete textual x86-64 assembly program from
// optimized IR and its register allocation. The text is intentionally a
// small, regular subset: it can be fed to the asmtext assembler and linked
// into an ELF executable.
func GenerateRegAsm(p *ir.Program, allocs []*regalloc.Result) (string, error) {
	e := &textRegEmitter{}
	if err := generateReg(e, p, allocs); err != nil {
		return "", err
	}
	return e.String(), nil
}

// GenerateRegAssembler emits the same program directly into an in-memory
// Assembler. It skips both assembly text and the asmtext parser.
func GenerateRegAssembler(p *ir.Program, allocs []*regalloc.Result) (*Assembler, error) {
	e := &directRegEmitter{Assembler: New()}
	if err := generateReg(e, p, allocs); err != nil {
		return nil, err
	}
	return e.Assembler, nil
}

func generateReg(e regEmitter, p *ir.Program, allocs []*regalloc.Result) error {
	if len(allocs) != len(p.Funcs) {
		return fmt.Errorf("internal: allocation count mismatch")
	}
	e.Data()
	for i := 0; i < p.Globals; i++ {
		e.DataLabel(globalLabel(i))
		e.Quad(0)
	}
	for i, s := range p.Strings {
		e.DataLabel(stringLabel(i))
		if len(s) > 0 {
			e.Bytes([]byte(s))
		}
	}
	e.DataLabel("newline")
	e.Bytes([]byte{'\n'})
	e.Align(8)
	e.DataLabel("heap_ptr")
	e.Quad(0)
	e.DataLabel("heap_end")
	e.Quad(0)
	e.Text()

	emitRegStart(e, p)
	emitRegRuntime(e)
	for i, f := range p.Funcs {
		if err := emitRegFunction(e, i, f, allocs[i], p.Strings); err != nil {
			return err
		}
	}
	return nil
}

func emitRegStart(e regEmitter, p *ir.Program) {
	e.Label("_start")
	e.MovRI(RAX, 9)
	e.XorRR(RDI, RDI)
	e.MovRI(RSI, heapBytes)
	e.MovRI(RDX, 3)
	e.MovRI(R10, 34)
	e.MovRI(R8, -1)
	e.XorRR(R9, R9)
	e.Syscall()
	e.MovAbsR("heap_ptr", RAX)
	e.MovRR(RBX, RAX)
	e.AddRI(RBX, heapBytes)
	e.MovAbsR("heap_end", RBX)
	e.Call(fnLabel(p.Init))
	e.Call(fnLabel(p.Main))
	e.MovRR(RDI, RAX)
	e.MovRI(RAX, 60)
	e.Syscall()
	e.UD2()
}

func emitRegRuntime(e regEmitter) {
	e.Label("__print_int")
	e.Push(RBP)
	e.MovRR(RBP, RSP)
	e.SubRI(RSP, 32)
	e.MovRR(RAX, RDI)
	e.LeaRM(RSI, RBP, -1)
	e.XorRR(RCX, RCX)
	e.XorRR(R8, R8)
	e.TestRR(RAX, RAX)
	e.Jcc(NS, "__pi_pos")
	e.MovRI(R8, 1)
	e.Neg(RAX)
	e.Label("__pi_pos")
	e.MovRI(R9, 10)
	e.Label("__pi_loop")
	e.XorRR(RDX, RDX)
	e.Div(R9)
	e.AddRI8(RDX, 48)
	e.Dec(RSI)
	e.MovByteMR(RSI, 0, RDX)
	e.Inc(RCX)
	e.TestRR(RAX, RAX)
	e.Jcc(NE, "__pi_loop")
	e.TestRR(R8, R8)
	e.Jcc(E, "__pi_write")
	e.Dec(RSI)
	e.MovByteMRI(RSI, 0, 45)
	e.Inc(RCX)
	e.Label("__pi_write")
	e.MovRR(RDX, RCX)
	e.MovRI(RAX, 1)
	e.MovRI(RDI, 1)
	e.Syscall()
	e.MovRR(RSP, RBP)
	e.Pop(RBP)
	e.Ret()

	e.Label("__alloc")
	e.Push(RBP)
	e.MovRR(RBP, RSP)
	e.TestRR(RDI, RDI)
	e.Jcc(NS, "__alloc_nonneg")
	e.MovRI(RDI, 1)
	e.MovRI(RAX, 60)
	e.Syscall()
	e.Label("__alloc_nonneg")
	e.MovRR(RAX, RDI)
	e.ShlRI(RAX, 3)
	e.MovRAbs(RCX, "heap_ptr")
	e.MovRR(RDX, RCX)
	e.AddRR(RDX, RAX)
	e.MovRAbs(R10, "heap_end")
	e.CmpRR(RDX, R10)
	e.Jcc(BE, "__alloc_ok")
	e.MovRI(RDI, 1)
	e.MovRI(RAX, 60)
	e.Syscall()
	e.Label("__alloc_ok")
	e.MovAbsR("heap_ptr", RDX)
	e.MovRR(RAX, RCX)
	e.MovRR(RSP, RBP)
	e.Pop(RBP)
	e.Ret()
}

func emitRegFunction(e regEmitter, fi int, f *ir.Func, alloc *regalloc.Result, stringsPool []string) error {
	used := make([]bool, len(allocRegs))
	for _, l := range alloc.Loc {
		if l.Reg >= 0 && l.Reg < len(allocRegs) {
			used[l.Reg] = true
		}
	}
	var saved []Reg
	for i, r := range allocRegs {
		if used[i] {
			saved = append(saved, r)
		}
	}
	saveArea := 8 * len(saved)
	localDisp := func(slot int) int { return -(saveArea + 8*(slot+1)) }
	spillDisp := func(idx int) int { return -(saveArea + 8*(f.NLocals+idx+1)) }
	frameSize := alignUp(saveArea+8*(f.NLocals+alloc.SpillCount), 16)

	fn := fnLabel(fi)
	labelOf := func(lab int) string { return fmt.Sprintf("L_%d_%d", fi, lab) }
	epilogue := fn + "_end"

	e.Label(fn)
	e.Push(RBP)
	e.MovRR(RBP, RSP)
	if frameSize > 0 {
		e.SubRI(RSP, int32(frameSize))
	}
	for i, r := range saved {
		e.MovMR(RBP, int32(-8*(i+1)), r)
	}
	// Copy incoming stack arguments into their local slots.
	for k := 0; k < f.NArgs; k++ {
		e.MovRM(RAX, RBP, int32(16+8*(f.NArgs-1-k)))
		e.MovMR(RBP, int32(localDisp(k)), RAX)
	}

	load := func(reg Reg, o ir.Operand) error {
		switch o.Kind {
		case ir.KConst:
			e.MovRI(reg, o.Imm)
		case ir.KTemp:
			if o.ID < 0 || o.ID >= len(alloc.Loc) {
				return fmt.Errorf("temp t%d has no allocation", o.ID)
			}
			l := alloc.Loc[o.ID]
			if l.Reg >= 0 {
				e.MovRR(reg, allocRegs[l.Reg])
			} else {
				e.MovRM(reg, RBP, int32(spillDisp(l.Spill)))
			}
		default:
			return fmt.Errorf("empty operand")
		}
		return nil
	}
	store := func(dst int, reg Reg) error {
		if dst < 0 || dst >= len(alloc.Loc) {
			return fmt.Errorf("destination t%d has no allocation", dst)
		}
		l := alloc.Loc[dst]
		if l.Reg >= 0 {
			e.MovRR(allocRegs[l.Reg], reg)
		} else {
			e.MovMR(RBP, int32(spillDisp(l.Spill)), reg)
		}
		return nil
	}
	setcc := func(c Cond) {
		e.Setcc(c)
		e.MovzxRAX_AL()
	}

	for _, in := range f.Instrs {
		switch in.Op {
		case ir.Nop:
		case ir.Copy:
			if err := load(RAX, in.A); err != nil {
				return err
			}
			if err := store(in.Dst, RAX); err != nil {
				return err
			}
		case ir.Neg:
			if err := load(RAX, in.A); err != nil {
				return err
			}
			e.Neg(RAX)
			if err := store(in.Dst, RAX); err != nil {
				return err
			}
		case ir.Not:
			if err := load(RAX, in.A); err != nil {
				return err
			}
			e.CmpRI(RAX, 0)
			setcc(E)
			if err := store(in.Dst, RAX); err != nil {
				return err
			}
		case ir.Add, ir.Sub, ir.Mul, ir.Div, ir.Mod,
			ir.Eq, ir.Ne, ir.Lt, ir.Le, ir.Gt, ir.Ge:
			if err := load(RAX, in.A); err != nil {
				return err
			}
			if err := load(RCX, in.B); err != nil {
				return err
			}
			switch in.Op {
			case ir.Add:
				e.AddRR(RAX, RCX)
			case ir.Sub:
				e.SubRR(RAX, RCX)
			case ir.Mul:
				e.ImulRR(RAX, RCX)
			case ir.Div, ir.Mod:
				e.Cqo()
				e.Idiv(RCX)
				if in.Op == ir.Mod {
					e.MovRR(RAX, RDX)
				}
			case ir.Eq:
				e.CmpRR(RAX, RCX)
				setcc(E)
			case ir.Ne:
				e.CmpRR(RAX, RCX)
				setcc(NE)
			case ir.Lt:
				e.CmpRR(RAX, RCX)
				setcc(L)
			case ir.Le:
				e.CmpRR(RAX, RCX)
				setcc(LE)
			case ir.Gt:
				e.CmpRR(RAX, RCX)
				setcc(G)
			case ir.Ge:
				e.CmpRR(RAX, RCX)
				setcc(GE)
			}
			if err := store(in.Dst, RAX); err != nil {
				return err
			}
		case ir.LoadLocal:
			e.MovRM(RAX, RBP, int32(localDisp(int(in.Imm))))
			if err := store(in.Dst, RAX); err != nil {
				return err
			}
		case ir.StoreLocal:
			if err := load(RAX, in.A); err != nil {
				return err
			}
			e.MovMR(RBP, int32(localDisp(int(in.Imm))), RAX)
		case ir.AddrLocal:
			e.LeaRM(RAX, RBP, int32(localDisp(int(in.Imm))))
			if err := store(in.Dst, RAX); err != nil {
				return err
			}
		case ir.LoadGlobal:
			e.MovRAbs(RAX, globalLabel(int(in.Imm)))
			if err := store(in.Dst, RAX); err != nil {
				return err
			}
		case ir.StoreGlobal:
			if err := load(RAX, in.A); err != nil {
				return err
			}
			e.MovAbsR(globalLabel(int(in.Imm)), RAX)
		case ir.AddrGlobal:
			e.LeaAbs(RAX, globalLabel(int(in.Imm)))
			if err := store(in.Dst, RAX); err != nil {
				return err
			}
		case ir.LoadInd:
			if err := load(RAX, in.A); err != nil {
				return err
			}
			e.MovRM(RAX, RAX, 0)
			if err := store(in.Dst, RAX); err != nil {
				return err
			}
		case ir.StoreInd:
			if err := load(RAX, in.A); err != nil {
				return err
			}
			if err := load(RCX, in.B); err != nil {
				return err
			}
			e.MovMR(RAX, 0, RCX)
		case ir.PtrAdd:
			if err := load(RAX, in.A); err != nil {
				return err
			}
			if err := load(RCX, in.B); err != nil {
				return err
			}
			e.ShlRI(RCX, 3)
			e.AddRR(RAX, RCX)
			if err := store(in.Dst, RAX); err != nil {
				return err
			}
		case ir.Label:
			e.Label(labelOf(int(in.Imm)))
		case ir.Jump:
			e.Jmp(labelOf(int(in.Imm)))
		case ir.JumpIfZero, ir.JumpIfNotZero:
			if err := load(RAX, in.A); err != nil {
				return err
			}
			e.CmpRI(RAX, 0)
			if in.Op == ir.JumpIfZero {
				e.Jcc(E, labelOf(int(in.Imm)))
			} else {
				e.Jcc(NE, labelOf(int(in.Imm)))
			}
		case ir.Call:
			for _, a := range in.Args {
				if err := load(RAX, a); err != nil {
					return err
				}
				e.Push(RAX)
			}
			e.Call(fnLabel(int(in.Imm)))
			if len(in.Args) > 0 {
				e.AddRI(RSP, int32(8*len(in.Args)))
			}
			if err := store(in.Dst, RAX); err != nil {
				return err
			}
		case ir.Return:
			if err := load(RAX, in.A); err != nil {
				return err
			}
			e.Jmp(epilogue)
		case ir.PrintInt, ir.PrintBool:
			if err := load(RDI, in.A); err != nil {
				return err
			}
			e.Call("__print_int")
			e.MovRI(RAX, 0)
			if err := store(in.Dst, RAX); err != nil {
				return err
			}
		case ir.PrintStr:
			idx := int(in.Imm)
			if idx < 0 || idx >= len(stringsPool) {
				return fmt.Errorf("bad string index %d", idx)
			}
			e.MovRI(RAX, 1)
			e.MovRI(RDI, 1)
			e.LeaAbs(RSI, stringLabel(idx))
			e.MovRI(RDX, int64(len(stringsPool[idx])))
			e.Syscall()
			e.MovRI(RAX, 0)
			if err := store(in.Dst, RAX); err != nil {
				return err
			}
		case ir.Println:
			e.MovRI(RAX, 1)
			e.MovRI(RDI, 1)
			e.LeaAbs(RSI, "newline")
			e.MovRI(RDX, 1)
			e.Syscall()
			e.MovRI(RAX, 0)
			if err := store(in.Dst, RAX); err != nil {
				return err
			}
		case ir.Alloc:
			if err := load(RDI, in.A); err != nil {
				return err
			}
			e.Call("__alloc")
			if err := store(in.Dst, RAX); err != nil {
				return err
			}
		default:
			return fmt.Errorf("cannot emit IR op %s", in.Op)
		}
	}

	e.Label(epilogue)
	for i, r := range saved {
		e.MovRM(r, RBP, int32(-8*(i+1)))
	}
	e.MovRR(RSP, RBP)
	e.Pop(RBP)
	e.Ret()
	return nil
}
