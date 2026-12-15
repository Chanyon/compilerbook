// Package asmtext assembles the small, regular Intel-syntax assembly dialect
// emitted by the register-allocating x64 backend.
package asmtext

import (
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"

	"cub/x64"
)

// Assemble parses assembly text and returns an x64 assembler with code, data,
// labels and fixups ready for x64.LinkELF.
func Assemble(src string) (*x64.Assembler, error) {
	a := x64.New()
	section := "text"
	for ln, raw := range strings.Split(src, "\n") {
		line := raw
		if i := strings.IndexByte(line, ';'); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, ".") {
			if err := directive(a, &section, line); err != nil {
				return nil, fmt.Errorf("line %d: %w", ln+1, err)
			}
			continue
		}
		if strings.HasSuffix(line, ":") {
			name := strings.TrimSpace(strings.TrimSuffix(line, ":"))
			if !validLabel(name) {
				return nil, fmt.Errorf("line %d: bad label %q", ln+1, name)
			}
			if section == "data" {
				a.DataLabel(name)
			} else {
				a.Label(name)
			}
			continue
		}
		if section != "text" {
			return nil, fmt.Errorf("line %d: instruction outside .text: %s", ln+1, line)
		}
		if err := instruction(a, line); err != nil {
			return nil, fmt.Errorf("line %d: %w", ln+1, err)
		}
	}
	return a, nil
}

func directive(a *x64.Assembler, section *string, line string) error {
	fields := strings.Fields(line)
	cmd := fields[0]
	switch cmd {
	case ".data":
		*section = "data"
	case ".text":
		*section = "text"
	case ".align":
		if len(fields) != 2 {
			return fmt.Errorf(".align needs one operand")
		}
		n, err := strconv.Atoi(fields[1])
		if err != nil || n <= 0 {
			return fmt.Errorf("bad alignment %q", fields[1])
		}
		a.AlignData(n)
	case ".quad":
		if len(fields) != 2 {
			return fmt.Errorf(".quad needs one operand")
		}
		v, err := strconv.ParseInt(fields[1], 0, 64)
		if err != nil {
			return fmt.Errorf("bad .quad %q", fields[1])
		}
		var b [8]byte
		binary.LittleEndian.PutUint64(b[:], uint64(v))
		a.AddData(b[:])
	case ".bytes":
		rest := strings.TrimSpace(strings.TrimPrefix(line, ".bytes"))
		if rest == "" {
			return nil
		}
		for _, p := range strings.Split(rest, ",") {
			p = strings.TrimSpace(p)
			v, err := strconv.ParseInt(p, 0, 16)
			if err != nil || v < 0 || v > 255 {
				return fmt.Errorf("bad byte %q", p)
			}
			a.AddData([]byte{byte(v)})
		}
	default:
		return fmt.Errorf("unknown directive %s", cmd)
	}
	return nil
}

var regByName = map[string]x64.Reg{
	"rax": x64.RAX, "rcx": x64.RCX, "rdx": x64.RDX, "rbx": x64.RBX,
	"rsp": x64.RSP, "rbp": x64.RBP, "rsi": x64.RSI, "rdi": x64.RDI,
	"r8": x64.R8, "r9": x64.R9, "r10": x64.R10, "r11": x64.R11,
	"r12": x64.R12, "r13": x64.R13, "r14": x64.R14, "r15": x64.R15,
}

// Longest register names first, so rbp matches before r8 etc.
var regNamesByLen = []string{
	"rax", "rcx", "rdx", "rbx", "rsp", "rbp", "rsi", "rdi",
	"r8", "r9", "r10", "r11", "r12", "r13", "r14", "r15",
}

func parseReg(s string) (x64.Reg, bool) {
	r, ok := regByName[s]
	return r, ok
}

func parseImm(s string) (int64, error) {
	return strconv.ParseInt(strings.TrimSpace(s), 0, 64)
}

type memRef struct {
	base  x64.Reg
	disp  int32
	label string
}

