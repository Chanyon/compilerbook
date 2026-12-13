# 第 14 章 从虚拟机到真实机器

## 14.1 好消息：栈式字节码和机器栈几乎同构

虚拟机的操作数栈是一个 `[]int64`，`sp` 指向栈顶。x86-64 的机器栈也是一个向下增长的数组，`rsp` 指向栈顶。

虚拟机的局部变量在帧的固定槽位里。x86-64 的局部变量在 `rbp` 的负偏移处。

虚拟机的 `CALL` 把参数复制到新帧。x86-64 的 `call` 把返回地址压栈，被调用函数再从栈上取参数。

所以从字节码到 x64，大部分指令都是一一对应的：

| 字节码 | x64 指令序列 |
|---|---|
| `PUSH imm` | `mov rax, imm; push rax` |
| `POP` | `add rsp, 8` |
| `LOAD_LOCAL n` | `mov rax, [rbp-8*(n+1)]; push rax` |
| `STORE_LOCAL n` | `pop rax; mov [rbp-8*(n+1)], rax` |
| `ADDR_LOCAL n` | `lea rax, [rbp-8*(n+1)]; push rax` |
| `LOAD_GLOBAL i` | `mov rax, [g_i]; push rax` |
| `STORE_GLOBAL i` | `pop rax; mov [g_i], rax` |
| `ADDR_GLOBAL i` | `lea rax, [g_i]; push rax` |
| `LOAD_IND` | `pop rax; mov rax, [rax]; push rax` |
| `STORE_IND` | `pop rax; pop rcx; mov [rcx], rax` |
| `ADD` | `pop rcx; pop rax; add rax, rcx; push rax` |
| `SUB` | `pop rcx; pop rax; sub rax, rcx; push rax` |
| `MUL` | `pop rcx; pop rax; imul rax, rcx; push rax` |
| `DIV` | `pop rcx; pop rax; cqo; idiv rcx; push rax` |
| `MOD` | 同上，`push rdx` |
| `NEG` | `pop rax; neg rax; push rax` |
| `NOT` | `pop rax; cmp rax,0; sete al; movzx rax,al; push rax` |
| `EQ`…`GE` | `pop rcx; pop rax; cmp rax,rcx; setcc al; movzx; push` |
| `JMP` | `jmp L` |
| `JZ` | `pop rax; cmp rax,0; je L` |
| `JNZ` | `pop rax; cmp rax,0; jne L` |
| `CALL f,n` | `call fn_f; add rsp,8*n; push rax` |
| `RET` | `pop rax; mov rsp,rbp; pop rbp; ret` |
| `PTR_ADD` | `pop rcx; pop rax; shl rcx,3; add rax,rcx; push rax` |

这张表就是本章的骨架。剩下的工作是：

1. 设计帧布局；
2. 生成函数序言和尾声；
3. 实现 `print_int` 和 `alloc` 运行时；
4. 把数据放进 ELF。

## 14.2 帧布局

### 14.2.1 调用者

调用 `add(10, 20)` 时，调用者：

```asm
push 10
push 20
call add
add rsp, 16
push rax
```

假设调用前 `rsp = S`：

```text
push 10     → [S-8]  = 10, rsp = S-8
push 20     → [S-16] = 20, rsp = S-16
call add    → [S-24] = 返回地址, rsp = S-24
```

### 14.2.2 被调用者

```asm
add:
    push rbp            ; [S-32] = 旧 rbp, rsp = S-32
    mov  rbp, rsp       ; rbp = S-32
    sub  rsp, 16        ; 局部变量空间
```

此时：

```text
[rbp]     = 旧 rbp
[rbp+8]   = 返回地址
[rbp+16]  = 20      （最后一个参数）
[rbp+24]  = 10      （第一个参数）
[rbp-8]   = 局部槽位 0
[rbp-16]  = 局部槽位 1
```

参数顺序是反的：先压入的参数在更高的地址。因此第 `k` 个参数在：

```text
rbp + 16 + 8*(nargs-1-k)
```

函数序言把参数复制到局部槽位：

