// Package x64 contains a small x86-64 assembler and the bytecode-to-x64
// code generator.
package x64

import (
	"encoding/binary"
	"fmt"
)

// Reg is a 64-bit general purpose register.
type Reg int

const (
	RAX Reg = iota
	RCX
	RDX
	RBX
	RSP
	RBP
	RSI
	RDI
	R8
	R9
	R10
	R11
	R12
	R13
	R14
	R15
)

var regNames = [...]string{
	"rax", "rcx", "rdx", "rbx", "rsp", "rbp", "rsi", "rdi",
	"r8", "r9", "r10", "r11", "r12", "r13", "r14", "r15",
}

func (r Reg) String() string { return regNames[r] }

// Condition codes for Setcc and Jcc.
type Cond int

const (
	O  Cond = 0
	NO Cond = 1
	B  Cond = 2
	AE Cond = 3
	E  Cond = 4
	NE Cond = 5
	BE Cond = 6
	A  Cond = 7
	S  Cond = 8
	NS Cond = 9
	L  Cond = 12
	GE Cond = 13
	LE Cond = 14
	G  Cond = 15
)

type fixKind uint8

const (
	fixRel32 fixKind = iota
	fixAbs32
)

type fixup struct {
	at    int
	label string
	kind  fixKind
}

// Assembler builds machine code and a data block with symbolic labels.
type Assembler struct {
	code       []byte
	data       []byte
	labels     map[string]int
	dataLabels map[string]int
	fixups     []fixup
}

func New() *Assembler {
	return &Assembler{
		labels:     map[string]int{},
		dataLabels: map[string]int{},
	}
}

func (a *Assembler) Code() []byte { return a.code }
func (a *Assembler) Data() []byte { return a.data }

// Label records the current code offset.
func (a *Assembler) Label(name string) { a.labels[name] = len(a.code) }

// DataLabel records the current data offset.
func (a *Assembler) DataLabel(name string) { a.dataLabels[name] = len(a.data) }

// AddData appends bytes to the data block.
func (a *Assembler) AddData(b []byte) { a.data = append(a.data, b...) }

// AlignData pads the data block with zero bytes.
func (a *Assembler) AlignData(n int) {
	for len(a.data)%n != 0 {
		a.data = append(a.data, 0)
	}
}

func (a *Assembler) byte(b byte) { a.code = append(a.code, b) }

func (a *Assembler) bytes(b ...byte) { a.code = append(a.code, b...) }

func (a *Assembler) dword(v uint32) {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], v)
	a.code = append(a.code, b[:]...)
}

func (a *Assembler) rex(w bool, reg, index, rm int) {
	r := 0x40
	if w {
		r |= 8
	}
	if reg&8 != 0 {
		r |= 4
	}
	if index&8 != 0 {
		r |= 2
	}
	if rm&8 != 0 {
		r |= 1
	}
	if r != 0x40 {
		a.byte(byte(r))
	}
}

func (a *Assembler) modrmReg(reg, rm int) {
	a.byte(byte(0xC0 | ((reg & 7) << 3) | (rm & 7)))
}

// modrmMem emits ModRM/SIB/displacement for [base+disp]. base < 0 means
// absolute disp32 addressing.
func (a *Assembler) modrmMem(reg, base int, disp int32) {
	if base < 0 {
		a.byte(byte(((reg & 7) << 3) | 4))
		a.byte(0x25) // SIB: no index, disp32
		a.dword(uint32(disp))
		return
	}
	rm := base & 7
	mod := 0
	switch {
	case disp == 0 && rm != 5:
		mod = 0
	case disp >= -128 && disp <= 127:
		mod = 1
	default:
		mod = 2
	}
	a.byte(byte((mod << 6) | ((reg & 7) << 3) | rm))
	if rm == 4 {
		a.byte(0x24) // SIB: no index, base = rsp/r12
	}
	if mod == 1 {
		a.byte(byte(disp))
	} else if mod == 2 {
		a.dword(uint32(disp))
	}
}

func (a *Assembler) absFixup(label string) {
	a.fixups = append(a.fixups, fixup{at: len(a.code), label: label, kind: fixAbs32})
	a.dword(0)
}

