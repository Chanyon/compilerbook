# 附录 C：测试、调试与继续前进

## C.1 构建

```bash
cd code
go build -o cub ./cmd/cub
```

Windows 下生成 `cub.exe`：

```powershell
cd code
go build -o cub.exe ./cmd/cub
```

## C.2 四条执行路径

```bash
./cub run      examples/fib.cub
./cub ir       examples/fib.cub
./cub vm       examples/fib.cub
./cub build    examples/fib.cub -o fib.elf
./cub asm      examples/fib.cub
./cub regbuild examples/fib.cub -o fib-reg.elf
./cub regbuild examples/fib.cub -o fib-direct.elf -direct
./cub run      examples/modules/app/main.cub
```

前两条直接在宿主上执行；`cub build` 生成栈式后端的 Linux ELF；`cub regbuild` 走寄存器分配 + 汇编文本 + ELF，加 `-direct` 则直接写入内存中的汇编器，跳过文本解析；`cub ir` 用来观察优化前后的 IR，最后一条演示目录模块。在 Windows 上，用 WSL 运行：

```bash
wsl -d Ubuntu-24.04 -- bash -c \
  'cp /mnt/d/vibecode/compilerbook/code/fib.elf /tmp/fib && chmod +x /tmp/fib && /tmp/fib'
```

解释器、虚拟机、栈式 ELF 和寄存器分配 ELF 四条路径的输出必须一致。这是最重要的回归测试。

## C.3 示例程序

### C.3.1 fib.cub

覆盖：递归、函数调用、字符串输出、整数输出。

```text
fib(10) = 55
```

### C.3.2 features.cub

覆盖：全局变量、循环、`continue`、逻辑运算、局部变量地址、堆分配、下标、指针参数。

```text
sum = 25
logic = 1
42
43
arr[3] = 9
p[4] = 16
add = 42
```

### C.3.3 edge.cub

覆盖：全局初始化调用函数、变量遮蔽、负数、除法/取模、`else if`、指针算术、`break`。

```text
counter = 3
inner = 2
outer = 1
neg = -12345
div = -3
mod = -1
sign(-9) = -1
11,22,33
q = 33
a[2] = 99
n = 5
```

### C.3.4 null.cub

覆盖：`null`、堆指针、解引用。

```text
ok: p is not null
value = 5
q is null
```

### C.3.5 optimize.cub

覆盖：常量折叠、局部常量传播、代数化简、分支化简、不可达代码删除。

```text
7
then
```

用 `./cub ir examples/optimize.cub` 可以对照优化前后的 IR 和统计信息。

### C.3.6 modules/app/main.cub

覆盖：目录模块、多文件模块、`import`、`pub`、跨模块函数和全局变量。

```text
add = 5
calls = 1
banner: 16
calls = 2
tag = 7
twice = 42
```

入口文件位于 `examples/modules/app/main.cub`；加载器会自动读取同目录的 `helpers.cub` 以及被导入的 `mathx`、`greet` 模块。

### C.3.7 spill.cub

覆盖：8 个同时活跃的参数、寄存器溢出槽、callee-saved 寄存器保存与恢复。

```text
36
```

可以用 `./cub asm examples/spill.cub` 观察 `main` 如何把部分临时值放进溢出槽。

## C.4 观察字节码

```bash
./cub bc examples/features.cub
```

输出包括函数表和每条指令。对照源码，找出：

- `while` 的条件跳转；
- `if` 的 `JZ` / `JMP`；
- `p[i]` 的 `PTR_ADD` + `LOAD_IND`；
- 函数调用的 `CALL`。

如果某个表达式的字节码和你预期不符，先用 `./cub ir` 看优化后的 IR，再回到第 7、8、10 章检查生成与优化规则。

## C.5 观察机器码

```bash
objdump -d -Mintel fib.elf | less
```

重点看：

- `_start` 如何调用 `mmap` 和 `exit`；
- `__print_int` 的除法循环；
- 函数序言 `push rbp; mov rbp,rsp; sub rsp,...`；
- `CALL` 后的 `add rsp, 8*n`；
- `RET` 的 `pop rax; mov rsp,rbp; pop rbp; ret`。

`objdump` 的地址从 `0x401000` 开始，和 ELF 的 `e_entry` 对应。

## C.6 观察 ELF

```bash
readelf -h fib.elf
readelf -l fib.elf
xxd fib.elf | head
```

检查：

- `e_entry` 是否是 `0x401000`；
- 程序头 `p_vaddr` 是否是 `0x400000`；
- `p_filesz` 是否等于文件大小；
- 文件偏移 `0x1000` 处是否是代码。

## C.7 常见错误与排查

### C.7.1 解释器输出正确，机器码输出错误

先比较三条路径的输出。如果只有机器码错，问题通常在后端：

