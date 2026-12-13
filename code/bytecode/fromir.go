package bytecode

import (
	"fmt"

	"cub/ir"
)

type jumpFix struct {
	pc    int
	label int
}

// CompileIR lowers optimized three-address IR to the stack bytecode format
// used by the VM and the x64 backend. Temps are allocated in extra local
// slots after the source-level locals.
func CompileIR(p *ir.Program) (*Program, error) {
	out := &Program{
		Globals: p.Globals,
		Strings: p.Strings,
		Init:    p.Init,
		Main:    p.Main,
	}
	for _, f := range p.Funcs {
		info := &FuncInfo{
			Name: f.Name, Start: len(out.Code),
			NArgs: f.NArgs, NLocals: f.NLocals + f.TempCount,
		}
		labelPC := map[int]int{}
		var fixups []jumpFix

		emit := func(op Op, a, b int64) int {
			out.Code = append(out.Code, Instr{Op: op, A: a, B: b})
			return len(out.Code) - 1
		}
		slot := func(temp int) int64 { return int64(f.NLocals + temp) }
		load := func(o ir.Operand) error {
			switch o.Kind {
			case ir.KConst:
				emit(Push, o.Imm, 0)
			case ir.KTemp:
				emit(LoadLocal, slot(o.ID), 0)
			default:
				return fmt.Errorf("internal: empty operand")
			}
			return nil
		}
		store := func(temp int) { emit(StoreLocal, slot(temp), 0) }

		for _, in := range f.Instrs {
			switch in.Op {
			case ir.Nop:
				// optimized away
			case ir.Copy:
				if err := load(in.A); err != nil {
					return nil, err
				}
				store(in.Dst)
			case ir.Neg, ir.Not:
				if err := load(in.A); err != nil {
					return nil, err
				}
				if in.Op == ir.Neg {
					emit(Neg, 0, 0)
				} else {
					emit(Not, 0, 0)
				}
				store(in.Dst)
			case ir.Add, ir.Sub, ir.Mul, ir.Div, ir.Mod,
				ir.Eq, ir.Ne, ir.Lt, ir.Le, ir.Gt, ir.Ge:
				if err := load(in.A); err != nil {
					return nil, err
				}
				if err := load(in.B); err != nil {
					return nil, err
				}
				op, ok := bcBin(in.Op)
				if !ok {
					return nil, fmt.Errorf("internal: bad binary op %s", in.Op)
				}
				emit(op, 0, 0)
				store(in.Dst)
			case ir.LoadLocal:
				emit(LoadLocal, in.Imm, 0)
				store(in.Dst)
			case ir.StoreLocal:
				if err := load(in.A); err != nil {
					return nil, err
				}
				emit(StoreLocal, in.Imm, 0)
			case ir.AddrLocal:
				emit(AddrLocal, in.Imm, 0)
				store(in.Dst)
			case ir.LoadGlobal:
				emit(LoadGlobal, in.Imm, 0)
				store(in.Dst)
			case ir.StoreGlobal:
				if err := load(in.A); err != nil {
					return nil, err
				}
				emit(StoreGlobal, in.Imm, 0)
			case ir.AddrGlobal:
				emit(AddrGlobal, in.Imm, 0)
				store(in.Dst)
			case ir.LoadInd:
				if err := load(in.A); err != nil {
					return nil, err
				}
				emit(LoadInd, 0, 0)
				store(in.Dst)
			case ir.StoreInd:
				if err := load(in.A); err != nil {
					return nil, err
				}
				if err := load(in.B); err != nil {
					return nil, err
				}
				emit(StoreInd, 0, 0)
			case ir.PtrAdd:
				if err := load(in.A); err != nil {
					return nil, err
				}
				if err := load(in.B); err != nil {
					return nil, err
				}
				emit(PtrAdd, 0, 0)
				store(in.Dst)
			case ir.Label:
				labelPC[int(in.Imm)] = len(out.Code)
			case ir.Jump:
				pc := emit(Jmp, 0, 0)
				fixups = append(fixups, jumpFix{pc: pc, label: int(in.Imm)})
			case ir.JumpIfZero, ir.JumpIfNotZero:
				if err := load(in.A); err != nil {
					return nil, err
				}
				op := Jz
				if in.Op == ir.JumpIfNotZero {
					op = Jnz
				}
				pc := emit(op, 0, 0)
				fixups = append(fixups, jumpFix{pc: pc, label: int(in.Imm)})
			case ir.Call:
				for _, a := range in.Args {
					if err := load(a); err != nil {
						return nil, err
					}
				}
				emit(Call, in.Imm, int64(len(in.Args)))
				store(in.Dst)
			case ir.Return:
				if err := load(in.A); err != nil {
					return nil, err
				}
				emit(Ret, 0, 0)
			case ir.PrintInt, ir.PrintBool:
				if err := load(in.A); err != nil {
					return nil, err
				}
				op := PrintInt
				if in.Op == ir.PrintBool {
					op = PrintBool
				}
				emit(op, 0, 0)
				store(in.Dst)
			case ir.PrintStr:
				emit(PrintStr, in.Imm, 0)
				store(in.Dst)
			case ir.Println:
				emit(Println, 0, 0)
				store(in.Dst)
			case ir.Alloc:
				if err := load(in.A); err != nil {
					return nil, err
				}
				emit(Alloc, 0, 0)
				store(in.Dst)
			default:
				return nil, fmt.Errorf("internal: cannot lower IR op %s", in.Op)
			}
		}
		for _, fx := range fixups {
			pc, ok := labelPC[fx.label]
			if !ok {
				return nil, fmt.Errorf("%s: undefined IR label L%d", f.Name, fx.label)
			}
			out.Code[fx.pc].A = int64(pc)
		}
		out.Funcs = append(out.Funcs, info)
	}
	return out, nil
}

func bcBin(op ir.Op) (Op, bool) {
	switch op {
	case ir.Add:
		return Add, true
	case ir.Sub:
		return Sub, true
	case ir.Mul:
		return Mul, true
	case ir.Div:
		return Div, true
	case ir.Mod:
		return Mod, true
	case ir.Eq:
		return Eq, true
	case ir.Ne:
		return Ne, true
	case ir.Lt:
		return Lt, true
	case ir.Le:
		return Le, true
	case ir.Gt:
		return Gt, true
	case ir.Ge:
		return Ge, true
	}
	return 0, false
}
