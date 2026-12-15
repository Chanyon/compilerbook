package x64

import (
	"encoding/binary"
	"fmt"

	"cub/bytecode"
)

const (
	elfBase   = int64(0x400000)
	codeFile  = 0x1000
	heapBytes = 64 << 20
)

func alignUp(n, a int) int { return (n + a - 1) &^ (a - 1) }

func fnLabel(i int) string     { return fmt.Sprintf("fn_%d", i) }
func globalLabel(i int) string { return fmt.Sprintf("g_%d", i) }
func stringLabel(i int) string { return fmt.Sprintf("str_%d", i) }

// BuildELF compiles bytecode to a statically linked x86-64 ELF executable.
func BuildELF(p *bytecode.Program) ([]byte, error) {
	a := New()

	// Data segment: globals, string literals, a newline, and heap bookkeeping.
	for i := 0; i < p.Globals; i++ {
		a.AlignData(8)
		a.DataLabel(globalLabel(i))
		a.AddData(make([]byte, 8))
	}
	for i, s := range p.Strings {
		a.DataLabel(stringLabel(i))
		a.AddData([]byte(s))
	}
	a.DataLabel("newline")
	a.AddData([]byte{'\n'})
	a.AlignData(8)
	a.DataLabel("heap_ptr")
	a.AddData(make([]byte, 8))
	a.DataLabel("heap_end")
	a.AddData(make([]byte, 8))

	emitStart(a, p)
	emitPrintInt(a)
	emitAlloc(a)
	emitFunctions(a, p)
	return LinkELF(a, "_start")
}

// LinkELF lays out an assembler's code and data blocks as one static ELF
// executable. entryLabel names the code label where the kernel should start.
func LinkELF(a *Assembler, entryLabel string) ([]byte, error) {
	entryOff, ok := a.labels[entryLabel]
	if !ok {
		return nil, fmt.Errorf("undefined entry label %q", entryLabel)
	}
	codeLen := len(a.Code())
	dataOff := codeFile + alignUp(codeLen, 8)
	codeBase := elfBase + codeFile
	dataBase := elfBase + int64(dataOff)
	code, err := a.Link(codeBase, dataBase)
	if err != nil {
		return nil, err
	}
	data := a.Data()
	total := dataOff + len(data)
	file := make([]byte, total)
	writeELFHeader(file, int64(total), codeBase+int64(entryOff))
	copy(file[codeFile:], code)
	copy(file[dataOff:], data)
	return file, nil
}

func emitStart(a *Assembler, p *bytecode.Program) {
	a.Label("_start")
	// Reserve a 64 MiB anonymous mapping for the bump allocator.
	a.MovRI(RAX, 9) // SYS_mmap
	a.XorRR(RDI, RDI)
	a.MovRI(RSI, heapBytes)
	a.MovRI(RDX, 3)    // PROT_READ | PROT_WRITE
	a.MovRI(R10, 0x22) // MAP_PRIVATE | MAP_ANONYMOUS
	a.MovRI(R8, -1)    // fd
	a.XorRR(R9, R9)    // offset
	a.Syscall()
	a.MovAbsR("heap_ptr", RAX)
	a.MovRR(RBX, RAX)
	a.AddRI(RBX, heapBytes)
	a.MovAbsR("heap_end", RBX)

	a.Call(fnLabel(p.Init))
	a.Call(fnLabel(p.Main))
	a.MovRR(RDI, RAX)
	a.MovRI(RAX, 60) // SYS_exit
	a.Syscall()
	a.UD2()
}

// emitPrintInt writes a signed 64-bit integer in decimal without libc.
func emitPrintInt(a *Assembler) {
	a.Label("__print_int")
	a.Push(RBP)
	a.MovRR(RBP, RSP)
	a.SubRI(RSP, 32)
	a.MovRR(RAX, RDI)
	a.LeaRM(RSI, RBP, -1)
	a.XorRR(RCX, RCX)
	a.XorRR(R8, R8)
	a.TestRR(RAX, RAX)
	a.Jcc(NS, "__pi_pos")
	a.MovRI(R8, 1)
	a.Neg(RAX)
	a.Label("__pi_pos")
	a.MovRI(R9, 10)
	a.Label("__pi_loop")
	a.XorRR(RDX, RDX)
	a.Div(R9)
	a.AddRI8(RDX, '0')
	a.Dec(RSI)
	a.MovByteMR(RSI, 0, RDX)
	a.Inc(RCX)
	a.TestRR(RAX, RAX)
	a.Jcc(NE, "__pi_loop")
	a.TestRR(R8, R8)
	a.Jcc(E, "__pi_write")
	a.Dec(RSI)
	a.MovByteMRI(RSI, 0, '-')
	a.Inc(RCX)
	a.Label("__pi_write")
	a.MovRR(RDX, RCX)
	a.MovRI(RAX, 1) // SYS_write
	a.MovRI(RDI, 1) // stdout
	a.Syscall()
	a.MovRR(RSP, RBP)
	a.Pop(RBP)
	a.Ret()
}

