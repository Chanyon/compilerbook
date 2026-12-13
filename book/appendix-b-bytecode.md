# 附录 B：字节码指令集

## B.1 指令格式

```go
type Instr struct {
    Op Op
    A  int64
    B  int64
}
```

逻辑上每条指令是 1 字节 opcode 加两个 8 字节整数。Go 结构体可能因对齐产生填充，但这不影响语义；这里不追求紧凑，追求可读性。关键是**定长**：跳转目标可以在所有指令生成完后统一回填。

## B.2 指令表

### B.2.1 栈与常量

| 指令 | A | B | 语义 |
|---|---|---|---|
| `PUSH` | 立即数 | — | `push(A)` |
| `POP` | — | — | `pop()` |

### B.2.2 局部变量

| 指令 | A | B | 语义 |
|---|---|---|---|
| `LOAD_LOCAL` | 槽位 | — | `push(mem[frame.base+A])` |
| `STORE_LOCAL` | 槽位 | — | `mem[frame.base+A] = pop()` |
| `ADDR_LOCAL` | 槽位 | — | `push(frame.base+A)` |

### B.2.3 全局变量

| 指令 | A | B | 语义 |
|---|---|---|---|
| `LOAD_GLOBAL` | 下标 | — | `push(mem[A+1])` |
| `STORE_GLOBAL` | 下标 | — | `mem[A+1] = pop()` |
| `ADDR_GLOBAL` | 下标 | — | `push(A+1)` |

地址 0 保留给 `null`，所以全局变量从 1 开始。

### B.2.4 间接访问

| 指令 | A | B | 语义 |
|---|---|---|---|
| `LOAD_IND` | — | — | `a = pop(); push(mem[a])` |
| `STORE_IND` | — | — | `v = pop(); a = pop(); mem[a] = v` |
| `PTR_ADD` | — | — | `i = pop(); p = pop(); push(p+i)` |

`PTR_ADD` 的单位是元素。虚拟机直接相加；机器码把 `i` 乘以 8。

### B.2.5 算术与逻辑

| 指令 | 语义 |
|---|---|
| `ADD` | `y=pop(); x=pop(); push(x+y)` |
| `SUB` | `push(x-y)` |
| `MUL` | `push(x*y)` |
| `DIV` | `push(x/y)`，除零报错 |
| `MOD` | `push(x%y)`，除零报错 |
| `NEG` | `push(-pop())` |
| `NOT` | `push(pop()==0 ? 1 : 0)` |

### B.2.6 比较

| 指令 | 语义 |
|---|---|
| `EQ` | `push(x==y)` |
| `NE` | `push(x!=y)` |
| `LT` | `push(x<y)` |
| `LE` | `push(x<=y)` |
| `GT` | `push(x>y)` |
| `GE` | `push(x>=y)` |

结果用 0/1 表示。

### B.2.7 控制流

| 指令 | A | 语义 |
|---|---|---|
| `JMP` | 目标 PC | `pc = A` |
| `JZ` | 目标 PC | `if pop()==0 { pc=A }` |
| `JNZ` | 目标 PC | `if pop()!=0 { pc=A }` |

### B.2.8 函数

| 指令 | A | B | 语义 |
|---|---|---|---|
| `CALL` | 函数下标 | 参数个数 | 建立新帧，跳转到 `Funcs[A].Start` |
| `RET` | — | — | 弹出返回值，恢复调用者，`pc` 回到返回地址 |

### B.2.9 输出与内存

| 指令 | A | B | 语义 |
|---|---|---|---|
| `PRINT_INT` | — | — | 输出 `pop()` 的十进制，`push(0)` |
| `PRINT_BOOL` | — | — | 输出 1/0，`push(0)` |
| `PRINT_STR` | 字符串下标 | — | 输出 `Strings[A]`，`push(0)` |
| `PRINTLN` | — | — | 输出换行，`push(0)` |
| `ALLOC` | — | — | `n=pop(); push(alloc(n))` |

## B.3 调用约定

调用者：

```text
push arg0
push arg1
...
CALL f, nargs
```

虚拟机：

```text
base = sp
copy(args, sp-nargs .. sp)
sp = base + f.NLocals
push frame {retPC, base, callerSp=base-nargs}
pc = f.Start
```

被调用者：

