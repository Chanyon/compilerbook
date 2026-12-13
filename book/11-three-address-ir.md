# 第 11 章 三地址 IR 与优化

## 11.1 为什么还需要一层 IR

第 7 到第 9 章，我们已经能把语法树直接翻译成字节码：

```text
AST ──► 栈式字节码
```

这条路能跑通，但它有一个问题：**优化很难做**。

语法树是嵌套的，字节码是栈式的。想在“`a + b` 的结果只被使用一次”这种层面上做分析，必须同时理解树的形状和栈的深度。更麻烦的是，很多优化需要知道“这个值从哪里来、到哪里去”，而栈式代码把数据流隐藏在 `push` / `pop` 的顺序里。

工业编译器通常在 AST 和后端之间插入一层**中间表示**（IR，Intermediate Representation）。IR 比 AST 更接近机器，但还没有绑定寄存器、指令编码和调用约定。它应该：

- 指令是线性的，便于遍历；
- 每个值有明确的名字，便于分析；
- 控制流用标签和跳转表示，便于构造控制流图；
- 不依赖具体后端，可以被解释、编译成字节码，或编译成机器码。

本章实现的是一种经典的 IR：**三地址码**（three-address code，TAC）。

## 11.2 什么是“三地址”

三地址码的名字来自它的典型形式：

```text
x = y op z
```

一条指令最多涉及三个“地址”：

- 一个目的地 `x`；
- 两个源操作数 `y`、`z`。

例如：

```c
t0 = a + b
t1 = t0 * c
```

每条指令只做一件小事。复杂的表达式被拆成一串这样的小指令。

三地址码不要求每个操作数都必须是变量。常量可以直接出现：

```text
t0 = t1 + 5
```

也不要求一定有目的地。跳转、存储、返回、输出都没有“结果”：

```text
if t0 == 0 goto L1
local[2] = t1
return t0
```

关键是：**指令之间的关系是显式的**。`t1` 被哪条指令定义、被哪些指令使用，一目了然。

## 11.3 IR 的数据结构

[`code/ir/ir.go`](../code/ir/ir.go) 定义了 IR 的核心类型。

### 11.3.1 操作数

```go
type OperandKind uint8

const (
    KNone OperandKind = iota
    KTemp
    KConst
)

type Operand struct {
    Kind OperandKind
    ID   int
    Imm  int64
}
```

- `KTemp`：虚拟寄存器，编号在函数内唯一；
- `KConst`：整数常量；
- `KNone`：空操作数（例如只使用一个源的指令，第二个源就是空的）。

构造辅助函数：

```go
func T(id int) Operand { return Operand{Kind: KTemp, ID: id} }
func C(v int64) Operand { return Operand{Kind: KConst, Imm: v} }
```

`KNone` 是零值。这一点很重要：如果零值被当成 `KTemp(0)`，那么所有“没有第二个操作数”的指令都会假装使用了 `t0`，活跃性分析会完全错误。这是设计 IR 时很容易踩的坑。

### 11.3.2 指令

```go
type Instr struct {
    Op   Op
    Dst  int
    A, B Operand
    Args []Operand
    Imm  int64
}
```

- `Dst`：目的虚拟寄存器编号（没有结果时为 0，不使用）；
- `A`、`B`：两个源操作数；
- `Args`：函数调用的实参列表；
- `Imm`：附加立即数，含义由 `Op` 决定。

`Imm` 的用途：

| 指令 | `Imm` 的含义 |
|---|---|
| `LoadLocal` / `StoreLocal` / `AddrLocal` | 局部槽位 |
| `LoadGlobal` / `StoreGlobal` / `AddrGlobal` | 全局下标 |
| `Label` / `Jump` / `JumpIfZero` / `JumpIfNotZero` | 标签编号 |
| `Call` | 函数下标 |
| `PrintStr` | 字符串池下标 |

指令集：

```text
Copy  Neg  Not
Add  Sub  Mul  Div  Mod
Eq  Ne  Lt  Le  Gt  Ge
LoadLocal  StoreLocal  AddrLocal
LoadGlobal  StoreGlobal  AddrGlobal
LoadInd  StoreInd  PtrAdd
Label  Jump  JumpIfZero  JumpIfNotZero
Call  Return
PrintInt  PrintBool  PrintStr  Println
Alloc
```