```go
for k := 0; k < f.NArgs; k++ {
    a.MovRM(RAX, RBP, int32(16+8*(f.NArgs-1-k)))
    a.MovMR(RBP, int32(-8*(k+1)), RAX)
}
```

复制之后，函数体可以像普通局部变量一样访问参数。这也让参数可以被赋值（Cub 允许修改参数）。

### 14.2.3 帧大小

`frameSize = align16(8 * f.NLocals)`。

局部槽位 `n` 在 `rbp - 8*(n+1)`。如果 `NLocals = 3`，槽位在 `rbp-8`、`rbp-16`、`rbp-24`，帧大小 24，向上对齐到 32。

对齐到 16 是为了让 `rsp` 在调用其他函数时保持 16 字节对齐。System V ABI 要求调用点 `rsp` 是 16 的倍数（进入函数时是 16 的倍数加 8，因为返回地址占 8 字节）。我们的函数不依赖 SSE，但保持对齐是好习惯。

## 14.3 函数序言与尾声

序言：

```go
a.Push(RBP)
a.MovRR(RBP, RSP)
if frameSize > 0 {
    a.SubRI(RSP, int32(frameSize))
}
```

尾声：

```asm
pop rax          ; 返回值
mov rsp, rbp
pop rbp
ret
```

`RET` 字节码自带返回值，所以先把它弹到 `rax`。如果函数体没有显式返回，字节码末尾的 `PUSH 0; RET` 会兜底。

## 14.4 逐条翻译

[`code/x64/codegen.go`](../code/x64/codegen.go) 的 `emitInstr` 是一个大 `switch`。这里挑几条关键的。

### 14.4.1 压栈与弹栈

```go
case bytecode.Push:
    a.MovRI(RAX, in.A)
    a.Push(RAX)

case bytecode.Pop:
    a.AddRI(RSP, 8)
```

`PUSH` 的立即数可以是负数，`MovRI` 使用 64 位立即数，能表示所有 `int64`。

### 14.4.2 局部变量

```go
case bytecode.LoadLocal:
    a.MovRM(RAX, RBP, -8*int32(in.A+1))
    a.Push(RAX)

case bytecode.StoreLocal:
    a.Pop(RAX)
    a.MovMR(RBP, -8*int32(in.A+1), RAX)

case bytecode.AddrLocal:
    a.LeaRM(RAX, RBP, -8*int32(in.A+1))
    a.Push(RAX)
```

`LeaRM` 只计算地址，不读内存。这正是 `&x` 需要的。

### 14.4.3 全局变量

```go
case bytecode.LoadGlobal:
    a.MovRAbs(RAX, globalLabel(int(in.A)))
    a.Push(RAX)

case bytecode.StoreGlobal:
    a.Pop(RAX)
    a.MovAbsR(globalLabel(int(in.A)), RAX)

case bytecode.AddrGlobal:
    a.LeaAbs(RAX, globalLabel(int(in.A)))
    a.Push(RAX)
```

`g_i` 是数据段里的标签。链接时，`MovRAbs` 的 32 位位移被填成真实地址。

### 14.4.4 间接读写

```go
case bytecode.LoadInd:
    a.Pop(RAX)
    a.MovRM(RAX, RAX, 0)
    a.Push(RAX)

case bytecode.StoreInd:
    a.Pop(RAX) // 值
    a.Pop(RCX) // 地址
    a.MovMR(RCX, 0, RAX)
```

`MovRM(RAX, RAX, 0)` 编码成 `mov rax, [rax]`，即解引用。

### 14.4.5 算术

```go
case bytecode.Add:
    a.Pop(RCX)
    a.Pop(RAX)
    a.AddRR(RAX, RCX)
    a.Push(RAX)
```

为什么先弹到 `rcx` 再弹到 `rax`？因为栈顶是右操作数，次顶是左操作数。加法交换，但减法不交换：

```go
case bytecode.Sub:
    a.Pop(RCX) // 右
    a.Pop(RAX) // 左
    a.SubRR(RAX, RCX)
    a.Push(RAX)
```