func (a *Assembler) relFixup(label string) {
	a.fixups = append(a.fixups, fixup{at: len(a.code), label: label, kind: fixRel32})
	a.dword(0)
}

func (a *Assembler) Push(r Reg) {
	if r >= R8 {
		a.byte(0x41)
	}
	a.byte(byte(0x50 + (r & 7)))
}

func (a *Assembler) Pop(r Reg) {
	if r >= R8 {
		a.byte(0x41)
	}
	a.byte(byte(0x58 + (r & 7)))
}

func (a *Assembler) MovRI(dst Reg, imm int64) {
	a.rex(true, 0, 0, int(dst))
	a.byte(byte(0xB8 + (dst & 7)))
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], uint64(imm))
	a.code = append(a.code, b[:]...)
}

func (a *Assembler) MovRR(dst, src Reg) {
	a.rex(true, int(src), 0, int(dst))
	a.byte(0x89)
	a.modrmReg(int(src), int(dst))
}

func (a *Assembler) MovRM(dst Reg, base Reg, disp int32) {
	a.rex(true, int(dst), 0, int(base))
	a.byte(0x8B)
	a.modrmMem(int(dst), int(base), disp)
}

func (a *Assembler) MovMR(base Reg, disp int32, src Reg) {
	a.rex(true, int(src), 0, int(base))
	a.byte(0x89)
	a.modrmMem(int(src), int(base), disp)
}

func (a *Assembler) LeaRM(dst Reg, base Reg, disp int32) {
	a.rex(true, int(dst), 0, int(base))
	a.byte(0x8D)
	a.modrmMem(int(dst), int(base), disp)
}

func (a *Assembler) MovRAbs(dst Reg, label string) {
	a.rex(true, int(dst), 0, 0)
	a.byte(0x8B)
	a.byte(byte(((dst & 7) << 3) | 4))
	a.byte(0x25)
	a.absFixup(label)
}

func (a *Assembler) MovAbsR(label string, src Reg) {
	a.rex(true, int(src), 0, 0)
	a.byte(0x89)
	a.byte(byte(((src & 7) << 3) | 4))
	a.byte(0x25)
	a.absFixup(label)
}

func (a *Assembler) LeaAbs(dst Reg, label string) {
	a.rex(true, int(dst), 0, 0)
	a.byte(0x8D)
	a.byte(byte(((dst & 7) << 3) | 4))
	a.byte(0x25)
	a.absFixup(label)
}

func (a *Assembler) AddRR(dst, src Reg) {
	a.rex(true, int(src), 0, int(dst))
	a.byte(0x01)
	a.modrmReg(int(src), int(dst))
}

func (a *Assembler) SubRR(dst, src Reg) {
	a.rex(true, int(src), 0, int(dst))
	a.byte(0x29)
	a.modrmReg(int(src), int(dst))
}

func (a *Assembler) ImulRR(dst, src Reg) {
	a.rex(true, int(dst), 0, int(src))
	a.bytes(0x0F, 0xAF)
	a.modrmReg(int(dst), int(src))
}

func (a *Assembler) Idiv(r Reg) {
	a.rex(true, 0, 0, int(r))
	a.byte(0xF7)
	a.modrmReg(7, int(r))
}

func (a *Assembler) Div(r Reg) {
	a.rex(true, 0, 0, int(r))
	a.byte(0xF7)
	a.modrmReg(6, int(r))
}

func (a *Assembler) Neg(r Reg) {
	a.rex(true, 0, 0, int(r))
	a.byte(0xF7)
	a.modrmReg(3, int(r))
}

func (a *Assembler) CmpRR(a1, b Reg) {
	a.rex(true, int(b), 0, int(a1))
	a.byte(0x39)
	a.modrmReg(int(b), int(a1))
}

func (a *Assembler) TestRR(a1, b Reg) {
	a.rex(true, int(b), 0, int(a1))
	a.byte(0x85)
	a.modrmReg(int(b), int(a1))
}

func (a *Assembler) XorRR(dst, src Reg) {
	a.rex(true, int(src), 0, int(dst))
	a.byte(0x31)
	a.modrmReg(int(src), int(dst))
}

func (a *Assembler) Setcc(c Cond) {
	a.bytes(0x0F, byte(0x90+int(c)))
	a.byte(0xC0) // al
}