func parseMem(s string) (memRef, error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "[") || !strings.HasSuffix(s, "]") {
		return memRef{}, fmt.Errorf("bad memory operand %q", s)
	}
	inner := strings.TrimSpace(s[1 : len(s)-1])
	if r, ok := parseReg(inner); ok {
		return memRef{base: r}, nil
	}
	// Longest-prefix match for base register + signed displacement.
	for _, name := range regNamesByLen {
		if !strings.HasPrefix(inner, name) || len(inner) <= len(name) {
			continue
		}
		rest := inner[len(name):]
		if rest[0] != '+' && rest[0] != '-' {
			continue
		}
		d, err := strconv.ParseInt(rest, 0, 32)
		if err != nil {
			return memRef{}, fmt.Errorf("bad displacement in %q", s)
		}
		return memRef{base: regByName[name], disp: int32(d)}, nil
	}
	if validLabel(inner) {
		return memRef{label: inner}, nil
	}
	return memRef{}, fmt.Errorf("bad memory operand %q", s)
}

func validLabel(s string) bool {
	if s == "" {
		return false
	}
	for i, c := range s {
		if c == '_' || c == '.' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (i > 0 && c >= '0' && c <= '9') {
			continue
		}
		return false
	}
	return true
}

type operandKind int

const (
	opReg operandKind = iota
	opImm
	opMem
)

type operand struct {
	kind operandKind
	reg  x64.Reg
	imm  int64
	mem  memRef
}

func parseOperand(s string) (operand, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return operand{}, fmt.Errorf("empty operand")
	}
	if r, ok := parseReg(s); ok {
		return operand{kind: opReg, reg: r}, nil
	}
	if strings.HasPrefix(s, "[") {
		m, err := parseMem(s)
		if err != nil {
			return operand{}, err
		}
		return operand{kind: opMem, mem: m}, nil
	}
	v, err := parseImm(s)
	if err != nil {
		return operand{}, fmt.Errorf("bad operand %q", s)
	}
	return operand{kind: opImm, imm: v}, nil
}

