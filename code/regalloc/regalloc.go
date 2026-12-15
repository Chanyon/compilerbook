// Package regalloc assigns IR temporaries to a small set of callee-saved
// registers using liveness analysis, an interference graph and graph coloring.
package regalloc

import "cub/ir"

// NumRegs is the number of allocatable registers. The x64 backend maps
// colors 0..4 to rbx, r12, r13, r14 and r15.
const NumRegs = 5

// Location is where a temp lives. Reg >= 0 means a register (color); otherwise
// Spill is the spill slot index.
type Location struct {
	Reg   int
	Spill int
}

// InReg reports whether the location is a register.
func (l Location) InReg() bool { return l.Reg >= 0 }

// Result is the allocation for one function.
type Result struct {
	Loc        []Location
	SpillCount int
}

// AllocateProgram allocates every function in a program.
func AllocateProgram(p *ir.Program) []*Result {
	out := make([]*Result, len(p.Funcs))
	for i, f := range p.Funcs {
		out[i] = Allocate(f)
	}
	return out
}

// Allocate colors one function.
func Allocate(f *ir.Func) *Result {
	tcnt := f.TempCount
	res := &Result{Loc: make([]Location, tcnt)}
	for i := range res.Loc {
		res.Loc[i] = Location{Reg: -1, Spill: -1}
	}
	if tcnt == 0 {
		return res
	}

	liveIn, liveOut := liveness(f)
	adj := interference(f, liveIn, liveOut, tcnt)
	color, spills := colorGraph(adj, tcnt)
	for t := 0; t < tcnt; t++ {
		if color[t] >= 0 {
			res.Loc[t] = Location{Reg: color[t], Spill: -1}
		} else {
			res.Loc[t] = Location{Reg: -1, Spill: spills[t]}
		}
	}
	for _, s := range spills {
		if s+1 > res.SpillCount {
			res.SpillCount = s + 1
		}
	}
	return res
}

