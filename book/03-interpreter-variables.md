# 第 3 章 解释器：变量与作用域

## 3.1 变量不只是“名字到值的映射”

在脚本语言里，变量通常用一个哈希表保存：

```text
x -> 10
y -> 20
```

这在解释器里够用，但它掩盖了两个重要问题：

1. **作用域**：内层块的 `x` 和外层块的 `x` 是两个不同的变量，哈希表会互相覆盖。
2. **存储位置**：编译器后端不能查哈希表，它需要知道“这个变量在当前栈帧的第几个位置”。

所以从这一章开始，我们采用一个更接近真实编译器的模型：

- 语义分析阶段建立**作用域链**，把每个变量声明解析成一个**符号引用**（`VarRef`）；
- 每个局部变量获得一个函数内的**槽位编号**（slot）；
- 每个全局变量获得一个**全局下标**；
- 运行时，局部变量放在当前栈帧的槽位数组里，全局变量放在全局数组里。

这样，解释器和后面的字节码、机器码可以使用同一套名字解析结果。

## 3.2 符号表与作用域链

[`code/sema/sema.go`](../code/sema/sema.go) 用一组栈式的 `scope` 表示作用域：

```go
type scope struct {
    vars map[string]*ast.VarRef
}

type Checker struct {
    prog       *ast.Program
    globalRefs map[string]*ast.VarRef
    scopes     []*scope
    current    *ast.FuncDecl
    nextSlot   int
    loopDepth  int
}
```

`scopes` 是一个栈：进入块时 `pushScope`，离开时 `popScope`。查找变量时从栈顶往下找：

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

这个顺序非常重要：**局部变量优先于全局变量**。如果内层块声明了同名变量，它会遮住外层的变量，而不是修改外层变量。

### 3.2.1 声明局部变量

```go
func (c *Checker) declareLocal(name string, typ ast.Type, p ast.Pos) (*ast.VarRef, error) {
    s := c.scopes[len(c.scopes)-1]
    if _, ok := s.vars[name]; ok {
        return nil, c.errf(p, "duplicate variable %q in this scope", name)
    }
    ref := &ast.VarRef{Name: name, Typ: typ, Slot: c.nextSlot}
    c.nextSlot++
    s.vars[name] = ref
    return ref, nil
}
```

这里有两个不变量：

1. **同一作用域内不能重复声明**同名变量；
2. **不同作用域可以重名**，因为它们位于不同的 `scope`，并且获得不同的槽位。

槽位是只增不减的。即使两个变量在不同分支里，编译器也分别给它们编号，不做槽位复用。这不是最优的，但实现简单，且不会出现“一个变量覆盖另一个变量”的 bug。槽位复用留作本章练习；附录 C 也给出了优化方向。

### 3.2.2 遮蔽

```c
func main(): int {
    var x: int = 1;
    {
        var x: int = 2;
        print_int(x);   // 2
    }
    print_int(x);       // 1
    return 0;
}
```

语义分析过程：

1. 函数作用域压栈，声明 `x`，槽位 0；
2. 遇到内层块，压入新作用域，声明 `x`，槽位 1；
3. 内层 `print_int(x)` 从栈顶找到槽位 1；
4. 离开内层块，弹出作用域；
5. 外层 `print_int(x)` 找到槽位 0。

运行时，两个 `x` 分别存放在 `frame[0]` 和 `frame[1]`，互不影响。

## 3.3 变量的类型与零值

Cub 的变量声明必须写类型：

```c
var x: int;
var flag: bool;
var p: ptr;
```

如果没有初始化，变量获得该类型的零值：

| 类型 | 零值 |
|---|---|
| `int` | `0` |
| `bool` | `false` |
| `ptr` | `null` |

解释器用 `zero(t)` 构造零值：

```go
func zero(t ast.Type) Value {
    switch t {
    case ast.Bool:
        return Value{K: KBool}
    case ast.Ptr:
        return Value{K: KPtr}
    default:
        return Value{K: KInt}
    }
}
```

注意 `var x: int;` 和 `var x: int = 0;` 在语义上等价，但前者不需要生成初始化表达式，字节码可以直接压入 0。

## 3.4 语义分析：声明、读取、赋值

### 3.4.1 变量声明

`VarStmt` 检查类型、检查初始化表达式、分配槽位：