func splitOps(rest string) []string {
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return nil
	}
	parts := strings.Split(rest, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func need(ops []string, n int) error {
	if len(ops) != n {
		return fmt.Errorf("expected %d operands, got %d", n, len(ops))
	}
	return nil
}

var condByMnemonic = map[string]x64.Cond{
	"je": x64.E, "jz": x64.E,
	"jne": x64.NE, "jnz": x64.NE,
	"jl": x64.L, "jle": x64.LE, "jg": x64.G, "jge": x64.GE,
	"jb": x64.B, "jbe": x64.BE, "ja": x64.A, "jae": x64.AE,
	"js": x64.S, "jns": x64.NS,
}

var setccByMnemonic = map[string]x64.Cond{
	"sete": x64.E, "setz": x64.E,
	"setne": x64.NE, "setnz": x64.NE,
	"setl": x64.L, "setle": x64.LE, "setg": x64.G, "setge": x64.GE,
	"setb": x64.B, "setbe": x64.BE, "seta": x64.A, "setae": x64.AE,
}

func instruction(a *x64.Assembler, line string) error {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return nil
	}
	mn := fields[0]
	rest := strings.TrimSpace(strings.TrimPrefix(line, mn))
	ops := splitOps(rest)

	// No-operand instructions.
	switch mn {
	case "ret":
		if err := need(ops, 0); err != nil {
			return err
		}
		a.Ret()
		return nil
	case "syscall":
		if err := need(ops, 0); err != nil {
			return err
		}
		a.Syscall()
		return nil
	case "cqo":
		if err := need(ops, 0); err != nil {
			return err
		}
		a.Cqo()
		return nil
	case "nop":
		a.Nop()
		return nil
	case "ud2":
		a.UD2()
		return nil
	}
	if cc, ok := condByMnemonic[mn]; ok {
		if err := need(ops, 1); err != nil {
			return err
		}
		if !validLabel(ops[0]) {
			return fmt.Errorf("bad jump target %q", ops[0])
		}
		a.Jcc(cc, ops[0])
		return nil
	}
	if cc, ok := setccByMnemonic[mn]; ok {
		if err := need(ops, 1); err != nil {
			return err
		}
		if ops[0] != "al" {
			return fmt.Errorf("only setcc al is supported")
		}
		a.Setcc(cc)
		return nil
	}

	switch mn {
	case "mov":
		if err := need(ops, 2); err != nil {
			return err
		}
		d, err := parseOperand(ops[0])
		if err != nil {
			return err
		}
		if d.kind == opMem {
			if ops[1] == "dl" || ops[1] == "al" {
				if d.mem.label != "" {
					return fmt.Errorf("byte store to absolute address is not supported")
				}
				r := x64.RDX
				if ops[1] == "al" {
					r = x64.RAX
				}
				a.MovByteMR(d.mem.base, d.mem.disp, r)
				return nil
			}
		}
		s, err := parseOperand(ops[1])
		if err != nil {
			return err
		}
		switch {
		case d.kind == opReg && s.kind == opReg:
			a.MovRR(d.reg, s.reg)
		case d.kind == opReg && s.kind == opImm:
			a.MovRI(d.reg, s.imm)
		case d.kind == opReg && s.kind == opMem:
			if s.mem.label != "" {
				a.MovRAbs(d.reg, s.mem.label)
			} else {
				a.MovRM(d.reg, s.mem.base, s.mem.disp)
			}
		case d.kind == opMem && s.kind == opReg:
			if d.mem.label != "" {
				a.MovAbsR(d.mem.label, s.reg)
			} else {
				a.MovMR(d.mem.base, d.mem.disp, s.reg)
			}
		default:
			return fmt.Errorf("unsupported mov operands %q, %q", ops[0], ops[1])
		}
		return nil

	case "movb":
		if err := need(ops, 2); err != nil {
			return err
		}
		d, err := parseMem(ops[0])
		if err != nil {
			return err
		}
		if d.label != "" {
			return fmt.Errorf("movb needs a register-based address")
		}
		if ops[1] == "dl" {
			a.MovByteMR(d.base, d.disp, x64.RDX)
			return nil
		}
		v, err := parseImm(ops[1])
		if err != nil || v < 0 || v > 255 {
			return fmt.Errorf("bad byte immediate %q", ops[1])
		}
		a.MovByteMRI(d.base, d.disp, byte(v))
		return nil

	case "addb":
		if err := need(ops, 2); err != nil {
			return err
		}
		if ops[0] != "dl" {
			return fmt.Errorf("only addb dl, imm is supported")
		}
		v, err := parseImm(ops[1])
		if err != nil || v < 0 || v > 255 {
			return fmt.Errorf("bad byte immediate %q", ops[1])
		}
		a.AddRI8(x64.RDX, byte(v))
		return nil

	case "lea":
		if err := need(ops, 2); err != nil {
			return err
		}
		d, err := parseOperand(ops[0])
		if err != nil || d.kind != opReg {
			return fmt.Errorf("lea needs a register destination")
		}
		m, err := parseMem(ops[1])
		if err != nil {
			return err
		}
		if m.label != "" {
			a.LeaAbs(d.reg, m.label)
		} else {
			a.LeaRM(d.reg, m.base, m.disp)
		}
		return nil

	case "add", "sub":
		if err := need(ops, 2); err != nil {
			return err
		}
		d, err := parseOperand(ops[0])
		if err != nil || d.kind != opReg {
			return fmt.Errorf("%s needs a register destination", mn)
		}
		s, err := parseOperand(ops[1])
		if err != nil {
			return err
		}
		if s.kind == opReg {
			if mn == "add" {
				a.AddRR(d.reg, s.reg)
			} else {
				a.SubRR(d.reg, s.reg)
			}
			return nil
		}
		if s.kind == opImm {
			if s.imm < -1<<31 || s.imm >= 1<<31 {
				return fmt.Errorf("immediate out of range")
			}
			if mn == "add" {
				a.AddRI(d.reg, int32(s.imm))
			} else {
				a.SubRI(d.reg, int32(s.imm))
			}
			return nil
		}
		return fmt.Errorf("unsupported %s operands", mn)

	case "imul":
		if err := need(ops, 2); err != nil {
			return err
		}
		d, err := parseOperand(ops[0])
		if err != nil || d.kind != opReg {
			return fmt.Errorf("imul needs registers")
		}
		s, err := parseOperand(ops[1])
		if err != nil || s.kind != opReg {
			return fmt.Errorf("imul needs registers")
		}
		a.ImulRR(d.reg, s.reg)
		return nil

	case "div", "idiv":
		if err := need(ops, 1); err != nil {
			return err
		}
		r, ok := parseReg(ops[0])
		if !ok {
			return fmt.Errorf("%s needs a register", mn)
		}
		if mn == "div" {
			a.Div(r)
		} else {
			a.Idiv(r)
		}
		return nil

	case "neg", "inc", "dec":
		if err := need(ops, 1); err != nil {
			return err
		}
		r, ok := parseReg(ops[0])
		if !ok {
			return fmt.Errorf("%s needs a register", mn)
		}
		switch mn {
		case "neg":
			a.Neg(r)
		case "inc":
			a.Inc(r)
		case "dec":
			a.Dec(r)
		}
		return nil

	case "shl":
		if err := need(ops, 2); err != nil {
			return err
		}
		r, ok := parseReg(ops[0])
		if !ok {
			return fmt.Errorf("shl needs a register")
		}
		v, err := parseImm(ops[1])
		if err != nil || v < 0 || v > 63 {
			return fmt.Errorf("bad shift count")
		}
		a.ShlRI(r, byte(v))
		return nil

	case "cmp":
		if err := need(ops, 2); err != nil {
			return err
		}
		d, err := parseOperand(ops[0])
		if err != nil || d.kind != opReg {
			return fmt.Errorf("cmp needs a register destination")
		}
		s, err := parseOperand(ops[1])
		if err != nil {
			return err
		}
		if s.kind == opReg {
			a.CmpRR(d.reg, s.reg)
			return nil
		}
		if s.kind == opImm {
			if s.imm < -1<<31 || s.imm >= 1<<31 {
				return fmt.Errorf("immediate out of range")
			}
			a.CmpRI(d.reg, int32(s.imm))
			return nil
		}
		return fmt.Errorf("unsupported cmp operands")

	case "test":
		if err := need(ops, 2); err != nil {
			return err
		}
		d, err := parseOperand(ops[0])
		if err != nil || d.kind != opReg {
			return fmt.Errorf("test needs a register destination")
		}
		s, err := parseOperand(ops[1])
		if err != nil || s.kind != opReg {
			return fmt.Errorf("test needs registers")
		}
		a.TestRR(d.reg, s.reg)
		return nil

	case "xor":
		if err := need(ops, 2); err != nil {
			return err
		}
		d, err := parseOperand(ops[0])
		if err != nil || d.kind != opReg {
			return fmt.Errorf("xor needs a register destination")
		}
		s, err := parseOperand(ops[1])
		if err != nil || s.kind != opReg {
			return fmt.Errorf("xor needs registers")
		}
		a.XorRR(d.reg, s.reg)
		return nil

	case "movzx":
		if err := need(ops, 2); err != nil {
			return err
		}
		if ops[0] != "rax" || ops[1] != "al" {
			return fmt.Errorf("only movzx rax, al is supported")
		}
		a.MovzxRAX_AL()
		return nil

	case "push", "pop":
		if err := need(ops, 1); err != nil {
			return err
		}
		r, ok := parseReg(ops[0])
		if !ok {
			return fmt.Errorf("%s needs a register", mn)
		}
		if mn == "push" {
			a.Push(r)
		} else {
			a.Pop(r)
		}
		return nil

	case "call", "jmp":
		if err := need(ops, 1); err != nil {
			return err
		}
		if !validLabel(ops[0]) {
			return fmt.Errorf("bad label %q", ops[0])
		}
		if mn == "call" {
			a.Call(ops[0])
		} else {
			a.Jmp(ops[0])
		}
		return nil
	}

	return fmt.Errorf("unsupported instruction %q", mn)
}
