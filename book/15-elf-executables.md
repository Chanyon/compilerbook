# 第 15 章 二进制可执行文件

## 15.1 从机器码到进程

我们已经有了机器指令和数据，但 Linux 还不知道如何加载它们。需要一种文件格式告诉内核：

- 这是我的入口地址；
- 这段字节应该被放到哪个虚拟地址；
- 哪些区域可读、可写、可执行；
- 文件有多大，内存要多大。

这就是 **ELF**（Executable and Linkable Format）。

ELF 不只是一个“可执行文件后缀”。目标文件（`.o`）、共享库（`.so`）、核心转储（core dump）都用 ELF。我们只需要其中最小的一部分：一个静态可执行文件，一个 `PT_LOAD` 段。

## 15.2 ELF 文件的两套“头”

ELF 有两种描述结构：

- **ELF 头**：整个文件的元信息，包括入口地址、程序头表位置、节头表位置；
- **程序头表**：告诉加载器“哪些段要映射到内存”；
- **节头表**：告诉链接器和调试器“代码、数据、符号表分别在哪里”。

节头表主要用于链接和调试。**操作系统加载程序时只看程序头表**。所以我们可以完全不生成节头表，文件仍然可以运行。

```text
┌────────────────────┐ 0x0
│ ELF 头（64 字节）   │
├────────────────────┤ 0x40
│ 程序头（56 字节）   │
├────────────────────┤ 0x78
│ 填充               │
├────────────────────┤ 0x1000
│ 代码               │
├────────────────────┤
│ 数据               │
└────────────────────┘
```

## 15.3 ELF 头

ELF64 头固定 64 字节。关键字段：

| 偏移 | 字段 | 我们的值 | 含义 |
|---|---|---|---|
| 0 | `e_ident` | `7F 45 4C 46 ...` | 魔数、位数、字节序 |
| 16 | `e_type` | 2 | `ET_EXEC`，可执行文件 |
| 18 | `e_machine` | 62 | `EM_X86_64` |
| 20 | `e_version` | 1 | 当前版本 |
| 24 | `e_entry` | `0x401000` | 入口虚拟地址 |
| 32 | `e_phoff` | 64 | 程序头表偏移 |
| 40 | `e_shoff` | 0 | 没有节头表 |
| 48 | `e_flags` | 0 | x86-64 不用 |
| 52 | `e_ehsize` | 64 | ELF 头大小 |
| 54 | `e_phentsize` | 56 | 一个程序头的大小 |
| 56 | `e_phnum` | 1 | 只有一个段 |
| 58 | `e_shentsize` | 0 | 没有节头 |
| 60 | `e_shnum` | 0 | |
| 62 | `e_shstrndx` | 0 | |

`e_ident` 的前 16 字节：

```text
7F 45 4C 46    ; \x7f E L F
02             ; ELFCLASS64
01             ; ELFDATA2LSB（小端）
01             ; EV_CURRENT
00             ; System V ABI
00 00 00 00 00 00 00 00
```

## 15.4 程序头

一个 `PT_LOAD` 程序头 56 字节：

| 偏移 | 字段 | 我们的值 |
|---|---|---|
| 0 | `p_type` | 1（`PT_LOAD`） |
| 4 | `p_flags` | 7（读 + 写 + 执行） |
| 8 | `p_offset` | 0 |
| 16 | `p_vaddr` | `0x400000` |
| 24 | `p_paddr` | `0x400000` |
| 32 | `p_filesz` | 文件总大小 |
| 40 | `p_memsz` | 文件总大小 |
| 48 | `p_align` | `0x1000` |

`p_offset = 0` 表示从文件开头映射。`p_vaddr = 0x400000` 表示映射到虚拟地址 `0x400000`。文件偏移 `0x1000` 处的代码，就被映射到：

```text
0x400000 + 0x1000 = 0x401000
```

这正是我们的入口地址。

### 15.4.1 对齐要求

ELF 规定：

```text
p_vaddr ≡ p_offset (mod p_align)
```

我们的 `p_vaddr = 0x400000`，`p_offset = 0`，`p_align = 0x1000`，两者模 0x1000 都是 0，满足要求。

如果 `p_offset` 不是页对齐，加载器可能无法直接映射，需要额外的复制。简单起见，我们让代码从 `0x1000` 开始，数据紧跟在代码后面。

