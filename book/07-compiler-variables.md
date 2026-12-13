# 第 7 章 编译器：变量与表达式

## 7.1 从“求值”到“生成指令”

解释器遇到 `a + b` 时，直接算出结果：

```go
x := eval(a)
y := eval(b)
return x + y
```

编译器遇到同样的树，不能算，只能生成“以后怎么算”的指令：

```text
LOAD_LOCAL a
LOAD_LOCAL b
ADD
```

这是一个根本性的转变：**编译器不执行程序，它生成执行程序的步骤**。

本章实现表达式、变量、赋值和函数调用。控制流留给下一章，因为跳转需要标签和回填，值得单独讲。

## 7.2 编译器的输入已经“准备好了”

[`code/sema/sema.go`](../code/sema/sema.go) 已经做了三件关键的事：

1. 每个 `Ident` 都有 `Obj *VarRef`，指向它绑定的变量；
2. 每个局部变量都有槽位号 `Slot`，每个全局变量都有 `GlobalIndex`；
3. 每个 `Call` 都有 `Func *FuncDecl` 或 `Builtin string`。

所以字节码编译器不需要再做名字查找。它只需要根据注解选择指令：

```go
case *ast.Ident:
    if n.Obj.IsGlobal {
        c.emit(LoadGlobal, int64(n.Obj.GlobalIndex), 0)
    } else {
        c.emit(LoadLocal, int64(n.Obj.Slot), 0)
    }
```

这是把“语义分析”和“代码生成”分开的最大好处：代码生成器可以假设输入是合法的。

## 7.3 编译器结构

```go
type compiler struct {
    p         *Program
    labels    map[int]int
    nextLabel int
    loops     []loopCtx
    funcIndex map[*ast.FuncDecl]int
}
```

- `p`：正在构造的字节码程序；
- `labels`：符号标签 → 指令下标；
- `nextLabel`：标签编号生成器；
- `loops`：循环上下文栈，用于 `break` / `continue`；
- `funcIndex`：函数声明 → 函数下标。

发射一条指令：

```go
func (c *compiler) emit(op Op, a, b int64) int {
    c.p.Code = append(c.p.Code, Instr{Op: op, A: a, B: b})
    return len(c.p.Code) - 1
}
```

生成一个尚未确定位置的标签：

```go
func (c *compiler) label() int {
    c.nextLabel++
    return c.nextLabel
}

func (c *compiler) place(l int) {
    c.labels[l] = len(c.p.Code)
}
```

跳转指令先填标签编号，等所有代码生成完，再统一替换成真实 PC：

```go
for i := range p.Code {
    switch p.Code[i].Op {
    case Jmp, Jz, Jnz:
        pc := c.labels[int(p.Code[i].A)]
        p.Code[i].A = int64(pc)
    }
}
```

这种技术叫**回填**（backpatching）。它让我们可以先写“跳到后面某个位置”，而不用提前知道那个位置。

## 7.4 处理变量声明

局部变量声明编译成“计算初始化表达式，然后存入槽位”：

```go
case *ast.VarStmt:
    if n.Decl.Init != nil {
        if err := c.expr(n.Decl.Init); err != nil {
            return err
        }
    } else {
        c.emit(Push, 0, 0)
    }
    if n.Decl.IsGlobal {
        c.emit(StoreGlobal, int64(n.Decl.Index), 0)
    } else {
        c.emit(StoreLocal, int64(n.Decl.Index), 0)
    }
```

例如：

```c
var x: int = 1 + 2;
```

生成：

```text
PUSH 1
PUSH 2
ADD
STORE_LOCAL x
```

没有初始化时：

```c
var x: int;
```

生成：

```text
PUSH 0
STORE_LOCAL x
```

`bool` 的零值是 0，`ptr` 的零值也是 0，所以统一压 0 即可。

## 7.5 读取变量

读取局部变量用 `LOAD_LOCAL`，读取全局变量用 `LOAD_GLOBAL`：

```go
case *ast.Ident:
    if n.Obj.IsGlobal {
        c.emit(LoadGlobal, int64(n.Obj.GlobalIndex), 0)
    } else {
        c.emit(LoadLocal, int64(n.Obj.Slot), 0)
    }
```

字节码里的变量访问是**零次名字查找**。`LOAD_LOCAL 2` 直接说“当前帧第 2 个槽位”，虚拟机不需要知道变量叫什么。

## 7.6 赋值与左值

