# 第 13 章 x64 指令编码

## 13.1 指令是字节

在第 12 章里，我们写的是：

```asm
mov rax, [rbp-8]
```

CPU 看到的却是：

```text
48 8B 45 F8
```

这四类字节分别是：

```text
48        REX 前缀
8B        操作码
45        ModRM
F8        位移（-8）
```

本章的目标，是让 Go 程序能够生成这串字节。我们不追求覆盖全部 x86-64，只实现编译器真正用到的形式。

## 13.2 指令的一般格式

一条 x86-64 指令可以包含：

```text
[legacy prefixes] [REX] opcode [ModRM] [SIB] [displacement] [immediate]
```

- **legacy prefixes**：操作数大小、地址大小、重复前缀等。本书不用。
- **REX**：64 位扩展前缀，启用 64 位操作数和 `r8`–`r15`。
- **opcode**：1–3 个字节，决定“做什么”。
- **ModRM**：一个字节，描述寄存器/内存操作数。
- **SIB**：比例-变址-基址，用于复杂内存寻址。
- **displacement**：位移，1 或 4 字节。
- **immediate**：立即数，1、2、4 或 8 字节。

顺序是固定的。解码器先读前缀，再读操作码，再根据操作码决定后面有没有 ModRM、SIB、位移和立即数。

## 13.3 REX 前缀

REX 的格式是：

```text
0100 W R X B
```

- `W`：1 表示 64 位操作数；
- `R`：扩展 ModRM 的 `reg` 字段（第 4 位）；
- `X`：扩展 SIB 的 `index` 字段；
- `B`：扩展 ModRM 的 `rm` 字段或操作码中的寄存器号。

例如：

```text
48 = 0100 1000  → W=1，其他为 0
49 = 0100 1001  → W=1，B=1
4D = 0100 1101  → W=1，R=1，B=1
```

`r8`–`r15` 的编号是 8–15，低 3 位是 0–7，第 4 位通过 REX 的 R/X/B 表示。

### 13.3.1 什么时候需要 REX

- 使用 64 位操作数：`W=1`；
- 使用 `r8`–`r15`：对应的 R/X/B 置 1；
- 使用 `spl`、`bpl`、`sil`、`dil` 这些 8 位寄存器：需要 REX 前缀（即使不置位），否则它们会被解释成 `ah`、`ch`、`dh`、`bh`。

我们的汇编器只使用 `al` 和 `dl` 作为 8 位寄存器，所以最后一条规则暂时用不到。

## 13.4 ModRM

ModRM 一个字节：

```text
mod(2) reg(3) rm(3)
```

- `mod`：寄存器还是内存，以及位移长度；
- `reg`：寄存器操作数，或者操作码的扩展；
- `rm`：另一个操作数：寄存器或内存基址。

`mod` 的含义：

| mod | 含义 |
|---|---|
| 00 | 内存，无位移（但 `rm=101` 表示绝对 disp32） |
| 01 | 内存，8 位位移 |
| 10 | 内存，32 位位移 |
| 11 | 寄存器 |

如果 `rm=100`，说明后面还有一个 SIB 字节。如果 `rm=101` 且 `mod=00`，表示没有基址，使用 32 位绝对位移。

### 13.4.1 寄存器到寄存器

`mov rax, rcx`：

```text
REX.W = 48
opcode = 89        ; MOV r/m64, r64
modrm = C8         ; mod=11, reg=rcx(1), rm=rax(0)
```

字节：

```text
48 89 C8
```

`89` 的方向是“reg → r/m”，所以 `reg` 是源，`rm` 是目的。这和 Intel 语法的 `mov dst, src` 正好相反，写编码器时很容易搞混。

### 13.4.2 内存操作数

`mov rax, [rbp-8]`：

```text
REX.W = 48
opcode = 8B        ; MOV r64, r/m64
modrm = 45         ; mod=01, reg=rax(0), rm=rbp(5)
disp8 = F8         ; -8
```

字节：

