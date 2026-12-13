# 第 12 章 x64 汇编速成

## 12.1 不要害怕汇编

汇编看起来吓人，因为它的指令很多、缩写很多、历史包袱很重。但我们只需要其中很小的一部分：

- 在寄存器和内存之间搬数据；
- 做加减乘除和比较；
- 根据比较结果跳转；
- 调用函数、返回；
- 执行系统调用。

真正要写的机器码，可能只有二十几种指令形式。本章把它们讲清楚。

## 12.2 两种语法

x86 汇编有两种常见写法：

**AT&T 语法**（GNU `as` 默认）：

```asm
movq %rax, %rbx      # 源在前，目的在后
addq $8, %rsp
```

**Intel 语法**（NASM、MASM、我们自己的汇编器）：

```asm
mov rbx, rax         # 目的在前，源在后
add rsp, 8
```

本书和我们的 `x64.Asm` 使用 **Intel 风格**：`目的, 源`。这样和 Go 代码里的 `dst, src` 参数顺序一致，不容易搞混。

## 12.3 寄存器

16 个通用寄存器：

```text
rax rbx rcx rdx rsi rdi rbp rsp r8 r9 r10 r11 r12 r13 r14 r15
```

它们都是 64 位。也可以只用低 32 位、低 16 位或低 8 位：

| 64 位 | 32 位 | 16 位 | 8 位 |
|---|---|---|---|
| rax | eax | ax | al |
| rbx | ebx | bx | bl |
| rcx | ecx | cx | cl |
| rdx | edx | dx | dl |
| rsi | esi | si | sil |
| rdi | edi | di | dil |
| rbp | ebp | bp | bpl |
| rsp | esp | sp | spl |
| r8 | r8d | r8w | r8b |

写 32 位寄存器会清零对应 64 位寄存器的高 32 位。写 8 位或 16 位只改低位。这个规则在输出整数时很有用：我们可以用 `dl` 逐字节写数字。

## 12.4 寻址方式

最常用的内存操作数是 `[base + displacement]`：

```asm
mov rax, [rbp-8]     ; 读取 rbp-8 处的 8 个字节
mov [rbp-8], rax     ; 写入
lea rax, [rbp-8]     ; 把地址 rbp-8 放进 rax，不读内存
```

`lea` 是“load effective address”的缩写。它只计算地址，不访问内存。取局部变量的地址、计算数组元素地址，都靠它。

更复杂的寻址：

```asm
mov rax, [rbx+rcx*8]    ; 基址 + 变址 * 比例
mov rax, [rbx+rcx*8+16] ; 再加位移
```

比例只能是 1、2、4、8。指针算术 `p + i` 正好可以用 `i * 8` 来实现。

### 12.4.1 绝对地址

我们的 ELF 会加载到固定地址 `0x400000`，所以全局变量可以用 32 位绝对地址访问：

```asm
mov rax, [0x402000]
```

在 64 位模式下，这种形式需要 SIB 字节，编码稍复杂，但地址 < 2GB 时完全够用。第 13 章会讲它的编码。

## 12.5 数据传送

```asm
mov rax, 42          ; 立即数到寄存器
mov rax, rbx         ; 寄存器到寄存器
mov rax, [rbp-8]     ; 内存到寄存器
mov [rbp-8], rax     ; 寄存器到内存
```

`mov` 不做类型转换，只是复制位。`movzx` 用于零扩展：

```asm
movzx rax, al        ; 把 al 的 8 位零扩展到 rax
```

`movsx` 做符号扩展，本书暂不需要。

## 12.6 算术

```asm
add rax, rbx         ; rax = rax + rbx
sub rax, rbx         ; rax = rax - rbx
imul rax, rbx        ; rax = rax * rbx（有符号）
neg rax              ; rax = -rax
```

除法比较特殊。`idiv` 使用 `rdx:rax` 作为被除数：

```asm
cqo                  ; 把 rax 符号扩展到 rdx:rax
idiv rcx             ; rax = 商，rdx = 余数
```

`cqo` 是“convert quadword to octoword”的缩写：如果 `rax` 是负数，它把 `rdx` 设为全 1；否则设为 0。这样 `idiv` 才能正确处理负数。

除以零会触发 CPU 异常（Linux 上通常是 `SIGFPE`）。工业编译器会在除法前插入检查；本书的虚拟机返回错误，机器码版本暂时依赖硬件异常。

## 12.7 比较与标志位

```asm
cmp rax, rbx
```

`cmp` 做减法 `rax - rbx`，但不保存结果，只更新标志位。常用标志：

- `ZF`：结果为零；
- `SF`：结果为负；
- `CF`：无符号借位；
- `OF`：有符号溢出。

条件跳转根据标志位决定是否跳：