和字节码相比，IR 没有 `PUSH` / `POP`。操作数直接按名字引用，栈的细节被隐藏了。

第 10 章的模块信息在语义分析阶段已经变成了全局唯一的 `FuncDecl.Index` 和 `VarDecl.Index`，所以 IR 不需要再关心“这个名字来自哪个模块”。`mathx.add` 和 `app.add` 在 IR 里只是两个不同的函数下标。

### 11.3.3 函数与程序

```go
type Func struct {
    Name      string
    NArgs     int
    NLocals   int
    Instrs    []Instr
    TempCount int
}

type Program struct {
    Funcs   []*Func
    Init    int
    Main    int
    Globals int
    Strings []string
}
```

- `NLocals` 来自语义分析，包含参数和局部变量；
- `TempCount` 是 IR 临时值的数量；
- 函数 0 仍然是 `__init`，用户函数从 1 开始；
- `Init` / `Main` 保存入口函数下标。

## 11.4 从 AST 降级到 IR

[`code/ir/ir.go`](../code/ir/ir.go) 的 `Compile` 和 `bytecode.Compile` 结构非常相似，但生成的是 IR。

### 11.4.1 临时值

```go
func (l *lowerer) temp() int {
    id := l.f.TempCount
    l.f.TempCount++
    return id
}
```

每个函数有自己的临时值编号，从 `t0` 开始。不同函数的 `t0` 互不相干。

### 11.4.2 变量

读取变量：

```go
case *ast.Ident:
    d := l.temp()
    if n.Obj.IsGlobal {
        l.add(Instr{Op: LoadGlobal, Dst: d, Imm: int64(n.Obj.GlobalIndex)})
    } else {
        l.add(Instr{Op: LoadLocal, Dst: d, Imm: int64(n.Obj.Slot)})
    }
    return T(d), nil
```

`a + b` 会变成：

```text
t0 = local[0]      ; a
t1 = local[1]      ; b
t2 = t0 + t1
```

和字节码版本相比，结果不再“在栈顶”，而是明确写在 `t2` 里。

### 11.4.3 二元表达式

```go
a, _ := l.expr(n.X)
b, _ := l.expr(n.Y)
d := l.temp()
l.add(Instr{Op: op, Dst: d, A: a, B: b})
return T(d), nil
```

指针加法和减法需要特殊处理：

```text
t0 = ptr_add p, i     ; p + i
t1 = neg i
t2 = ptr_add p, t1    ; p - i
```

IR 层的 `PtrAdd` 仍然以“元素”为单位。第 14 章会把它翻译成机器指令，并在那里乘以 8。

### 11.4.4 短路逻辑

`&&` 和 `||` 在 IR 里也是控制流：

```text
t0 = a
if t0 == 0 goto Lfalse
t1 = b
t2 = t1
goto Lend
Lfalse:
t2 = 0
Lend:
```

`||` 类似，只是条件跳转变成 `if t != 0 goto Ltrue`，真分支赋 1。

这里用了一个结果临时值 `t2`，两个分支都给它赋值。IR 没有 SSA 的 `phi` 节点，所以用普通的 `Copy` 在汇合点合并值。

### 11.4.5 控制流

```c
if cond {
    then
} else {
    els
}
```

降级为：

```text
<cond>
if cond == 0 goto Lelse
<then>
goto Lend
Lelse:
<els>
Lend:
```

`while`：

```text
Lstart:
<cond>
if cond == 0 goto Lend
<body>
goto Lstart
Lend:
```

和字节码版本的跳转完全一样，只是条件值有了名字，而不是隐含在栈顶。

### 11.4.6 函数调用

```go
args[i] = l.expr(n.Args[i])
d := l.temp()
l.add(Instr{Op: Call, Dst: d, Args: args, Imm: int64(l.idx[n.Func])})
return T(d), nil
```

实参从左到右求值，结果写入一个新的临时值。内建函数有专用指令：