```go
case *ast.VarStmt:
    d := n.Decl
    if d.Typ == ast.Str || d.Typ == ast.Void {
        return c.errf(d.P, "variable %q cannot have type %s", d.Name, d.Typ)
    }
    if d.Init != nil {
        t, err := c.checkExpr(d.Init)
        if err != nil {
            return err
        }
        if t != d.Typ {
            return c.errf(d.Init.Pos(), "initializer has type %s, want %s", t, d.Typ)
        }
    }
    ref, err := c.declareLocal(d.Name, d.Typ, d.P)
    if err != nil {
        return err
    }
    d.Index = ref.Slot
    d.IsGlobal = false
```

`d.Index` 被填成槽位号。后面的解释器和字节码编译器直接使用它，不需要再查名字。

### 3.4.2 标识符

读取变量时，语义分析把 `Ident` 绑定到 `VarRef`：

```go
case *ast.Ident:
    ref := c.lookup(n.Name)
    if ref == nil {
        return ast.Invalid, c.errf(n.P, "undefined variable %q", n.Name)
    }
    n.Obj = ref
    n.SetType(ref.Typ)
    return ref.Typ, nil
```

`Ident.Obj` 是一个指针，指向符号表里的条目。注意：**同一个声明只会创建一个 `VarRef`**，所有引用它的 `Ident` 都指向同一个对象。

### 3.4.3 赋值与左值

赋值语句的左边必须是**左值**（lvalue）：可以放在赋值号左边、有确定存储位置的表达式。Cub 的左值有三种：

- 变量：`x`
- 解引用：`*p`
- 下标：`p[i]`

```go
func (c *Checker) checkLValue(e ast.Expr) (ast.Type, error) {
    switch e.(type) {
    case *ast.Ident, *ast.Deref, *ast.Index:
        return c.checkExpr(e)
    default:
        return ast.Invalid, c.errf(e.Pos(), "expression is not assignable")
    }
}
```

赋值语句先检查左值类型，再检查右值类型：

```go
tt, err := c.checkLValue(n.Target)
vt, err := c.checkExpr(n.Value)
if tt != vt {
    return c.errf(n.P, "cannot assign %s to %s", vt, tt)
}
```

因此 `1 = x`、`f() = 2`、`x + 1 = 3` 都会在编译期被拒绝。

## 3.5 运行时：栈帧与存储单元

### 3.5.1 Value

解释器的值是一个带标签的联合体：

```go
type Kind uint8

const (
    KInt Kind = iota
    KBool
    KPtr
    KStr
)

type Value struct {
    K Kind
    I int64
    B bool
    P *Pointer
    S string
}
```

`KStr` 只用于字符串字面量，不能声明字符串变量。这样 `print_str` 可以拿到内容，而类型系统不需要支持字符串运算。

### 3.5.2 Cell

每个局部变量和全局变量都放在一个 `Cell` 里：

```go
type Cell struct {
    mem []Value
    idx int
    id  *int
}

func newCell(v Value) *Cell {
    id := new(int)
    return &Cell{mem: []Value{v}, id: id}
}
```

为什么要用“一个只有单个元素的切片”而不是直接存 `Value`？

因为后面要实现 `&x`。取地址需要一个可以指向的存储位置。`mem []Value` 提供了一个连续数组，`idx` 是数组中的位置。对于普通变量，数组长度为 1，`idx` 为 0；对于 `alloc(n)` 分配的堆数组，`mem` 长度为 n，指针可以在其中移动。

`id` 用来判断两个指针是否指向同一个分配。不能直接用 Go 的切片比较，因为切片不可比较；也不能简单比较第一个元素的地址，因为空分配没有元素。

### 3.5.3 帧

函数调用时，解释器创建一个槽位数组：

```go
frame := make([]*Cell, f.NLocals)
for i, p := range f.Params {
    frame[p.Slot] = newCell(args[i])
}
in.frames = append(in.frames, frame)
```

`f.NLocals` 是语义分析算出的槽位总数，包含参数。参数按声明顺序占用前面的槽位，局部变量从后面继续编号。

读取局部变量：

```go
func (in *Interp) cellOf(n *ast.Ident) (*Cell, error) {
    if n.Obj.IsGlobal {
        return in.globals[n.Obj.GlobalIndex], nil
    }
    c := in.frame()[n.Obj.Slot]
    if c == nil {
        return nil, in.errf(n.P, "variable %q used before declaration", n.Name)
    }
    return c, nil
}
```