| 指令 | 含义 | 条件 |
|---|---|---|
| `je` / `jz` | 相等 / 为零 | ZF=1 |
| `jne` / `jnz` | 不等 / 非零 | ZF=0 |
| `jl` | 小于（有符号） | SF≠OF |
| `jle` | 小于等于 | ZF=1 或 SF≠OF |
| `jg` | 大于 | ZF=0 且 SF=OF |
| `jge` | 大于等于 | SF=OF |
| `jbe` | 小于等于（无符号） | CF=1 或 ZF=1 |

`setcc` 把条件结果写成一个字节：

```asm
cmp rax, rbx
sete al              ; 相等则 al=1，否则 al=0
movzx rax, al
```

我们的比较运算就是这样实现的：`CMP` + `SETcc` + `MOVZX`。

## 12.8 跳转与标签

```asm
        jmp done
        mov rax, 1
done:
        ret
```

汇编器把标签解析成相对当前指令的位移：

```text
E9 <rel32>     ; jmp
0F 84 <rel32>  ; je
```

`rel32` 是目标地址减去“下一条指令地址”。第 13 章会看到具体编码。

## 12.9 栈与函数

```asm
func:
    push rbp
    mov  rbp, rsp
    sub  rsp, 32
    mov  [rbp-8], rdi
    ; ...
    mov  rsp, rbp
    pop  rbp
    ret
```

`call` 压入返回地址并跳转；`ret` 弹出返回地址并跳回。

参数通常通过寄存器传递（System V），但本书为了配合栈式字节码，采用**栈传参**：

```asm
push arg0
push arg1
call func
add  rsp, 16        ; 调用者清理参数
```

被调用函数在 `[rbp+16]`、`[rbp+24]` 处看到参数（因为 `call` 压入了返回地址，`push rbp` 又压入了旧帧指针）。

这个约定不是 Linux 标准 ABI，但我们的程序不链接 libc，也不和外部函数互操作，所以可以自定义。第 14 章会详细推导偏移。

## 12.10 系统调用

Linux x86-64 用 `syscall` 指令：

```asm
mov rax, 60         ; SYS_exit
mov rdi, 42         ; 退出码
syscall
```

完整的最小程序（不经过 libc）：

```asm
_start:
    mov rax, 1      ; SYS_write
    mov rdi, 1      ; stdout
    lea rsi, [msg]
    mov rdx, 6
    syscall

    mov rax, 60
    xor rdi, rdi
    syscall

msg:
    .ascii "hello\n"
```

这段代码可以直接变成 ELF 的入口。第 15 章会手工构造包含它的 ELF 文件。

系统调用会破坏 `rcx` 和 `r11`，因为它们被用来保存返回地址和标志。编译器在系统调用前后不能假设这两个寄存器不变。

## 12.11 一个完整的汇编例子

计算 `(1 + 2) * 3` 并作为退出码：

```asm
_start:
    mov rax, 1
    add rax, 2      ; rax = 3
    imul rax, 3     ; rax = 9
    mov rdi, rax
    mov rax, 60
    syscall
```

用 GNU `as` 可以这样实验：

```bash
as -o demo.o demo.s
ld -o demo demo.o
./demo
echo $?
```

输出 `9`。

我们的编译器不会调用 `as` 和 `ld`；它直接生成机器码和 ELF。但用真实的汇编器做实验，可以帮助你确认自己对指令语义的理解。

## 12.12 与字节码的对应关系

| 字节码 | x64 |
|---|---|
| `PUSH imm` | `mov rax, imm; push rax` |
| `POP` | `add rsp, 8` |
| `LOAD_LOCAL n` | `mov rax, [rbp-8*(n+1)]; push rax` |
| `STORE_LOCAL n` | `pop rax; mov [rbp-8*(n+1)], rax` |
| `ADD` | `pop rcx; pop rax; add rax, rcx; push rax` |
| `CALL` | `call fn; add rsp, 8*nargs; push rax` |
| `RET` | `pop rax; mov rsp, rbp; pop rbp; ret` |
| `JMP` | `jmp L` |
| `JZ` | `pop rax; cmp rax, 0; je L` |

这张表就是第 14 章的全部内容。真正的工作量在于：把每条指令编码成正确的字节，处理标签回填和数据地址。

## 12.13 练习

1. 用汇编实现 `fib(10)`，通过退出码返回结果。
2. 用 `lea` 计算 `rbp-16` 的地址，把它存进 `rax`，再用 `mov` 读取该地址的值。解释两条指令的区别。
3. 实现有符号除法 `-7 / 2`。`cqo` 和 `idiv` 的结果分别是什么？
4. 用 `cmp` 和 `setl` 实现“小于则返回 1，否则返回 0”。
5. 写一个系统调用，输出字符串 `"ok\n"`，然后以退出码 0 结束。

下一章，我们把这些指令变成字节。