// emitAlloc is a bump allocator: rdi = number of 8-byte cells, rax = address.
func emitAlloc(a *Assembler) {
	a.Label("__alloc")
	a.Push(RBP)
	a.MovRR(RBP, RSP)
	a.TestRR(RDI, RDI)
	a.Jcc(NS, "__alloc_nonneg")
	a.MovRI(RDI, 1)
	a.MovRI(RAX, 60)
	a.Syscall()
	a.Label("__alloc_nonneg")
	a.MovRR(RAX, RDI)
	a.ShlRI(RAX, 3)
	a.MovRAbs(RCX, "heap_ptr")
	a.MovRR(RDX, RCX)
	a.AddRR(RDX, RAX)
	a.MovRAbs(R10, "heap_end")
	a.CmpRR(RDX, R10)
	a.Jcc(BE, "__alloc_ok")
	a.MovRI(RDI, 1)
	a.MovRI(RAX, 60)
	a.Syscall()
	a.Label("__alloc_ok")
	a.MovAbsR("heap_ptr", RDX)
	a.MovRR(RAX, RCX)
	a.MovRR(RSP, RBP)
	a.Pop(RBP)
	a.Ret()
}

func emitFunctions(a *Assembler, p *bytecode.Program) {
	for i, f := range p.Funcs {
		end := len(p.Code)
		if i+1 < len(p.Funcs) {
			end = p.Funcs[i+1].Start
		}
		a.Label(fnLabel(i))
		frameSize := alignUp(8*f.NLocals, 16)
		a.Push(RBP)
		a.MovRR(RBP, RSP)
		if frameSize > 0 {
			a.SubRI(RSP, int32(frameSize))
		}
		for k := 0; k < f.NArgs; k++ {
			a.MovRM(RAX, RBP, int32(16+8*(f.NArgs-1-k)))
			a.MovMR(RBP, int32(-8*(k+1)), RAX)
		}
		for pc := f.Start; pc < end; pc++ {
			a.Label(fmt.Sprintf("L_%d", pc))
			emitInstr(a, p, p.Code[pc])
		}
	}
}