```text
t0 = print_int t1
t1 = print_str #0
t2 = alloc t3
```

`Print*` 的 `Dst` 表示内建函数的返回值。在 Cub 里它们都返回 0，优化器可以利用这一点。

## 11.5 临时值如何变成栈槽

IR 里有虚拟寄存器，真实机器上没有“无限寄存器”。在寄存器分配之前，最简单、最可靠的办法是把每个临时值放到栈上。

[`code/bytecode/fromir.go`](../code/bytecode/fromir.go) 做这件事：

```go
info := &FuncInfo{
    Name: f.Name, Start: len(out.Code),
    NArgs: f.NArgs, NLocals: f.NLocals + f.TempCount,
}
```

临时值 `tN` 的槽位是：

```text
slot(tN) = f.NLocals + N
```

例如函数有 3 个源级槽位，那么：

```text
t0 -> local[3]
t1 -> local[4]
t2 -> local[5]
```

IR 的 `LoadLocal` 仍然使用源级槽位；只有临时值访问使用扩展后的槽位。字节码函数帧因此比源级 `NLocals` 大，但这不需要改虚拟机或机器码后端。

`CompileIR` 还负责把 IR 的标签跳转回填成字节码 PC：

```go
case ir.Label:
    labelPC[int(in.Imm)] = len(out.Code)
case ir.Jump:
    pc := emit(Jmp, 0, 0)
    fixups = append(fixups, jumpFix{pc: pc, label: int(in.Imm)})
```

函数生成完后：

```go
for _, fx := range fixups {
    pc := labelPC[fx.label]
    out.Code[fx.pc].A = int64(pc)
}
```

这和第 8 章的标签回填是同一种技术，只是标签从 AST 阶段移到了 IR 阶段。

## 11.6 优化器的总体结构

[`code/ir/opt.go`](../code/ir/opt.go) 实现了一个小而完整的优化流水线：

```go
func Optimize(p *Program) Stats {
    var st Stats
    for _, f := range p.Funcs {
        for round := 0; round < 8; round++ {
            changed := false
            if foldConstants(f, &st) { changed = true }
            if propagateCopies(f, &st) { changed = true }
            if simplifyCFG(f, &st) { changed = true }
            if removeUnreachable(f, &st) { changed = true }
            if deadCode(f, &st) { changed = true }
            if !changed { break }
        }
    }
}
```

每一遍都可能让另一遍发现新机会，所以重复到不动点（最多 8 轮）。

| 优化 | 做什么 |
|---|---|
| 常量折叠 | `2 * 3` → `6` |
| 局部常量传播 | `local[0] = 7; t = local[0]` → `t = 7` |
| 代数化简 | `x + 0`、`x * 1`、`x * 0` |
| 复制传播 | `t1 = t0; use t1` → `use t0` |
| 跳转化简 | `if 1 == 0 goto L` → 删除；`if 0 == 0 goto L` → `goto L` |
| 不可达块删除 | 删除没有路径到达的基本块 |
| 无用代码删除 | 删除结果没人使用、且没有副作用的纯指令 |

## 11.7 常量折叠与局部常量传播

### 11.7.1 折叠

`foldConstants` 在基本块内维护两个表：

```go
consts      := map[int]int64{} // 临时值 -> 常量
localConsts := map[int]int64{} // 局部槽位 -> 常量
```

遇到二元运算：

```go
a, oka := isConst(in.A)
b, okb := isConst(in.B)
if oka && okb {
    if v, ok := evalBin(in.Op, a, b); ok {
        in.Op = Copy
        in.A = C(v)
        in.B = Operand{}
        consts[in.Dst] = v
    }
}
```

`x = 2 * 3` 变成 `x = 6`。除法/取模只有在除数非零时才折叠；否则会改变“运行时应当报错”的行为。

### 11.7.2 局部变量

仅仅折叠临时值还不够。真实程序里，常量经常先存进变量：

```c
var a: int = 1 + 2 * 3;
var b: int = a + 0;
```

IR：

```text
t0 = 2 * 3
t1 = 1 + t0
local[0] = t1
t2 = local[0]
t3 = t2 + 0
local[1] = t3
```

