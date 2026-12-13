# 第 9 章 编译器：函数与非局部变量

## 9.1 函数是代码，也是地址

在解释器里，函数是一个 `*ast.FuncDecl`，调用时直接执行它的函数体。在字节码里，函数必须变成：

- 一段有入口地址的指令；
- 一份参数个数和局部槽位数量的元数据；
- 一个可以被 `CALL` 引用的下标。

```go
type FuncInfo struct {
    Name    string
    Start   int
    NArgs   int
    NLocals int
}
```

`Start` 是函数第一条指令在 `Program.Code` 中的下标。`NArgs` 和 `NLocals` 决定调用时如何建立帧。

## 9.2 先给所有函数编号

函数可以互相调用，甚至可以递归。因此不能在编译到某个函数时才给它编号；必须先给所有函数分配稳定的下标。

```go
for i, f := range prog.Funcs {
    c.funcIndex[f] = i + 1
}
```

为什么从 1 开始？因为下标 0 留给合成的全局初始化函数 `__init`。

```text
函数 0：__init
函数 1：第一个用户函数
函数 2：第二个用户函数
...
```

`main` 的下标通过查表得到：

```go
p.Main = c.funcIndex[prog.FuncByName["main"]]
```

这样即使 `main` 写在文件最后，虚拟机也知道从哪里开始。

## 9.3 全局初始化函数

全局变量的初始化表达式可能很复杂：

```c
var g: int = 1 + 2 * 3;
var h: int = compute(g);
```

如果在数据段里直接写死初值，就只能支持字面量。为了支持任意表达式，编译器生成一个 `__init` 函数，在 `main` 之前执行：

```go
initInfo := &FuncInfo{Name: "__init", Start: len(p.Code)}
for _, g := range prog.Globals {
    if g.Init == nil {
        continue
    }
    if err := c.expr(g.Init); err != nil {
        return nil, err
    }
    c.emit(StoreGlobal, int64(g.Index), 0)
}
c.emit(Push, 0, 0)
c.emit(Ret, 0, 0)
p.Funcs = append(p.Funcs, initInfo)
p.Init = 0
```

`__init` 没有参数、没有局部变量，只做三件事：

1. 按声明顺序计算每个全局变量的初始化表达式；
2. 用 `STORE_GLOBAL` 写入；
3. 返回 0。

全局变量本身在内存中已经为零，所以没有初始化器的全局变量不需要生成任何代码。

初始化顺序很重要：

```c
var a: int = 1;
var b: int = a + 1;
```

`b` 的初始化能看到 `a` 已经被赋值。如果反过来写：

```c
var b: int = a + 1;
var a: int = 1;
```

语义分析允许这种写法（因为所有全局变量都可见），但运行到 `b` 的初始化时，`a` 仍然是 0。这是“声明顺序决定初始化顺序”的直接后果。C、C++ 等语言也有类似的规则和陷阱。

## 9.4 编译函数体

每个用户函数：

```go
for _, f := range prog.Funcs {
    info := &FuncInfo{
        Name: f.Name, Start: len(p.Code),
        NArgs: len(f.Params), NLocals: f.NLocals,
    }
    if err := c.block(f.Body); err != nil {
        return nil, err
    }
    c.emit(Push, 0, 0)
    c.emit(Ret, 0, 0)
    p.Funcs = append(p.Funcs, info)
}
```

最后两条 `PUSH 0; RET` 是“兜底返回”。语义分析已经保证所有路径都有 `return`，所以正常情况下不会执行到它们；但生成它们可以让字节码在异常情况下也有确定行为。

`f.NLocals` 是语义分析算出的槽位总数，包含参数。函数体里的 `LOAD_LOCAL` 使用这些槽位。

## 9.5 调用指令

函数调用编译成：

```text
<求值 arg0>
<求值 arg1>
...
CALL funcIndex, nargs
```

```go
for _, a := range n.Args {
    if err := c.expr(a); err != nil {
        return err
    }
}
idx := c.funcIndex[n.Func]
c.emit(Call, int64(idx), int64(len(n.Args)))
```

