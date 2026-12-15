# 第 16 章 寄存器分配与汇编代码生成

## 16.1 从“全部放栈上”到“尽量放寄存器”

第 14 章的后端把每个 IR 临时值都放在栈槽里。它的优点是简单、可靠，而且和栈式字节码一一对应。缺点是慢：每次加法都要先从栈上读出两个操作数，算完再写回栈。

真实 CPU 有寄存器。把热门的临时值放进寄存器，是编译器后端最重要的优化之一。问题是：**寄存器只有十几个，而临时值可能有几百个**。

我们需要一个**寄存器分配器**（register allocator）：

- 分析每个临时值在哪些程序点上“还活着”；
- 判断哪些临时值同时活跃，因而不能共用寄存器；
- 用有限的寄存器给尽量多的临时值着色；
- 给分配不到寄存器的临时值安排**溢出槽**（spill slot）。

本章实现一条完整的新后端：

```text
优化后的三地址 IR
        │
        ▼
  活跃性分析 + 干扰图
        │
        ▼
  图着色寄存器分配
        │
        ▼
  x86-64 汇编文本（.s）
        │
        ▼
  asmtext 汇编器 ──► 机器码
        │
        ▼
     ELF 可执行文件
```

这条路径和前面的“字节码 → 机器码”后端并存：

- `./cub build`：字节码栈式后端，适合对照第 14 章；
- `./cub regbuild`：寄存器分配后端，本章的新路径；
- `./cub asm`：只打印寄存器分配后的汇编文本。

## 16.2 可用的寄存器

x86-64 有 16 个通用寄存器。它们各有分工：

| 寄存器 | 本章用途 |
|---|---|
| `rax` | 返回值、临时计算、系统调用号 |
| `rcx` | 临时计算、`idiv` 的除数 |
| `rdx` | 除法余数、系统调用参数 |
| `rsi` / `rdi` | 系统调用和运行时参数 |
| `r8`–`r11` | 临时计算、系统调用参数 |
| `rsp` | 栈顶，不能分配给临时值 |
| `rbp` | 帧基址，不能分配给临时值 |
| `rbx` / `r12`–`r15` | **分配器可用的 5 个寄存器** |

为什么只分配 `rbx`、`r12`–`r15`？

因为它们都是 **callee-saved**（被调用者保存）寄存器。按照调用约定，一个函数如果使用了这些寄存器，必须在开头保存旧值，在返回前恢复。这样：

- 调用者把临时值放在 `rbx` 里；
- 调用 `foo`；
- `foo` 如果也用了 `rbx`，会自己保存和恢复；
- 调用返回后，调用者的 `rbx` 仍然是原来的值。

于是，**跨函数调用的临时值可以安全地留在寄存器里**。其他寄存器（`rax`、`rcx`、`rdx`、`rsi`、`rdi`、`r8`–`r11`）是 caller-saved，调用后值可能被破坏，我们把它们只当作指令选择时的临时寄存器（scratch）。

[`code/regalloc/regalloc.go`](../code/regalloc/regalloc.go) 定义可分配寄存器的数量：

```go
const NumRegs = 5
```

[`code/x64/regcodegen.go`](../code/x64/regcodegen.go) 把颜色 `0..4` 映射到具体寄存器：

```go
var allocRegs = []Reg{RBX, R12, R13, R14, R15}
```

## 16.3 从 IR 到活跃性

寄存器分配的第一个问题：

> 在程序的某个位置，哪些临时值后面还会被用到？

这就是**活跃性分析**（liveness analysis）。

### 16.3.1 use 与 def

对一条 IR 指令：

- `use`：它读取的临时值；
- `def`：它写入的临时值。

例如：

```text
t0 = local[0]
t1 = t0 + 1
local[0] = t1
```

- `t0 = local[0]`：`def = {t0}`，`use = {}`；
- `t1 = t0 + 1`：`def = {t1}`，`use = {t0}`；
- `local[0] = t1`：`def = {}`，`use = {t1}`。

`ir.Uses` 和 `ir.Defines` 已经提供了这些信息。

### 16.3.2 后继

