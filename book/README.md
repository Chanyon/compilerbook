# 从源代码到机器码

## 用 Go 从零实现一个编译器

这是一本写给程序员、学生和自学者的编译器入门书。我们不满足于“把源码翻译成另一种源码”，而是沿着一条完整的路线走下去：

1. 写一个能真正运行程序的**树遍历解释器**；
2. 用目录、`module`、`import`、`pub` 支持**多文件模块系统**；
3. 把语法树降级成**三地址 IR**，做常量折叠、传播、控制流化简和死代码删除；
4. 把优化后的 IR 编译成**栈式字节码**，写一台**虚拟机**；
5. 学习 **x86-64 汇编与指令编码**；
6. 把 IR 翻译成**真正的机器指令**；
7. 用活跃性分析、干扰图和图着色实现**寄存器分配**，生成汇编文本并汇编成机器码；
8. 手工构造 **ELF 可执行文件**，让程序脱离解释器直接在 Linux 上运行。

全书使用 **Go** 作为实现语言。目标平台是 **Linux x86-64**；在 Windows 上可以通过 WSL 运行生成的可执行文件。

---

## 目录

- [前言](00-preface.md)

### 第一部分：解释器

1. [导论：编译器到底在做什么](01-introduction.md)
2. [一个简单的计算器：词法、语法与表达式](02-calculator.md)
3. [解释器：变量与作用域](03-interpreter-variables.md)
4. [解释器：控制流与函数](04-interpreter-control.md)

### 第二部分：字节码编译器与中间表示

5. [计算机如何工作](05-how-computers-work.md)
6. [虚拟机与字节码](06-vm-and-bytecode.md)
7. [编译器：变量与表达式](07-compiler-variables.md)
8. [编译器：控制流](08-compiler-control-flow.md)
9. [编译器：函数与非局部变量](09-compiler-functions.md)
10. [简单模块系统](10-modules.md)
11. [三地址 IR 与优化](11-three-address-ir.md)

### 第三部分：机器码

12. [x64 汇编速成](12-x64-assembly.md)
13. [x64 指令编码](13-x64-encoding.md)
14. [从虚拟机到真实机器](14-vm-to-real-machine.md)
15. [二进制可执行文件](15-elf-executables.md)
16. [寄存器分配与汇编代码生成](16-register-allocation.md)
17. [指针与内存](17-pointers-and-memory.md)

### 附录

- [附录 A：Cub 语言语法与词法](appendix-a-grammar.md)
- [附录 B：字节码指令集](appendix-b-bytecode.md)
- [附录 C：测试、调试与继续前进](appendix-c-testing.md)

---

## 代码在哪里

完整实现位于仓库的 [`code/`](../code) 目录：

```text
code/
  token/       词法单元
  lexer/       词法分析器
  ast/         抽象语法树
  parser/      递归下降语法分析器
  loader/      目录模块加载、import 解析与拓扑排序
  sema/        模块感知的名字解析与静态类型检查
  interp/      第一部分：树遍历解释器
  ir/          第二部分：三地址 IR、降级与优化
  bytecode/    第二部分：IR → 栈式字节码
  vm/          第二部分：虚拟机
  regalloc/    第三部分：活跃性分析、干扰图、图着色寄存器分配
  asmtext/     第三部分：汇编文本 → 机器码
  x64/         第三部分：x64 汇编器、栈式与寄存器分配代码生成、ELF 构造
  cmd/cub/     命令行入口
  examples/    示例程序
```

编译命令行工具：

```bash
cd code
go build -o cub ./cmd/cub
```

运行示例：

```bash
./cub run examples/fib.cub       # 解释执行
./cub ir  examples/fib.cub       # 打印优化前后的三地址 IR
./cub vm  examples/fib.cub       # IR → 优化 → 字节码 → 虚拟机
./cub bc  examples/fib.cub       # 打印优化后的字节码
./cub build examples/fib.cub -o fib.elf
./cub asm   examples/fib.cub              # 寄存器分配后的汇编文本
./cub regbuild examples/fib.cub -o fib-reg.elf
./cub regbuild examples/fib.cub -o fib-direct.elf -direct  # 直接写内存，跳过文本
./fib.elf                        # Linux / WSL 下运行

./cub run examples/modules/app/main.cub   # 多文件模块示例
```

如果使用 Windows，生成的可执行文件可以在 WSL 中运行：

```powershell
wsl -d Ubuntu-24.04 -- bash -c "cp /mnt/d/vibecode/compilerbook/code/fib.elf /tmp/fib && chmod +x /tmp/fib && /tmp/fib"
```

---

## 本书的语言：Cub

Cub 是一个静态类型的小语言。它有：

- `int`（64 位有符号整数）、`bool`、`ptr` 三种类型；
- 全局变量、局部变量、块作用域与变量遮蔽；
- `if` / `else`、`while`、`break`、`continue`、`return`；
- 顶层函数、递归、前向引用；
- 目录模块：`module`、`import`、`pub`、`x.name` 限定访问；
- 指针：`&x`、`*p`、`p[i]`、`alloc(n)`；
- 内建输出：`print_int`、`print_bool`、`print_str`、`println`。

一个完整的 Cub 程序：

```c
func fib(n: int): int {
    if n < 2 {
        return n;
    }
    return fib(n - 1) + fib(n - 2);
}

func main(): int {
    print_str("fib(10) = ");
    print_int(fib(10));
    println();
    return 0;
}
```

它刻意省略了字符串变量、数组类型、结构体、浮点数、闭包和垃圾回收。省略不是偷懒，而是为了让每一个阶段都能被完整理解。第 17 章会讨论如何在这些基础上继续扩展。

---

## 阅读建议

- **按顺序读**。第 2 章到第 4 章建立的词法、语法和解释器，是后面所有部分的基础。
- **边读边运行**。每章都有可以放进 `examples/` 的测试程序，先让输出正确，再修改。
- **不要害怕汇编**。第 12、13 章只讲我们真正用到的那一小部分 x64。
- **先理解数据流，再抠语法细节**。编译器最难的不是写 `for` 循环，而是想清楚“这个名字现在指向哪个存储位置”。

每章末尾有练习。练习不是装饰：编译器的很多设计只有在亲手改坏一次之后才会真正理解。

---

## 环境

- Go 1.19 或更高版本；
- Linux x86-64，或 Windows + WSL2；
- 可选：`readelf`、`objdump`、`gdb`，用于观察生成的文件和调试。

书中代码不依赖任何第三方 Go 包。
