# 第 10 章 简单模块系统

## 10.1 为什么需要模块

到目前为止，我们的程序都是一个文件。所有函数和全局变量共享同一张名字表：

```c
var counter: int = 0;
func helper(): int { ... }
func main(): int { ... }
```

程序一大，就会出现两个问题：

1. **名字冲突**：两个库都想定义 `init`、`parse`、`value`；
2. **封装缺失**：任何函数都能看到并修改任何全局变量。

工业语言用模块、包、命名空间来解决这两个问题。本章给 Cub 加一个尽量小、但完整的模块系统：

- 一个目录就是一个模块；
- 目录名就是模块名；
- 目录下的每个 `.cub` 文件都属于这个模块；
- 文件开头写 `module x;`；
- 默认所有声明都是私有的；
- 用 `pub` 公开变量或函数；
- 其他模块用 `import x;` 导入，用 `x.name` 访问公开符号。

它不追求 Go 的包管理、Rust 的可见性细则或 Java 的 classpath，只讲清楚“多文件、命名空间、可见性、初始化顺序”这四件事。

## 10.2 语法

一个模块文件：

```c
module mathx;

pub var calls: int = 0;

pub func add(a: int, b: int): int {
    calls = calls + 1;
    return a + b;
}

func secret(): int {
    return 99;
}
```

规则：

- `module` 必须是文件的第一条声明（注释和空白除外）；
- `module` 后面跟一个标识符，分号结尾；
- `import` 只能出现在 `module` 之后、其他声明之前；
- `pub` 只能修饰顶层的 `var` 和 `func`；
- 没有 `pub` 的函数、全局变量都是私有的；
- 私有符号在**本模块内部**仍然可以自由使用；
- 其他模块只能通过 `模块名.符号名` 访问公开符号。

例如：

```c
module app;

import greet;
import mathx;

func main(): int {
    print_int(mathx.add(2, 3));
    greet.banner(4);
    return 0;
}
```

`mathx.add` 和 `greet.banner` 是限定名（qualified name）。Cub 没有结构体和对象，所以点号只用于模块限定，不会和字段访问混淆。

## 10.3 目录结构

目录名就是模块名。假设项目根目录是 `examples/modules`：

```text
examples/modules/
  app/
    main.cub        module app;
    helpers.cub     module app;
  mathx/
    math.cub        module mathx;
  greet/
    greet.cub       module greet;
```

- `app` 模块有两个文件；它们都属于 `app`；
- 入口文件是 `app/main.cub`；
- 项目根是入口模块目录的父目录，即 `examples/modules`；
- `import mathx;` 会在项目根下寻找 `mathx/` 目录；
- `import greet;` 会在项目根下寻找 `greet/` 目录。

加载器会读取模块目录下所有 `.cub` 文件，而不是只读入口文件。每个文件都必须写：

```c
module app;
```

如果 `app/helpers.cub` 写了 `module mathx;`，加载器会报错：文件声明的模块名与所在目录不一致。

## 10.4 一个完整的例子

[`code/examples/modules/mathx/math.cub`](../code/examples/modules/mathx/math.cub)：

```c
module mathx;

pub var calls: int = 0;

pub func add(a: int, b: int): int {
    calls = calls + 1;
    return a + b;
}

pub func square(x: int): int {
    return x * x;
}

func secret(): int {
    return 99;
}
```

`mathx` 公开了 `calls`、`add`、`square`，隐藏了 `secret`。

[`code/examples/modules/greet/greet.cub`](../code/examples/modules/greet/greet.cub)：

```c
module greet;

import mathx;

pub var tag: int = 7;

pub func banner(n: int): int {
    print_str("banner: ");
    print_int(mathx.square(n));
    println();
    return 0;
}
```

`greet` 导入了 `mathx`，并用 `mathx.square` 访问公开函数。

[`code/examples/modules/app/helpers.cub`](../code/examples/modules/app/helpers.cub)：

```c
module app;

pub func twice(n: int): int {
    return n + n;
}
```

[`code/examples/modules/app/main.cub`](../code/examples/modules/app/main.cub)：