每条指令的后继由控制流决定：

- `Jump L`：后继是 `L` 指向的指令；
- `JumpIfZero` / `JumpIfNotZero`：后继是目标标签和顺序下一条指令；
- `Return`：没有后继；
- 其他指令：后继是顺序下一条指令。

```go
switch in.Op {
case ir.Jump:
    succ[i] = append(succ[i], labelAt[int(in.Imm)])
case ir.JumpIfZero, ir.JumpIfNotZero:
    succ[i] = append(succ[i], labelAt[int(in.Imm)], i+1)
case ir.Return:
    // none
default:
    succ[i] = append(succ[i], i+1)
}
```

标签本身也是指令，跳转目标指向标签所在的指令下标。

### 16.3.3 数据流方程

对每条指令 `i`：

```text
liveOut(i) = ∪ liveIn(s)        for s in succ(i)
liveIn(i)  = use(i) ∪ (liveOut(i) - def(i))
```

反复迭代，直到所有集合不再变化。由于有循环，某些集合会随着反向边的传播逐渐变大；不动点算法会自然处理这一点。

```go
for {
    changed := false
    for i := n - 1; i >= 0; i-- {
        out := union(liveIn[s] for s in succ[i])
        in := use[i] ∪ (out - def[i])
        if out != liveOut[i] || in != liveIn[i] {
            liveOut[i], liveIn[i] = out, in
            changed = true
        }
    }
    if !changed { break }
}
```

复杂度是 `O(指令数 × 临时值数 × 迭代次数)`。对于本书的程序规模，这完全够用。

## 16.4 干扰图

知道活跃性之后，就能判断哪些临时值“不能共用寄存器”。

如果两个临时值在某个程序点上同时活跃，它们就**互相干扰**（interfere）。把临时值看作顶点，干扰看作边，得到**干扰图**（interference graph）。

构图方法：

1. 在每条指令处，`liveIn` 里的所有临时值两两加边；
2. `liveOut` 里的所有临时值两两加边；
3. 如果指令定义了 `d`，那么 `d` 和 `liveOut` 里的每个临时值加边。

```go
addClique := func(set []bool) {
    for a := 0; a < tcnt; a++ {
        if !set[a] { continue }
        for b := a + 1; b < tcnt; b++ {
            if set[b] { addEdge(a, b) }
        }
    }
}
for i, in := range f.Instrs {
    addClique(liveIn[i])
    addClique(liveOut[i])
    if ir.Defines(in.Op) {
        for t := range liveOut[i] {
            if liveOut[i][t] { addEdge(in.Dst, t) }
        }
    }
}
```

一个例子：

```text
t0 = local[0]
t1 = local[1]
t2 = t0 + t1
return t2
```

活跃性：

```text
指令                  liveOut
t0 = local[0]         {t0, t1}
t1 = local[1]         {t0, t1}
t2 = t0 + t1          {t2}
return t2             {}
```

`t0` 和 `t1` 在第一条指令之后同时活跃，所以它们之间有一条边。`t2` 与它们不同时活跃，可以复用寄存器。

## 16.5 图着色

有了干扰图，寄存器分配就变成了**图着色**问题：

- 每个颜色代表一个寄存器；
- 相邻的顶点不能同色；
- 只有 `NumRegs = 5` 种颜色；
- 染不上色的顶点进入溢出槽。

### 16.5.1 简化与选择

经典的 Chaitin 风格算法分两步。

**简化**：反复找一个“度数小于 K”的顶点（K=5），把它从图中删除并压栈。这样的顶点即使所有剩余邻居都用了不同颜色，也一定还剩至少一种颜色可用。

如果所有剩余顶点的度数都 `>= K`，就选一个顶点作为**溢出候选**，删除并压栈，同时标记它“溢出”。

**选择**：从栈顶弹出顶点：

- 如果它是溢出候选，分配一个溢出槽；
- 否则查看已经着色的邻居用了哪些颜色，选一个没用过的最小颜色。