赋值分两类。

### 7.6.1 直接给变量赋值

```c
x = expr;
```

先编译右值，再存：

```go
if id, ok := n.Target.(*ast.Ident); ok {
    if err := c.expr(n.Value); err != nil {
        return err
    }
    if id.Obj.IsGlobal {
        c.emit(StoreGlobal, int64(id.Obj.GlobalIndex), 0)
    } else {
        c.emit(StoreLocal, int64(id.Obj.Slot), 0)
    }
    return nil
}
```

例如 `x = y + 1`：

```text
LOAD_LOCAL y
PUSH 1
ADD
STORE_LOCAL x
```

### 7.6.2 通过指针赋值

```c
*p = expr;
p[i] = expr;
```

需要先算出地址，再算值，最后 `STORE_IND`：

```go
if err := c.addr(n.Target); err != nil {
    return err
}
if err := c.expr(n.Value); err != nil {
    return err
}
c.emit(StoreInd, 0, 0)
```

`addr` 负责生成“这个左值的地址”：

```go
func (c *compiler) addr(e ast.Expr) error {
    switch n := e.(type) {
    case *ast.Ident:
        if n.Obj.IsGlobal {
            c.emit(AddrGlobal, int64(n.Obj.GlobalIndex), 0)
        } else {
            c.emit(AddrLocal, int64(n.Obj.Slot), 0)
        }
    case *ast.Deref:
        return c.expr(n.X)
    case *ast.Index:
        if err := c.expr(n.X); err != nil {
            return err
        }
        if err := c.expr(n.Idx); err != nil {
            return err
        }
        c.emit(PtrAdd, 0, 0)
    default:
        return fmt.Errorf("%s: expression has no address", e.Pos())
    }
    return nil
}
```

三个分支对应三种左值：

- 变量：`ADDR_LOCAL` / `ADDR_GLOBAL`；
- `*p`：地址就是 `p` 的值，直接编译 `p`；
- `p[i]`：地址是 `p + i`，用 `PTR_ADD`。

注意 `PtrAdd` 的单位是“元素”。虚拟机里地址是单元下标，所以直接相加；机器码里地址是字节，所以会乘以 8。这个差异被封装在一条指令里，前端不需要知道。

## 7.7 解引用与下标

读取 `*p`：

```go
case *ast.Deref:
    if err := c.expr(n.X); err != nil {
        return err
    }
    c.emit(LoadInd, 0, 0)
```

读取 `p[i]`：

```go
case *ast.Index:
    if err := c.addr(n); err != nil {
        return err
    }
    c.emit(LoadInd, 0, 0)
```

也就是说，`p[i]` 被统一处理成 `*(p + i)`。这简化了类型检查和代码生成。

## 7.8 算术与比较

二元运算的编译非常机械：

```go
if err := c.expr(n.X); err != nil { return err }
if err := c.expr(n.Y); err != nil { return err }

switch n.Op {
case "+":
    c.emit(Add, 0, 0)
case "-":
    c.emit(Sub, 0, 0)
case "*":
    c.emit(Mul, 0, 0)
case "/":
    c.emit(Div, 0, 0)
case "%":
    c.emit(Mod, 0, 0)
case "==":
    c.emit(Eq, 0, 0)
// ...
}
```

先左后右，保证求值顺序和解释器一致。

### 7.8.1 指针加法

`p + i` 不能直接发 `ADD`，因为后端需要把 `i` 乘以元素大小。字节码用专门的 `PTR_ADD`：

```go
if n.Op == "+" && (n.X.GetType() == ast.Ptr || n.Y.GetType() == ast.Ptr) {
    if n.X.GetType() == ast.Ptr {
        c.expr(n.X)
        c.expr(n.Y)
    } else {
        c.expr(n.Y) // 先压指针
        c.expr(n.X) // 再压整数
    }
    c.emit(PtrAdd, 0, 0)
    return nil
}
```

`i + p` 和 `p + i` 在语义上等价，但栈上的顺序必须统一为“指针在下，整数在上”，这样后端才知道哪个是哪个。

指针减法 `p - i` 编译成“取负，再做指针加法”：

```go
if n.Op == "-" && n.X.GetType() == ast.Ptr {
    c.expr(n.X)
    c.expr(n.Y)
    c.emit(Neg, 0, 0)
    c.emit(PtrAdd, 0, 0)
    return nil
}
```

### 7.8.2 一元运算