优化器记录 `local[0] = 7`，于是 `t2 = local[0]` 可以直接变成 `t2 = 7`，再折叠 `t3`，最终：

```text
local[0] = 7
local[1] = 7
```

什么时候必须清空 `localConsts`？

- `AddrLocal`：取地址后，指针可能改写这个局部变量；
- `StoreInd`：通过指针写入，可能别名任何局部变量；
- `Call`：指针可能作为参数传进去，被调函数可能改写它；
- `Label`：控制流汇合，不同路径上的常量可能不同。

这是“保守但正确”的典型例子。优化器宁可少优化，也不能把程序改错。

## 11.8 代数化简

一些运算有恒等式：

```text
x + 0 = x
0 + x = x
x - 0 = x
x * 1 = x
1 * x = x
x * 0 = 0
x / 1 = x
x % 1 = 0
x == x = 1
x != x = 0
```

[`code/ir/opt.go`](../code/ir/opt.go) 的 `setCopyIdentity` 把这些模式改写成 `Copy`：

```go
func setCopyIdentity(in *Instr) bool {
    b, okb := isConst(in.B)
    a, oka := isConst(in.A)
    switch in.Op {
    case Add:
        if okb && b == 0 { return copyFrom(in.A) }
        if oka && a == 0 { return copyFrom(in.B) }
    case Mul:
        if (oka && a == 0) || (okb && b == 0) {
            return copyFrom(C(0))
        }
        if okb && b == 1 { return copyFrom(in.A) }
        if oka && a == 1 { return copyFrom(in.B) }
    // ...
    }
    return false
}
```

注意 `x * 0 = 0` 的前提是：`x` 的那条计算指令已经执行过。如果 `x` 来自一次可能除零的除法，除法仍然会先执行、仍然会报错；我们只是不把它的结果继续传播。优化没有改变可观察行为。

## 11.9 复制传播

```text
t1 = t0
t2 = t1 + 1
```

如果 `t1` 只是一个副本，可以把 `t2` 改成：

```text
t2 = t0 + 1
```

`propagateCopies` 在基本块内维护 `temp -> Operand` 的别名表：

```go
aliases := map[int]Operand{}
```

遇到 `Copy d, A` 时：

```go
aliases[d] = A
```

遇到使用 `d` 的地方，就把 `d` 替换成 `A`。但有一个关键规则：**定义会杀死别名**。

```go
delete(aliases, in.Dst)
for k, v := range aliases {
    if v.Kind == KTemp && v.ID == in.Dst {
        delete(aliases, k)
    }
}
```

如果 `t5 = 10`，那么所有“`t7` 是 `t5` 的副本”的别名都失效了，因为 `t5` 的值变了。

`Label` 处也要清空别名表，因为不同前驱可能带来不同的值。

## 11.10 控制流图与活跃性分析

无用代码删除（dead code elimination，DCE）需要回答：

> 在这个程序点上，临时值 `t` 的值以后还会被使用吗？

这需要**控制流图**（CFG）和**活跃性分析**（liveness analysis）。

### 11.10.1 基本块

基本块是一段顺序执行、中间没有跳转目标的指令序列。划分方法：

1. 第一条指令是 leader；
2. 每个标签是 leader；
3. 每条跳转/返回指令的下一条是 leader。

`buildBlocks` 实现这个划分。每个块记录：

```go
type block struct {
    start, end int
    succ       []int
    use, def   map[int]bool
    liveIn     map[int]bool
    liveOut    map[int]bool
}
```

### 11.10.2 use 与 def

- `use`：在块内**先被读、后可能被写**的临时值；
- `def`：在块内被定义的临时值。

```go
for _, in := range block {
    for _, u := range Uses(in) {
        if !def[u] { use[u] = true }
    }
    if Defines(in.Op) { def[in.Dst] = true }
}
```

`Uses` 和 `Defines` 在 `ir.go` 里定义。注意 `StoreInd` 使用了地址和值，`JumpIfZero` 使用了条件，`Call` 使用了所有实参。

### 11.10.3 数据流方程

活跃性是反向数据流：