```c
module app;

import greet;
import mathx;

func main(): int {
    print_str("add = ");
    print_int(mathx.add(2, 3));
    println();

    print_str("calls = ");
    print_int(mathx.calls);
    println();

    greet.banner(4);

    mathx.calls = mathx.calls + 1;
    print_str("calls = ");
    print_int(mathx.calls);
    println();

    print_str("tag = ");
    print_int(greet.tag);
    println();

    print_str("twice = ");
    print_int(twice(21));
    println();
    return 0;
}
```

运行：

```bash
./cub run examples/modules/app/main.cub
```

输出：

```text
add = 5
calls = 1
banner: 16
calls = 2
tag = 7
twice = 42
```

这个例子覆盖了：

- 多文件模块（`app` 的 `main.cub` + `helpers.cub`）；
- 跨模块函数调用；
- 跨模块全局变量读写；
- 跨模块 `pub` 变量；
- 私有函数；
- 模块之间的导入依赖；
- 解释器、虚拟机、原生 ELF 三条路径。

## 10.5 AST 上的模块信息

[`code/ast/ast.go`](../code/ast/ast.go) 给声明增加了模块和可见性字段：

```go
type FuncDecl struct {
    P        Pos
    Name     string
    Module   string
    Pub      bool
    QualName string
    // ...
}

type VarDecl struct {
    P      Pos
    Name   string
    Module string
    Pub    bool
    // ...
}
```

`QualName` 形如 `mathx.add`，只用于错误信息和调试输出。真正的函数索引仍然是全局唯一的整数 `Index`，所以机器码标签不需要处理模块名。

限定访问用一个新节点表示：

```go
type ModuleRef struct {
    P      Pos
    Module string
    Name   string
    Obj    *VarRef
    Typ    Type
}
```

函数调用则多了一个 `Module` 字段：

```go
type Call struct {
    P       Pos
    Module  string // 为空表示非限定调用
    Name    string
    Args    []Expr
    Func    *FuncDecl
    Builtin string
    Typ     Type
}
```

解析 `mathx.add(2, 3)` 时：

- `mathx` 是模块名；
- `add` 是函数名；
- `Call.Module = "mathx"`；
- `Call.Name = "add"`。

解析 `mathx.calls` 时得到 `ModuleRef{Module: "mathx", Name: "calls"}`。它可以出现在表达式、赋值左边、`&` 后面或 `p[i]` 里。

## 10.6 加载器：目录到程序

[`code/loader/loader.go`](../code/loader/loader.go) 负责把目录树变成一个扁平的程序。

### 10.6.1 入口与项目根

```go
abs, _ := filepath.Abs(path)
entry, _ := parser.Parse(string(src))
dir := filepath.Dir(abs)

if filepath.Base(dir) != entry.ModuleName {
    return error
}
root := filepath.Dir(dir)
```

例如入口是 `examples/modules/app/main.cub`：

```text
dir  = examples/modules/app
base = app
root = examples/modules
```

模块 `mathx` 的目录就是 `root/mathx`。

### 10.6.2 加载一个模块

```go
func (l *loader) load(name string) error {
    if l.state[name] == 1 {
        return importCycle(...)
    }
    dir := filepath.Join(l.root, name)

    // 读取 dir 下所有 *.cub，按文件名排序
    // 每个文件必须写 module name;
    // 合并函数、全局变量和 import
    // 对每个 import 递归 load
    // 最后把本模块加入 order
}
```

几个不变量：

- 同一个目录下的所有 `.cub` 文件属于同一个模块；
- 文件里的 `module` 必须与目录名完全一致；
- 模块的 import 是**模块级**的：同一模块所有文件的 import 取并集；
- import 按名字排序，保证加载顺序稳定；
- 加载顺序是**依赖优先**（imports-first）：先加载被导入的模块，再加载当前模块。

### 10.6.3 环检测

如果 `a` 导入 `b`，`b` 又导入 `a`：

```text
a -> b -> a
```

加载器用 `state` 标记“正在加载”的模块：

```go
switch l.state[name] {
case 1:
    return fmt.Errorf("import cycle: %s -> %s", ...)
case 2:
    return nil
}
```

