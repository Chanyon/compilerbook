## 从源代码到机器码

> 所有内容有AI编写不保证正确性！！！！！！！！

用 Go 从零实现一个编译器的完整书稿与代码。

- 书稿目录：[`book/README.md`](book/README.md)
- 完整实现：[`code/`](code)
- 目标语言：Cub（静态类型，`int` / `bool` / `ptr`，函数、控制流、指针、目录模块）
- 目标平台：Linux x86-64 ELF

## 快速开始

```bash
cd code
go build -o cub ./cmd/cub

./cub run   examples/fib.cub
./cub ir    examples/fib.cub
./cub vm    examples/fib.cub
./cub bc    examples/fib.cub
./cub build examples/fib.cub -o fib.elf
./cub asm   examples/fib.cub
./cub regbuild examples/fib.cub -o fib-reg.elf
./cub regbuild examples/fib.cub -o fib-direct.elf -direct

./cub run examples/modules/app/main.cub
./cub build examples/modules/app/main.cub -o modapp.elf
```

在 Windows 上，生成的 ELF 可以用 WSL 运行：

```powershell
wsl -d Ubuntu-24.04 -- bash -c `
  "cp /mnt/d/vibecode/compilerbook/code/fib.elf /tmp/fib && chmod +x /tmp/fib && /tmp/fib"
```

## 执行路径

| 命令 | 执行方式 | 章节 |
|---|---|---|
| `cub run` | 树遍历解释器 | 第 2–4 章 |
| `cub vm` | 模块加载 + 三地址 IR + 优化 + 栈式字节码虚拟机 | 第 6–11 章 |
| `cub build` | 模块加载 + 三地址 IR + 优化 + 栈式 x86-64 后端 + ELF | 第 12–15 章 |
| `cub regbuild` | 模块加载 + 三地址 IR + 优化 + 寄存器分配 + 汇编文本/直接内存 + ELF | 第 16 章 |

所有路径共享同一个前端：词法分析、语法分析、模块加载、名字解析与类型检查。字节码、栈式机器码和寄存器分配后端都消费同一份优化后的三地址 IR。

## 示例

`code/examples/` 中包含：

- `calc.cub`：表达式优先级；
- `fib.cub`：递归；
- `features.cub`：循环、全局变量、指针、堆分配；
- `edge.cub`：作用域、负数、除法、`break`；
- `null.cub`：空指针；
- `stress.cub`：多参数、`int64` 边界、嵌套循环；
- `optimize.cub`：常量折叠、分支化简和死代码删除；
- `spill.cub`：8 个同时活跃的参数，触发寄存器溢出；
- `modules/app/main.cub`：多文件目录模块、`import`、`pub` 与跨模块访问。

所有示例都应在解释器、虚拟机、栈式 ELF 和寄存器分配 ELF 下输出一致。Windows + WSL 下可以运行对拍脚本：

```powershell
cd code
pwsh -NoProfile -File check.ps1
```