### 15.4.2 RWX 段

我们的段同时可读、可写、可执行（`p_flags = 7`）。这很简单，但不安全：代码页不应该可写，数据页不应该可执行。

工业编译器通常会生成多个段：

- 代码段：`R + X`；
- 只读数据段：`R`；
- 可写数据段：`R + W`。

本书为了减少 ELF 复杂度，使用一个 RWX 段。现代 Linux 默认允许这种映射；某些加固内核（例如启用严格的 W^X）可能拒绝。第 15.8 节会讨论如何拆分。

## 15.5 文件布局与地址

[`code/x64/codegen.go`](../code/x64/codegen.go) 的 `BuildELF` 做四件事：

1. 生成代码和数据，记录标签；
2. 计算代码段、数据段的虚拟地址；
3. 解析所有标签和地址修复；
4. 写 ELF 头，拼接文件。

```go
codeLen := len(a.Code())
dataOff := codeFile + alignUp(codeLen, 8)
codeBase := elfBase + codeFile
dataBase := elfBase + int64(dataOff)

code, err := a.Link(codeBase, dataBase)
data := a.Data()
total := dataOff + len(data)

file := make([]byte, total)
writeELFHeader(file, int64(total), codeBase)
copy(file[codeFile:], code)
copy(file[dataOff:], data)
```

常量：

```go
const (
    elfBase  = int64(0x400000)
    codeFile = 0x1000
)
```

- 代码文件偏移：`0x1000`；
- 代码虚拟地址：`0x400000 + 0x1000 = 0x401000`；
- 数据文件偏移：`0x1000 + align8(codeLen)`；
- 数据虚拟地址：`0x400000 + dataOff`。

代码里的 `mov rax, [g_0]` 需要一个 32 位绝对地址。生成指令时我们还不知道 `g_0` 在哪里，所以先写 0，记录一个 `abs32` 修复。等 `dataBase` 确定后，再回填。

跳转和调用是相对的，只需要知道代码内部的标签偏移。`Link` 统一处理两种修复：

```go
case fixRel32:
    target := a.labels[f.label]
    disp := int64(target) - int64(f.at+4)

case fixAbs32:
    if off, ok := a.dataLabels[f.label]; ok {
        addr := dataBase + int64(off)
        // 写入 addr
    } else if off, ok := a.labels[f.label]; ok {
        addr := codeBase + int64(off)
        // 写入 addr
    }
```

## 15.6 写 ELF 头

[`code/x64/codegen.go`](../code/x64/codegen.go) 的 `writeELFHeader`：

```go
func writeELFHeader(file []byte, total int64, entry int64) {
    copy(file[0:4], []byte{0x7F, 'E', 'L', 'F'})
    file[4] = 2 // ELFCLASS64
    file[5] = 1 // ELFDATA2LSB
    file[6] = 1 // EV_CURRENT
    file[7] = 0 // System V ABI

    put16 := func(off int, v uint16) { binary.LittleEndian.PutUint16(file[off:], v) }
    put32 := func(off int, v uint32) { binary.LittleEndian.PutUint32(file[off:], v) }
    put64 := func(off int, v uint64) { binary.LittleEndian.PutUint64(file[off:], v) }

    put16(16, 2)   // ET_EXEC
    put16(18, 62)  // EM_X86_64
    put32(20, 1)   // EV_CURRENT
    put64(24, uint64(entry))
    put64(32, 64)  // e_phoff
    put64(40, 0)   // e_shoff
    put32(48, 0)
    put16(52, 64)
    put16(54, 56)
    put16(56, 1)
    put16(58, 0)
    put16(60, 0)
    put16(62, 0)

    put32(64, 1)              // PT_LOAD
    put32(68, 7)              // RWE
    put64(72, 0)              // p_offset
    put64(80, uint64(elfBase)) // p_vaddr
    put64(88, uint64(elfBase)) // p_paddr
    put64(96, uint64(total))   // p_filesz
    put64(104, uint64(total))  // p_memsz
    put64(112, 0x1000)         // p_align
}
```

这些偏移看起来枯燥，但每一个都对应内核加载器要读的字段。写错一个，程序就会：

- 找不到入口（`e_entry` 错）；
- 段没映射（`p_offset`/`p_vaddr` 错）；
- 权限不对（`p_flags` 错）；
- 加载长度不够（`p_filesz` 错）。

