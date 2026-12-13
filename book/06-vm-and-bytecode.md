# 第 6 章 虚拟机与字节码

## 6.1 为什么需要中间层

有了 AST 解释器，为什么还要字节码？

因为 AST 是树，CPU 是线性的。把树直接翻译成机器码当然可以，但会同时面对两个难题：

1. 树的结构如何映射到指令；
2. 指令如何编码成字节。

字节码把这两个问题分开：

```text
AST ──► 字节码（线性、简单、与平台无关）
              │
              ├──► 虚拟机执行（Go 的 switch）
              │
              └──► x64 机器码（第 14 章）
```

字节码是一台“理想机器”的指令集。它的指令很短，语义很清楚，没有寄存器分配，也没有指令编码。先把程序编译到这台机器上，确认语义正确，再翻译到真实机器，会容易得多。

为了先建立直觉，第 7–9 章会直接从 AST 生成这种字节码。第 11 章会在 AST 与字节码之间加入**三地址 IR**，并让虚拟机和机器码后端消费优化后的 IR。

## 6.2 一台栈式机器

Cub 的虚拟机是一台**栈式机器**：

- 所有表达式的结果都压在一个**操作数栈**上；
- 二元运算从栈顶弹出两个值，计算后压回结果；
- 局部变量不在栈顶，而在当前**帧**的固定槽位里；
- 函数调用会创建新帧，参数从操作数栈复制到新帧。

例如：

```c
a + b * 2
```

编译成：

```text
LOAD_LOCAL a
LOAD_LOCAL b
PUSH 2
MUL
ADD
```

执行过程：

```text
指令            操作数栈（栈顶在右）
LOAD_LOCAL a    [a]
LOAD_LOCAL b    [a, b]
PUSH 2          [a, b, 2]
MUL             [a, b*2]
ADD             [a + b*2]
```

栈顶就是“当前值”。这就是为什么栈式字节码不需要为每个临时值起名字。

## 6.3 指令集

[`code/bytecode/bytecode.go`](../code/bytecode/bytecode.go) 定义了全部指令：

```go
type Op uint8

const (
    Push Op = iota
    Pop
    LoadLocal
    StoreLocal
    AddrLocal
    LoadGlobal
    StoreGlobal
    AddrGlobal
    LoadInd
    StoreInd
    Add
    Sub
    Mul
    Div
    Mod
    Neg
    Not
    Eq
    Ne
    Lt
    Le
    Gt
    Ge
    Jmp
    Jz
    Jnz
    Call
    Ret
    PrintInt
    PrintBool
    PrintStr
    Println
    Alloc
    PtrAdd
)
```

每条指令最多带两个整数参数：

```go
type Instr struct {
    Op Op
    A  int64
    B  int64
}
```

参数的含义由 `Op` 决定：

| 指令 | A | B | 语义 |
|---|---|---|---|
| `PUSH` | 立即数 | — | 压入 A |
| `POP` | — | — | 弹出一个值 |
| `LOAD_LOCAL` | 槽位 | — | 压入当前帧第 A 个槽位 |
| `STORE_LOCAL` | 槽位 | — | 弹出值，写入第 A 个槽位 |
| `ADDR_LOCAL` | 槽位 | — | 压入第 A 个槽位的地址 |
| `LOAD_GLOBAL` | 全局下标 | — | 压入全局变量 |
| `STORE_GLOBAL` | 全局下标 | — | 弹出值，写入全局变量 |
| `ADDR_GLOBAL` | 全局下标 | — | 压入全局变量地址 |
| `LOAD_IND` | — | — | 弹出地址，压入该地址的值 |
| `STORE_IND` | — | — | 弹出值，再弹出地址，写入 |
| `ADD`…`MOD` | — | — | 二元算术 |
| `NEG` / `NOT` | — | — | 一元运算 |
| `EQ`…`GE` | — | — | 比较，压入 0/1 |
| `JMP` | 目标 PC | — | 无条件跳转 |
| `JZ` | 目标 PC | — | 弹出值，为 0 则跳转 |
| `JNZ` | 目标 PC | — | 弹出值，非 0 则跳转 |
| `CALL` | 函数下标 | 参数个数 | 调用函数 |
| `RET` | — | — | 弹出返回值，返回调用者 |
| `PRINT_INT` | — | — | 弹出并输出整数，压入 0 |
| `PRINT_BOOL` | — | — | 输出 1/0，压入 0 |
| `PRINT_STR` | 字符串下标 | — | 输出字符串，压入 0 |
| `PRINTLN` | — | — | 输出换行，压入 0 |
| `ALLOC` | — | — | 弹出元素个数，压入堆地址 |
| `PTR_ADD` | — | — | 弹出下标和指针，压入新指针 |

