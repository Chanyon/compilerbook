// Package vm executes Cub bytecode. The operand stack and all local
// variables live in one flat []int64, so addresses are ordinary integers.
package vm

import (
	"fmt"
	"os"

	"cub/bytecode"
)

const (
	// MemSize is the size of the virtual memory in 64-bit cells.
	MemSize = 1 << 20
	// StackBase is where the call stack begins. The heap grows up from the
	// end of the globals and must never reach StackBase.
	StackBase = 1 << 19
)

type frame struct {
	retPC    int
	base     int
	callerSp int
	nlocals  int
}

// VM holds the state of a running program.
type VM struct {
	p      *bytecode.Program
	mem    []int64
	sp     int
	heap   int
	frames []frame
}

// Run executes the global initializer and then main.
func Run(p *bytecode.Program) (int, error) {
	if p.Globals > StackBase {
		return 0, fmt.Errorf("too many globals")
	}
	v := &VM{
		p:   p,
		mem: make([]int64, MemSize),
		sp:  StackBase,
		// Cell 0 is reserved for the null pointer, so globals live at 1..G.
		heap: p.Globals + 1,
	}
	if _, err := v.runFunc(p.Init); err != nil {
		return 0, err
	}
	if _, err := v.pop(); err != nil { // discard the initializer's return value
		return 0, err
	}
	r, err := v.runFunc(p.Main)
	if err != nil {
		return 0, err
	}
	return int(r), nil
}

func (v *VM) runFunc(idx int) (int64, error) {
	if idx < 0 || idx >= len(v.p.Funcs) {
		return 0, fmt.Errorf("bad function index %d", idx)
	}
	f := v.p.Funcs[idx]
	base := v.sp
	if base+f.NLocals > MemSize {
		return 0, fmt.Errorf("stack overflow")
	}
	v.sp = base + f.NLocals
	v.frames = append(v.frames, frame{retPC: -1, base: base, callerSp: base, nlocals: f.NLocals})
	return v.execute(f.Start)
}

