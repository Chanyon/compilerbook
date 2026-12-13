# 第 4 章 解释器：控制流与函数

## 4.1 控制流不是“返回一个值”

表达式求值返回一个值。语句则可能做三件不同的事：

- 正常执行完，继续下一条；
- 从函数返回；
- 跳出循环（`break`）或进入下一轮（`continue`）。

如果让每个 `evalStmt` 都返回一个 `Value`，就表达不了“返回”和“跳出”。用 Go 的 `panic` 也可以实现，但那样会把正常控制流和错误处理混在一起。

Cub 的解释器使用一个显式的信号枚举：

```go
type signal int

const (
    sigNone signal = iota
    sigReturn
    sigBreak
    sigContinue
)
```

语句的求值签名是：

```go
func (in *Interp) evalStmt(s ast.Stmt) (signal, Value, error)
```

`sigReturn` 时，第三个位置带着返回值；其他情况忽略返回值。`error` 只表示真正的运行时错误，例如除以零。

## 4.2 if / else

语法：

```c
if cond {
    ...
} else if cond2 {
    ...
} else {
    ...
}
```

`else if` 在语法树里就是“else 分支是一个 IfStmt”，不需要特殊节点。

语义分析检查条件必须是 `bool`：

```go
case *ast.IfStmt:
    t, err := c.checkExpr(n.Cond)
    if err != nil {
        return err
    }
    if t != ast.Bool {
        return c.errf(n.Cond.Pos(), "if condition must be bool, got %s", t)
    }
    if err := c.checkBlock(n.Then, true); err != nil {
        return err
    }
    if n.Else != nil {
        if err := c.checkStmt(n.Else); err != nil {
            return err
        }
    }
```

`checkBlock(n.Then, true)` 的第二个参数表示“进入新作用域”。因此 `if` 分支里声明的变量不会泄漏到外面。

解释执行：

```go
case *ast.IfStmt:
    c, err := in.evalExpr(n.Cond)
    if err != nil {
        return sigNone, Value{}, err
    }
    if c.K != KBool {
        return sigNone, Value{}, in.errf(n.Cond.Pos(), "condition is not a bool")
    }
    if c.B {
        return in.evalBlock(n.Then)
    }
    if n.Else != nil {
        return in.evalStmt(n.Else)
    }
    return sigNone, Value{}, nil
```

如果 `then` 分支里有 `return`，`evalBlock` 会把 `sigReturn` 原样传上来，外层函数调用就能收到返回值。

## 4.3 while

```c
while cond {
    body
}
```

求值循环：

```go
case *ast.WhileStmt:
    for {
        c, err := in.evalExpr(n.Cond)
        if err != nil {
            return sigNone, Value{}, err
        }
        if c.K != KBool {
            return sigNone, Value{}, in.errf(n.Cond.Pos(), "condition is not a bool")
        }
        if !c.B {
            return sigNone, Value{}, nil
        }
        sig, v, err := in.evalBlock(n.Body)
        if err != nil {
            return sigNone, Value{}, err
        }
        switch sig {
        case sigBreak:
            return sigNone, Value{}, nil
        case sigReturn:
            return sigReturn, v, nil
        }
    }
```

`continue` 不需要显式处理：它不在 `switch` 的 `break` / `return` 分支里，于是循环自然进入下一轮。这是“信号枚举”比异常更清晰的地方：每种信号的去向一目了然。

`break` 和 `continue` 只能出现在循环内，语义分析用 `loopDepth` 检查：

```go
case *ast.BreakStmt:
    if c.loopDepth == 0 {
        return c.errf(n.P, "break outside a loop")
    }
case *ast.ContinueStmt:
    if c.loopDepth == 0 {
        return c.errf(n.P, "continue outside a loop")
    }
```

进入 `while` 体时 `loopDepth++`，离开时 `loopDepth--`。

## 4.4 函数调用

### 4.4.1 声明与签名

函数声明包含名字、参数、返回类型和函数体：

```go
type FuncDecl struct {
    P       Pos
    Name    string
    Params  []*Param
    Ret     Type
    Body    *Block
    Index   int // 在 Program.Funcs 中的下标
    NLocals int // 槽位总数（含参数）
}
```

所有函数都必须是顶层声明。语义分析先收集所有签名，再检查函数体，所以函数可以调用在它后面声明的函数：

```c
func even(n: int): int {
    if n == 0 { return 1; }
    return odd(n - 1);
}

func odd(n: int): int {
    if n == 0 { return 0; }
    return even(n - 1);
}
```

如果一边解析一边检查，`even` 看到 `odd` 时就会失败。**先收集、后检查**是编译器处理前向引用的常用办法。

### 4.4.2 调用时的帧

解释器维护一个帧栈：

```go
type Interp struct {
    prog    *ast.Program
    globals []*Cell
    frames  [][]*Cell
    depth   int
}
```

调用函数时：

1. 为新帧分配 `f.NLocals` 个槽位；
2. 把实参放进参数对应的槽位；
3. 压入帧栈；
4. 执行函数体；
5. 弹出帧，检查是否收到 `sigReturn`。

```go
func (in *Interp) call(f *ast.FuncDecl, args []Value) (Value, error) {
    if in.depth >= maxCallDepth {
        return Value{}, in.errf(f.P, "call stack too deep")
    }
    frame := make([]*Cell, f.NLocals)
    for i, p := range f.Params {
        frame[p.Slot] = newCell(args[i])
    }
    in.frames = append(in.frames, frame)
    in.depth++
    sig, ret, err := in.evalBlock(f.Body)
    in.depth--
    in.frames = in.frames[:len(in.frames)-1]
    if err != nil {
        return Value{}, err
    }
    if sig != sigReturn {
        return Value{}, in.errf(f.P, "function %q returned without a value", f.Name)
    }
    return ret, nil
}
```