```text
48 8B 45 F8
```

`mod=01` 表示 8 位位移。如果位移是 0，且基址不是 `rbp/r13`，可以用 `mod=00`，省掉一个字节。但 `rbp` 的 `rm=101` 在 `mod=00` 时表示绝对地址，所以编译器必须用 `mod=01` + `disp8=0` 来表示 `[rbp]`。

### 13.4.3 SIB

当基址是 `rsp/r12`（`rm=100`）时，必须再加一个 SIB 字节：

```text
scale(2) index(3) base(3)
```

例如 `mov rax, [rsp+8]`：

```text
48 8B 44 24 08
```

- `44`：mod=01, reg=0, rm=100；
- `24`：scale=0, index=100（无变址）, base=100（rsp）；
- `08`：位移 8。

如果基址是 `rsp`，但 `index` 也是 `100`，表示没有变址寄存器。

### 13.4.4 绝对地址

我们的 ELF 加载到 `0x400000`，全局变量地址小于 2GB，可以用 32 位绝对位移：

```text
mov rax, [0x402000]
```

编码：

```text
48 8B 04 25 00 20 40 00
```

- `04`：mod=00, reg=0, rm=100；
- `25`：SIB，base=101（无基址），index=100（无变址）；
- 后面 4 字节是 `0x00402000`。

`lea rax, [0x402000]` 只需把操作码 `8B` 换成 `8D`：

```text
48 8D 04 25 00 20 40 00
```

## 13.5 常用指令编码表

| 指令 | 字节 | 说明 |
|---|---|---|
| `mov r64, imm64` | `REX.W B8+rd imm64` | 10 字节 |
| `mov r64, r64` | `REX.W 89 /r` | reg=源，rm=目的 |
| `mov r64, [mem]` | `REX.W 8B /r` | reg=目的 |
| `mov [mem], r64` | `REX.W 89 /r` | reg=源 |
| `lea r64, [mem]` | `REX.W 8D /r` | reg=目的 |
| `add r64, r64` | `REX.W 01 /r` | reg=源，rm=目的 |
| `sub r64, r64` | `REX.W 29 /r` | reg=源，rm=目的 |
| `imul r64, r64` | `REX.W 0F AF /r` | reg=目的，rm=源 |
| `idiv r64` | `REX.W F7 /7` | 被除数在 rdx:rax |
| `div r64` | `REX.W F7 /6` | 无符号 |
| `neg r64` | `REX.W F7 /3` | |
| `cmp r64, r64` | `REX.W 39 /r` | reg=源，rm=目的 |
| `test r64, r64` | `REX.W 85 /r` | |
| `xor r64, r64` | `REX.W 31 /r` | |
| `push r64` | `50+rd` | 高寄存器加 REX.B |
| `pop r64` | `58+rd` | |
| `call rel32` | `E8 rel32` | 相对调用 |
| `jmp rel32` | `E9 rel32` | 相对跳转 |
| `je rel32` | `0F 84 rel32` | 条件跳转 |
| `jne rel32` | `0F 85 rel32` | |
| `jl rel32` | `0F 8C rel32` | |
| `sete al` | `0F 94 C0` | |
| `movzx rax, al` | `48 0F B6 C0` | |
| `syscall` | `0F 05` | |
| `ret` | `C3` | |

`/r` 表示 ModRM 的 `reg` 字段是寄存器操作数，`/0`–`/7` 表示 `reg` 字段是操作码扩展。

## 13.6 汇编器实现

[`code/x64/asm.go`](../code/x64/asm.go) 把这些规则封装成方法。核心是三个函数：

### 13.6.1 REX

```go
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
```

如果没有任何扩展位，也不需要 64 位操作数，就省略 REX。对 8 位操作数要特别小心；我们的 `dl` 编号是 2，不需要 REX。

### 13.6.2 ModRM 与 SIB