func (v *VM) execute(pc int) (int64, error) {
	for {
		if pc < 0 || pc >= len(v.p.Code) {
			return 0, fmt.Errorf("bad program counter %d", pc)
		}
		in := v.p.Code[pc]
		pc++
		switch in.Op {
		case bytecode.Push:
			if err := v.push(in.A); err != nil {
				return 0, err
			}
		case bytecode.Pop:
			if _, err := v.pop(); err != nil {
				return 0, err
			}
		case bytecode.LoadLocal:
			f := v.top()
			if err := v.push(v.mem[f.base+int(in.A)]); err != nil {
				return 0, err
			}
		case bytecode.StoreLocal:
			x, err := v.pop()
			if err != nil {
				return 0, err
			}
			f := v.top()
			v.mem[f.base+int(in.A)] = x
		case bytecode.AddrLocal:
			f := v.top()
			if err := v.push(int64(f.base + int(in.A))); err != nil {
				return 0, err
			}
		case bytecode.LoadGlobal:
			if err := v.push(v.mem[int(in.A)+1]); err != nil {
				return 0, err
			}
		case bytecode.StoreGlobal:
			x, err := v.pop()
			if err != nil {
				return 0, err
			}
			v.mem[int(in.A)+1] = x
		case bytecode.AddrGlobal:
			if err := v.push(in.A + 1); err != nil {
				return 0, err
			}
		case bytecode.LoadInd:
			a, err := v.pop()
			if err != nil {
				return 0, err
			}
			if a == 0 || a < 0 || a >= int64(len(v.mem)) {
				return 0, fmt.Errorf("bad pointer %d", a)
			}
			if err := v.push(v.mem[int(a)]); err != nil {
				return 0, err
			}
		case bytecode.StoreInd:
			x, err := v.pop()
			if err != nil {
				return 0, err
			}
			a, err := v.pop()
			if err != nil {
				return 0, err
			}
			if a == 0 || a < 0 || a >= int64(len(v.mem)) {
				return 0, fmt.Errorf("bad pointer %d", a)
			}
			v.mem[int(a)] = x
		case bytecode.Add:
			x, y, err := v.bin()
			if err != nil {
				return 0, err
			}
			if err := v.push(x + y); err != nil {
				return 0, err
			}
		case bytecode.Sub:
			x, y, err := v.bin()
			if err != nil {
				return 0, err
			}
			if err := v.push(x - y); err != nil {
				return 0, err
			}
		case bytecode.Mul:
			x, y, err := v.bin()
			if err != nil {
				return 0, err
			}
			if err := v.push(x * y); err != nil {
				return 0, err
			}
		case bytecode.Div:
			x, y, err := v.bin()
			if err != nil {
				return 0, err
			}
			if y == 0 {
				return 0, fmt.Errorf("division by zero")
			}
			if err := v.push(x / y); err != nil {
				return 0, err
			}
		case bytecode.Mod:
			x, y, err := v.bin()
			if err != nil {
				return 0, err
			}
			if y == 0 {
				return 0, fmt.Errorf("division by zero")
			}
			if err := v.push(x % y); err != nil {
				return 0, err
			}
		case bytecode.Neg:
			x, err := v.pop()
			if err != nil {
				return 0, err
			}
			if err := v.push(-x); err != nil {
				return 0, err
			}
		case bytecode.Not:
			x, err := v.pop()
			if err != nil {
				return 0, err
			}
			if x == 0 {
				if err := v.push(1); err != nil {
					return 0, err
				}
			} else if err := v.push(0); err != nil {
				return 0, err
			}
		case bytecode.Eq, bytecode.Ne, bytecode.Lt, bytecode.Le, bytecode.Gt, bytecode.Ge:
			x, y, err := v.bin()
			if err != nil {
				return 0, err
			}
			var b bool
			switch in.Op {
			case bytecode.Eq:
				b = x == y
			case bytecode.Ne:
				b = x != y
			case bytecode.Lt:
				b = x < y
			case bytecode.Le:
				b = x <= y
			case bytecode.Gt:
				b = x > y
			case bytecode.Ge:
				b = x >= y
			}
			if b {
				if err := v.push(1); err != nil {
					return 0, err
				}
			} else if err := v.push(0); err != nil {
				return 0, err
			}
		case bytecode.Jmp:
			pc = int(in.A)
		case bytecode.Jz:
			x, err := v.pop()
			if err != nil {
				return 0, err
			}
			if x == 0 {
				pc = int(in.A)
			}
		case bytecode.Jnz:
			x, err := v.pop()
			if err != nil {
				return 0, err
			}
			if x != 0 {
				pc = int(in.A)
			}
		case bytecode.Call:
			fi := int(in.A)
			if fi < 0 || fi >= len(v.p.Funcs) {
				return 0, fmt.Errorf("bad function index %d", fi)
			}
			f := v.p.Funcs[fi]
			nargs := int(in.B)
			if nargs != f.NArgs {
				return 0, fmt.Errorf("calling %s with %d args, want %d", f.Name, nargs, f.NArgs)
			}
			if v.sp < nargs {
				return 0, fmt.Errorf("stack underflow in call")
			}
			base := v.sp
			copy(v.mem[base:base+nargs], v.mem[base-nargs:base])
			if base+f.NLocals > MemSize {
				return 0, fmt.Errorf("stack overflow")
			}
			v.sp = base + f.NLocals
			v.frames = append(v.frames, frame{
				retPC: pc, base: base, callerSp: base - nargs, nlocals: f.NLocals,
			})
			pc = f.Start
		case bytecode.Ret:
			r, err := v.pop()
			if err != nil {
				return 0, err
			}
			f := v.frames[len(v.frames)-1]
			v.frames = v.frames[:len(v.frames)-1]
			v.sp = f.callerSp
			if err := v.push(r); err != nil {
				return 0, err
			}
			if f.retPC < 0 {
				return r, nil
			}
			pc = f.retPC
		case bytecode.PrintInt:
			x, err := v.pop()
			if err != nil {
				return 0, err
			}
			fmt.Fprintf(os.Stdout, "%d", x)
			if err := v.push(0); err != nil {
				return 0, err
			}
		case bytecode.PrintBool:
			x, err := v.pop()
			if err != nil {
				return 0, err
			}
			if x != 0 {
				fmt.Fprint(os.Stdout, "1")
			} else {
				fmt.Fprint(os.Stdout, "0")
			}
			if err := v.push(0); err != nil {
				return 0, err
			}
		case bytecode.PrintStr:
			if in.A < 0 || int(in.A) >= len(v.p.Strings) {
				return 0, fmt.Errorf("bad string index %d", in.A)
			}
			fmt.Fprint(os.Stdout, v.p.Strings[in.A])
			if err := v.push(0); err != nil {
				return 0, err
			}
		case bytecode.Println:
			fmt.Fprint(os.Stdout, "\n")
			if err := v.push(0); err != nil {
				return 0, err
			}
		case bytecode.Alloc:
			n, err := v.pop()
			if err != nil {
				return 0, err
			}
			if n < 0 || v.heap+int(n) > StackBase {
				return 0, fmt.Errorf("out of heap memory")
			}
			addr := int64(v.heap)
			v.heap += int(n)
			if err := v.push(addr); err != nil {
				return 0, err
			}
		case bytecode.PtrAdd:
			x, y, err := v.bin()
			if err != nil {
				return 0, err
			}
			if err := v.push(x + y); err != nil {
				return 0, err
			}
		default:
			return 0, fmt.Errorf("unknown opcode %s", in.Op)
		}
	}
}

func (v *VM) top() frame { return v.frames[len(v.frames)-1] }

func (v *VM) push(x int64) error {
	if v.sp >= len(v.mem) {
		return fmt.Errorf("stack overflow")
	}
	v.mem[v.sp] = x
	v.sp++
	return nil
}

func (v *VM) pop() (int64, error) {
	if v.sp <= 0 {
		return 0, fmt.Errorf("stack underflow")
	}
	v.sp--
	return v.mem[v.sp], nil
}

func (v *VM) bin() (int64, int64, error) {
	y, err := v.pop()
	if err != nil {
		return 0, 0, err
	}
	x, err := v.pop()
	if err != nil {
		return 0, 0, err
	}
	return x, y, nil
}