- 参数偏移；
- `CALL` 后没有清理参数；
- 局部槽位偏移；
- 全局地址修复；
- 指针加法没有乘 8。

用 `objdump` 对照第 14 章的映射表，逐条检查。

### C.7.2 程序直接段错误

可能原因：

- `e_entry` 错；
- `p_filesz` 太小；
- 栈不平衡导致 `ret` 跳到错误地址；
- 解引用 `null`；
- `alloc` 越界；
- 除零。

用 `gdb`：

```bash
gdb /tmp/fib
(gdb) run
(gdb) bt
(gdb) info registers
(gdb) x/10i $rip
```

没有调试符号，但寄存器、栈和指令仍然可看。

### C.7.3 编译期报“function may finish without returning a value”

语义分析采用保守判定。确保：

- 每个分支都有 `return`；
- 如果使用 `if`，必须有 `else`；
- 不要依赖 `while true` 的无限循环。

例如：

```c
func f(n: int): int {
    if n > 0 {
        return 1;
    } else {
        return 0;
    }
}
```

### C.7.4 指针程序在虚拟机正确，在机器码错误

最常见的原因是 `PTR_ADD`。虚拟机地址是单元下标，机器码地址是字节地址。检查 `emitInstr` 的 `PtrAdd` 分支是否执行了 `shl rcx, 3`。

另一个原因是 `null` 和合法地址冲突。虚拟机必须保留地址 0。

## C.8 写测试

最直接的测试是“三路对拍”：

1. 准备一批 Cub 程序；
2. 分别用 `run`、`vm`、`build + 运行` 执行；
3. 比较标准输出和退出码。

可以用 shell 脚本：

```bash
for f in examples/*.cub; do
    ./cub run "$f" > /tmp/a.txt
    ./cub vm  "$f" > /tmp/b.txt
    diff /tmp/a.txt /tmp/b.txt || echo "mismatch: $f"
done
```

对于机器码，需要先复制到 WSL 并执行。仓库提供了一个 Windows/WSL 下的对拍脚本：

```powershell
cd code
pwsh -NoProfile -File check.ps1
```

它会构建 `cub.exe`，对每个示例比较解释器、虚拟机和原生 ELF 的输出。

### C.8.1 单元测试建议

- 词法：每个 token 的类别、值、位置；
- 语法：优先级、结合性、错误位置；
- 语义：类型错误、作用域、重复声明；
- 字节码：关键表达式的指令序列；
- 汇编器：已知指令的字节；
- ELF：头部字段、入口、段长度。

## C.9 性能

本书的实现以正确和清晰为目标。可能的优化方向：

1. **常量折叠**：在字节码生成前计算 `1 + 2`；
2. **死代码消除**：删除不可达指令；
3. **寄存器分配**：把栈顶值缓存在寄存器里；
4. **直接线程化**：虚拟机用函数指针表代替 `switch`；
5. **内联**：把小函数展开到调用点；
6. **尾调用优化**：复用当前帧；
7. **更好的分配器**：free list、size class、GC。

每项优化都需要测试来保证语义不变。先有“三路对拍”，再谈优化。

## C.10 继续扩展语言

### C.10.1 数组

```c
var a: int[10];
```

需要：

- 类型系统支持数组；
- 指针算术知道元素大小；
- 数组退化为指针；
- 边界信息（可选）。

### C.10.2 结构体

```c
struct Point { x: int; y: int; }
var p: Point;
print_int(p.x);
```

需要：

- 字段偏移计算；
- 对齐规则；
- 结构体指针；
- 按值传递/返回。

### C.10.3 字符串

如果字符串成为一等值，需要：

- 长度 + 数据表示；
- 拼接、比较；
- 堆分配；
- 生命周期管理。

### C.10.4 闭包

需要环境对象、函数值、间接调用。第 9 章有讨论。

### C.10.5 模块与链接

需要：

- 多个源文件；
- 符号表；
- 重定位；
- 目标文件格式；
- 链接器。

这是从“单文件编译器”走向“真实工具链”的一大步。

## C.11 推荐阅读

- Intel 64 and IA-32 Architectures Software Developer's Manual；
- System V Application Binary Interface: AMD64 Architecture Processor Supplement；
- ELF-64 Object File Format；
- *Compilers: Principles, Techniques, and Tools*（龙书）；
- *Engineering a Compiler*；
- *Crafting Interpreters*；
- Lua、CPython、Go 的编译器源码。

## C.12 最后的话

编译器是一个可以被完全理解的系统。它没有魔法：只有字符、树、指令、地址和字节。

当你能把一个 `while` 循环拆成 `JZ` 和 `JMP`，把一个函数调用拆成 `push`、`call`、`ret`，把一个 ELF 文件拆成头和段，你就真正掌握了“程序如何运行”。

接下来，去改坏它，再修好它。那是学习编译器最好的方式。