```go
case *ast.Unary:
    if err := c.expr(n.X); err != nil {
        return err
    }
    switch n.Op {
    case "-":
        c.emit(Neg, 0, 0)
    case "!":
        c.emit(Not, 0, 0)
    }
```

`&x` 由 `addr` 处理，`*p` 由 `Deref` 处理，不会走到这里。

## 7.9 函数调用与内建函数

普通函数调用：

```go
for _, a := range n.Args {
    if err := c.expr(a); err != nil {
        return err
    }
}
idx := c.funcIndex[n.Func]
c.emit(Call, int64(idx), int64(len(n.Args)))
```

实参从左到右压栈。`CALL` 的两个参数分别是函数下标和参数个数。虚拟机用参数个数来复制实参、清理栈。

内建函数没有函数体，直接翻译成专用指令：

```go
switch n.Builtin {
case "print_int":
    c.expr(n.Args[0])
    c.emit(PrintInt, 0, 0)
case "print_bool":
    c.expr(n.Args[0])
    c.emit(PrintBool, 0, 0)
case "println":
    c.emit(Println, 0, 0)
case "print_str":
    lit := n.Args[0].(*ast.StringLit)
    c.emit(PrintStr, int64(lit.Index), 0)
case "alloc":
    c.expr(n.Args[0])
    c.emit(Alloc, 0, 0)
}
```

`print_str` 的参数必须是字符串字面量，所以可以直接取它的字符串池下标，不需要在运行时传递字符串对象。

## 7.10 表达式语句

如果表达式只用于副作用，例如：

```c
print_int(x);
x + 1;
```

编译器会生成表达式代码，然后弹掉结果：

```go
case *ast.ExprStmt:
    if err := c.expr(n.X); err != nil {
        return err
    }
    c.emit(Pop, 0, 0)
```

语义分析并不禁止 `x + 1;` 这种无意义语句。它合法，只是没有效果。工业编译器会给出警告；本书不做。

## 7.11 一个完整的例子

```c
var g: int = 5;

func add(a: int, b: int): int {
    return a + b;
}

func main(): int {
    var x: int = 3;
    var y: int = add(x, g);
    print_int(y);
    return 0;
}
```

`main` 的字节码大致是：

```text
PUSH 3
STORE_LOCAL 0        ; x
LOAD_LOCAL 0
LOAD_GLOBAL 0
CALL 1, 2            ; add(x, g)
STORE_LOCAL 1        ; y
LOAD_LOCAL 1
PRINT_INT
POP                  ; 丢弃 print_int 的返回值
PUSH 0
RET
```

`add` 的字节码：

```text
LOAD_LOCAL 0
LOAD_LOCAL 1
ADD
RET
```

可以用命令查看真实输出：

```bash
./cub bc examples/features.cub
```

`cub bc` 会先打印函数表，再逐条打印指令。对照源码，找出每条指令对应的表达式。

## 7.12 常见错误

**错误一：赋值顺序反了。**
`*p = v` 必须先算地址，再算值。如果先算值，`STORE_IND` 弹栈顺序就错了。

**错误二：局部槽位和参数槽位冲突。**
语义分析把参数放在 0..n-1，局部变量从 n 开始。字节码编译器必须使用 `Obj.Slot`，不能自己重新编号。

**错误三：字符串字面量当普通值。**
`StringLit` 在表达式位置只压 0；真正的字符串输出由 `PRINT_STR` 用池下标完成。如果类型检查漏掉“字符串不能参与运算”，运行时就会看到无意义的值。

**错误四：指针加法没有用 `PTR_ADD`。**
在虚拟机里，`p + i` 和普通加法碰巧结果一样（都是单元下标），但在机器码里会差 8 倍。必须使用专用指令，才能让后端做正确的缩放。

## 7.13 练习

1. 为 `x += 1` 增加语法和字节码。它应该复用 `LOAD` / `STORE`，还是新增一条指令？
2. 实现常量折叠：如果 `1 + 2` 的两个操作数都是字面量，直接在编译期算出 3，只发 `PUSH 3`。
3. 给 `cub bc` 增加源码行号，把每条指令和它对应的源码位置一起打印。
4. 在 `expr` 里统计每种指令的生成次数，看看哪个表达式最“重”。
5. 如果允许 `print_str` 接收变量，字节码需要增加什么表示？运行时又需要保存什么？

下一章，我们加入跳转，让编译器能处理 `if`、`while`、`break` 和 `continue`。