发现环时直接报错。这样全局初始化顺序不会出现“先有鸡还是先有蛋”的问题。

### 10.6.4 扁平化

加载完成后，所有模块按依赖顺序排好：

```go
p := &ast.Program{
    Root:         entry.ModuleName,
    Modules:      l.order,
    ModuleByName: l.modules,
}
for _, m := range l.order {
    p.Globals = append(p.Globals, m.Globals...)
    p.Funcs = append(p.Funcs, m.Funcs...)
}
```

后端的视角非常简单：它仍然看到一组函数和一组全局变量，只是每个声明多了 `Module` 字段。函数索引、全局索引在整个程序中唯一。

## 10.7 语义分析：两个命名空间

### 10.7.1 非限定名字

在模块内部，非限定名字只查两个地方：

1. 当前函数的局部作用域；
2. **当前模块**的全局变量和函数。

```go
func (c *Checker) lookup(name string) *ast.VarRef {
    // 局部作用域...
    if c.currentModule != nil {
        if r, ok := c.globalRefs[c.currentModule.Name][name]; ok {
            return r
        }
    }
    return nil
}
```

因此：

```c
module app;
import mathx;

func main(): int {
    return add(1, 2);   // 错误：add 不是 app 的函数
}
```

即使 `mathx.add` 是公开的，也不能不加限定地调用。必须写：

```c
return mathx.add(1, 2);
```

这让名字来源一目了然，也避免了多个 import 之间的歧义。

### 10.7.2 限定名字

`mathx.add` 的解析步骤：

1. 当前模块是否导入了 `mathx`？
2. `mathx` 是否存在？
3. `mathx` 里是否有 `add`？
4. 如果调用方不是 `mathx` 自己，`add` 是否 `pub`？

```go
func (c *Checker) resolveFunc(module, name string, p ast.Pos) (*ast.FuncDecl, error) {
    if !c.imports(module) {
        return nil, error("module is not imported")
    }
    f := c.funcs[module][name]
    if f == nil {
        return nil, error("no such function")
    }
    if module != c.currentModule.Name && !f.Pub {
        return nil, error("private")
    }
    return f, nil
}
```

变量的 `resolveVar` 逻辑相同，只是查全局变量表。

### 10.7.3 模块内部的私有访问

模块内部不需要限定，也不需要 `pub`：

```c
module mathx;

func secret(): int { return 99; }

pub func reveal(): int {
    return secret();   // 合法，同一个模块
}
```

其他模块不能写 `mathx.secret()`，会得到“private”错误。

### 10.7.4 导入是模块级的

同一模块的多个文件共享 import 并集：

```text
app/main.cub     import mathx;
app/helpers.cub  // 没有 import
```

`helpers.cub` 里的函数也可以使用 `mathx.add`，因为 `app` 模块整体导入了 `mathx`。

这是本简单模块系统的取舍。Go 的 import 是文件级的；Cub 选择模块级，减少读者需要跟踪的上下文。

## 10.8 后端：模块信息如何消失

### 10.8.1 函数和全局变量

语义分析为整个程序分配全局唯一的索引：

```text
函数 0：__init
函数 1：mathx.add
函数 2：mathx.square
函数 3：mathx.secret
函数 4：greet.banner
函数 5：app.twice
函数 6：app.main
...
```

`mathx.add` 和 `app.add` 即使同名，也有不同的 `FuncDecl.Index`，机器码标签 `fn_1`、`fn_5` 不会冲突。

全局变量同理：

```text
global[0] = mathx.calls
global[1] = greet.tag
global[2] = app.some_global
```

`mathx.calls` 和 `app.calls` 可以同名，索引不同。

### 10.8.2 限定变量访问

IR 层把 `mathx.calls` 编译成：

```text
t0 = global[0]
```

赋值：

```text
global[0] = t1
```

取地址：

```text
t0 = &global[0]
```

和本模块全局变量的指令完全一样。模块信息在语义分析阶段已经变成了 `GlobalIndex`，后端不需要知道它来自哪个模块。