func emitInstr(a *Assembler, p *bytecode.Program, in bytecode.Instr) {
	switch in.Op {
	case bytecode.Push:
		a.MovRI(RAX, in.A)
		a.Push(RAX)
	case bytecode.Pop:
		a.AddRI(RSP, 8)
	case bytecode.LoadLocal:
		a.MovRM(RAX, RBP, -8*int32(in.A+1))
		a.Push(RAX)
	case bytecode.StoreLocal:
		a.Pop(RAX)
		a.MovMR(RBP, -8*int32(in.A+1), RAX)
	case bytecode.AddrLocal:
		a.LeaRM(RAX, RBP, -8*int32(in.A+1))
		a.Push(RAX)
	case bytecode.LoadGlobal:
		a.MovRAbs(RAX, globalLabel(int(in.A)))
		a.Push(RAX)
	case bytecode.StoreGlobal:
		a.Pop(RAX)
		a.MovAbsR(globalLabel(int(in.A)), RAX)
	case bytecode.AddrGlobal:
		a.LeaAbs(RAX, globalLabel(int(in.A)))
		a.Push(RAX)
	case bytecode.LoadInd:
		a.Pop(RAX)
		a.MovRM(RAX, RAX, 0)
		a.Push(RAX)
	case bytecode.StoreInd:
		a.Pop(RAX)
		a.Pop(RCX)
		a.MovMR(RCX, 0, RAX)
	case bytecode.Add:
		a.Pop(RCX)
		a.Pop(RAX)
		a.AddRR(RAX, RCX)
		a.Push(RAX)
	case bytecode.Sub:
		a.Pop(RCX)
		a.Pop(RAX)
		a.SubRR(RAX, RCX)
		a.Push(RAX)
	case bytecode.Mul:
		a.Pop(RCX)
		a.Pop(RAX)
		a.ImulRR(RAX, RCX)
		a.Push(RAX)
	case bytecode.Div, bytecode.Mod:
		a.Pop(RCX)
		a.Pop(RAX)
		a.Cqo()
		a.Idiv(RCX)
		if in.Op == bytecode.Div {
			a.Push(RAX)
		} else {
			a.Push(RDX)
		}
	case bytecode.Neg:
		a.Pop(RAX)
		a.Neg(RAX)
		a.Push(RAX)
	case bytecode.Not:
		a.Pop(RAX)
		a.CmpRI(RAX, 0)
		a.Setcc(E)
		a.MovzxRAX_AL()
		a.Push(RAX)
	case bytecode.Eq, bytecode.Ne, bytecode.Lt, bytecode.Le, bytecode.Gt, bytecode.Ge:
		a.Pop(RCX)
		a.Pop(RAX)
		a.CmpRR(RAX, RCX)
		var cc Cond
		switch in.Op {
		case bytecode.Eq:
			cc = E
		case bytecode.Ne:
			cc = NE
		case bytecode.Lt:
			cc = L
		case bytecode.Le:
			cc = LE
		case bytecode.Gt:
			cc = G
		case bytecode.Ge:
			cc = GE
		}
		a.Setcc(cc)
		a.MovzxRAX_AL()
		a.Push(RAX)
	case bytecode.Jmp:
		a.Jmp(fmt.Sprintf("L_%d", in.A))
	case bytecode.Jz:
		a.Pop(RAX)
		a.CmpRI(RAX, 0)
		a.Jcc(E, fmt.Sprintf("L_%d", in.A))
	case bytecode.Jnz:
		a.Pop(RAX)
		a.CmpRI(RAX, 0)
		a.Jcc(NE, fmt.Sprintf("L_%d", in.A))
	case bytecode.Call:
		a.Call(fnLabel(int(in.A)))
		if in.B > 0 {
			a.AddRI(RSP, int32(8*in.B))
		}
		a.Push(RAX)
	case bytecode.Ret:
		a.Pop(RAX)
		a.MovRR(RSP, RBP)
		a.Pop(RBP)
		a.Ret()
	case bytecode.PrintInt, bytecode.PrintBool:
		a.Pop(RDI)
		a.Call("__print_int")
		a.MovRI(RAX, 0)
		a.Push(RAX)
	case bytecode.PrintStr:
		idx := int(in.A)
		a.MovRI(RAX, 1)
		a.MovRI(RDI, 1)
		a.LeaAbs(RSI, stringLabel(idx))
		a.MovRI(RDX, int64(len(p.Strings[idx])))
		a.Syscall()
		a.MovRI(RAX, 0)
		a.Push(RAX)
	case bytecode.Println:
		a.MovRI(RAX, 1)
		a.MovRI(RDI, 1)
		a.LeaAbs(RSI, "newline")
		a.MovRI(RDX, 1)
		a.Syscall()
		a.MovRI(RAX, 0)
		a.Push(RAX)
	case bytecode.Alloc:
		a.Pop(RDI)
		a.Call("__alloc")
		a.Push(RAX)
	case bytecode.PtrAdd:
		a.Pop(RCX)
		a.Pop(RAX)
		a.ShlRI(RCX, 3)
		a.AddRR(RAX, RCX)
		a.Push(RAX)
	default:
		a.UD2()
	}
}

func writeELFHeader(file []byte, total int64, entry int64) {
	copy(file[0:4], []byte{0x7F, 'E', 'L', 'F'})
	file[4] = 2 // ELFCLASS64
	file[5] = 1 // ELFDATA2LSB
	file[6] = 1 // EV_CURRENT
	file[7] = 0 // System V ABI
	put16 := func(off int, v uint16) { binary.LittleEndian.PutUint16(file[off:], v) }
	put32 := func(off int, v uint32) { binary.LittleEndian.PutUint32(file[off:], v) }
	put64 := func(off int, v uint64) { binary.LittleEndian.PutUint64(file[off:], v) }

	put16(16, 2)  // ET_EXEC
	put16(18, 62) // EM_X86_64
	put32(20, 1)  // EV_CURRENT
	put64(24, uint64(entry))
	put64(32, 64) // e_phoff
	put64(40, 0)  // e_shoff
	put32(48, 0)  // e_flags
	put16(52, 64) // e_ehsize
	put16(54, 56) // e_phentsize
	put16(56, 1)  // e_phnum
	put16(58, 0)  // e_shentsize
	put16(60, 0)  // e_shnum
	put16(62, 0)  // e_shstrndx

	put32(64, 1)               // PT_LOAD
	put32(68, 7)               // PF_R | PF_W | PF_X
	put64(72, 0)               // p_offset
	put64(80, uint64(elfBase)) // p_vaddr
	put64(88, uint64(elfBase)) // p_paddr
	put64(96, uint64(total))   // p_filesz
	put64(104, uint64(total))  // p_memsz
	put64(112, 0x1000)         // p_align
}