注意 `PRINT_*` 都会压入 0。这是因为内建函数在类型系统里返回 `int`，这样它们可以出现在表达式语句中，编译器不需要为“无返回值”单独设计一套规则。

## 6.4 程序的结构

一个字节码程序包含：

```go
type FuncInfo struct {
    Name    string
    Start   int
    NArgs   int
    NLocals int
}

type Program struct {
    Code    []Instr
    Funcs   []*FuncInfo
    Init    int
    Main    int
    Globals int
    Strings []string
}
```

- `Code`：所有函数的指令放在一个线性数组里；
- `Funcs`：每个函数的入口 PC、参数个数、槽位总数；
- `Init`：全局初始化函数的索引；
- `Main`：`main` 函数的索引；
- `Globals`：全局变量个数；
- `Strings`：字符串字面量池。

函数 0 是合成的 `__init`，负责执行全局变量的初始化表达式。用户函数从索引 1 开始。

## 6.5 内存布局

虚拟机用一块 `[]int64` 模拟内存：

```go
const (
    MemSize  = 1 << 20 // 8 MiB
    StackBase = 1 << 19
)
```

布局如下：

```text
地址 0          空指针 null（保留，永远不放有效数据）
地址 1..G       全局变量
地址 G+1..      堆（alloc 从这里向上增长）
...
地址 StackBase  栈的起点
地址 ...        操作数栈和调用帧（向上增长）
地址 MemSize    内存末尾
```

为什么保留地址 0？因为 `null` 的值是 0。如果第一个全局变量或第一次 `alloc` 也返回 0，就无法区分“空指针”和“合法指针”。这是指针语言里常见的约定：**地址 0 不可用**。

堆向上增长，栈向上增长，两者相向而行。如果堆碰到栈，`alloc` 报错；如果栈超出内存末尾，压栈报错。

## 6.6 虚拟机状态

```go
type frame struct {
    retPC    int
    base     int
    callerSp int
    nlocals  int
}

type VM struct {
    p      *bytecode.Program
    mem    []int64
    sp     int
    heap   int
    frames []frame
}
```

- `mem`：整个内存；
- `sp`：下一个空闲单元的下标（栈顶之上）；
- `heap`：堆顶；
- `frames`：调用帧栈。帧本身存在 Go 的切片里，不放在 `mem` 中；
- `frame.base`：当前帧局部变量在 `mem` 中的起始地址。

`sp` 同时用于操作数栈和调用帧。函数调用时，参数先在操作数栈上；调用指令把它们复制到新帧的局部槽位，然后 `sp` 移到新帧之后。

## 6.7 执行循环

虚拟机的核心是一个大 `switch`：

```go
func (v *VM) execute(pc int) (int64, error) {
    for {
        in := v.p.Code[pc]
        pc++
        switch in.Op {
        case bytecode.Push:
            v.push(in.A)
        case bytecode.LoadLocal:
            f := v.top()
            v.push(v.mem[f.base+int(in.A)])
        case bytecode.Add:
            y, _ := v.pop()
            x, _ := v.pop()
            v.push(x + y)
        // ...
        }
    }
}
```

真实代码里每个操作都检查错误，并返回有意义的错误信息。这里为了看清结构，省略了错误处理。

几个值得注意的实现细节：

### 6.7.1 局部变量

`LoadLocal` 使用当前帧的 `base`：

```go
f := v.top()
v.push(v.mem[f.base+int(in.A)])
```

`base` 在调用时确定，函数执行期间不变。局部变量的地址就是 `base + slot`。

### 6.7.2 全局变量

全局变量放在 `mem[1..G]`。字节码里的下标从 0 开始，所以访问时要加 1：

```go
v.push(v.mem[int(in.A)+1])
```

`ADDR_GLOBAL` 压入的是地址，不是值：

```go
v.push(in.A + 1)
```

### 6.7.3 间接读写

`LOAD_IND` 先弹出地址，再读内存：

```go
a := v.pop()
v.push(v.mem[a])
```

`STORE_IND` 的顺序是“先值后地址”：

```go
x := v.pop() // 值
a := v.pop() // 地址
v.mem[a] = x
```