```go
for left > 0 {
    pick := -1
    for t := 0; t < tcnt; t++ {
        if remaining[t] && degree[t] < NumRegs && ... {
            pick = t
        }
    }
    if pick == -1 {
        // 没有低度数顶点：选度数最小的作为溢出候选
        pick = minDegree(remaining)
        spilled[pick] = true
    }
    // 删除 pick，降低邻居度数，压栈
}
```

因为一个顶点被删除时度数 `< K`，它弹出时最多只有 `< K` 个已着色邻居，所以一定能找到颜色。溢出候选不占颜色，因此其他顶点的着色只会更容易。

### 16.5.2 溢出

分配不到寄存器的临时值被放进**溢出槽**：

```text
t7 -> [rbp-48]
t8 -> [rbp-56]
t9 -> [rbp-64]
```

代码生成时，使用溢出临时值就是一次 `mov` 读内存或写内存；使用寄存器临时值则是 `mov` 寄存器。

`regalloc.Result` 保存每个临时值的位置：

```go
type Location struct {
    Reg   int // >= 0 表示寄存器颜色
    Spill int // 否则是溢出槽编号
}

type Result struct {
    Loc        []Location
    SpillCount int
}
```

## 16.6 函数帧布局

采用寄存器分配后，函数帧里不再需要为每个临时值留槽位，只需要：

- 保存本函数用到的 callee-saved 寄存器；
- 源级局部变量和参数槽位；
- 真正的溢出槽。

[`code/x64/regcodegen.go`](../code/x64/regcodegen.go) 的布局：

```text
高地址
  [rbp+16+...]     调用者压入的参数
  [rbp+8]          返回地址
  [rbp]            旧 rbp
  [rbp-8]          保存的 rbx（如果使用）
  [rbp-16]         保存的 r12（如果使用）
  ...
  [rbp-saveArea-8] 局部槽位 0
  ...
  [rbp-...]        溢出槽 0
  ...
低地址  ← rsp
```

具体偏移：

```go
saveArea := 8 * len(saved)
localDisp := func(slot int) int {
    return -(saveArea + 8*(slot+1))
}
spillDisp := func(idx int) int {
    return -(saveArea + 8*(f.NLocals + idx + 1))
}
frameSize := alignUp(saveArea+8*(f.NLocals+alloc.SpillCount), 16)
```

函数序言：

```asm
fn_2:
    push rbp
    mov  rbp, rsp
    sub  rsp, frameSize
    mov  [rbp-8], rbx
    mov  [rbp-16], r12
    ...
    ; 把栈上的参数复制到局部槽位
    mov  rax, [rbp+24]
    mov  [rbp-...], rax
```

函数尾声：

```asm
fn_2_end:
    mov  rbx, [rbp-8]
    mov  r12, [rbp-16]
    ...
    mov  rsp, rbp
    pop  rbp
    ret
```

所有 `return` 语句都先把返回值放进 `rax`，再 `jmp fn_2_end`。

## 16.7 指令选择

有了分配结果，每条 IR 指令都能翻译成少量 x86-64 指令。

### 16.7.1 读操作数

把一个 IR 操作数读进指定寄存器：

```go
load := func(reg string, o ir.Operand) {
    switch o.Kind {
    case ir.KConst:
        line("mov %s, %d", reg, o.Imm)
    case ir.KTemp:
        l := alloc.Loc[o.ID]
        if l.Reg >= 0 {
            line("mov %s, %s", reg, allocRegs[l.Reg])
        } else {
            line("mov %s, [rbp%+d]", reg, spillDisp(l.Spill))
        }
    }
}
```

写回临时值：

```go
store := func(dst int, reg string) {
    l := alloc.Loc[dst]
    if l.Reg >= 0 {
        line("mov %s, %s", allocRegs[l.Reg], reg)
    } else {
        line("mov [rbp%+d], %s", spillDisp(l.Spill), reg)
    }
}
```

### 16.7.2 算术

```text
t2 = t0 + t1
```

假设 `t0 -> rbx`，`t1 -> r12`，`t2 -> r13`：

```asm
mov rax, rbx
mov rcx, r12
add rax, rcx
mov r13, rax
```

