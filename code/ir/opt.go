package ir

import "fmt"

// Stats summarizes what the optimizer changed.
type Stats struct {
	Folded      int
	Copies      int
	Dead        int
	Unreachable int
	Before      int
	After       int
}

// Optimize runs a small, conservative set of IR optimizations:
//
//   - constant folding and block-local constant propagation
//   - copy propagation
//   - jump and unreachable-code simplification
//   - liveness-based dead code elimination
//
// It repeats the passes until a fixed point is reached (or a small limit).
func Optimize(p *Program) Stats {
	var st Stats
	for _, f := range p.Funcs {
		st.Before += len(f.Instrs)
		for round := 0; round < 8; round++ {
			changed := false
			if foldConstants(f, &st) {
				changed = true
			}
			if propagateCopies(f, &st) {
				changed = true
			}
			if simplifyCFG(f, &st) {
				changed = true
			}
			if removeUnreachable(f, &st) {
				changed = true
			}
			if deadCode(f, &st) {
				changed = true
			}
			if !changed {
				break
			}
		}
		compact(f)
		st.After += len(f.Instrs)
	}
	return st
}

func compact(f *Func) {
	out := f.Instrs[:0]
	for _, in := range f.Instrs {
		if in.Op != Nop {
			out = append(out, in)
		}
	}
	f.Instrs = out
}

func isConst(o Operand) (int64, bool) {
	if o.Kind == KConst {
		return o.Imm, true
	}
	return 0, false
}