[`code/bytecode/bytecode.go`](../code/bytecode/bytecode.go) 和 [`code/ir/ir.go`](../code/ir/ir.go) 都增加了 `ModuleRef` 分支，但只是读取 `Obj.GlobalIndex`，没有额外的运行时开销。

### 10.8.3 函数调用

`mathx.add(2, 3)` 在 IR 里是：

```text
t0 = call f1(2, 3)
```

`f1` 是函数索引，和 `app.twice` 的 `f5` 一样是直接调用。Cub 没有函数值，所以不需要间接调用或模块查找表。

### 10.8.4 入口与初始化

加载器把模块按依赖顺序排列：

```text
mathx, greet, app
```

`ir.Compile` 的 `__init` 按 `prog.Globals` 的顺序执行全局初始化：

```text
mathx.calls = 0
greet.tag = 7
app...
```

因此被导入模块的全局变量先于导入者初始化。如果 `greet` 的全局初始化读取 `mathx.calls`，它看到的是已经初始化好的值。

根模块的 `main` 是程序入口：

```go
main := prog.MainFunc()
```

即使被导入模块里也有一个叫 `main` 的函数，它也不会被当作入口。

## 10.9 错误信息

模块系统最重要的不是“能跑”，而是“出错时说得清楚”。

### 10.9.1 私有符号

```c
module app;
import mathx;

func main(): int {
    return mathx.secret();
}
```

```text
error: 5:18: "secret" is private to module "mathx"
```

### 10.9.2 未导入

```c
module app;

func main(): int {
    return mathx.add(1, 2);
}
```

```text
error: 4:18: module "mathx" is not imported
```

### 10.9.3 目录名不匹配

```text
examples/modules/foo/main.cub
```

```c
module bar;
```

```text
error: .../foo/main.cub: module "bar" must live in a directory named "bar"
```

### 10.9.4 循环导入

```text
a -> b -> a
```

```text
error: import cycle: a -> b -> a
```

### 10.9.5 重复声明

同一模块的两个文件都定义 `helper`：

```text
error: duplicate function "helper" in module "app"
```

不同模块可以各自定义 `helper`，互不冲突。

## 10.10 单文件程序的兼容性

前面的章节有大量单文件示例：

```c
func main(): int { return 0; }
```

它们没有 `module` 声明。加载器把这种文件当作一个隐式模块 `__main__`：

```go
if entry.ModuleName == "" {
    return legacyProgram(entry, abs), nil
}
```

因此：

```bash
./cub run examples/fib.cub
```

仍然可以工作。只有当你使用 `module`、`import`、`pub` 时，才进入多文件模块模式。

## 10.11 局限

这个模块系统刻意保持简单：

- 没有 import 别名；
- 没有选择性导入（`import mathx.{add}`）；
- 没有 re-export（`pub import`）；
- 没有嵌套模块路径（`a.b.c`）；
- 没有单独编译和链接，每次仍然重新解析整个项目；
- 没有模块级初始化函数，只有全局变量初始化；
- 可见性只针对变量和函数，没有类型可见性（Cub 也没有用户定义类型）；
- import 是模块级并集，不是文件级；
- 不支持循环导入。

这些限制都可以在现有结构上逐步扩展。

## 10.12 练习

1. **import 别名**：支持 `import m = mathx;`，让 `m.add` 等价于 `mathx.add`。
2. **re-export**：支持 `pub import mathx;`，让导入当前模块的模块也能使用 `mathx` 的公开符号。
3. **文件级 import**：给每个 `FuncDecl`/`VarDecl` 记录来源文件，把 import 改成文件作用域。
4. **模块初始化函数**：支持 `pub func init(): int`，在全局变量初始化之后、`main` 之前按依赖顺序调用。
5. **选择性导入**：只把 `mathx` 的 `add` 引入当前模块的非限定名字空间，并检测重名。
6. **跨模块常量**：允许 `pub const`，并在编译期折叠。
7. **模块缓存**：为 `cub build` 增加增量解析，避免每次重新读取所有文件。

下一章，我们回到中端：把带模块信息的 AST 降级成三地址 IR，并实现一组优化。