虽然这里多了几条 `mov`，但下一次使用 `t2` 时可以直接从 `r13` 读取，不需要访问内存。实现上总是先算到 `rax`，再写回目标位置；这叫“固定寄存器模板”，简单可靠。

除法和取模：

```asm
mov rax, ...
mov rcx, ...
cqo
idiv rcx
; Div: 结果在 rax
; Mod: 结果在 rdx，需要 mov rax, rdx
```

比较：

```asm
mov rax, ...
mov rcx, ...
cmp rax, rcx
setl al
movzx rax, al
```

### 16.7.3 变量与指针

| IR | 汇编 |
|---|---|
| `t = local[n]` | `mov rax, [rbp...]`；写回 `t` |
| `local[n] = t` | 读 `t` 到 `rax`；`mov [rbp...], rax` |
| `t = &local[n]` | `lea rax, [rbp...]`；写回 `t` |
| `t = global[i]` | `mov rax, [g_i]`；写回 `t` |
| `t = *p` | 读 `p` 到 `rax`；`mov rax, [rax]`；写回 |
| `*p = v` | 读 `p` 到 `rax`，`v` 到 `rcx`；`mov [rax], rcx` |
| `t = ptr_add p, i` | 读 `p` 到 `rax`，`i` 到 `rcx`；`shl rcx, 3`；`add rax, rcx`；写回 |

这里 `local[n]` 和溢出槽都用 `rbp` 相对偏移，但偏移的计算不同：局部槽位在保存区之后，溢出槽在全部局部槽位之后。

### 16.7.4 调用

```text
t5 = call f1(t3, t4)
```

代码生成：

```asm
mov rax, ...
push rax          ; 参数 0
mov rax, ...
push rax          ; 参数 1
call fn_1
add rsp, 16
mov r13, rax      ; 返回值写回 t5
```

参数仍然通过栈传递，和第 14 章的约定一致。因为临时值只分配在 callee-saved 寄存器或溢出槽里，`push` / `call` / 被调用函数都不会破坏它们。

### 16.7.5 内建函数与系统调用

- `print_int`：把参数放进 `rdi`，`call __print_int`；
- `print_bool`：同样输出 0/1；
- `print_str`：内联 `write` 系统调用，字符串标签来自数据段；
- `println`：输出换行；
- `alloc`：参数放进 `rdi`，`call __alloc`。

这些调用会破坏 `rax`、`rcx`、`rdx`、`rsi`、`rdi`、`r8`–`r11`，但不会破坏 `rbx`、`r12`–`r15`。这正是只把临时值分配到 callee-saved 寄存器的好处。

## 16.8 汇编文本与可执行文件

新后端不只是直接写机器码，它先生成文本汇编，再交给一个小型汇编器：

```text
优化后的 IR
  → GenerateRegAsm  → 汇编文本（.s）
  → asmtext.Assemble → x64.Assembler（机器码 + 数据 + 标签修复）
  → x64.LinkELF      → ELF 文件
```

### 16.8.1 汇编文本格式

[`code/x64/regcodegen.go`](../code/x64/regcodegen.go) 生成一个很小的 Intel 风格子集：

```asm
.data
g_0:
    .quad 0
str_0:
    .bytes 102, 105, 98
newline:
    .bytes 10
    .align 8
heap_ptr:
    .quad 0
heap_end:
    .quad 0

.text
_start:
    mov rax, 9
    xor rdi, rdi
    ...
```

指令形式：

```asm
mov rax, 42
mov rax, rbx
mov rax, [rbp-8]
mov [rbp-8], rax
mov rax, [g_0]
mov [g_0], rax
lea rax, [rbp-8]
lea rsi, [str_0]
add rax, rcx
sub rax, rcx
imul rax, rcx
idiv rcx
cmp rax, rcx
sete al
movzx rax, al
push rax
pop rax
call fn_1
je L_2_3
```

只支持我们生成的指令形式，不支持任意 x86-64。

### 16.8.2 文本汇编器

[`code/asmtext/asmtext.go`](../code/asmtext/asmtext.go) 逐行解析：