```go
func (a *Assembler) modrmMem(reg, base int, disp int32) {
    if base < 0 {
        a.byte(byte(((reg & 7) << 3) | 4))
        a.byte(0x25)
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
        a.byte(0x24)
    }
    if mod == 1 {
        a.byte(byte(disp))
    } else if mod == 2 {
        a.dword(uint32(disp))
    }
}
```

这段代码处理了三个边界情况：

- `base < 0`：绝对地址，使用 SIB + disp32；
- `rm == 4`（`rsp/r12`）：追加 SIB；
- `rm == 5`（`rbp/r13`）且位移为 0：必须用 `mod=01`，不能省略位移。

### 13.6.3 位移与标签

跳转和调用的目标是相对的，生成指令时还不知道目标地址：

```go
func (a *Assembler) relFixup(label string) {
    a.fixups = append(a.fixups, fixup{
        at: len(a.code), label: label, kind: fixRel32,
    })
    a.dword(0)
}
```

`at` 记录位移字段的起始位置。链接时：

```go
target := a.labels[f.label]
disp := int64(target) - int64(f.at+4)
binary.LittleEndian.PutUint32(out[f.at:], uint32(int32(disp)))
```

为什么是 `at+4`？因为相对位移是“目标地址减去下一条指令地址”，而位移字段占 4 字节，下一条指令正好在 `at+4`。

数据地址用 `abs32` 修复：

```go
addr := dataBase + int64(off)
binary.LittleEndian.PutUint32(out[f.at:], uint32(addr))
```

我们的代码段和数据段都在 2GB 以下，所以 32 位地址足够。

## 13.7 验证编码

可以写一个小测试：生成 `mov rax, [rbp-8]`，检查字节是否是 `48 8B 45 F8`。

```go
a := New()
a.MovRM(RAX, RBP, -8)
fmt.Printf("% X\n", a.Code()) // 48 8B 45 F8
```

再试 `push rax`：

```go
a.Push(RAX) // 50
```

`call` 需要标签，不能单独看字节，但可以看到 `E8 00 00 00 00` 占位。

### 13.7.1 用 objdump 对照

生成一个可执行文件后：

```bash
objdump -d -Mintel app | head
```

你会看到类似：

```text
401000: 48 8B 45 F8    mov rax,[rbp-0x8]
401004: 48 01 C8       add rax,rcx
```

如果字节和反汇编对不上，通常是 ModRM 的 `reg/rm` 顺序反了，或者 REX 的 W 位漏了。

## 13.8 常见错误

**错误一：`mov` 方向搞反。**
Intel 语法是 `mov dst, src`，但 `89 /r` 的编码是 `reg=src, rm=dst`。如果直接按参数顺序填，寄存器会反过来。

**错误二：`rbp` 的零位移。**
`[rbp]` 不能编码成 `mod=00`，因为 `rm=101` 在 `mod=00` 时表示绝对地址。必须用 `mod=01, disp8=0`。

**错误三：忘记 SIB。**
基址是 `rsp` 或 `r12` 时，必须加 SIB 字节，否则解码器会把后面的字节当成 SIB。

**错误四：相对位移的基准。**
`rel32 = target - (instruction_end)`，不是 `target - instruction_start`。少了 4 字节，跳转会偏到指令中间。

**错误五：绝对地址超过 32 位。**
我们的 ELF 加载在 `0x400000`，没问题。如果改成 PIE 或加载到高地址，`abs32` 会失效，必须改用 RIP 相对寻址。

## 13.9 练习

1. 手工编码 `mov rbx, 0x1234`、`add rbx, rax`、`cmp rbx, 0`，并用 `objdump` 验证。
2. 实现 `inc r64`（`FF /0`）和 `dec r64`（`FF /1`）。
3. 实现 `mov [rbp-16], 42`（`C7 /0 id`）。
4. 给 `Assembler` 增加 `Jne`、`Jl`、`Jle` 的快捷方法。
5. 解释为什么 `call` 使用相对位移而不是绝对地址。相对调用对 PIE 有什么好处？

下一章，我们把字节码逐条翻译成这些指令。