实参从左到右压栈。`CALL` 的参数个数告诉虚拟机要复制多少个值、返回时清理多少空间。

### 9.5.1 虚拟机如何处理

回顾第 6 章的调用逻辑：

```text
base = sp
copy(args, sp-nargs .. sp)
sp = base + nlocals
push frame {retPC, base, callerSp: base-nargs}
pc = callee.Start
```

新帧的参数槽位就是 `base + 0 .. base + nargs-1`。函数体里的 `LOAD_LOCAL 0` 读取第一个参数。

返回时：

```text
r = pop()
frame = pop()
sp = frame.callerSp
push(r)
pc = frame.retPC
```

`callerSp` 是参数压入之前的位置，所以返回后参数被自动清理，栈顶只剩返回值。

### 9.5.2 一个调用例子

```c
func add(a: int, b: int): int {
    return a + b;
}

func main(): int {
    return add(10, 20);
}
```

`main`：

```text
PUSH 10
PUSH 20
CALL 1, 2
RET
```

`add`：

```text
LOAD_LOCAL 0
LOAD_LOCAL 1
ADD
RET
```

执行到 `CALL` 时：

```text
操作数栈： [10, 20]
base = sp
复制后：   [10, 20, 10, 20]
新帧 base 指向第二个 10
sp 移到新帧末尾
```

`add` 返回 30 后，`sp` 恢复到第一个 10 的位置，压入 30：

```text
操作数栈： [30]
```

然后 `main` 的 `RET` 把 30 返回给虚拟机入口。

## 9.6 递归

递归不需要任何特殊指令。每次 `CALL` 都会创建新帧，参数和局部变量互不覆盖：

```c
func fact(n: int): int {
    if n == 0 {
        return 1;
    }
    return n * fact(n - 1);
}
```

`fact(3)` 的帧栈：

```text
fact(3)  n=3  → 3 * fact(2)
fact(2)  n=2  → 2 * fact(1)
fact(1)  n=1  → 1 * fact(0)
fact(0)  n=0  → 1
```

返回时逐层相乘。虚拟机的 `frames` 切片会增长到 4 层，然后逐层弹出。

## 9.7 非局部变量：全局变量

“非局部变量”指的是不在当前函数局部作用域里声明的变量。Cub 只有一种：**全局变量**。

```c
var counter: int = 0;

func inc(): int {
    counter = counter + 1;
    return counter;
}
```

`inc` 里的 `counter` 不是参数，也不是局部变量。语义分析把它解析为全局引用：

```go
type VarRef struct {
    Name        string
    Typ         Type
    IsGlobal    bool
    Slot        int
    GlobalIndex int
}
```

字节码使用 `LOAD_GLOBAL` / `STORE_GLOBAL`，下标是 `GlobalIndex`。

全局变量和局部变量的区别不只是“作用域”：

| | 局部变量 | 全局变量 |
|---|---|---|
| 存储位置 | 当前帧的槽位 | 独立的数据区 |
| 生命周期 | 函数调用期间 | 整个程序 |
| 地址 | `frame.base + slot` | 全局数据地址 |
| 初始化 | 每次执行声明时 | 程序启动时一次 |

在虚拟机里，全局变量放在 `mem[1..G]`，地址 0 保留给 `null`。在机器码里，全局变量放在 ELF 的数据段，第 15 章会看到它们如何被加载。

### 9.7.1 全局变量的地址

`&g` 需要全局变量的地址。字节码用 `ADDR_GLOBAL`：

```text
ADDR_GLOBAL 0
```

虚拟机压入 `1`（下标 0 加 1）。机器码则压入数据段中的真实地址。两种后端的地址数值不同，但语义一致：都指向同一个全局存储单元。

### 9.7.2 为什么不做闭包

Cub 的函数只能顶层声明，不能嵌套，也不能把函数作为值。因此函数里不会出现“捕获外层函数局部变量”的情况。

这是一个有意的简化。闭包需要：