- `.data` / `.text` 切换段；
- `.quad` 写 8 字节；
- `.bytes` 写原始字节；
- `.align` 对齐；
- `label:` 记录代码或数据标签；
- 指令：解析助记符和操作数，调用第 13 章的 `x64.Assembler` 对应方法。

例如：

```asm
mov rax, [rbp-8]
```

被解析成：

```text
助记符: mov
目标:   rax（寄存器）
源:     [rbp-8]（基址 rbp，位移 -8）
```

然后调用：

```go
a.MovRM(x64.RAX, x64.RBP, -8)
```

这会把 `48 8B 45 F8` 写入代码缓冲区。所有标签、跳转和数据地址修复都复用第 13 章的 `Assembler`。

### 16.8.3 链接成 ELF

```go
a, _ := asmtext.Assemble(text)
img, _ := x64.LinkELF(a, "_start")
os.WriteFile(out, img, 0o755)
```

`LinkELF` 和第 15 章的 `BuildELF` 使用同一套布局：

- 代码从文件偏移 `0x1000` 开始；
- 虚拟地址 `0x401000`；
- 数据紧跟在代码之后；
- 单个 `PT_LOAD`，入口是 `_start` 的地址。

## 16.9 可选：直接使用内存形式的汇编数据

### 16.9.1 文本中转的代价

默认的 `cub regbuild` 走的是完整文本路径：

```text
IR
  → 生成汇编文本
  → asmtext 逐行解析
  → x64.Assembler 内存中的机器码
  → ELF
```

这条路径的好处是**可观察**：`cub asm` 打印的文本就是真正被汇编的输入，你可以把它保存成 `.s` 文件、用 `objdump` 对照、甚至改成 GNU `as` 的语法做实验。

但正式构建时，文本中转是有代价的：

- 每条指令都要格式化成一个字符串；
- 这些字符串要拼成一个大文本；
- `asmtext` 要再次切词、解析寄存器、解析内存操作数；
- 任何解析器的边界情况都可能成为新的错误来源。

既然指令选择已经知道要发哪条指令，为什么还要先变成字符串、再解析回来？

### 16.9.2 一个发射器接口

[`code/x64/regcodegen.go`](../code/x64/regcodegen.go) 把“指令选择”和“输出形式”分开。指令选择只依赖一个接口：

```go
type regEmitter interface {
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
    SubRI(r Reg, imm int32)
    AddRI(r Reg, imm int32)
    CmpRI(r Reg, imm int32)
    ShlRI(r Reg, imm byte)
    Inc(r Reg)
    Dec(r Reg)
    MovByteMR(base Reg, disp int32, src Reg)
    MovByteMRI(base Reg, disp int32, imm byte)
    AddRI8(r Reg, imm byte)
    // ...
}
```

这个接口有两个实现。

**文本发射器** `textRegEmitter`：每个方法往 `strings.Builder` 里写一行汇编文本，和前面的 `GenerateRegAsm` 完全一样。

**直接发射器** `directRegEmitter`：内嵌一个 `*x64.Assembler`，每个方法直接调用第 13 章的编码器：

```go
type directRegEmitter struct {
    *Assembler
}

func (d *directRegEmitter) Data() {}
func (d *directRegEmitter) Text() {}
func (d *directRegEmitter) Align(n int) { d.AlignData(n) }
func (d *directRegEmitter) Quad(v int64) {
    var b [8]byte
    binary.LittleEndian.PutUint64(b[:], uint64(v))
    d.AddData(b[:])
}
func (d *directRegEmitter) Bytes(bs []byte) { d.AddData(bs) }
```

`MovRI`、`MovRR`、`Push`、`Call`、`Jcc` 这些方法直接由内嵌的 `*Assembler` 提供，不需要再写一遍。数据段也直接写入 `Assembler` 的 `data` 缓冲区。

### 16.9.3 同一套指令选择，两种输出

核心生成函数只写一次：

```go
func generateReg(e regEmitter, p *ir.Program, allocs []*regalloc.Result) error {
    e.Data()
    // 全局变量、字符串、newline、heap_ptr、heap_end
    // _start、运行时、每个函数
    // 全部通过 e.MovRI / e.Call / e.Label ...
}
```