```text
liveOut(B) = ∪ liveIn(S)   for S in succ(B)
liveIn(B)  = use(B) ∪ (liveOut(B) - def(B))
```

反复迭代，直到所有集合不再变化。循环会让集合变大，最终稳定。

### 11.10.4 删除无用指令

知道每个块的 `liveOut` 后，从块尾向前扫描：

```go
live := copy(liveOut)
for i := end-1; i >= start; i-- {
    in := instrs[i]
    if Defines(in.Op) && isPure(in.Op) && !live[in.Dst] {
        in.Op = Nop   // 结果没人用，删掉
        continue
    }
    if Defines(in.Op) { delete(live, in.Dst) }
    for _, u := range Uses(in) { live[u] = true }
}
```

这里最重要的词是 **pure**。只有没有副作用的指令才能因为“结果没人用”而删除。

我们的 `isPure` 只包含：

```text
Copy  Neg  Not  Add  Sub  Mul
Eq  Ne  Lt  Le  Gt  Ge
LoadLocal  LoadGlobal  AddrLocal  AddrGlobal
```

以下指令即使在结果没人用时也**不能删**：

| 指令 | 原因 |
|---|---|
| `Div` / `Mod` | 除数为 0 会报错 |
| `LoadInd` | 空指针/越界会报错 |
| `PtrAdd` | 可能形成无效指针，保守保留 |
| `Alloc` | 有堆分配副作用 |
| `Call` | 可能输出、写内存、递归 |
| `Print*` | 有输出 |
| `Store*` | 写内存 |
| `Jump*` / `Return` | 控制流 |

保守的代价是少删几条指令；错误的代价是程序行为改变。编译器优化必须站在“保守”这一边。

## 11.11 不可达代码删除

有些代码根本没有路径到达：

```c
if false {
    print_str("never\n");
}
```

常量折叠会把条件变成“永远不跳”，随后分支的一侧就不可达。

`removeUnreachable` 从入口块 0 出发，沿 CFG 的后继做广度优先搜索，标记所有可达块。没有被标记的块整块删除。

这里有一个容易忽略的细节：**只包含标签、没有真实指令的块必须“落到”下一个块**。否则：

```text
L1:
L2:
return 0
```

`L1` 块只有标签，`L2` 块包含 `return`。如果 `L1` 没有后继，`L2` 就会被误判为不可达，`return` 被删掉。

修复方法是：`lastReal` 返回 -1 时，仍然添加“顺序后继”：

```go
if last < 0 {
    idx := indexOfBlock(blocks, b)
    if idx+1 < len(blocks) {
        b.succ = append(b.succ, idx+1)
    }
    continue
}
```

这个 bug 在开发本章代码时真实出现过：优化后的 IR 少了一个 `return`，虚拟机直接跑飞。它提醒我们：**控制流分析里，“空”不等于“结束”**。

## 11.12 一个完整的优化例子

[`code/examples/optimize.cub`](../code/examples/optimize.cub)：

```c
func main(): int {
    var a: int = 1 + 2 * 3;
    var b: int = a + 0;
    var c: int = b * 1;
    print_int(c);
    println();

    var dead: int = 40 + 2;
    if true {
        print_str("then\n");
    } else {
        print_str("else\n");
    }

    if 1 == 2 {
        print_str("never\n");
    }

    return 0;
}
```

优化前：

```text
func 1 main (args=0 locals=4 temps=14)
  t0 = 2 * 3
  t1 = 1 + t0
  local[0] = t1
  t2 = local[0]
  t3 = t2 + 0
  local[1] = t3
  t4 = local[1]
  t5 = t4 * 1
  local[2] = t5
  t6 = local[2]
  t7 = print_int t6
  t8 = println
  t9 = 40 + 2
  local[3] = t9
  if 1 == 0 goto L1
  t10 = print_str #0
  goto L2
  L1:
  t11 = print_str #1
  L2:
  t12 = 1 == 2
  if t12 == 0 goto L3
  t13 = print_str #2
  goto L4
  L3:
  L4:
  return 0
```

优化后：