注意：**新帧的父作用域不是调用者的帧**。局部变量只能通过当前帧的槽位访问，不能访问调用者的局部变量。Cub 没有闭包，所以也不需要保存“定义时的环境”。

### 4.4.3 实参求值顺序

调用表达式先从左到右求值所有实参，再进入函数：

```go
args := make([]Value, len(n.Args))
for i, a := range n.Args {
    v, err := in.evalExpr(a)
    if err != nil {
        return Value{}, err
    }
    args[i] = v
}
return in.call(n.Func, args)
```

这个顺序会影响带副作用的程序：

```c
print_int(next());  // 先求值 next()
```

Cub 明确规定从左到右。后面的字节码编译器会保持同样的顺序，三种执行方式才不会出现行为差异。

### 4.4.4 递归与调用深度

递归调用就是普通的函数调用。每次调用都会创建新帧，所以局部变量互不干扰：

```c
func sum(n: int): int {
    if n == 0 {
        return 0;
    }
    var rest: int = sum(n - 1);
    return n + rest;
}
```

`sum(3)` 的帧栈大致是：

```text
sum(3)  rest = sum(2)
sum(2)  rest = sum(1)
sum(1)  rest = sum(0)
sum(0)  返回 0
```

每一层的 `rest` 位于不同的帧，互不覆盖。

解释器设置了一个 `maxCallDepth = 10000` 的保护。真实的机器栈更小，深层递归会触发栈溢出；第 12 章会看到 Linux 如何用 guard page 保护栈。

## 4.5 main 与程序入口

`main` 是一个普通的无参函数，只是它的返回值会作为进程退出码：

```go
main := prog.FuncByName["main"]
v, err := in.call(main, nil)
if err != nil {
    return 0, err
}
return int(v.I), nil
```

语义分析会检查：

```go
main, ok := c.prog.FuncByName["main"]
if !ok {
    return fmt.Errorf("program has no main function")
}
if len(main.Params) != 0 {
    return c.errf(main.P, "main must not take parameters")
}
if main.Ret != ast.Int {
    return c.errf(main.P, "main must return int")
}
```

在 Linux 上，退出码只有低 8 位有效。`main` 返回 256 时，`$?` 看到的是 0。这是操作系统的约定，不是编译器的问题。

## 4.6 一个完整的例子：斐波那契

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

执行 `fib(4)` 的过程：

```text
fib(4)
├─ fib(3)
│  ├─ fib(2)
│  │  ├─ fib(1) -> 1
│  │  └─ fib(0) -> 0
│  └─ fib(1) -> 1
└─ fib(2)
   ├─ fib(1) -> 1
   └─ fib(0) -> 0
```

这个展开是理解“调用栈”的最好图示。每一层都有自己的 `n`，返回时把结果相加。

## 4.7 语义分析如何保证“一定有返回值”

Cub 的函数都返回值，所以每个函数体都必须在所有路径上返回。语义分析用一个保守的判定：

```go
func blockAlwaysReturns(b *ast.Block) bool {
    if len(b.Stmts) == 0 {
        return false
    }
    return stmtAlwaysReturns(b.Stmts[len(b.Stmts)-1])
}

func stmtAlwaysReturns(s ast.Stmt) bool {
    switch n := s.(type) {
    case *ast.ReturnStmt:
        return true
    case *ast.BlockStmt:
        return blockAlwaysReturns(n.Body)
    case *ast.IfStmt:
        return n.Else != nil &&
            blockAlwaysReturns(n.Then) &&
            stmtAlwaysReturns(n.Else)
    }
    return false
}
```

这个判定比较保守：

- `if` 必须有 `else`，且两个分支都返回；
- `while` 一律认为可能不返回；
- `break`、`continue` 不改变“函数是否返回”的判断。

因此下面这个函数会被拒绝，尽管它实际上永远不会正常结束：

```c
func f(): int {
    while true {
        // 没有 return
    }
}
```

工业编译器会做更精细的控制流分析。这里选择保守规则，保证不会生成“函数末尾没有返回值”的机器码。

## 4.8 验证

```c
func even(n: int): int {
    if n == 0 { return 1; }
    return odd(n - 1);
}

func odd(n: int): int {
    if n == 0 { return 0; }
    return even(n - 1);
}

func main(): int {
    print_bool(even(10) == 1);
    println();
    print_bool(odd(10) == 1);
    println();
    return 0;
}
```

输出：

```text
1
0
```

## 4.9 练习

1. 给 Cub 增加 `for` 语句。你可以把它在解析阶段脱糖成 `while`，也可以新增 AST 节点。
2. 增加 `do { ... } while cond;`，注意 `continue` 应该跳到条件判断，而不是循环体开头。
3. 让 `maxCallDepth` 可配置，并在超限时打印当前函数名和调用位置。
4. 实现尾递归优化：如果 `return f(...)` 是函数最后一条语句，可以复用当前帧。解释器里怎么做？字节码和机器码里又怎么做？
5. 想一想：如果 Cub 支持嵌套函数，`call` 创建新帧时还需要保存什么？第 9 章会讨论。

到这里，第一部分结束。我们已经有了一门能运行的语言。接下来要问一个更底层的问题：CPU 到底是如何执行“加法”和“函数调用”的？