于是有两个入口：

```go
// 文本路径：返回汇编文本，稍后交给 asmtext 解析
func GenerateRegAsm(p *ir.Program, allocs []*regalloc.Result) (string, error) {
    e := &textRegEmitter{}
    if err := generateReg(e, p, allocs); err != nil {
        return "", err
    }
    return e.String(), nil
}

// 直接路径：返回已经填好机器码和数据的 Assembler
func GenerateRegAssembler(p *ir.Program, allocs []*regalloc.Result) (*Assembler, error) {
    e := &directRegEmitter{Assembler: New()}
    if err := generateReg(e, p, allocs); err != nil {
        return nil, err
    }
    return e.Assembler, nil
}
```

两条路径的指令选择完全相同，只是一条把指令**写成文本**，另一条把指令**直接编码进内存**。

```text
文本路径：
  IR → generateReg(textRegEmitter) → 汇编文本
     → asmtext.Assemble → Assembler → LinkELF → ELF

直接路径：
  IR → generateReg(directRegEmitter) → Assembler → LinkELF → ELF
```

### 16.9.4 命令行开关

`regbuild` 默认仍然走文本路径：

```bash
./cub regbuild examples/fib.cub -o fib-text.elf
```

加上 `-direct` 后跳过文本和 `asmtext`：

```bash
./cub regbuild examples/fib.cub -o fib-direct.elf -direct
```

输出：

```text
wrote fib-direct.elf (4912 bytes, direct mode)
```

两条路径生成的 ELF 应该是**逐字节相同**的：它们使用相同的寄存器分配、相同的指令模板、相同的 `Assembler` 编码和相同的 `LinkELF` 布局。你可以验证：

```bash
./cub regbuild examples/fib.cub -o /tmp/a.elf
./cub regbuild examples/fib.cub -o /tmp/b.elf -direct
sha256sum /tmp/a.elf /tmp/b.elf
```

### 16.9.5 什么时候用哪一种

| 场景 | 建议路径 |
|---|---|
| 学习、调试、观察生成的指令 | 文本路径 |
| 想用外部工具分析汇编 | 文本路径 |
| 修改汇编文本、实验指令模板 | 文本路径 |
| 正常构建，追求更少开销 | 直接路径 |
| 不想维护/触发文本解析器 | 直接路径 |

`cub asm` 始终打印文本，因为它的目的就是“看”。`cub regbuild` 默认用文本路径，是为了让读者确认“可执行文件确实来自这份汇编”；成熟工具链完全可以选择直接路径。

## 16.10 一个会溢出的例子

[`code/examples/spill.cub`](../code/examples/spill.cub)：

```c
var a: int = 1;
var b: int = 2;
var c: int = 3;
var d: int = 4;
var e: int = 5;
var f: int = 6;
var g: int = 7;
var h: int = 8;

func sum8(p1: int, p2: int, p3: int, p4: int, p5: int, p6: int, p7: int, p8: int): int {
    return p1 + p2 + p3 + p4 + p5 + p6 + p7 + p8;
}

func main(): int {
    print_int(sum8(a, b, c, d, e, f, g, h));
    println();
    return 0;
}
```

`sum8` 的 8 个参数在调用前都要先求值。于是 8 个临时值在 `call` 之前同时活跃，而只有 5 个寄存器，至少有 3 个要溢出。

查看汇编：

```bash
./cub asm examples/spill.cub
```

会看到 `main` 的序言保存了 5 个 callee-saved 寄存器：

```asm
fn_2:
    push rbp
    mov  rbp, rsp
    sub  rsp, ...
    mov  [rbp-8], rbx
    mov  [rbp-16], r12
    mov  [rbp-24], r13
    mov  [rbp-32], r14
    mov  [rbp-40], r15
```

以及溢出槽的读写：

```asm
    mov  [rbp-64], rax
    mov  [rbp-56], rax
    mov  [rbp-48], rax
    ...
    mov  rax, [rbp-64]
    ...
```

构建并运行：