这个顺序必须和字节码编译器一致。第 7 章编译 `*p = v` 时，会先算地址，再算值，最后发 `STORE_IND`。

## 6.8 函数调用

这是虚拟机里最微妙的部分。先看调用指令：

```go
case bytecode.Call:
    f := v.p.Funcs[int(in.A)]
    nargs := int(in.B)

    base := v.sp
    copy(v.mem[base:base+nargs], v.mem[base-nargs:base])
    v.sp = base + f.NLocals
    v.frames = append(v.frames, frame{
        retPC:    pc,
        base:     base,
        callerSp: base - nargs,
        nlocals:  f.NLocals,
    })
    pc = f.Start
```

假设调用 `add(10, 20)`，调用前操作数栈是：

```text
... [10, 20]   ← sp
```

`base = sp` 指向 20 后面的空位。`copy` 把 10、20 复制到 `base`、`base+1`：

```text
... [10, 20] [10, 20]   ← sp 移到新帧之后
             ↑ base
```

参数槽位就是新帧的第 0、1 个局部变量。函数体可以直接 `LOAD_LOCAL 0/1`。

`callerSp = base - nargs` 记录“参数压入之前”的栈顶。返回时，虚拟机会把 `sp` 恢复到这里，再把返回值压进去，于是参数被自动“弹掉”。

返回指令：

```go
case bytecode.Ret:
    r := v.pop()
    f := v.frames[len(v.frames)-1]
    v.frames = v.frames[:len(v.frames)-1]
    v.sp = f.callerSp
    v.push(r)
    if f.retPC < 0 {
        return r, nil
    }
    pc = f.retPC
```

`retPC < 0` 是程序入口的哨兵：`main` 或 `__init` 返回时，整个执行结束。

### 6.8.1 为什么参数要复制

参数本来就在操作数栈上，为什么不直接让新帧的 `base` 指向它们？

因为函数体可能还需要在操作数栈上做运算。如果 `base` 指向参数，运算压栈会覆盖参数。复制到新帧之后，参数有了稳定的位置，操作数栈可以自由增长。

代价是多一次复制。对于教学虚拟机，这完全值得。

## 6.9 全局初始化

`__init` 是一个普通函数，只是没有参数、没有局部变量。它的字节码大致是：

```text
PUSH 7
STORE_GLOBAL 0
PUSH 3
STORE_GLOBAL 1
PUSH 0
RET
```

`vm.Run` 先执行 `__init`，再执行 `main`：

```go
if _, err := v.runFunc(p.Init); err != nil {
    return 0, err
}
r, err := v.runFunc(p.Main)
```

如果全局初始化调用了函数，调用会正常压帧、返回，不需要特殊处理。

## 6.10 验证

用第 4 章的斐波那契程序：

```bash
./cub vm examples/fib.cub
```

输出应该和解释器一致：

```text
fib(10) = 55
```

再试一个带指针和循环的程序：

```bash
./cub vm examples/features.cub
```

如果输出也一致，说明局部变量、全局变量、调用、循环、指针读写都在虚拟机里正确工作了。

## 6.11 常见错误

**错误一：参数顺序反了。**
调用前压入 `[a, b]`，复制到新帧后第 0 个槽位应该是 `a`。如果复制方向反了，函数会拿到交换后的参数。

**错误二：返回后没有清理参数。**
`callerSp` 必须记录参数压入之前的位置，而不是 `base`。否则返回后栈上会残留参数，下一次调用就会错位。

**错误三：全局变量下标偏移。**
虚拟机为 null 保留了地址 0，所以全局变量在 `mem` 中的地址是 `index+1`。字节码里的下标仍然是 `0..G-1`。

**错误四：堆和栈重叠。**
`alloc` 必须检查 `heap + n <= StackBase`。否则堆会写进栈帧，程序会出现难以调试的随机错误。

## 6.12 练习

1. 给虚拟机加一个 `DUP` 指令，复制栈顶。它能简化哪些字节码？
2. 实现 `SWAP`，交换栈顶两个值。
3. 给 `LOAD_LOCAL` / `STORE_LOCAL` 加边界检查，越界时报出函数名和槽位。
4. 在 `execute` 里统计每条指令执行次数，输出热点指令。这是最原始的 profiler。
5. 如果把 `MemSize` 改成 1024，哪些程序会失败？错误信息是否清晰？

下一章，我们开始写字节码编译器：把语法树变成这些指令。