乘法和加法类似。除法：

```go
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
```

`cqo` 把 `rax` 符号扩展到 `rdx:rax`，`idiv` 做有符号除法。余数在 `rdx`。

### 14.4.6 比较

```go
case bytecode.Eq, bytecode.Ne, bytecode.Lt, bytecode.Le, bytecode.Gt, bytecode.Ge:
    a.Pop(RCX)
    a.Pop(RAX)
    a.CmpRR(RAX, RCX)
    var cc Cond
    switch in.Op {
    case bytecode.Eq: cc = E
    case bytecode.Ne: cc = NE
    case bytecode.Lt: cc = L
    case bytecode.Le: cc = LE
    case bytecode.Gt: cc = G
    case bytecode.Ge: cc = GE
    }
    a.Setcc(cc)
    a.MovzxRAX_AL()
    a.Push(RAX)
```

`cmp rax, rcx` 计算 `rax - rcx`。`setl` 等条件码按有符号比较，正好匹配 Cub 的 `int64` 语义。

### 14.4.7 调用

```go
case bytecode.Call:
    a.Call(fnLabel(int(in.A)))
    if in.B > 0 {
        a.AddRI(RSP, int32(8*in.B))
    }
    a.Push(RAX)
```

`call` 压入返回地址，跳转到函数入口。函数返回后，`rsp` 指向最后一个参数；`add rsp, 8*n` 清理参数；`push rax` 把返回值放到调用者的操作数栈上。

### 14.4.8 指针加法

```go
case bytecode.PtrAdd:
    a.Pop(RCX)
    a.Pop(RAX)
    a.ShlRI(RCX, 3)
    a.AddRR(RAX, RCX)
    a.Push(RAX)
```

虚拟机的地址是“单元下标”，机器码的地址是“字节地址”。指针指向 `int64`，所以元素下标乘以 8。`shl rcx, 3` 就是乘以 8。

## 14.5 运行时

### 14.5.1 程序入口

Linux 从一个叫 `_start` 的符号开始执行。我们的 `_start`：

1. 用 `mmap` 预留 64 MiB 堆；
2. 保存堆的起点和终点；
3. 调用 `__init`；
4. 调用 `main`；
5. 用 `exit` 系统调用退出。

```go
a.Label("_start")
a.MovRI(RAX, 9)      // SYS_mmap
a.XorRR(RDI, RDI)
a.MovRI(RSI, 64<<20)
a.MovRI(RDX, 3)
a.MovRI(R10, 0x22)
a.MovRI(R8, -1)
a.XorRR(R9, R9)
a.Syscall()
a.MovAbsR("heap_ptr", RAX)
a.MovRR(RBX, RAX)
a.AddRI(RBX, 64<<20)
a.MovAbsR("heap_end", RBX)

a.Call(fnLabel(p.Init))
a.Call(fnLabel(p.Main))
a.MovRR(RDI, RAX)
a.MovRI(RAX, 60)
a.Syscall()
```

`mmap` 的参数：

```text
rdi = addr = 0（让内核选择）
rsi = length = 64 MiB
rdx = prot = 3（读 + 写）
r10 = flags = 0x22（私有 + 匿名）
r8  = fd = -1
r9  = offset = 0
```

返回值 `rax` 是映射区的起始地址。

### 14.5.2 print_int

`print_int` 需要把 `int64` 转成十进制字符串。没有 libc，只能自己除 10：

```asm
__print_int:
    push rbp
    mov  rbp, rsp
    sub  rsp, 32
    mov  rax, rdi
    lea  rsi, [rbp-1]     ; 缓冲区末尾
    xor  rcx, rcx         ; 位数
    xor  r8, r8           ; 负数标志
    test rax, rax
    jns  .pos
    mov  r8, 1
    neg  rax
.pos:
    mov  r9, 10
.loop:
    xor  rdx, rdx
    div  r9               ; rax=商, rdx=余数
    add  dl, '0'
    dec  rsi
    mov  [rsi], dl
    inc  rcx
    test rax, rax
    jnz  .loop
    test r8, r8
    jz   .write
    dec  rsi
    mov  byte [rsi], '-'
    inc  rcx
.write:
    mov  rdx, rcx
    mov  rax, 1           ; SYS_write
    mov  rdi, 1           ; stdout
    syscall
    mov  rsp, rbp
    pop  rbp
    ret
```