// liveness computes liveIn/liveOut sets for every instruction. Instruction
// indices are the IR instruction positions; successors come from labels/jumps.
func liveness(f *ir.Func) (liveIn, liveOut [][]bool) {
	n := len(f.Instrs)
	tcnt := f.TempCount
	liveIn = make([][]bool, n)
	liveOut = make([][]bool, n)
	for i := 0; i < n; i++ {
		liveIn[i] = make([]bool, tcnt)
		liveOut[i] = make([]bool, tcnt)
	}
	if n == 0 {
		return
	}

	labelAt := map[int]int{}
	for i, in := range f.Instrs {
		if in.Op == ir.Label {
			labelAt[int(in.Imm)] = i
		}
	}
	succ := make([][]int, n)
	for i, in := range f.Instrs {
		switch in.Op {
		case ir.Jump:
			if t, ok := labelAt[int(in.Imm)]; ok {
				succ[i] = append(succ[i], t)
			}
		case ir.JumpIfZero, ir.JumpIfNotZero:
			if t, ok := labelAt[int(in.Imm)]; ok {
				succ[i] = append(succ[i], t)
			}
			if i+1 < n {
				succ[i] = append(succ[i], i+1)
			}
		case ir.Return:
			// no successors
		default:
			if i+1 < n {
				succ[i] = append(succ[i], i+1)
			}
		}
	}

	uses := make([][]int, n)
	defs := make([]int, n)
	for i, in := range f.Instrs {
		uses[i] = ir.Uses(in)
		defs[i] = -1
		if ir.Defines(in.Op) {
			defs[i] = in.Dst
		}
	}

	// Backward dataflow to a fixed point. Loops make the sets grow until
	// every back edge has been propagated.
	for {
		changed := false
		for i := n - 1; i >= 0; i-- {
			out := make([]bool, tcnt)
			for _, s := range succ[i] {
				for t := 0; t < tcnt; t++ {
					if liveIn[s][t] {
						out[t] = true
					}
				}
			}
			in := make([]bool, tcnt)
			for _, u := range uses[i] {
				if u >= 0 && u < tcnt {
					in[u] = true
				}
			}
			for t := 0; t < tcnt; t++ {
				if out[t] && t != defs[i] {
					in[t] = true
				}
			}
			if !sameBool(out, liveOut[i]) || !sameBool(in, liveIn[i]) {
				liveOut[i] = out
				liveIn[i] = in
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	return
}

func sameBool(a, b []bool) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// interference builds the interference graph. Two temps interfere if they are
// simultaneously live at any instruction boundary, or if one is defined while
// the other is live across that definition.
func interference(f *ir.Func, liveIn, liveOut [][]bool, tcnt int) []map[int]bool {
	adj := make([]map[int]bool, tcnt)
	for i := range adj {
		adj[i] = map[int]bool{}
	}
	addEdge := func(a, b int) {
		if a == b || a < 0 || b < 0 || a >= tcnt || b >= tcnt {
			return
		}
		adj[a][b] = true
		adj[b][a] = true
	}
	addClique := func(set []bool) {
		for a := 0; a < tcnt; a++ {
			if !set[a] {
				continue
			}
			for b := a + 1; b < tcnt; b++ {
				if set[b] {
					addEdge(a, b)
				}
			}
		}
	}
	for i, in := range f.Instrs {
		addClique(liveIn[i])
		addClique(liveOut[i])
		if ir.Defines(in.Op) && in.Dst >= 0 && in.Dst < tcnt {
			for t := 0; t < tcnt; t++ {
				if liveOut[i][t] {
					addEdge(in.Dst, t)
				}
			}
		}
	}
	return adj
}

// colorGraph is a Chaitin-style simplify/select graph coloring algorithm.
// Nodes that cannot be colored become spills; the returned slice maps a temp
// to a color (>=0) or -1, and spillSlot maps spilled temps to slots.
func colorGraph(adj []map[int]bool, tcnt int) (color []int, spillSlot map[int]int) {
	color = make([]int, tcnt)
	for i := range color {
		color[i] = -1
	}
	spillSlot = map[int]int{}

	remaining := make([]bool, tcnt)
	degree := make([]int, tcnt)
	for t := 0; t < tcnt; t++ {
		remaining[t] = true
		degree[t] = len(adj[t])
	}
	var stack []int
	spilled := make([]bool, tcnt)
	left := tcnt
	for left > 0 {
		pick := -1
		// Prefer a node that can certainly be colored.
		for t := 0; t < tcnt; t++ {
			if !remaining[t] {
				continue
			}
			if degree[t] < NumRegs && (pick == -1 || degree[t] < degree[pick]) {
				pick = t
			}
		}
		if pick == -1 {
			// No low-degree node: choose a spill candidate (lowest degree).
			for t := 0; t < tcnt; t++ {
				if !remaining[t] {
					continue
				}
				if pick == -1 || degree[t] < degree[pick] {
					pick = t
				}
			}
			spilled[pick] = true
		}
		remaining[pick] = false
		left--
		stack = append(stack, pick)
		for nb := range adj[pick] {
			if remaining[nb] {
				degree[nb]--
			}
		}
	}

	nextSpill := 0
	for len(stack) > 0 {
		t := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if spilled[t] {
			spillSlot[t] = nextSpill
			nextSpill++
			continue
		}
		used := make([]bool, NumRegs)
		for nb := range adj[t] {
			if color[nb] >= 0 {
				used[color[nb]] = true
			}
		}
		c := -1
		for k := 0; k < NumRegs; k++ {
			if !used[k] {
				c = k
				break
			}
		}
		if c < 0 {
			// Defensive fallback; the simplify rule normally prevents this.
			spillSlot[t] = nextSpill
			nextSpill++
			continue
		}
		color[t] = c
	}
	return
}