- 函数类型和函数值；
- 堆分配的环境对象；
- 捕获变量的分析；
- 间接调用；
- 环境指针的传递和生命周期管理。

这些都可以实现，但会让本书的后端复杂度成倍增加。第 9.9 节给出扩展思路。

## 9.8 语义分析如何区分局部与全局

语义分析的 `lookup` 先查作用域栈，再查全局表：

```go
func (c *Checker) lookup(name string) *ast.VarRef {
    for i := len(c.scopes) - 1; i >= 0; i-- {
        if r, ok := c.scopes[i].vars[name]; ok {
            return r
        }
    }
    if r, ok := c.globalRefs[name]; ok {
        return r
    }
    return nil
}
```

因此：

```c
var x: int = 1;

func f(): int {
    var x: int = 2;
    return x;       // 局部 x
}

func g(): int {
    return x;       // 全局 x
}
```

`f` 里的 `x` 是局部变量，`g` 里的 `x` 是全局变量。它们可以同名，因为作用域不同。

局部变量可以遮蔽全局变量，但反过来不行：全局变量不能引用某个函数的局部变量。

## 9.9 如果要支持闭包

假设我们给 Cub 加入嵌套函数：

```c
func outer(x: int): int {
    func inner(y: int): int {
        return x + y;
    }
    return inner(2);
}
```

`inner` 访问了 `outer` 的局部变量 `x`。这需要**静态链**（static link）或**闭包环境**。

### 9.9.1 静态链

每个帧保存一个指向“定义它的外层帧”的指针。访问非局部变量时，沿着静态链走固定层数：

```text
inner 的帧 → static link → outer 的帧 → 取 x
```

调用 `inner` 时，调用者必须把正确的 `outer` 帧传进去。这要求编译器知道每个函数的词法父函数，以及调用点的嵌套深度。

### 9.9.2 闭包

如果 `inner` 可以作为值返回：

```c
func make_adder(x: int): ??? {
    func add(y: int): int { return x + y; }
    return add;
}
```

那么 `outer` 返回后，`x` 不能留在栈上。必须把它**装箱**到堆上，形成一个闭包对象：

```text
closure = { code: add 的地址, env: { x: ... } }
```

调用闭包时，先从闭包对象里取出代码地址和环境指针，再间接调用。

### 9.9.3 对本书后端的影响

- 需要函数类型和函数值；
- `CALL` 可能变成间接调用；
- 参数传递需要额外的环境指针；
- 堆分配和生命周期管理变得重要；
- 机器码需要处理函数指针和闭包布局。

这些都不是不可逾越的，但会把一本“最小完整编译器”的书变成两本。我们选择把精力放在“从源码到机器码”的主干上。

## 9.10 验证

```c
var counter: int = 0;

func inc(): int {
    counter = counter + 1;
    return counter;
}

func fact(n: int): int {
    if n == 0 {
        return 1;
    }
    return n * fact(n - 1);
}

func main(): int {
    inc();
    inc();
    print_int(counter);   // 2
    println();
    print_int(fact(5));   // 120
    println();
    return 0;
}
```

三种执行方式都应输出：

```text
2
120
```

## 9.11 练习

1. 实现嵌套函数和静态链。先只支持“内层函数在父函数返回前调用”，不要求把函数作为值。
2. 给函数增加默认参数。默认值在调用点求值，还是在函数体内求值？两种语义有什么不同？
3. 实现函数重载（按参数个数）。字节码的 `CALL` 需要增加什么信息？
4. 增加 `extern` 函数声明，让 Cub 能调用 Linux 系统调用。你需要在机器码阶段生成什么？
5. 如果全局变量初始化顺序出错，程序会出现什么现象？写一个例子并解释。

下一章，我们给语言加上**模块系统**：目录名就是模块名，每个文件用 `module x;` 声明归属，默认私有，用 `pub` 公开，用 `import x;` 和 `x.name` 访问其他模块。这样程序就可以拆成多个文件、多个目录，而不再共享一个全局名字空间。