func (a *Assembler) MovzxRAX_AL() {
	a.bytes(0x48, 0x0F, 0xB6, 0xC0)
}

func (a *Assembler) Call(label string) {
	a.byte(0xE8)
	a.relFixup(label)
}

func (a *Assembler) Jmp(label string) {
	a.byte(0xE9)
	a.relFixup(label)
}

func (a *Assembler) Jcc(c Cond, label string) {
	a.bytes(0x0F, byte(0x80+int(c)))
	a.relFixup(label)
}

func (a *Assembler) Ret()     { a.byte(0xC3) }
func (a *Assembler) Syscall() { a.bytes(0x0F, 0x05) }
func (a *Assembler) Leave()   { a.byte(0xC9) }
func (a *Assembler) Cqo()     { a.bytes(0x48, 0x99) }
func (a *Assembler) Nop()     { a.byte(0x90) }
func (a *Assembler) UD2()     { a.bytes(0x0F, 0x0B) }

func (a *Assembler) SubRI(r Reg, imm int32) {
	a.rex(true, 0, 0, int(r))
	a.byte(0x81)
	a.modrmReg(5, int(r))
	a.dword(uint32(imm))
}

func (a *Assembler) AddRI(r Reg, imm int32) {
	a.rex(true, 0, 0, int(r))
	a.byte(0x81)
	a.modrmReg(0, int(r))
	a.dword(uint32(imm))
}

func (a *Assembler) CmpRI(r Reg, imm int32) {
	a.rex(true, 0, 0, int(r))
	a.byte(0x81)
	a.modrmReg(7, int(r))
	a.dword(uint32(imm))
}

func (a *Assembler) ShlRI(r Reg, imm byte) {
	a.rex(true, 0, 0, int(r))
	a.byte(0xC1)
	a.modrmReg(4, int(r))
	a.byte(imm)
}

func (a *Assembler) Inc(r Reg) {
	a.rex(true, 0, 0, int(r))
	a.byte(0xFF)
	a.modrmReg(0, int(r))
}

func (a *Assembler) Dec(r Reg) {
	a.rex(true, 0, 0, int(r))
	a.byte(0xFF)
	a.modrmReg(1, int(r))
}

func (a *Assembler) MovByteMR(base Reg, disp int32, src Reg) {
	// Only the low byte of src is stored; callers use DL.
	a.rex(false, int(src), 0, int(base))
	a.byte(0x88)
	a.modrmMem(int(src), int(base), disp)
}

func (a *Assembler) MovByteMRI(base Reg, disp int32, imm byte) {
	a.rex(false, 0, 0, int(base))
	a.byte(0xC6)
	a.modrmMem(0, int(base), disp)
	a.byte(imm)
}

func (a *Assembler) AddRI8(r Reg, imm byte) {
	a.rex(false, 0, 0, int(r))
	a.byte(0x80)
	a.modrmReg(0, int(r))
	a.byte(imm)
}

// Link resolves all fixups. codeBase and dataBase are the virtual addresses
// where the code and data blocks will be loaded.
func (a *Assembler) Link(codeBase, dataBase int64) ([]byte, error) {
	out := make([]byte, len(a.code))
	copy(out, a.code)
	for _, f := range a.fixups {
		switch f.kind {
		case fixRel32:
			target, ok := a.labels[f.label]
			if !ok {
				return nil, fmt.Errorf("undefined code label %q", f.label)
			}
			disp := int64(target) - int64(f.at+4)
			if disp < -(1<<31) || disp >= (1<<31) {
				return nil, fmt.Errorf("relative jump out of range")
			}
			binary.LittleEndian.PutUint32(out[f.at:], uint32(int32(disp)))
		case fixAbs32:
			var off int
			var ok bool
			if off, ok = a.dataLabels[f.label]; ok {
				addr := dataBase + int64(off)
				binary.LittleEndian.PutUint32(out[f.at:], uint32(addr))
			} else if off, ok = a.labels[f.label]; ok {
				addr := codeBase + int64(off)
				binary.LittleEndian.PutUint32(out[f.at:], uint32(addr))
			} else {
				return nil, fmt.Errorf("undefined label %q", f.label)
			}
		}
	}
	return out, nil
}
