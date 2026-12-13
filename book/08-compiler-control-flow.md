# 第 8 章 编译器：控制流

## 8.1 跳转是控制流的全部

CPU 没有“if 语句”这种指令，它只有：

- 无条件跳转 `jmp`；
- 条件跳转 `jz` / `jnz`（以及更多条件码）。

高级语言里的 `if`、`while`、`for`、`break`、`&&`、`||`，最终都变成“比较 + 条件跳转 + 无条件跳转”。

字节码也一样：

```text
JMP  target     ; 直接跳
JZ   target     ; 弹出栈顶，为 0 则跳
JNZ  target     ; 弹出栈顶，非 0 则跳
```

编译器的工作，是把嵌套的语句结构翻译成这些跳转和标签。

## 8.2 if / else

### 8.2.1 没有 else

```c
if cond {
    body
}
next;
```

应该变成：

```text
    <cond>
    JZ Lend
    <body>
Lend:
    <next>
```

条件为假时跳过 `body`，为真时执行完自然落到 `Lend`。

### 8.2.2 有 else

```c
if cond {
    then
} else {
    els
}
next;
```

```text
    <cond>
    JZ Lelse
    <then>
    JMP Lend
Lelse:
    <els>
Lend:
    <next>
```

`then` 执行完必须跳过 `else`，否则会“两个分支都执行”。

### 8.2.3 实现

```go
case *ast.IfStmt:
    lElse := c.label()
    lEnd := c.label()

    if err := c.expr(n.Cond); err != nil {
        return err
    }
    c.emit(Jz, int64(lElse), 0)

    if err := c.block(n.Then); err != nil {
        return err
    }
    c.emit(Jmp, int64(lEnd), 0)

    c.place(lElse)
    if n.Else != nil {
        if err := c.stmt(n.Else); err != nil {
            return err
        }
    }
    c.place(lEnd)
```

即使没有 `else`，也会生成一个空的 `JMP Lend`。这是一条无用的跳转，但实现简单，而且可以被后续的跳转优化删掉。本书不做优化。

`else if` 不需要特殊处理：`n.Else` 是另一个 `IfStmt`，递归调用 `c.stmt` 即可。

## 8.3 while

```c
while cond {
    body
}
next;
```

```text
Lstart:
    <cond>
    JZ Lend
    <body>
    JMP Lstart
Lend:
    <next>
```

条件在每轮开始时重新计算。`body` 执行完跳回 `Lstart`。

```go
case *ast.WhileStmt:
    lStart := c.label()
    lEnd := c.label()

    c.place(lStart)
    if err := c.expr(n.Cond); err != nil {
        return err
    }
    c.emit(Jz, int64(lEnd), 0)

    c.loops = append(c.loops, loopCtx{
        breakLabel:    lEnd,
        continueLabel: lStart,
    })
    err := c.block(n.Body)
    c.loops = c.loops[:len(c.loops)-1]
    if err != nil {
        return err
    }

    c.emit(Jmp, int64(lStart), 0)
    c.place(lEnd)
```

注意 `place(lStart)` 在生成条件之前。`continue` 应该跳到 `Lstart`，也就是重新判断条件，而不是跳过条件直接执行循环体。

## 8.4 break 与 continue

循环上下文栈保存当前循环的两个标签：

```go
type loopCtx struct {
    breakLabel    int
    continueLabel int
}
```

遇到 `break`，跳到 `breakLabel`；遇到 `continue`，跳到 `continueLabel`：

```go
case *ast.BreakStmt:
    c.emit(Jmp, int64(c.loops[len(c.loops)-1].breakLabel), 0)

case *ast.ContinueStmt:
    c.emit(Jmp, int64(c.loops[len(c.loops)-1].continueLabel), 0)
```

为什么用栈？因为循环可以嵌套：

```c
while a {
    while b {
        break;      // 只跳出内层
    }
    continue;       // 继续外层
}
```

`break` / `continue` 总是作用于最内层循环，所以取栈顶即可。语义分析已经保证它们不在循环外。

## 8.5 短路求值

`&&` 和 `||` 不是普通的二元运算，它们有短路语义：

```c
if p != null && *p > 0 {
    ...
}
```

如果 `p` 是空指针，右边的 `*p` 不能求值。所以 `&&` 必须编译成跳转，而不是先算两边再 `AND`。

### 8.5.1 逻辑与

```c
a && b
```

语义：如果 `a` 为假，结果是假，不求值 `b`；否则结果是 `b`。

```text
    <a>
    JZ  Lfalse
    <b>
    JMP Lend
Lfalse:
    PUSH 0
Lend:
```

### 8.5.2 逻辑或

```c
a || b
```

语义：如果 `a` 为真，结果是真，不求值 `b`；否则结果是 `b`。