## 15.7 验证

生成并运行：

```bash
./cub build examples/fib.cub -o fib.elf
wsl -d Ubuntu-24.04 -- bash -c \
  'cp /mnt/d/vibecode/compilerbook/code/fib.elf /tmp/fib && chmod +x /tmp/fib && /tmp/fib'
```

输出：

```text
fib(10) = 55
```

用 `readelf` 检查：

```bash
readelf -h /tmp/fib
readelf -l /tmp/fib
file /tmp/fib
```

你会看到：

```text
ELF Header:
  Magic:   7f 45 4c 46 02 01 01 00 ...
  Class:                             ELF64
  Data:                              2's complement, little endian
  Type:                              EXEC (Executable file)
  Machine:                           Advanced Micro Devices X86-64
  Entry point address:               0x401000
  Number of program headers:         1

Program Headers:
  Type           Offset             VirtAddr           PhysAddr
  LOAD           0x0000000000000000 0x0000000000400000 0x0000000000400000
                 0x00000000000012d0 0x00000000000012d0  RWE    0x1000
```

`file` 会显示：

```text
ELF 64-bit LSB executable, x86-64, version 1 (SYSV), statically linked, no section header
```

“no section header”是正常的：我们只生成运行所需的程序头，没有生成调试用的节头。

用 `objdump` 反汇编：

```bash
objdump -d -Mintel /tmp/fib | head -40
```

可以看到 `_start`、`__print_int`、`__alloc` 和用户函数。地址从 `0x401000` 开始，正是 `e_entry`。

## 15.8 如果要拆分权限

一个更安全的布局是三个段：

```text
段 1：文件头 + 代码     R + X
段 2：只读数据           R
段 3：可写数据           R + W
```

对应三个 `PT_LOAD` 程序头，`p_flags` 分别是 `5`、`4`、`6`。文件偏移和虚拟地址都要按页对齐。

这会让 `BuildELF` 复杂不少：

- 需要分别计算代码、只读数据、可写数据的偏移；
- 需要多个修复基址；
- 需要确保每段满足 `p_vaddr ≡ p_offset (mod 0x1000)`。

本书保留单段，是为了让 ELF 的结构清晰可见。你可以把拆分权限作为练习。

## 15.9 为什么不链接 libc

如果链接 libc，我们可以直接调用 `printf`、`malloc`，代码会短很多。但那样就看不到：

- 系统调用如何工作；
- 字符串如何逐字节输出；
- 堆如何用 `mmap` 获得；
- 程序如何从 `_start` 开始，而不是从 `main` 开始。

不链接 libc 的代价是：

- 没有启动代码，必须自己写 `_start`；
- 没有 `printf`，必须自己实现 `print_int`；
- 没有 `malloc`，必须自己实现 bump allocator；
- 没有标准库，字符串处理全靠手写。

这正是本书想让你看到的“机器真相”。

## 15.10 常见错误

**错误一：入口地址写成文件偏移。**
`e_entry` 是虚拟地址 `0x401000`，不是文件偏移 `0x1000`。写成后者，内核会跳到未映射的地址。

**错误二：`p_filesz` 小于实际文件。**
数据段没被完整映射，访问全局变量会段错误。

**错误三：`p_offset` 和 `p_vaddr` 不对齐。**
加载器可能拒绝映射，或者映射到错误位置。

**错误四：忘记 `chmod +x`。**
ELF 文件即使格式正确，没有执行权限也运行不了。

**错误五：在 Windows 文件系统上直接执行。**
`/mnt/d/...` 下的文件默认可能没有执行权限，复制到 WSL 的 `/tmp` 再 `chmod +x` 最稳妥。

## 15.11 练习

1. 用 `readelf -l` 和 `xxd` 对照 ELF 头的每一个字段，确认偏移和值。
2. 把单段改成“代码 RX + 数据 RW”两个段。注意页对齐。
3. 增加一个 `.text` 节头表，让 `objdump` 能按节名显示。节头表不影响运行，但能帮助调试。
4. 生成一个 PIE（位置无关可执行文件），把绝对地址改成 RIP 相对寻址。
5. 写一个最小的汇编程序，用 `as` 和 `ld` 生成 ELF，再和我们的 ELF 比较 `readelf` 输出。

下一章，我们回到语言层面，完整实现指针与内存。