```bash
./cub regbuild examples/spill.cub -o spill.elf
./spill.elf
```

输出：

```text
36
```

## 16.11 命令

```bash
./cub asm      examples/fib.cub            # 打印寄存器分配后的汇编
./cub regbuild examples/fib.cub -o fib.elf # 汇编文本 → 机器码 → ELF
./cub regbuild examples/fib.cub -o fib-direct.elf -direct
./fib.elf
```

`-direct` 走内存直写路径，不生成文本，也不调用 `asmtext`。

原来的：

```bash
./cub build examples/fib.cub -o fib-stack.elf
```

仍然可用，走的是第 14 章的栈式后端。所有路径输出相同，可以互相对拍。

## 16.12 正确性要点

寄存器分配最容易出错的地方：

### 16.12.1 活跃性必须覆盖循环

如果只用“临时值第一次出现到最后一次出现”的线性区间，循环中的临时值可能在反向边上被错误地认为已经死亡。本章直接对 CFG 做数据流迭代，循环会自然收敛。

### 16.12.2 调用会破坏 caller-saved 寄存器

`rax`、`rcx`、`rdx`、`rsi`、`rdi`、`r8`–`r11` 在调用后不可信。本章不把临时值分配给它们，从根本上避免这个问题。

### 16.12.3 callee-saved 寄存器要保存和恢复

函数使用了 `rbx`、`r12`–`r15` 中的某几个，就必须在序言保存、尾声恢复。只保存实际用到的寄存器，而不是全部 5 个。

### 16.12.4 溢出槽不能和局部槽位重叠

局部槽位从 `saveArea` 之后开始，溢出槽从全部局部槽位之后开始。帧大小要按 16 字节对齐。

### 16.12.5 `div` / `idiv` 破坏 `rdx`

除法前要 `cqo`，除法后用 `rax`（商）或 `rdx`（余数）。不要把活着的临时值放在 `rdx` 里跨过除法；本章的临时值放在 callee-saved 寄存器，所以安全。

## 16.13 局限与改进

本章的分配器是一个清晰但朴素的教学实现：

- 只有 5 个可分配寄存器；
- 没有使用 caller-saved 寄存器；
- 没有 move coalescing（合并复制）；
- 没有活跃区间分裂；
- 溢出候选一旦选中就不再尝试着色；
- 没有根据循环深度计算溢出代价；
- 指令选择总是经过 `rax`，没有做寄存器合并；
- 汇编文本只支持本后端生成的子集。

可以继续做的练习：

1. 增加 `rsi`、`rdi`、`r8`–`r11` 等 caller-saved 寄存器，并对跨调用的临时值限制颜色；
2. 实现线性扫描分配器，和本章的图着色对比；
3. 实现 move coalescing：如果 `t1 = t0`，尽量让它们同色；
4. 给溢出候选计算代价（循环里的溢出更贵）；
5. 实现活跃区间分裂，减少溢出；
6. 在 `asmtext` 中加入更多指令，使它成为真正可复用的汇编器；
7. 用 `objdump` 对比栈式后端和寄存器分配后端的代码大小、指令数。

## 16.14 练习

1. 在 `spill.cub` 中把参数减到 5 个，观察溢出槽是否消失。
2. 写一个循环，循环体内有 6 个同时活跃的变量，验证分配器会溢出哪些临时值。
3. 修改 `NumRegs` 为 3，重新运行所有示例，解释结果。
4. 打印每个函数的分配结果：每个临时值分到了哪个寄存器或溢出槽。
5. 在 `asmtext` 中实现 `and`、`or` 指令，并在 [`code/x64/asm.go`](../code/x64/asm.go) 中补上编码。
6. 实现 caller-saved 寄存器分配：跨调用的临时值不能使用这些寄存器（提示：可以在干扰图中加入“调用点活跃”的特殊约束）。
7. 对比文本路径和 `-direct` 路径的构建耗时、内存分配和 ELF 哈希；尝试在直接模式下输出每条指令的注释，看看如何做到“直接生成机器码但保留可读日志”。

下一章，我们回到语言层，完成指针与内存的最后一块拼图。