```text
    <a>
    JNZ Ltrue
    <b>
    JMP Lend
Ltrue:
    PUSH 1
Lend:
```

### 8.5.3 实现

```go
func (c *compiler) binary(n *ast.Binary) error {
    switch n.Op {
    case "&&":
        lFalse := c.label()
        lEnd := c.label()
        c.expr(n.X)
        c.emit(Jz, int64(lFalse), 0)
        c.expr(n.Y)
        c.emit(Jmp, int64(lEnd), 0)
        c.place(lFalse)
        c.emit(Push, 0, 0)
        c.place(lEnd)
        return nil
    case "||":
        lTrue := c.label()
        lEnd := c.label()
        c.expr(n.X)
        c.emit(Jnz, int64(lTrue), 0)
        c.expr(n.Y)
        c.emit(Jmp, int64(lEnd), 0)
        c.place(lTrue)
        c.emit(Push, 1, 0)
        c.place(lEnd)
        return nil
    }
    // 普通二元运算……
}
```

这段代码很好地说明了“表达式也可以包含控制流”。在编译器内部，表达式和语句的边界并没有那么严格。

## 8.6 一个完整的字节码例子

```c
func main(): int {
    var i: int = 0;
    var sum: int = 0;
    while i < 10 {
        i = i + 1;
        if i % 2 == 0 {
            continue;
        }
        sum = sum + i;
    }
    print_int(sum);
    return 0;
}
```

`while` 部分的字节码（省略具体下标）大致是：

```text
Lstart:
    LOAD_LOCAL i
    PUSH 10
    LT
    JZ Lend

    LOAD_LOCAL i
    PUSH 1
    ADD
    STORE_LOCAL i

    LOAD_LOCAL i
    PUSH 2
    MOD
    PUSH 0
    EQ
    JZ Lno_continue
    JMP Lstart
Lno_continue:

    LOAD_LOCAL sum
    LOAD_LOCAL i
    ADD
    STORE_LOCAL sum
    JMP Lstart

Lend:
    LOAD_LOCAL sum
    PRINT_INT
```

`continue` 直接跳到 `Lstart`，于是跳过后面的累加；`if` 的 `lElse` 就是 `Lno_continue`。所有标签在代码生成结束后都会被替换成真实 PC。

## 8.7 条件表达式的类型

在 Cub 里，`if` 和 `while` 的条件必须是 `bool`。这带来两个好处：

1. 不会出现 `if 1` 这种隐式转换；
2. 字节码不需要区分“整数真值”和“布尔真值”，0/1 就是假/真。

`&&`、`||`、`!` 也只接受 `bool`。比较运算（`<`、`==` 等）产生 `bool`。因此条件表达式总是 0/1。

如果将来加入整数真值，`JZ` 可以直接复用，但类型检查需要允许 `int` 出现在条件位置。这不会影响字节码，只会影响前端。

## 8.8 标签与回填

为什么不在生成跳转时直接填 PC？

因为在生成 `JZ Lend` 的时候，`Lend` 还没有出现。我们只能先记下一个符号标签，等所有代码生成完再回填。

这带来一个约束：**跳转指令的编码长度必须固定**。如果先假设短跳转（1 字节位移），后来发现目标太远需要改成 4 字节，前面所有标签的位置都会变化，回填就复杂了。

我们的字节码指令是定长的（`Op + A + B`），所以没有这个问题。机器码阶段会遇到同样的问题；第 13 章会用固定 32 位位移来解决。

## 8.9 常见错误

**错误一：`continue` 跳到循环体开头。**
如果 `continue` 跳回 `body` 的第一条指令，就会跳过条件判断，可能造成死循环。正确目标是 `Lstart`，也就是条件表达式之前。

**错误二：`else` 分支没有跳过。**
`then` 执行完必须 `JMP Lend`。否则 `then` 会“掉进” `else`。

**错误三：`&&` 用普通 `AND`。**
先求值两边再按位与，会破坏短路语义。`p != null && *p > 0` 在 `p` 为空时会崩溃。

**错误四：嵌套循环的 `break` 用错标签。**
必须使用循环上下文栈的栈顶，不能用一个全局的 `breakLabel`。

## 8.10 练习

1. 为 `for i := 0; i < n; i = i + 1 { ... }` 增加语法。你可以在解析阶段脱糖成 `while`，也可以新增 AST 节点。
2. 实现 `do { ... } while cond;`。`continue` 应该跳到条件判断，而不是循环体开头。
3. 增加 `else if` 的字节码优化：如果 `else` 分支本身是 `if`，能否少生成一条 `JMP`？
4. 给 `while` 增加 `loop` 标签名字，方便调试字节码。
5. 如果字节码指令不是定长的，回填需要怎么改？提示：两遍扫描或跳转 trampoline。

下一章，我们处理函数调用、调用约定和全局变量。