```text
func 1 main (args=0 locals=4 temps=14)
  local[0] = 7
  local[1] = 7
  local[2] = 7
  t7 = print_int 7
  t8 = println
  local[3] = 42
  t10 = print_str #0
  L2:
  L3:
  L4:
  return 0
```

统计：

```text
instructions: 29 -> 12, folded=11, copied=0, dead=9, unreachable=7
```

逐条解释：

- `2 * 3`、`1 + 6` 被折叠成 7；
- `a + 0`、`b * 1` 被代数化简，局部常量传播让 `b`、`c` 也变成 7；
- `if true` 的条件 `1 == 0` 是假，`else` 分支被删除；
- `if 1 == 2` 的条件恒假，整个 `then` 分支被删除；
- `dead` 的计算 `40 + 2` 被折叠成 42，但 `local[3] = 42` 被保留——这是一次**存储**，可能通过指针被观察到；
- `L2 L3 L4` 这些标签暂时保留。它们已经没有人跳转，但删除标签需要额外的引用计数；本书把这一步留作练习。

输出不变：

```text
7
then
```

## 11.13 接入流水线

在引入 IR 之前，`cub vm` 和 `cub build` 直接调用：

```go
bc, _ := bytecode.Compile(prog)
```

现在改为：

```go
irp, _ := ir.Compile(prog)
ir.Optimize(irp)
bc, _ := bytecode.CompileIR(irp)
```

`bytecode.Compile` 仍然保留在仓库里。它是一个“直接降级器”，对应第 7–9 章的讲解；`bytecode.CompileIR` 是现在的默认路径。保留两者有一个好处：你可以在代码里用同一个程序对比“直接字节码”和“IR 优化后字节码”的指令数量——把 `cmd/cub` 里的 `buildBytecode` 临时改成直接调用 `bytecode.Compile(prog)` 即可。

命令行增加了：

```bash
./cub ir examples/optimize.cub
```

它会打印优化前后的 IR 和统计信息。

`cub bc` 打印的是**优化后**的字节码；`cub vm` 和 `cub build` 也都走优化路径。解释器 `cub run` 仍然直接遍历 AST，不经过 IR——解释器的目标是清晰，而不是性能。

## 11.14 局限与下一步

本章的优化器刻意保持简单：

- **没有 SSA**：临时值可以被多次赋值；没有 `phi` 节点。SSA 能让很多分析更简单，但需要额外的构造和销毁阶段。
- **常量传播只在基本块内**：跨块传播需要每个块入口的常量合并（只有所有前驱都相同的常量才能传播）。
- **没有全局值编号（GVN）**：重复的子表达式不会被合并。
- **没有寄存器分配**：临时值全部放在栈槽里。下一步可以把活跃区间映射到寄存器。
- **没有内联、循环优化、逃逸分析**：这些是工业优化器的主题。

但这条流水线已经具备真实编译器的骨架：

```text
AST
  │  降级
  ▼
三地址 IR
  │  常量折叠 / 传播 / CFG / DCE
  ▼
优化后的 IR
  │
  ├──► 栈式字节码 ──► 虚拟机
  │
  └──► x86-64 机器码 ──► ELF
```

## 11.15 练习

1. 实现**跨基本块常量传播**。提示：为每个块计算 `in` 常量集合，在汇合点取交集。
2. 实现**公共子表达式消除**：如果同一个 `op a b` 在同一个块内已经计算过，复用之前的结果。
3. 实现**无用标签删除**：统计所有跳转目标，删除没有被引用的 `Label`。
4. 实现**局部变量死存储删除**：如果 `local[x] = v` 之后再也没有 `LoadLocal x`，且没有 `AddrLocal x`，删除这次存储。注意 `StoreInd` 和 `Call` 的别名问题。
5. 把 `Copy` 传播扩展到跨块，构造 SSA 形式。你需要为每个汇合点插入 `phi`。
6. 给优化器加一个 `-O0` / `-O1` 开关，比较优化前后的字节码和运行时间。
7. 用 `cub ir` 观察 `examples/features.cub`，找出至少三处可以进一步优化的地方。

下一章，我们终于进入真实的 x86-64：先学习汇编，再学习指令编码。