几个细节：

- 缓冲区在 `rbp-1` 向下写，最大 20 位数字加符号，`sub rsp, 32` 足够；
- 用无符号 `div`，因为负数已经通过 `neg` 转成正数；
- `-2^63` 的 `neg` 仍是它自己，但无符号除法会正确得到 `9223372036854775808`，再加上负号，结果正确；
- 写完后用 `rsp = rbp; pop rbp` 恢复栈。

### 14.5.3 alloc

```asm
__alloc:
    push rbp
    mov  rbp, rsp
    mov  rax, rdi
    shl  rax, 3            ; 元素数 * 8
    mov  rcx, [heap_ptr]
    mov  rdx, rcx
    add  rdx, rax
    mov  r10, [heap_end]
    cmp  rdx, r10
    jbe  .ok
    mov  rdi, 1
    mov  rax, 60
    syscall                ; 堆耗尽，退出
.ok:
    mov  [heap_ptr], rdx
    mov  rax, rcx
    mov  rsp, rbp
    pop  rbp
    ret
```

这是一个** bump allocator**：只前进，不回收。`mmap` 得到的内存初始为零，所以 `alloc(n)` 返回的 `n` 个单元天然是 0。

## 14.6 数据段

全局变量、字符串、换行符、堆指针，都放在数据段：

```go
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
```

每个全局变量 8 字节，初始为 0。字符串是原始字节，长度由编译器知道，`PRINT_STR` 直接生成 `mov rdx, len`。

## 14.7 验证

```bash
./cub build examples/fib.cub -o fib.elf
wsl -d Ubuntu-24.04 -- bash -c \
  'cp /mnt/d/vibecode/compilerbook/code/fib.elf /tmp/fib && chmod +x /tmp/fib && /tmp/fib'
```

输出：

```text
fib(10) = 55
```

再用 `objdump` 看看生成的代码：

```bash
objdump -d -Mintel /tmp/fib | head -40
```

你会看到 `_start`、`__print_int`、`__alloc` 和各个函数。字节码里的 `PUSH` 变成了 `mov` + `push`，`ADD` 变成了 `pop` + `add` + `push`。

## 14.8 常见错误

**错误一：参数偏移算错。**
第一个参数在 `rbp+16+8*(nargs-1)`，不是 `rbp+16`。因为栈向下增长，先压入的参数地址更高。

**错误二：调用后忘记清理参数。**
`call` 不会自动弹出参数。如果调用者不 `add rsp, 8*n`，下一次 `push` 会覆盖参数，或者返回地址错位。

**错误三：`rsp` 和 `rbp` 混淆。**
局部变量用 `rbp` 负偏移；操作数栈用 `rsp`。在函数体中 `rsp` 会随 `push/pop` 变化，不能拿它当帧基址。

**错误四：指针加法没乘 8。**
机器地址是字节地址。`p + 1` 必须加 8，否则会读到同一个 8 字节单元的高半部分。

**错误五：系统调用破坏寄存器。**
`syscall` 会破坏 `rcx` 和 `r11`。如果在这两个寄存器里保存了跨系统调用的值，就会出错。我们的编译器不跨指令保存寄存器，所以安全。

## 14.9 练习

1. 为除法生成除零检查：如果除数为 0，输出错误并退出。
2. 实现 `print_hex`，用查表法或移位法输出十六进制。
3. 把 `print_int` 改成递归版本，比较代码大小。
4. 给 `alloc` 加一个简单的 free list，支持 `free(p)`。
5. 尝试用寄存器缓存栈顶值（例如 `rax`），减少 `push/pop`。这会引入哪些正确性问题？

下一章，我们把这些代码和数据装进一个 ELF 文件。