func evalBin(op Op, a, b int64) (int64, bool) {
	switch op {
	case Add:
		return a + b, true
	case Sub:
		return a - b, true
	case Mul:
		return a * b, true
	case Div:
		if b == 0 {
			return 0, false
		}
		return a / b, true
	case Mod:
		if b == 0 {
			return 0, false
		}
		return a % b, true
	case Eq:
		if a == b {
			return 1, true
		}
		return 0, true
	case Ne:
		if a != b {
			return 1, true
		}
		return 0, true
	case Lt:
		if a < b {
			return 1, true
		}
		return 0, true
	case Le:
		if a <= b {
			return 1, true
		}
		return 0, true
	case Gt:
		if a > b {
			return 1, true
		}
		return 0, true
	case Ge:
		if a >= b {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

func foldConstants(f *Func, st *Stats) bool {
	consts := map[int]int64{}
	localConsts := map[int]int64{}
	changed := false
	resolve := func(o Operand) Operand {
		if o.Kind == KTemp {
			if v, ok := consts[o.ID]; ok {
				return C(v)
			}
		}
		return o
	}
	reset := func() {
		consts = map[int]int64{}
		localConsts = map[int]int64{}
	}

	for i := range f.Instrs {
		in := &f.Instrs[i]
		switch in.Op {
		case Nop:
			continue
		case Label:
			reset()
			continue
		}

		na := resolve(in.A)
		nb := resolve(in.B)
		if na != in.A || nb != in.B {
			in.A, in.B = na, nb
			changed = true
		}
		for j := range in.Args {
			if n := resolve(in.Args[j]); n != in.Args[j] {
				in.Args[j] = n
				changed = true
			}
		}

		switch in.Op {
		case Copy:
			if v, ok := isConst(in.A); ok {
				consts[in.Dst] = v
			} else {
				delete(consts, in.Dst)
			}
		case Neg:
			if v, ok := isConst(in.A); ok {
				in.Op = Copy
				in.A = C(-v)
				in.B = Operand{}
				consts[in.Dst] = -v
				st.Folded++
				changed = true
			} else {
				delete(consts, in.Dst)
			}
		case Not:
			if v, ok := isConst(in.A); ok {
				r := int64(0)
				if v == 0 {
					r = 1
				}
				in.Op = Copy
				in.A = C(r)
				in.B = Operand{}
				consts[in.Dst] = r
				st.Folded++
				changed = true
			} else {
				delete(consts, in.Dst)
			}
		case LoadLocal:
			if v, ok := localConsts[int(in.Imm)]; ok {
				in.Op = Copy
				in.A = C(v)
				in.B = Operand{}
				delete(consts, in.Dst)
				consts[in.Dst] = v
				st.Folded++
				changed = true
			} else {
				delete(consts, in.Dst)
			}
		case StoreLocal:
			if v, ok := isConst(in.A); ok {
				localConsts[int(in.Imm)] = v
			} else {
				delete(localConsts, int(in.Imm))
			}
		case AddrLocal:
			delete(localConsts, int(in.Imm))
			delete(consts, in.Dst)
		case Add, Sub, Mul, Div, Mod, Eq, Ne, Lt, Le, Gt, Ge:
			a, oka := isConst(in.A)
			b, okb := isConst(in.B)
			if oka && okb {
				if v, ok := evalBin(in.Op, a, b); ok {
					in.Op = Copy
					in.A = C(v)
					in.B = Operand{}
					consts[in.Dst] = v
					st.Folded++
					changed = true
					break
				}
			}
			if setCopyIdentity(in) {
				if v, ok := isConst(in.A); ok {
					consts[in.Dst] = v
				} else {
					delete(consts, in.Dst)
				}
				st.Folded++
				changed = true
				break
			}
			delete(consts, in.Dst)
		case JumpIfZero, JumpIfNotZero:
			if v, ok := isConst(in.A); ok {
				taken := (in.Op == JumpIfZero && v == 0) || (in.Op == JumpIfNotZero && v != 0)
				if taken {
					in.Op = Jump
					in.A = Operand{}
					st.Folded++
				} else {
					in.Op = Nop
					st.Folded++
				}
				changed = true
				reset()
			}
		case Jump, Return:
			reset()
		case Call:
			delete(consts, in.Dst)
			localConsts = map[int]int64{}
		case PrintInt, PrintBool, PrintStr, Println:
			consts[in.Dst] = 0
		case LoadGlobal, AddrGlobal, LoadInd, Alloc, PtrAdd:
			delete(consts, in.Dst)
		case StoreGlobal:
			// A global store cannot change caller-local temps.
		case StoreInd:
			// The pointer may alias any local variable.
			localConsts = map[int]int64{}
		}
	}
	return changed
}

// setCopyIdentity applies algebraic identities such as x+0, x*1 and x*0.
func setCopyIdentity(in *Instr) bool {
	copyFrom := func(o Operand) bool {
		in.Op = Copy
		in.A = o
		in.B = Operand{}
		return true
	}
	b, okb := isConst(in.B)
	a, oka := isConst(in.A)
	switch in.Op {
	case Add:
		if okb && b == 0 {
			return copyFrom(in.A)
		}
		if oka && a == 0 {
			return copyFrom(in.B)
		}
	case Sub:
		if okb && b == 0 {
			return copyFrom(in.A)
		}
	case Mul:
		if (oka && a == 0) || (okb && b == 0) {
			return copyFrom(C(0))
		}
		if okb && b == 1 {
			return copyFrom(in.A)
		}
		if oka && a == 1 {
			return copyFrom(in.B)
		}
	case Div:
		if okb && b == 1 {
			return copyFrom(in.A)
		}
	case Mod:
		if okb && b == 1 {
			return copyFrom(C(0))
		}
	case Eq:
		if in.A == in.B {
			return copyFrom(C(1))
		}
	case Ne:
		if in.A == in.B {
			return copyFrom(C(0))
		}
	}
	return false
}

func propagateCopies(f *Func, st *Stats) bool {
	aliases := map[int]Operand{}
	changed := false
	resolve := func(o Operand) Operand {
		for i := 0; i < 16 && o.Kind == KTemp; i++ {
			n, ok := aliases[o.ID]
			if !ok {
				break
			}
			if n == o {
				break
			}
			o = n
		}
		return o
	}
	for i := range f.Instrs {
		in := &f.Instrs[i]
		if in.Op == Label {
			aliases = map[int]Operand{}
			continue
		}
		if in.Op == Nop {
			continue
		}

		na := resolve(in.A)
		nb := resolve(in.B)
		if na != in.A || nb != in.B {
			in.A, in.B = na, nb
			changed = true
			st.Copies++
		}
		for j := range in.Args {
			if n := resolve(in.Args[j]); n != in.Args[j] {
				in.Args[j] = n
				changed = true
				st.Copies++
			}
		}

		if !Defines(in.Op) {
			continue
		}
		// A write to d invalidates d and every alias that points at d.
		delete(aliases, in.Dst)
		for k, v := range aliases {
			if v.Kind == KTemp && v.ID == in.Dst {
				delete(aliases, k)
			}
		}
		if in.Op == Copy && (in.A.Kind == KTemp || in.A.Kind == KConst) {
			aliases[in.Dst] = in.A
		}
	}
	return changed
}

func simplifyCFG(f *Func, st *Stats) bool {
	changed := false
	// A Copy of a temp to itself carries no information.
	for i := range f.Instrs {
		in := &f.Instrs[i]
		if in.Op == Copy && in.A.Kind == KTemp && in.A.ID == in.Dst {
			in.Op = Nop
			st.Unreachable++
			changed = true
		}
	}

	for i := 0; i < len(f.Instrs); i++ {
		in := &f.Instrs[i]
		if in.Op != Jump && in.Op != Return {
			continue
		}
		// Code after an unconditional transfer is unreachable until the
		// next label, which may be a branch target.
		for j := i + 1; j < len(f.Instrs); j++ {
			if f.Instrs[j].Op == Label {
				break
			}
			if f.Instrs[j].Op != Nop {
				f.Instrs[j].Op = Nop
				st.Unreachable++
				changed = true
			}
		}
		// Jump to the immediately following label is redundant.
		if in.Op == Jump {
			j := i + 1
			for j < len(f.Instrs) && f.Instrs[j].Op == Nop {
				j++
			}
			if j < len(f.Instrs) && f.Instrs[j].Op == Label && f.Instrs[j].Imm == in.Imm {
				in.Op = Nop
				st.Unreachable++
				changed = true
			}
		}
	}
	return changed
}

type block struct {
	start, end int
	succ       []int
	use, def   map[int]bool
	liveIn     map[int]bool
	liveOut    map[int]bool
}

func deadCode(f *Func, st *Stats) bool {
	if len(f.Instrs) == 0 {
		return false
	}
	blocks, labelBlock := buildBlocks(f)
	if len(blocks) == 0 {
		return false
	}

	// Backward liveness dataflow.
	for _, b := range blocks {
		b.use = map[int]bool{}
		b.def = map[int]bool{}
		for i := b.start; i < b.end; i++ {
			in := f.Instrs[i]
			if in.Op == Nop || in.Op == Label {
				continue
			}
			for _, u := range Uses(in) {
				if !b.def[u] {
					b.use[u] = true
				}
			}
			if Defines(in.Op) {
				b.def[in.Dst] = true
			}
		}
		b.liveIn = map[int]bool{}
		b.liveOut = map[int]bool{}
	}
	linkBlocks(f, blocks, labelBlock)

	for {
		changed := false
		for _, b := range blocks {
			out := map[int]bool{}
			for _, s := range b.succ {
				for k := range blocks[s].liveIn {
					out[k] = true
				}
			}
			in := map[int]bool{}
			for k := range b.use {
				in[k] = true
			}
			for k := range out {
				if !b.def[k] {
					in[k] = true
				}
			}
			if !sameSet(out, b.liveOut) || !sameSet(in, b.liveIn) {
				b.liveOut, b.liveIn = out, in
				changed = true
			}
		}
		if !changed {
			break
		}
	}

	removed := false
	for _, b := range blocks {
		live := map[int]bool{}
		for k := range b.liveOut {
			live[k] = true
		}
		for i := b.end - 1; i >= b.start; i-- {
			in := &f.Instrs[i]
			if in.Op == Nop || in.Op == Label {
				continue
			}
			if Defines(in.Op) && isPure(in.Op) && !live[in.Dst] {
				in.Op = Nop
				st.Dead++
				removed = true
				continue
			}
			if Defines(in.Op) {
				delete(live, in.Dst)
			}
			for _, u := range Uses(*in) {
				live[u] = true
			}
		}
	}
	if removed {
		compact(f)
	}
	return removed
}

func isPure(op Op) bool {
	switch op {
	case Copy, Neg, Not, Add, Sub, Mul, Eq, Ne, Lt, Le, Gt, Ge,
		LoadLocal, LoadGlobal, AddrLocal, AddrGlobal:
		return true
	}
	// Div/Mod can trap on zero, LoadInd can trap on a bad pointer,
	// PtrAdd may form an invalid pointer, and Alloc has a side effect,
	// so they are never removed as "pure".
	return false
}

func linkBlocks(f *Func, blocks []*block, labelBlock map[int]int) {
	for _, b := range blocks {
		last := lastReal(f, b)
		if last < 0 {
			// A block containing only labels (or NOPs) falls through.
			idx := indexOfBlock(blocks, b)
			if idx+1 < len(blocks) {
				b.succ = append(b.succ, idx+1)
			}
			continue
		}
		in := f.Instrs[last]
		switch in.Op {
		case Jump:
			if t, ok := labelBlock[int(in.Imm)]; ok {
				b.succ = append(b.succ, t)
			}
		case JumpIfZero, JumpIfNotZero:
			if t, ok := labelBlock[int(in.Imm)]; ok {
				b.succ = append(b.succ, t)
			}
			idx := indexOfBlock(blocks, b)
			if idx+1 < len(blocks) {
				b.succ = append(b.succ, idx+1)
			}
		case Return:
			// no successors
		default:
			idx := indexOfBlock(blocks, b)
			if idx+1 < len(blocks) {
				b.succ = append(b.succ, idx+1)
			}
		}
	}
}

func removeUnreachable(f *Func, st *Stats) bool {
	if len(f.Instrs) == 0 {
		return false
	}
	blocks, labelBlock := buildBlocks(f)
	if len(blocks) == 0 {
		return false
	}
	linkBlocks(f, blocks, labelBlock)
	reachable := make([]bool, len(blocks))
	queue := []int{0}
	reachable[0] = true
	for len(queue) > 0 {
		b := queue[0]
		queue = queue[1:]
		for _, s := range blocks[b].succ {
			if s >= 0 && s < len(blocks) && !reachable[s] {
				reachable[s] = true
				queue = append(queue, s)
			}
		}
	}
	changed := false
	for i, b := range blocks {
		if reachable[i] {
			continue
		}
		for j := b.start; j < b.end; j++ {
			if f.Instrs[j].Op != Nop {
				f.Instrs[j].Op = Nop
				st.Unreachable++
				changed = true
			}
		}
	}
	if changed {
		compact(f)
	}
	return changed
}

func buildBlocks(f *Func) ([]*block, map[int]int) {
	n := len(f.Instrs)
	leader := map[int]bool{0: true}
	for i, in := range f.Instrs {
		if in.Op == Label {
			leader[i] = true
		}
		switch in.Op {
		case Jump, JumpIfZero, JumpIfNotZero, Return:
			if i+1 < n {
				leader[i+1] = true
			}
		}
	}
	var starts []int
	for i := 0; i < n; i++ {
		if leader[i] {
			starts = append(starts, i)
		}
	}
	var blocks []*block
	for i, s := range starts {
		e := n
		if i+1 < len(starts) {
			e = starts[i+1]
		}
		if e > s {
			blocks = append(blocks, &block{start: s, end: e})
		}
	}
	labelBlock := map[int]int{}
	for bi, b := range blocks {
		for i := b.start; i < b.end; i++ {
			if f.Instrs[i].Op == Label {
				labelBlock[int(f.Instrs[i].Imm)] = bi
			}
		}
	}
	return blocks, labelBlock
}

func lastReal(f *Func, b *block) int {
	for i := b.end - 1; i >= b.start; i-- {
		switch f.Instrs[i].Op {
		case Nop, Label:
			continue
		default:
			return i
		}
	}
	return -1
}

func indexOfBlock(bs []*block, b *block) int {
	for i, x := range bs {
		if x == b {
			return i
		}
	}
	return -1
}

func sameSet(a, b map[int]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

// DumpStats formats optimization statistics.
func DumpStats(st Stats) string {
	return fmt.Sprintf("instructions: %d -> %d, folded=%d, copied=%d, dead=%d, unreachable=%d",
		st.Before, st.After, st.Folded, st.Copies, st.Dead, st.Unreachable)
}