```text
RET:
    r = pop()
    frame = pop()
    sp = frame.callerSp
    push(r)
    pc = frame.retPC
```

`retPC < 0` 表示程序入口（`main` 或 `__init`），返回后整个执行结束。

## B.4 内存布局

```text
0                 null
1 .. G            全局变量
G+1 .. heap       堆（向上增长）
...
StackBase ..      操作数栈 + 调用帧（向上增长）
MemSize           内存末尾
```

常量：

```go
MemSize   = 1 << 20 // 1,048,576 个 int64（8 MiB）
StackBase = 1 << 19 // 524,288
```

## B.5 函数表

```go
type FuncInfo struct {
    Name    string
    Start   int
    NArgs   int
    NLocals int
}
```

- 函数 0 是 `__init`；
- 用户函数从 1 开始；
- `Main` 保存 `main` 的下标；
- `NLocals` 包含参数。

第 10 章的模块系统在语义分析后已经把函数和全局变量展平成全局唯一的索引，所以字节码不包含模块名。第 11 章引入三地址 IR 后，字节码通常由 IR 生成。IR 临时值 `tN` 占用源级 `NLocals` 之后的额外槽位，因此字节码函数表里的 `NLocals` 可能大于源码声明的局部变量数。

## B.6 一个完整例子

```c
func add(a: int, b: int): int {
    return a + b;
}

func main(): int {
    return add(10, 20);
}
```

字节码：

```text
func 0 __init (args=0 locals=0) @0
func 1 add    (args=2 locals=2) @2
func 2 main   (args=0 locals=0) @6

   0  PUSH           0 0
   1  RET            0 0
   2  LOAD_LOCAL     0 0
   3  LOAD_LOCAL     1 0
   4  ADD            0 0
   5  RET            0 0
   6  PUSH           10 0
   7  PUSH           20 0
   8  CALL           1 2
   9  RET            0 0
```

`CALL 1 2` 的意思是：调用函数 1（`add`），传入 2 个参数。

## B.7 与机器码的对照

| 字节码 | 机器码 |
|---|---|
| `PUSH` | `mov rax, imm; push rax` |
| `POP` | `add rsp, 8` |
| `LOAD_LOCAL` | `mov rax, [rbp-8*(n+1)]; push rax` |
| `STORE_LOCAL` | `pop rax; mov [rbp-8*(n+1)], rax` |
| `ADDR_LOCAL` | `lea rax, [rbp-8*(n+1)]; push rax` |
| `LOAD_GLOBAL` | `mov rax, [g_i]; push rax` |
| `STORE_GLOBAL` | `pop rax; mov [g_i], rax` |
| `ADDR_GLOBAL` | `lea rax, [g_i]; push rax` |
| `LOAD_IND` | `pop rax; mov rax, [rax]; push rax` |
| `STORE_IND` | `pop rax; pop rcx; mov [rcx], rax` |
| `ADD` | `pop rcx; pop rax; add rax, rcx; push rax` |
| `SUB` | `pop rcx; pop rax; sub rax, rcx; push rax` |
| `MUL` | `pop rcx; pop rax; imul rax, rcx; push rax` |
| `DIV` | `pop rcx; pop rax; cqo; idiv rcx; push rax` |
| `MOD` | 同上，`push rdx` |
| `NEG` | `pop rax; neg rax; push rax` |
| `NOT` | `pop rax; cmp rax,0; sete al; movzx rax,al; push rax` |
| `EQ`–`GE` | `pop rcx; pop rax; cmp rax,rcx; setcc al; movzx; push` |
| `JMP` | `jmp L` |
| `JZ` | `pop rax; cmp rax,0; je L` |
| `JNZ` | `pop rax; cmp rax,0; jne L` |
| `CALL` | `call fn; add rsp,8*n; push rax` |
| `RET` | `pop rax; mov rsp,rbp; pop rbp; ret` |
| `PTR_ADD` | `pop rcx; pop rax; shl rcx,3; add rax,rcx; push rax` |
| `ALLOC` | `pop rdi; call __alloc; push rax` |
| `PRINT_INT` | `pop rdi; call __print_int; push 0` |
| `PRINT_STR` | `write(1, str, len); push 0` |
| `PRINTLN` | `write(1, "\n", 1); push 0` |