`in.frame()` 返回当前栈帧。`n.Obj.Slot` 是语义分析填好的槽位。**运行时完全没有名字查找**，只有数组下标。

## 3.6 执行声明与赋值

变量声明在运行时做两件事：计算初始化表达式，把结果放进当前帧的槽位。

```go
case *ast.VarStmt:
    v := zero(n.Decl.Typ)
    if n.Decl.Init != nil {
        var err error
        v, err = in.evalExpr(n.Decl.Init)
        if err != nil {
            return sigNone, Value{}, err
        }
    }
    slot := n.Decl.Index
    if n.Decl.IsGlobal {
        in.globals[slot].set(v)
    } else {
        in.frame()[slot] = newCell(v)
    }
```

注意：每次执行到 `var` 语句都创建一个新的 `Cell`。这在循环里很重要：

```c
var i: int = 0;
while i < 3 {
    var x: int = i * 10;
    print_int(x);
    i = i + 1;
}
```

每轮循环都会给 `x` 一个新的槽位单元，上一轮的值不会残留。

赋值语句先求右值，再写入左值：

```go
case *ast.AssignStmt:
    v, err := in.evalExpr(n.Value)
    if err != nil {
        return sigNone, Value{}, err
    }
    if err := in.assign(n.Target, v); err != nil {
        return sigNone, Value{}, err
    }
```

`assign` 根据左值类型分派：

```go
func (in *Interp) assign(target ast.Expr, v Value) error {
    switch n := target.(type) {
    case *ast.Ident:
        c, err := in.cellOf(n)
        if err != nil {
            return err
        }
        c.set(v)
        return nil
    case *ast.Deref:
        p, err := in.evalExpr(n.X)
        // 写入 *p
    case *ast.Index:
        // 计算 p + i，再写入
    }
}
```

## 3.7 全局变量

全局变量在程序启动时创建，生命周期贯穿整个程序：

```go
func Run(prog *ast.Program) (int, error) {
    in := &Interp{prog: prog}
    in.globals = make([]*Cell, len(prog.Globals))
    for _, g := range prog.Globals {
        in.globals[g.Index] = newCell(zero(g.Typ))
    }
    for _, g := range prog.Globals {
        if g.Init == nil {
            continue
        }
        v, err := in.evalExpr(g.Init)
        if err != nil {
            return 0, err
        }
        in.globals[g.Index].set(v)
    }

    main := prog.FuncByName["main"]
    v, err := in.call(main, nil)
    return int(v.I), err
}
```

全局初始化按声明顺序执行。后面的初始化表达式可以引用前面的全局变量，也可以调用函数。初始化时 `frames` 是空的，但函数调用会正常压入帧，所以 `init_counter()` 这种写法可以工作。

## 3.8 错误检查

语义分析会提前发现很多错误：

```c
func main(): int {
    x = 1;          // undefined variable "x"
    var y: bool = 3; // initializer has type int, want bool
    1 = 2;          // expression is not assignable
    return 0;
}
```

解释器还保留了一些运行时检查，例如除以零、未初始化槽位、空指针解引用。这些检查在后面的虚拟机中也会出现；到了机器码阶段，一部分会变成硬件异常。

## 3.9 验证

```c
func main(): int {
    var x: int = 10;
    {
        var x: int = 20;
        print_int(x);
        println();
    }
    print_int(x);
    println();

    var flag: bool;
    if flag {
        print_str("unreachable\n");
    } else {
        print_str("false\n");
    }
    return 0;
}
```

输出：

```text
20
10
false
```

## 3.10 练习

1. 让语义分析支持“变量必须先初始化才能读取”。这需要记录每个变量是否已赋值，并在控制流汇合时取交集。
2. 在局部变量离开作用域后回收槽位（提示：记录每个作用域开始时 `nextSlot` 的值，离开时恢复）。注意不要破坏循环中的重新声明。
3. 增加常量声明 `const N: int = 10;`，在语义分析阶段直接替换为字面量。
4. 如果两个局部变量永远不同时存活，能否共用同一个槽位？给出一个判断算法。
5. 解释为什么 `frame[slot]` 里存的是 `*Cell`，而不是直接存 `Value`。

下一章，我们加入控制流和函数调用，让解释器真正“活”起来。
